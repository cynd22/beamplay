"""The library UI's player protocol: typed status snapshots and commands.

PlayerSession owns the process/socket and signals. PlayerClient owns the wire
command names. Status preserves presence separately from values: an old player
omitting a track is different from one explicitly reporting null (off).
Nested tune/source dictionaries use the same setting keys as config files.
"""

from dataclasses import dataclass, fields, field, replace
from functools import cache
from typing import Callable
import json
import os

from PySide6.QtCore import QTimer


@cache
def _status_fields(cls):
    return frozenset(f.name for f in fields(cls)) - {"_present"}


@dataclass(frozen=True)
class Status:
    position: float | None = None
    duration: float | None = None
    paused: bool | None = None
    eof: bool | None = None
    volume: float | None = 1.0
    muted: bool | None = False
    beam: bool | None = None
    beam_ready: bool | None = None
    beam_auto: bool | None = None      # None: a player too old to say
    beam_reason: str | None = None
    message: str | None = ""
    fph: str | None = ""
    decode: str | None = None
    source_rate: str | None = None
    crt_hz: float | None = 0
    misses: int | None = 0
    audio_offset: float | None = 0.0
    audio_offset_base: float | None = None
    audio_device: str | None = ""
    preset: int | None = 0
    tuned: bool | None = None
    tune: dict[str, float] | None = None
    white_nits: float | None = None
    audio_track: int | None = None
    sub_track: int | str | None = None
    sidecar_subtitle: str | None = None
    look: str | None = None
    source: dict | None = None
    chapters: list[dict] | None = None
    _present: frozenset[str] = field(default_factory=frozenset, repr=False)

    @classmethod
    def from_wire(cls, message):
        names = _status_fields(cls)
        return cls(**{k: v for k, v in message.items() if k in names},
                   _present=frozenset(message))

    def __bool__(self):
        return bool(self._present)

    def merged(self, message):
        names = _status_fields(type(self))
        values = {k: getattr(self, k) for k in self._present
                  if k in names}
        values.update((k, v) for k, v in message.items() if k in names)
        return type(self)(**values, _present=self._present | frozenset(message))

    def with_hello(self, hello):
        """Overlay's historical fallback: status wins even when explicitly null."""
        names = _status_fields(type(self))
        present = self._present & names
        values = {k: v for k, v in hello.items() if k in names}
        values.update((k, getattr(self, k)) for k in present)
        return type(self)(**values, _present=frozenset(hello) | present)

    def after_load(self):
        values = {k: getattr(self, k) for k in self._present
                  if k in self.__dataclass_fields__ and k not in
                  ("_present", "eof", "position", "duration", "message", "decode", "source_rate")}
        return replace(self.from_wire(dict(values, eof=False)),
                       _present=(self._present - {"position", "duration", "message", "decode", "source_rate"}) | {"eof"})

    def audio_offset_base_or(self, default):
        return self.audio_offset_base if self.has_audio_offset_base else default

    def sidecar_subtitle_or(self, default):
        return self.sidecar_subtitle if self.has_sidecar_subtitle else default

    @property
    def has_position(self):
        return "position" in self._present

    @property
    def has_duration(self):
        return "duration" in self._present

    @property
    def has_paused(self):
        return "paused" in self._present

    @property
    def has_volume(self):
        return "volume" in self._present

    @property
    def has_eof(self):
        return "eof" in self._present

    @property
    def has_beam(self):
        return "beam" in self._present

    @property
    def has_beam_ready(self):
        return "beam_ready" in self._present

    @property
    def has_audio_offset(self):
        return "audio_offset" in self._present

    @property
    def has_audio_offset_base(self):
        return "audio_offset_base" in self._present

    @property
    def has_audio_track(self):
        return "audio_track" in self._present

    @property
    def has_sub_track(self):
        return "sub_track" in self._present

    @property
    def has_sidecar_subtitle(self):
        return "sidecar_subtitle" in self._present


LOAD_REPLY_TIMEOUT_MS = 30000


Reply = Callable[[bool, str, dict], None]
_OMIT = object()


