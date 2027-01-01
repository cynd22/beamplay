"""Beam on automatically (Settings → Playback, default on), and back on after
the shell's own transitions.

The player always starts with the beam off (config.ForLaunch: "the beam always
starts off and is only enabled with B once hardware timing qualifies").
Once per player start, when status first shows
`beam_ready` at an eligible rate while the beam is off, the shell sends
`beam` with on=true and auto=true. The player checks its current plan
again on arrival.

The player also turns the beam off, and leaves it off, when timing stops
qualifying, the plan disallows beam, a missed-present burst hits, or the
output is blocked; in control mode it never turns it back on. Shader changes
can therefore leave the beam off. So:

**Restore after our own transitions.** If the beam was on when the shell sent
a transition (`look`, `load`, `seek`, `chapter`, `audio_track`, `sub_track`;
a (re)start counts too, from the start's automatic beam-on) and it goes off
within RESTORE_WINDOW_S without the user turning it off, the shell sends
`beam` on=true auto=true once, when status shows `beam_ready` again (waiting at
most WAIT_READY_S). One restore per transition; a drop within GIVE_UP_S of a
restore is never restored (no on/off loop). A missed-present burst during
plain playback (no transition in the window) is never restored: that safety
stops visible flicker, and re-arming it would flicker on and off.

Never when the setting is off, and never after the user turned the beam off
with B (or the menu / any `beam` the shell didn't send itself) in this app
session: that choice stands until they turn it on again.

Never by itself at a slow tube rate either (`beam_auto` false, under about
50 Hz: 25 fps on a 144 Hz panel would flash 25 times a second). B still turns
it on there, and after that a transition within the same file may restore it
at that same rate. A switch in the player's own controls (`beam_choice`) counts
as B.

**Why it is off.** offText is "BEAM OFF · <beam_reason>" while the beam is
off after being on in this run and the user didn't turn it off (the overlay bar and the library's
now-playing line show it). There is no beam-on hint toast. Drops, restores
and give-ups are noted in the player log (session.note).
"""

import time

from PySide6.QtCore import QObject, Property, Signal, Slot

SETTING = "auto_beam"
RESTORE_WINDOW_S = 5.0    # a drop this soon after a shell transition is ours
GIVE_UP_S = 10.0          # a drop this soon after a restore stays off
WAIT_READY_S = 30.0       # a pending restore waits this long for beam_ready
USER_BEAM_S = 2.0         # a drop this soon after the user's `beam` is theirs
TRANSITIONS = frozenset({"look", "load", "seek", "chapter", "audio_track", "sub_track"})


