"""Tune mode: the tune knobs as tune.go has them, what the shell knows of
their live values (TuneState), and the controller's tune panel part
(TuneMixin): T on/off, the knob steppers and slider, Up/Down/Left/Right in
tune mode, and the "Save as shader…" name typed with forwarded keys.

The tune panel is open only while tune mode is on (overlay.py has the
overall design)."""

import math
import re

from PySide6.QtCore import Slot

from . import keymap as keymap_mod

# The tune knobs as tune.go has them: label, config key, step, lo, hi,
# decimals, the player's OSD name (its status `message` after a step is
# "<NAME> <value>"). Knob i: code 2i+1 up, 2i+2 down.
TUNE_SPECS = (
    ("Beam width", "beam_sigma", 0.02, 0.1, 0.5, 2, "BEAM WIDTH"),
    ("Bloom", "beam_bloom", 0.02, 0.0, 0.45, 2, "BEAM BLOOM"),
    ("Horizontal softness", "beam_h_sigma", 0.05, 0.0, 2.0, 2, "H SOFTNESS"),
    ("Grille size", "mask_size", 1.0, 1.0, 8.0, 0, "GRILLE SIZE"),
    ("Grille strength", "mask_strength", 0.05, 0.0, 1.0, 2, "GRILLE STRENGTH"),
    ("Phosphor decay", "phosphor_decay", 0.05, 0.0, 0.5, 2, "PHOSPHOR DECAY"),
    ("Black lift", "black_lift", 0.1, 0.0, 5.0, 1, "BLACK LIFT"),
    ("White nits", "white_nits", 10.0, 20.0, 400.0, 0, "WHITE NITS"),
    ("Flash balance", "flash_balance", 0.5, 0.0, 1.0, 1, "FLASH BALANCE"),
)
_TUNE_MSG = re.compile(r"^(%s) (-?\d+(?:\.\d+)?|AUTO)$" % "|".join(s[6] for s in TUNE_SPECS))
TUNE_MAX_STEPS = 60          # one slider drag sends at most this many steps
# beam_h_sigma's auto (a round spot, config.BeamHSigmaAuto): the knob's step
# below 0. tune.go: AUTO -up-> 0 -up-> 0.05 ...; 0 -down-> AUTO.
H_AUTO_KEY, H_AUTO = "beam_h_sigma", -1.0


def tune_step(value, spec, direction):
    """tune.go's step: round to the step grid, clamp."""
    step, lo, hi = spec[2], spec[3], spec[4]
    if spec[1] == H_AUTO_KEY:
        if value < 0:
            return 0.0 if direction > 0 else H_AUTO
        if value <= 0 and direction < 0:
            return H_AUTO
    return max(lo, min(hi, math.floor((value + direction * step) / step + 0.5) * step))


def tune_steps_to(cur, target, spec):
    """Signed steps from cur to target (a slider release), auto included."""
    direction = 1 if target > cur else -1
    best, distance = 0, abs(target - cur)
    for count in range(1, TUNE_MAX_STEPS + 1):
        next_value = tune_step(cur, spec, direction)
        if next_value == cur:
            break
        cur = next_value
        delta = abs(target - cur)
        if delta < distance:
            best, distance = direction * count, delta
        if (direction > 0 and cur >= target) or (direction < 0 and cur <= target):
            break
    return best