class PlayerClient:
    """Named commands and wire writes, using the session's socket and signals."""

    def __init__(self, session):
        self._session = session

    def _command(self, command, callback=None, **fields):
        return self._send(command, callback=callback,
                          **{k: v for k, v in fields.items() if v is not _OMIT})

    def _send(self, cmd, callback=None, **fields):
        """Send a command; returns its id (int) or None if not connected."""
        session = self._session
        if not session._connected or session._sock is None:
            return None
        cid = session._next_id
        session._next_id += 1
        msg = {"cmd": cmd, "id": cid}
        msg.update(fields)
        user_cb = callback

        def done(ok, err, reply, _cmd=cmd, _fields=dict(fields)):
            if user_cb is not None:
                user_cb(ok, err, reply)
            session.commandDone.emit(_cmd, _fields, ok, err)
        session._callbacks[cid] = done
        session.commandSent.emit(cmd, dict(fields))
        session._sock.write((json.dumps(msg, separators=(",", ":")) + "\n").encode())
        session._sock.flush()
        if cmd == "load":
            timeout_ms = LOAD_REPLY_TIMEOUT_MS
            def expired():
                cb = session._callbacks.pop(cid, None)
                if cb is None:
                    return
                err = f"player did not reply to load within {timeout_ms / 1000:g} s"
                session.note(err)
                session._fail(err)
                cb(False, err, {"ev": "reply", "id": cid, "ok": False, "error": err})
            QTimer.singleShot(timeout_ms, session, expired)
        return cid

    def quit(self, *, callback: Reply | None = None):
        return self._command("quit", callback=callback)

    def status(self, *, callback: Reply | None = None):
        return self._command("status", callback=callback)

    def details(self, *, callback: Reply | None = None):
        return self._command("details", callback=callback)

    def pause(self, *, paused=_OMIT, callback: Reply | None = None):
        return self._command("pause", callback=callback, paused=paused)

    def seek(self, *, to=_OMIT, by=_OMIT, callback: Reply | None = None):
        return self._command("seek", callback=callback, to=to, by=by)

    def volume(self, *, level=_OMIT, callback: Reply | None = None):
        return self._command("volume", callback=callback, level=level)

    def mute(self, *, muted=_OMIT, callback: Reply | None = None):
        return self._command("mute", callback=callback, muted=muted)

    def beam(self, *, on=_OMIT, auto=_OMIT, callback: Reply | None = None):
        return self._command("beam", callback=callback, on=on, auto=auto)

    def chapter(self, *, by=_OMIT, callback: Reply | None = None):
        return self._command("chapter", callback=callback, by=by)

    def audio_offset(self, *, to=_OMIT, by=_OMIT, callback: Reply | None = None):
        return self._command("audio_offset", callback=callback, to=to, by=by)

    def rebase_audio_offset(self, name, value, *, callback: Reply | None = None):
        return self._command("audio_offset_base", name=name, to=value, callback=callback)

    def audio_track(self, *, index=_OMIT, callback: Reply | None = None):
        return self._command("audio_track", callback=callback, index=index)

    def sub_track(self, *, index=_OMIT, callback: Reply | None = None):
        return self._command("sub_track", callback=callback, index=index)

    def look(self, *, path=_OMIT, callback: Reply | None = None):
        return self._command("look", callback=callback, path=path)

    def cursor(self, *, visible=_OMIT, callback: Reply | None = None):
        return self._command("cursor", callback=callback, visible=visible)

    def tune(self, *, action=_OMIT, code=_OMIT, path=_OMIT, name=_OMIT, callback: Reply | None = None):
        return self._command("tune", callback=callback, action=action, code=code, path=path, name=name)

    def load(self, path, start=0.0, callback: Reply | None = None, audio_track=None,
             sub_track=(), audio_offset=None):
        """Replace media; () omits the subtitle choice while None means off."""
        values = {"path": os.path.abspath(path)}
        if start and start > 0:
            values["start"] = float(start)
        if audio_track is not None:
            values["audio_track"] = int(audio_track)
        if sub_track != ():
            values["sub_track"] = sub_track if sub_track in (None, "sidecar", "auto") else int(sub_track)
        if audio_offset is not None:
            values["audio_offset"] = float(audio_offset)
        return self._command("load", callback=callback, **values)

    def source(self, *, deband=_OMIT, deband_iterations=_OMIT, deband_threshold=_OMIT,
             deband_radius=_OMIT, deband_grain=_OMIT, deflicker=_OMIT, deflicker_window=_OMIT,
             callback: Reply | None = None):
        return self._command("source", callback=callback, deband=deband,
                             deband_iterations=deband_iterations, deband_threshold=deband_threshold,
                             deband_radius=deband_radius, deband_grain=deband_grain, deflicker=deflicker,
                             deflicker_window=deflicker_window)

    def preset(self, *, index, callback: Reply | None = None):
        return self._command("preset", callback=callback, index=index)

    def fullscreen(self, *, on=_OMIT, callback: Reply | None = None):
        return self._command("fullscreen", callback=callback, on=on)