class AutoBeam(QObject):
    changed = Signal()
    offTextChanged = Signal()

    def __init__(self, backend, parent=None, clock=time.monotonic, window_s=RESTORE_WINDOW_S,
                 give_up_s=GIVE_UP_S, wait_ready_s=WAIT_READY_S):
        super().__init__(parent)
        self.backend = backend
        self.session = s = backend.session
        self._clock = clock
        self._window_s, self._give_up_s, self._wait_s = window_s, give_up_s, wait_ready_s
        self._armed = False            # waiting for this start's first beam_ready
        self._got_hello = False        # hello repeats on reconnect, not just start
        self._user_off = False         # the user turned the beam off this app session
        self.sent = 0                  # automatic `beam` commands sent (tests)
        self.restored = 0              # of which restores after a transition (tests)
        self._reset_run()
        s.helloReceived.connect(self._on_hello)
        s.finished.connect(self._on_finished)
        s.statusChanged.connect(self._on_status)
        s.commandDone.connect(self._on_command)
        if hasattr(s, "beamChosen"):
            s.beamChosen.connect(self._on_chosen)
        if hasattr(s, "commandSent"):
            s.commandSent.connect(self._on_sent)
        if hasattr(s, "connectedChanged"):
            s.connectedChanged.connect(self._update_off_text)

    def _reset_run(self):
        self._window_until = 0.0       # a drop before this restores (a shell transition)
        self._restore_since = 0.0      # a restore waits for beam_ready since (0 = none)
        self._restored_at = None       # the last restore (give-up)
        self._user_beam_at = None      # the user's last `beam` that may turn it off
        self._last_beam = False
        self._beam_after_reply = None  # accepted commands since the last status, in reply order
        self._was_on = False           # the beam was on in this run
        self._slow_hz = 0.0            # the slow rate the user turned it on at (0: none), this file
        self._off_text = ""

    def _get_enabled(self):
        return self.backend.setting(SETTING) != "0"

    @Slot(bool)
    def setEnabled(self, on):
        self.backend.setSetting(SETTING, "1" if on else "0")
        self.changed.emit()

    enabled = Property(bool, _get_enabled, notify=changed)
    offText = Property(str, lambda self: self._off_text, notify=offTextChanged)

    def _note(self, text):
        note = getattr(self.session, "note", None)
        if note is not None:
            note(text)

    def _send_on(self):
        cid = self.session.client.beam(on=True, auto=True)
        if cid is not None:
            self.sent += 1
        return cid is not None

    # ---- signals ----
    def _on_hello(self, _hello):
        if self._got_hello:
            return
        self._got_hello = True
        self._armed = True
        self._reset_run()
        self._update_off_text()

    def _on_finished(self, _summary):
        self._got_hello = False
        self._armed = False
        self._reset_run()
        self._update_off_text()

    def _on_sent(self, cmd, fields):
        if cmd == "beam" and fields.get("auto"):
            return
        now = self._clock()
        if cmd == "beam":
            # The user's choice wins over any pending restore.
            if fields.get("on") is not True:
                self._user_beam_at = now
            self._window_until = 0.0
            self._restore_since = 0.0
        elif cmd in TRANSITIONS:
            if self.session.status.beam:
                self._window_until = now + self._window_s

    def _on_status(self):
        st = self.session.status
        now = self._clock()
        beam = bool(st.beam)
        self._beam_after_reply = None  # this snapshot includes the preceding replies
        if self._last_beam and not beam:
            self._on_drop(st, now)
        self._last_beam = beam
        if beam:
            self._restore_since = 0.0
            self._was_on = True
        # A yes to one slow rate is not a yes to another (a look can change it).
        ready = bool(st.beam_ready) and (st.beam_auto is not False or (
            self._slow_hz > 0 and abs((st.crt_hz or 0) - self._slow_hz) <= 0.01 * self._slow_hz))
        if self._armed and st.has_beam_ready and ready:
            self._armed = False            # this start's first beam_ready: once only
            if not beam and not self._user_off and self._get_enabled() and self._send_on():
                # A (re)start is a shell transition too.
                self._window_until = now + self._window_s
        elif self._restore_since and not beam and ready:
            if now - self._restore_since > self._wait_s:
                self._restore_since = 0.0
                self._note(f"beam restore abandoned: not ready within {self._wait_s:g} s")
            elif not self._user_off and self._get_enabled():
                self._restore_since = 0.0
                if self._send_on():
                    self.restored += 1
                    self._restored_at = now
                    self._note("beam restored after a transition")
        self._update_off_text()

    def _on_drop(self, st, now):
        reason = str(st.beam_reason or "")
        by_user = self._user_beam_at is not None and now - self._user_beam_at <= USER_BEAM_S
        in_window = now <= self._window_until
        self._window_until = 0.0           # one restore per transition
        self._note(f"beam off: {reason or '(no reason)'}"
                   + (" (user)" if by_user else " (after a transition)" if in_window else ""))
        if by_user or self._user_off:
            return
        if not in_window or not self._get_enabled():
            return
        if self._restored_at is not None and now - self._restored_at <= self._give_up_s:
            self._note(f"beam off again within {self._give_up_s:g} s of a restore: giving up")
            return
        self._restore_since = now


    def _update_off_text(self):
        st = self.session.status
        text = ""
        if (self.session.connected and st.has_beam and not st.beam
                and not self._user_off and self._was_on):
            reason = str(st.beam_reason or "")
            text = "BEAM OFF · " + reason if reason else "BEAM OFF"
        if text != self._off_text:
            self._off_text = text
            self.offTextChanged.emit()

    def _on_command(self, cmd, fields, ok, _err):
        """A user `beam` (B: a toggle, no `on`): remember an off."""
        if cmd == "load" and ok:
            self._slow_hz = 0.0
        if cmd != "beam":
            return
        if ok:
            before = (bool(self.session.status.beam) if self._beam_after_reply is None
                      else self._beam_after_reply)
            self._beam_after_reply = bool(fields["on"]) if "on" in fields else not before
        if fields.get("auto"):
            return
        if not ok:
            return
        self._user_chose(self._beam_after_reply)

    def _user_chose(self, on):
        self._user_off = not on
        st = self.session.status
        self._slow_hz = float(st.crt_hz or 0) if on and st.beam_auto is False else 0.0
        self._update_off_text()

    def _on_chosen(self, on):
        """The player's own menu or bar: the same as B, which goes through us."""
        if not on:
            self._user_beam_at = self._clock()
        self._window_until = 0.0
        self._restore_since = 0.0
        self._user_chose(bool(on))
