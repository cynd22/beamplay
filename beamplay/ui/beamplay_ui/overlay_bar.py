"""The floating bar: its figures (timing line, readout, preset,
shader slot, AV offset, beam-off reason), showing and auto-hiding it, the
pointer, toasts and the title slot's transient events."""

import re

from PySide6.QtCore import Slot

from .overlay_text import _toml_key, fps_text, offset_ms_text
from .overlay_tune import _TUNE_MSG

# The player's plan message after a (re)plan, native.go:
# "<decode path> <source rate> FPH <fph> CRT <rounded crt>". The bar's timing
# line uses this only for older players without decode/source_rate status.
_PLAN_MSG = re.compile(r"^(\S+) (\d+(?:/\d+)?(?:\.\d+)?) FPH (\S+) CRT (\d+(?:\.\d+)?)$")


class BarMixin:
    """OverlayController's bar: state lives on the controller (_bar_shown,
    _hold, _cursor, _toast, _event, _decode, _source; overlay.py __init__).

    Uses: overlay.py (_player_status, the signals), overlay_input.py (cancel pointer
    dwell); the other parts call poke, _set_toast and _set_cursor here."""

    # ---- the bar's figures; the player is unchanged ----
    def _get_offset_text(self):
        """Bar readout "AV +40 ms" while the audio offset isn't 0."""
        v = self._player_status.audio_offset
        try:
            if abs(float(v or 0.0)) < 0.0005:
                return ""
        except (TypeError, ValueError):
            return ""
        return "AV " + offset_ms_text(v)

    def _get_readout(self):
        fph, crt = self._player_status.fph, self._player_status.crt_hz
        parts = []
        if fph:
            parts.append(f"FPH {fph}")
        try:
            if crt:
                parts.append(f"CRT {float(crt):g}")
        except (TypeError, ValueError):
            pass
        return " · ".join(parts)

    def _get_preset(self):
        if self.shaders is not None:
            return self.shaders.label_of(self.shaders.active_path())
        names = self.session.hello.get("presets") or []
        i = self._player_status.preset
        try:
            return str(names[int(i)])
        except (IndexError, TypeError, ValueError):
            return ""

    def _get_timing(self):
        """The bar's timing line: decode path and source rate from status (for
        older players, the plan message or probe), fph, the planned CRT rate rounded (status
        crt_hz = nominal panel Hz / fph), the AV offset, and the downsampled
        resolution ("480p") when the shader draws fewer tube lines than the
        source has (_downsample)."""
        fph = str(self._player_status.fph or "")
        crt = ""
        try:
            c = float(self._player_status.crt_hz or 0)
            if c > 0:
                crt = f"{c:.0f}"
        except (TypeError, ValueError):
            pass
        v = self._player_status.audio_offset
        try:
            av_zero = abs(float(v or 0.0)) < 0.0005
        except (TypeError, ValueError):
            av_zero = True
        # The first slot shows the frame rate ("23.976 fps") instead of
        # the usual "software"; the exact fraction stays next to it. A
        # non-software decode path is kept in front of the rate.
        source = self._player_status.source_rate
        if source is None:
            source = self._source or str(self._tracks.get("frame_rate") or "")
        path = self._player_status.decode
        if path is None:
            path = self._decode
        decode = " ".join(x for x in (
            "" if path in ("", "software") else path, fps_text(source)) if x)
        return {"decode": decode, "source": source,
                "fph": fph, "crt": crt, "lines": self._downsample(),
                "av": offset_ms_text(0.0 if av_zero else v), "avZero": av_zero}

    def _downsample(self):
        """ "480p" / "576p": the active shader's tube_lines whenever it is set
        (> 0, an SD tube), whatever the source's height; ""
        for 0 (HD / the source's own height). The player doesn't report tube_lines (status,
        tune, plan message), so it's read here from the active look file
        (status `look`, or the shader controller's), falling back to
        config.toml (look keys a shader leaves out come from there)."""
        look = self._player_status.look or ""
        if not look and self.shaders is not None:
            look = self.shaders.active_path() or ""
        files = [look] if look else []
        user = self.shaders.user_config() if self.shaders is not None else ""
        if user and user not in files:
            files.append(user)
        lines = 0
        for f in files:
            v = _toml_key(f, "tube_lines")
            if v is not None:
                lines = v
                break
        return f"{lines}p" if lines > 0 else ""

    def _beam_off_parts(self):
        t = self.autobeam.offText if self.autobeam is not None else ""
        if not t:
            return False, ""
        return True, t.partition(" · ")[2].strip()

    def _beam_control(self):
        """The player reports the beam off (status `beam` false): the bar's
        timing line offers "beam off" (a click asks for on) instead of "miss N"."""
        st = self.session.status
        return bool(self.session.connected and st.has_beam and not st.beam)

    def _get_shader_slot(self):
        """{"key": "3", "name": "Comfort SD"}: the suggested number (or "") and the name."""
        if self.shaders is not None:
            p = self.shaders.active_path()
            n = self.shaders.number_of(p) if p else 0
            return {"key": str(n) if n else "", "name": self.shaders.title_of(p) if p else "My config"}
        return {"key": "", "name": self._get_preset()}

    def _source_marks(self):
        return self.fixes.marks() if self.fixes is not None else ""

    def _source_toast(self, text):
        if self.session.connected and not self._leaving:
            self._set_toast(text)

    # ---- shaders ----
    def _shader_toast(self, text):
        if self.session.connected and not self._leaving:
            # The plain shader label ("3 · Comfort SD") has its own bar slot
            # (shd, highlighted on change): a toast, but no title-slot event.
            self._set_toast(text, event=not self._is_shader_label(text))

    def _is_shader_label(self, text):
        sh = self.shaders
        if sh is None:
            return False
        paths = {sh.active_path(), getattr(sh, "_live", None)}
        return any(text == sh.label_of(p) for p in paths if p is not None)

    # ---- bar ----
    def _keeps_bar(self):
        return (self.session.paused or self.session.eof or self._tune or self._hold
                or self._menu)

    @Slot()
    def poke(self):
        """Show the bar and restart its auto-hide timer."""
        if not self.session.connected or self._leaving:
            return
        self._cancel_pointer_dwell()
        if not self._bar_shown:
            self._bar_shown = True
            self.bar.show()
            self.changed.emit()
        self._hide_timer.start()

    def _auto_hide(self):
        if self._keeps_bar():
            return  # re-armed by the next edge/poke
        self._hide_bar()

    def _hide_bar(self):
        if self._bar_shown:
            self._bar_shown = False
            self.changed.emit()
            self.bar.hide()
        self._set_cursor(False)

    @Slot(bool)
    def holdBar(self, hold):
        """Pointer entered/left the bar, or a slider drag started/ended."""
        self._hold = bool(hold)
        if hold:
            self.poke()
        else:
            self._hide_timer.start()

    def _set_cursor(self, visible):
        if self._cursor is visible:
            return
        if self.session.client.cursor(visible=bool(visible)) is not None:
            self._cursor = visible

    def _set_toast(self, text, event=True):
        if text != self._toast:
            self._toast = text
            self.changed.emit()
        if text:
            self._toast_timer.start()
            if event:
                self._set_event(text)
            self.poke()

    def _set_event(self, text):
        """The bar's title slot shows a transient event for EVENT_MS (a toast,
        or a player message with no slot of its own); a new one restarts it.
        Beam off outranks it in QML."""
        if text != self._event:
            self._event = text
            self.changed.emit()
        if text:
            self._event_timer.start()

    def _on_message(self, msg):
        """A new status message. The plan message feeds the timing line; tune
        steps have the tune panel and END OF FILE the EOF hint; anything else
        is a title-slot event."""
        m = _PLAN_MSG.match(msg)
        if m:
            self._decode, self._source = m.group(1), m.group(2)
            return
        if not msg or _TUNE_MSG.match(msg) or msg.startswith("END OF FILE"):
            return
        self._set_event(msg)