class TuneState:
    """What the shell knows of the live tune values. A player with status
    `tune` (PROTOCOL.md section 4: every knob's exact effective value) is
    authoritative. Without it, values come from the config at start (`beamplay
    config get`), the player's "<NAME> <value>" message after each step, and
    status `white_nits`. Without any value a knob shows its net steps."""

    def __init__(self):
        self.base = [None] * len(TUNE_SPECS)
        self.value = [None] * len(TUNE_SPECS)
        self.confirmed = [False] * len(TUNE_SPECS)
        self.steps = [0] * len(TUNE_SPECS)
        self.loaded = False

    def reset_from(self, config_text):
        self.loaded = True
        for i, spec in enumerate(TUNE_SPECS):
            v = None
            if config_text is not None:
                try:
                    t = config_text(spec[1])
                    v = float(t) if t not in (None, "") else None
                except (TypeError, ValueError):
                    v = None
            self.base[i] = v
        self.revert()

    def revert(self):
        self.value = list(self.base)
        self.confirmed = [False] * len(TUNE_SPECS)
        self.steps = [0] * len(TUNE_SPECS)

    def stepped(self, i, direction):
        self.steps[i] += direction
        if self.value[i] is not None:
            self.value[i] = tune_step(self.value[i], TUNE_SPECS[i], direction)
            if i in (0, 1) and self.value[0] is not None and self.value[1] is not None:
                limit = self.value[0] - 0.05
                cap = max(0.0, (math.ceil(limit / 0.02) - 1) * 0.02)
                while cap >= limit:
                    cap -= 0.02
                if self.value[1] >= limit:
                    self.value[1] = max(0.0, cap)
            self.confirmed[i] = False

    def from_message(self, msg):
        """True if msg changed what we know."""
        if msg == "TUNING RESET":
            self.revert()
            return True
        m = _TUNE_MSG.match(msg or "")
        if not m:
            return False
        i = next(k for k, s in enumerate(TUNE_SPECS) if s[6] == m.group(1))
        v = H_AUTO if m.group(2) == "AUTO" else float(m.group(2))
        if self.value[i] == v and self.confirmed[i]:
            return False
        self.value[i], self.confirmed[i] = v, True
        return True

    def from_status(self, st):
        tune = st.tune
        if isinstance(tune, dict) and tune:
            changed = False
            for i, spec in enumerate(TUNE_SPECS):
                v = tune.get(spec[1])
                if isinstance(v, (int, float)) and not isinstance(v, bool):
                    v = float(v)
                    if self.value[i] != v or not self.confirmed[i]:
                        self.value[i], self.confirmed[i] = v, True
                        if self.base[i] is None:
                            self.base[i] = v
                        changed = True
            return changed
        v = st.white_nits
        if isinstance(v, (int, float)) and v > 0:
            i = next(k for k, s in enumerate(TUNE_SPECS) if s[1] == "white_nits")
            if self.value[i] != float(v) or not self.confirmed[i]:
                self.value[i], self.confirmed[i] = float(v), True
                if self.base[i] is None or not self.steps[i]:
                    self.base[i] = float(v)
                return True
        return False

    def rows(self):
        out = []
        for i, (label, key, step, lo, hi, dec, _osd) in enumerate(TUNE_SPECS):
            v = self.value[i]
            if v is None:
                n = self.steps[i]
                shown = (f"{n:+d} step" + ("" if abs(n) == 1 else "s")) if n else "start"
            elif key == H_AUTO_KEY and v < 0:
                shown = ("" if self.confirmed[i] else "≈ ") + "auto (round)"
            else:
                shown = ("" if self.confirmed[i] else "≈ ") + f"{v:.{dec}f}"
            out.append({"index": i, "label": label, "key": key, "step": step, "lo": lo,
                        "hi": hi, "decimals": dec, "known": v is not None,
                        "value": max(lo, float(v)) if v is not None else lo, "text": shown,
                        "confirmed": self.confirmed[i], "steps": self.steps[i]})
        return out


class TuneMixin:
    """OverlayController's tune panel: state lives on the controller
    (_tune, _tune_state, _tune_idx, _name_edit; overlay.py __init__).

    Uses: overlay.py (the signals), overlay_input.py (run: a button takes the
    same path as its key, which comes back to _run_tune here), overlay_bar.py
    (_set_toast), overlay_surfaces.py (_place_tune)."""

    # ---- tune panel ----
    @Slot(bool)
    def set_tune(self, on):
        """Tune mode on maps the tune panel (the keys stay with the player; the
        tune keys and the knob arrows work); off unmaps it."""
        on = bool(on)
        if on == self._tune or (on and self._leaving):
            return
        self._tune = on
        if on:
            if not self._tune_state.loaded:
                self._tune_state.reset_from(self._config_text)
                self._tune_state.from_status(self.session.status)
            self._place_tune()            # the bar's height may have changed
            self.tune_panel.show()
            self.tuneChanged.emit()
        else:
            self._name_edit = None
            self.tune_panel.hide()
            self._hide_timer.start()
        self.changed.emit()

    @Slot(int, int)
    def tuneStep(self, knob, direction):
        """Stepper buttons / Left-Right in the tune panel: one tune.go step."""
        if 0 <= knob < len(TUNE_SPECS) and direction:
            self.run(f"tune_{keymap_mod.TUNE_KNOBS[knob]}_{'up' if direction > 0 else 'down'}")

    @Slot(int, float)
    def tuneTo(self, knob, target):
        """Slider released at target: as many steps as it takes (the protocol has
        no absolute set). Only for knobs whose value is known."""
        if not 0 <= knob < len(TUNE_SPECS):
            return
        cur = self._tune_state.value[knob]
        if cur is None:
            return
        spec = TUNE_SPECS[knob]
        target = max(spec[3], min(spec[4], float(target)))
        n = tune_steps_to(cur, target, spec)
        n = max(-TUNE_MAX_STEPS, min(TUNE_MAX_STEPS, n))
        for _ in range(abs(n)):
            direction = 1 if n > 0 else -1
            code = knob * 2 + (1 if direction > 0 else 2)
            if self.session.client.tune(action="step", code=code, callback=self._tune_reply) is not None:
                self._tune_state.stepped(knob, direction)
                self.tuneChanged.emit()

    @Slot()
    def tuneSave(self):
        """Save as shader…: asks for a name (saver.py); see tuneSaveAs."""
        self.tuneSaveAs()

    @Slot()
    def tuneReset(self):
        self.run("tune_reset")

    def _run_tune(self, code, once):
        """A tune action from `run` (overlay_input.py): save, reset, or one knob step."""
        s = self.session
        if code == keymap_mod.TUNE_SAVE:
            once and self.tuneSaveAs()
        elif code == keymap_mod.TUNE_RESET:
            if once and s.client.tune(callback=self._tune_reply, action="reset") is not None:
                self._tune_state.revert()
                self.tuneChanged.emit()
        else:
            if s.client.tune(callback=self._tune_reply, code=code) is not None:
                self._tune_state.stepped((code - 1) // 2, 1 if code % 2 else -1)
                self.tuneChanged.emit()

    def _tune_reply(self, ok, err, _msg):
        if not ok:
            self._set_toast(f"Tune: {err or 'refused'}")

    # ---- "Save as shader…" in the tune panel: a name typed with forwarded keys ----
    def _name_key(self, key, mods):
        """While the name field is open every key edits it (nothing has focus;
        the player forwards the keys). Enter saves, Esc cancels."""
        k = keymap_mod.canon_key(key)
        if k in ("enter", "return", "kp enter"):
            self.nameSave()
        elif k in ("esc", "escape"):
            self.nameCancel()
        elif k == "backspace":
            self._name_edit = self._name_edit[:-1]
            self.tuneChanged.emit()
        elif k == "space":
            self._name_edit += " "
            self.tuneChanged.emit()
        elif len(key) == 1 and key.isprintable() and "ctrl" not in mods and "alt" not in mods:
            ch = key.upper() if "shift" in mods else key.lower()
            if len(self._name_edit) < 60:
                self._name_edit += ch
                self.tuneChanged.emit()
        return True

    @Slot()
    def tuneSaveAs(self):
        """The tune panel's "Save as shader…" (and P in tune mode): open the
        name field with the default name."""
        if self.saver is None:
            self.session.client.tune(callback=self._tune_reply, action="save")
            return
        self._name_edit = self.saver.default_name()
        self.tuneChanged.emit()

    @Slot()
    def nameSave(self):
        if self._name_edit is None:
            return
        name, self._name_edit = self._name_edit.strip(), None
        self.tuneChanged.emit()
        if self.saver is not None:
            self.saver.save_named(name)

    @Slot()
    def nameCancel(self):
        if self._name_edit is not None:
            self._name_edit = None
            self.tuneChanged.emit()

    def _tune_nav(self, m, k):
        if m or k not in ("up", "down", "left", "right"):
            return False
        if k in ("up", "down"):
            self._tune_idx = max(0, min(len(TUNE_SPECS) - 1, self._tune_idx + (-1 if k == "up" else 1)))
            self.navChanged.emit()
        else:
            self.tuneStep(self._tune_idx, 1 if k == "right" else -1)
        return True

    @Slot(int)
    def setTuneIndex(self, i):
        if 0 <= i < len(TUNE_SPECS) and i != self._tune_idx:
            self._tune_idx = i
            self.navChanged.emit()
