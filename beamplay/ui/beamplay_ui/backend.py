"""The QML-facing controller: the playlist (and probing its files), playback."""

import os
import time
from concurrent.futures import ThreadPoolExecutor

from PySide6.QtCore import QObject, QTimer, Property, Signal, Slot

from . import paths as P
from . import probe as probe_mod
from .db import Library
from .models import PlaylistModel, format_time, title_of
from .scanner import autoload_queue, is_video
from .session import KMS_NO_HOST, PlayerSession

WATCHED_FRACTION = 0.92
RESUME_MIN_SECONDS = 5.0
AUTOPLAY_SETTING = "autoplay_next"      # "1": seamless `load` of the next item at EOF
DIRECT_SETTING = "direct_display"      # "1": play through kms-host on a text VT (docs/kms.md)
DIRECT_HINT = ("Direct display is on, but no console helper is available, so this plays in a window. "
               "Set it up once with sudo beamplay/scripts/install-console-service.sh (it lets programs running "
               "as you open that console without a password: read docs/console-service.md first), or start kms-host "
               "by hand: Ctrl+Alt+F3, log in, run beamplay/scripts/kms-host.sh, Ctrl+Alt+F1 (docs/kms.md).")
CARRY_SETTING = "playlist_audio_offset"  # the playlist's carried audio offset (s), "" = none
LOAD_RETRIES = 10                      # a `load` refused while a look is prepared: tries again
LOAD_RETRY_MS = 150


class _Bridge(QObject):
    """Worker threads emit these; Qt queues them onto the GUI thread."""
    probed = Signal(str, object, float, object)   # path, size (object: >2 GiB overflows int), mtime, ProbeResult


class Backend(QObject):
    binaryChanged = Signal()
    notice = Signal(str)                       # transient message for the UI

    def __init__(self, library: Library, binary=None, parent=None, probe_workers=2,
                 session_factory=None):
        super().__init__(parent)
        self.db = library
        self._binary_override = binary
        self._bridge = _Bridge()
        self._bridge.probed.connect(self._on_probed)
        self._probe_pool = ThreadPoolExecutor(probe_workers, thread_name_prefix="probe")
        self._inflight_probe = set()

        self._playlist = PlaylistModel(self._file_info, self)
        self._playlist.changed.connect(self._persist_playlist)
        # Playlist files get probed (duration for the list, tracks for the
        # folder memory); debounced, since `changed` fires on every edit.
        self._probe_timer = QTimer(self, singleShot=True, interval=300)
        self._probe_timer.timeout.connect(self._probe_playlist)
        self._playlist.changed.connect(self._probe_timer.start)
        # A custom factory (tests) owns its session's binary; otherwise the session
        # follows the binary setting.
        self._sync_session_binary = session_factory is None
        make = session_factory or (lambda b: PlayerSession(b, self))
        self._session = make(self.binary)
        self._session.savePosition.connect(self._on_save_position)
        self._session.finished.connect(self._on_session_finished)
        self._session.errorOccurred.connect(self.notice)
        self._session.keyEvent.connect(self._on_player_key)
        self._session.loaded.connect(self._on_loaded)
        self._session.statusChanged.connect(self._on_status)
        self._session.runningChanged.connect(self._maybe_resume_work)
        self._session.finished.connect(lambda _s: self._maybe_resume_work())
        self._key_handler = None               # overlay.OverlayController takes keys over
        # () -> audio_offset_seconds; extras.py sets it from the config. The
        # base of a status without audio_offset_base (an older player).
        self.default_offset_fn = lambda: 0.0

        # (path) -> [extra play flags]; extras.py adds track memory and --config.
        self.start_args_hooks = []
        # (path) -> {audio_track, sub_track, audio_offset} for `load`; extras adds memory.
        self.load_fields_hooks = []
        # (then) -> None, called before a `load` to another file; it calls then()
        # when it's done (saver.py stashes a tuned look first).
        self.before_switch = None
        self._restart_pending = False          # quit, then start the current item
        self._start_override = None            # (path, position): restart_here's spot
        self._loading = None                   # path of a `load` in flight
        self._load_generation = 0              # navigation identity, even when paths repeat
        self._was_eof = False
        # Background work (inspecting playlist files) waits while a session
        # runs, so it never competes with the player (README "Overhead").
        self._deferred = {}                    # key -> job, run when no session
        self._resume_scheduled = False
        self._closed = False
        self._direct_hinted = False            # the "no kms-host" notice is shown once per app run
        self._force_window = False             # the next start plays in a window (kms-send found no host)
        # () -> bool: is a kms-host listening? (tests replace it)
        self.kms_host_alive = lambda: kms_host_alive(P.kms_host_socket())
        self.console_service_installed = lambda: P.console_service_installed()   # likewise

        # Audio offset carried through the playlist (README "Audio timing"):
        # mirrors the playing file's status offset; advancing to another item
        # passes it on, a fresh start from the library clears it (the folder
        # memory applies then). Saved with the playlist.
        self._carry = self._load_carry()
        self._session.statusChanged.connect(self._mirror_offset)

        saved = [p for p in self.db.playlist()]
        self._playlist.set_items(saved, self.db.playlist_current())

    # ---- properties ----
    playlist = Property(QObject, lambda self: self._playlist, constant=True)
    session = Property(QObject, lambda self: self._session, constant=True)

    def _get_binary(self):
        if self._binary_override:
            return self._binary_override
        return P.resolve_binary(self.db.setting("beamplay_bin", ""))

    binary = Property(str, _get_binary, notify=binaryChanged)
    binarySetting = Property(str, lambda self: self.db.setting("beamplay_bin", "") or "",
                             notify=binaryChanged)

    @Slot(str)
    def setBinarySetting(self, value):
        self.db.set_setting("beamplay_bin", value.strip())
        if self._sync_session_binary:
            self._session.binary = self.binary
        self.binaryChanged.emit()

    @Slot(str, result=str)
    def setting(self, key):
        return self.db.setting(key, "") or ""

    @Slot(str, str)
    def setSetting(self, key, value):
        self.db.set_setting(key, value)

    # ---- background work gate ----
    def _work_suspended(self):
        return bool(self._session.running)

    def _submit(self, key, run):
        """Run `run()` now, or queue it (once per key) until no session runs."""
        if self._work_suspended():
            self._deferred[key] = run
            return False
        run()
        return True

    @property
    def deferred_jobs(self):
        return len(self._deferred)

    def _maybe_resume_work(self):
        if self._deferred and not self._work_suspended() and not self._resume_scheduled:
            self._resume_scheduled = True
            QTimer.singleShot(0, self._resume_work)

    def _resume_work(self):
        self._resume_scheduled = False
        if self._closed or self._work_suspended():
            return
        jobs, self._deferred = self._deferred, {}
        for run in jobs.values():
            run()

    def _card(self, row):
        """A file as QML shows it (Continue watching)."""
        return {
            "path": row.path, "title": title_of(row.path),
            "folder": os.path.basename(os.path.dirname(row.path)),
            "duration": row.duration or 0.0, "durationText": format_time(row.duration),
            "progress": row.progress, "watched": row.watched,
        }

    # ---- probing playlist files ----
    def _probe_playlist(self):
        if self._closed:
            return
        for p in self._playlist.paths():
            row = self.db.file(p)
            if row is not None:
                self._ensure_probe(row)

    def _ensure_probe(self, row):
        if row.probe_fresh or row.path in self._inflight_probe:
            return
        path, size, mtime = row.path, row.size, row.mtime

        def run():
            if path in self._inflight_probe:
                return
            self._inflight_probe.add(path)
            binary = self.binary

            def job():
                res = probe_mod.run_inspect(binary, path)
                self._bridge.probed.emit(path, size, mtime, res)
            self._probe_pool.submit(job)
        self._submit(("probe", path), run)

    def _on_probed(self, path, size, mtime, res):
        if self._closed:
            return
        self._inflight_probe.discard(path)
        if res.cacheable:
            self.db.set_probe(path, size, mtime, res.duration, res.tracks, res.error)
        self._playlist.refresh(path)

    # ---- playlist ----
    def _file_info(self, path):
        row = self.db.file(path)
        if row is None:
            return {}
        return {"duration": row.duration, "progress": row.progress}

    def _persist_playlist(self):
        self.db.save_playlist(self._playlist.paths(), self._playlist.current)

    # ---- audio offset carried through the playlist ----
    def _load_carry(self):
        try:
            v = self.db.setting(CARRY_SETTING, "") or ""
            return float(v) if v != "" else None
        except ValueError:
            return None

    def carried_offset(self):
        """The offset the next playlist item starts with, or None (folder memory)."""
        return self._carry

    def set_carried_offset(self, seconds):
        v = None if seconds is None else round(float(seconds), 4)
        if v == self._carry:
            return
        self._carry = v
        self.db.set_setting(CARRY_SETTING, "" if v is None else repr(v))
        self.carryChanged.emit()

    carryChanged = Signal()

    def start_fresh(self):
        """A fresh start (not advancing in the playlist): drop the
        carried offset so the folder memory applies."""
        self.set_carried_offset(None)

    def _mirror_offset(self):
        s = self._session
        st = s.status
        if not s.connected or not st.has_audio_offset:
            return
        # Only the file the playlist means to play: while a fresh start or an
        # advance is under way the old file's status must not overwrite it.
        if not s.path or s.path != self._playlist.current_path():
            return
        # The folder correction (offset minus the device's base), like the
        # folder memory: advancing on another device keeps the fix, not the
        # old device's latency.
        try:
            self.set_carried_offset(float(st.audio_offset) - self.offset_base(st))
        except (TypeError, ValueError):
            pass

    def offset_base(self, st=None):
        """The open device's base offset: status audio_offset_base, else (an
        older player) the default audio_offset_seconds. Every correction
        (folder memory, playlist carry, Reset) is taken against this one base."""
        st = self._session.status if st is None else st
        try:
            return float(st.audio_offset_base)
        except (KeyError, TypeError, ValueError):
            try:
                return float(self.default_offset_fn() or 0.0)
            except (TypeError, ValueError):
                return 0.0

    def queue_autoload(self, path):
        """Replace the playlist with path + its later folder siblings; path is current.
        A fresh start: the carried offset is dropped."""
        self.start_fresh()
        path = os.path.abspath(path)
        items = autoload_queue(path)
        for p in items:
            if self.db.file(p) is None:
                try:
                    st = os.stat(p)
                    self.db.ensure_file(p, st.st_size, st.st_mtime)
                except OSError:
                    pass
        self._playlist.set_items(items, 0)
        return items

    @Slot(str)
    def open(self, path):
        """Browser double-click / Enter: autoload the folder and start playing."""
        if not path:
            return
        if not os.path.isfile(path) or not is_video(path):
            self.notice.emit(f"Not a playable file: {path}")
            return
        self.queue_autoload(path)
        self.play_queue_start()

    def play_queue_start(self):
        """Play the (new) current item: `load` it into a running player, or start one."""
        if self._session.running:
            self.go_to(max(0, self._playlist.current))
        else:
            self.playCurrent()

    @Slot(str)
    def enqueue(self, path):
        if path and os.path.isfile(path):
            self._playlist.append(os.path.abspath(path))

    def insert_paths(self, row, paths):
        """Insert files (absolute, existing videos) before playlist row."""
        files = [os.path.abspath(p) for p in paths if p and os.path.isfile(p) and is_video(p)]
        for p in files:
            if self.db.file(p) is None:
                try:
                    st = os.stat(p)
                    self.db.ensure_file(p, st.st_size, st.st_mtime)
                except OSError:
                    pass
        if files:
            self._playlist.insert(row, files)
        return files

    def play_next_row(self):
        """Where "Play Next" inserts: right after the current item."""
        cur = self._playlist.current
        return cur + 1 if cur >= 0 else self._playlist.count

    @Slot(int)
    def moveToNext(self, i):
        """Playlist row i becomes the item after the current one."""
        pl = self._playlist
        cur = pl.current
        if not 0 <= i < pl.count or i == cur:
            return
        dst = cur + 1 if i > cur else cur
        pl.move(i, min(dst, pl.count - 1))

    def set_watched(self, paths, watched):
        for p in paths:
            row = self.db.file(p)
            if row is None:
                continue
            self.db.set_position(p, 0.0, watched=bool(watched))
            self._playlist.refresh(p)

    @Slot(int)
    def playIndex(self, i):
        self._playlist.current = i
        self.playCurrent()

    @Slot()
    def playCurrent(self):
        path = self._playlist.current_path()
        if not path:
            if self._playlist.count:
                self._playlist.current = 0
                path = self._playlist.current_path()
            else:
                return
        if self._session.running:
            self.notice.emit("The player is already running; stop it first (Stop in the bar).")
            return
        start_at = self.resume_at(path)
        ov, self._start_override = self._start_override, None
        if ov is not None and ov[0] == path:
            start_at = ov[1]
        if self._sync_session_binary:
            self._session.binary = self.binary
        direct = self._want_direct()
        try:
            extra = [a for hook in self.start_args_hooks for a in hook(path)]
            if direct:
                self._session.start(path, P.new_socket_path(), start_at, extra_args=extra, direct=True,
                                    service=direct == "service")
            else:
                self._session.start(path, P.new_socket_path(), start_at, extra_args=extra)
        except RuntimeError as e:
            self.notice.emit(str(e))

    # ---- direct display (kms-host on a text VT, docs/kms.md) ----
    directDisplayChanged = Signal()

    def _get_direct(self):
        return self.db.setting(DIRECT_SETTING, "0") == "1"

    def _set_direct(self, on):
        self.db.set_setting(DIRECT_SETTING, "1" if on else "0")
        self.directDisplayChanged.emit()

    directDisplay = Property(bool, _get_direct, _set_direct, notify=directDisplayChanged)

    @Slot(bool)
    def setDirectDisplay(self, on):
        self._set_direct(bool(on))

    def _want_direct(self):
        """Play this start in direct display mode? Only with the setting on and
        a kms-host listening or the console service installed; otherwise a
        window, and the first time in this app run the library says how to
        set it up. Returns "" (window), "host" or "service"."""
        force, self._force_window = self._force_window, False
        if not self._get_direct() or force:
            return ""
        if self.kms_host_alive():
            return "host"
        if self.console_service_installed():
            return "service"
        self._no_host()
        return ""

    @Slot(result=str)
    def directReady(self):
        """What direct display would use right now: "host", "service" or ""."""
        if self.kms_host_alive():
            return "host"
        return "service" if self.console_service_installed() else ""

    def _no_host(self):
        if hasattr(self._session, "note"):
            self._session.note("direct display: no kms-host listening; playing in a window")
        if not self._direct_hinted:
            self._direct_hinted = True
            self.notice.emit(DIRECT_HINT)

    def resume_at(self, path):
        """Resume position for path (0 = from the start)."""
        row = self.db.file(path)
        if row and not row.watched and row.last_position > RESUME_MIN_SECONDS:
            if not row.duration or row.last_position < row.duration * WATCHED_FRACTION:
                return row.last_position
        return 0.0

    # ---- moving between playlist items ----
    autoplayChanged = Signal()

    def _get_autoplay(self):
        return self.db.setting(AUTOPLAY_SETTING, "0") == "1"

    def _set_autoplay(self, on):
        self.db.set_setting(AUTOPLAY_SETTING, "1" if on else "0")
        self.autoplayChanged.emit()

    autoplayNext = Property(bool, _get_autoplay, _set_autoplay, notify=autoplayChanged)

    @Slot(bool)
    def setAutoplayNext(self, on):
        self._set_autoplay(bool(on))

    @Slot(int)
    def goTo(self, i):
        self.go_to(i)

    def go_to(self, i, start_if_stopped=True, seamless_only=False):
        """Make playlist item i current and play it.

        While a player is connected this sends `load` (no window close/reopen).
        If the player refuses (an old player says "unsupported"; a new one may
        refuse e.g. a different frame rate), it falls back to quit + restart,
        except with seamless_only (autoplay), which never restarts: a window
        close/reopen is a whole-screen flash. Not running: start it (start_if_stopped) or only
        move the cursor. Returns "load" | "restart" | "start" | "moved" | ""."""
        pl = self._playlist
        if not 0 <= i < pl.count:
            return ""
        self._load_generation += 1
        generation = self._load_generation
        pl.current = i
        path = pl.current_path()
        s = self._session
        if s.connected:
            if self.before_switch is not None and s.path != path:
                def go():
                    if self._session.connected and self._playlist.current_path() == path:
                        self._send_load(path, seamless_only, generation)
                self.before_switch(go)
            else:
                self._send_load(path, seamless_only, generation)
            return "load"
        if s.running:
            # Starting up or reconnecting: no socket to load over yet.
            if seamless_only:
                return ""
            self._restart()
            return "restart"
        if start_if_stopped:
            self.playCurrent()
            return "start"
        return "moved"

    def _send_load(self, path, seamless_only, generation, tries=0):
        def current():
            return (not self._closed and generation == self._load_generation
                    and self._playlist.current_path() == path)

        if not current():
            return
        fields = {}
        for hook in self.load_fields_hooks:
            fields.update(hook(path) or {})
        start = self.resume_at(path)
        self._loading = path

        def done(ok, err, _msg):
            if not current():
                return             # superseded navigation, even if its path is current again
            if ok:
                return             # `loaded` follows
            self._loading = None
            if "a look is being prepared" in str(err or "") and tries < LOAD_RETRIES:
                # A shader or source switch a moment ago: it lands within a
                # source frame; load after it instead of restarting (a blink).
                def again():
                    if self._session.connected:
                        self._send_load(path, seamless_only, generation, tries + 1)
                QTimer.singleShot(LOAD_RETRY_MS, again)
                return
            if seamless_only:
                self.notice.emit(f"Next episode not started: {err or 'the player refused'}"
                                 " (autoplay never restarts the player)")
                return
            self._restart()
        cid = self._session.load(path, start=start, callback=done, **fields)
        if cid is None and current():
            self._loading = None
            if not seamless_only:
                self._restart()

    def restart_here(self):
        """Restart the player on the same file at the current position (a shader
        that can't switch live, after the user chose it explicitly)."""
        s = self._session
        path = s.path or self._playlist.current_path()
        if not path:
            return
        paths = self._playlist.paths()
        if path in paths and self._playlist.current != paths.index(path):
            self._playlist.current = paths.index(path)
        self._start_override = (path, float(s.position or 0.0))
        save = getattr(s, "save_now", None)
        if save is not None:
            save()
        self._restart()

    def _restart(self):
        """Fallback: quit the player and start the current item when it's gone."""
        if self._session.running:
            self._restart_pending = True
            self._session.quit()
        else:
            self.playCurrent()

    def _on_loaded(self, msg):
        path = str(msg.get("file") or self._session.path)
        self._loading = None
        self._was_eof = False
        if self.db.file(path) is None:
            try:
                st = os.stat(path)
                self.db.ensure_file(path, st.st_size, st.st_mtime)
            except OSError:
                pass
        row = self.db.file(path)
        if row is not None:
            # Marks it played now (Continue watching); the position itself is saved
            # by the session from here on.
            self.db.set_position(path, row.last_position, played_at=time.time())
        if self._playlist.current_path() != path:
            paths = self._playlist.paths()
            if path in paths:
                self._playlist.current = paths.index(path)
        self._playlist.refresh()

    def _on_status(self):
        eof = self._session.eof
        if eof == self._was_eof:
            return
        self._was_eof = eof
        if eof and self._loading is None and self._get_autoplay():
            nxt = self._playlist.current + 1
            if self._playlist.current_path() == self._session.path and nxt < self._playlist.count:
                self.go_to(nxt, seamless_only=True)

    def set_key_handler(self, fn):
        """Route forwarded player keys to fn(ev) instead of the basic map below."""
        self._key_handler = fn

    def _on_player_key(self, ev):
        """Keys pressed in the player window. While we're connected the player runs
        no bindings of its own except Esc, so the basics are mapped here."""
        if self._key_handler is not None:
            self._key_handler(ev)
            return
        key = str(ev.get("key", ""))
        mods = set(ev.get("mods") or [])
        s = self._session
        big = "shift" in mods
        if key == "Space":
            if not ev.get("repeat"):
                s.togglePause()
        elif key == "Left":
            s.seekBy(-60.0 if big else -5.0)
        elif key == "Right":
            s.seekBy(60.0 if big else 5.0)
        elif key == "Up":
            s.setVolume(s.volume + 0.05)          # setVolume caps at MAX_VOLUME
        elif key == "Down":
            s.setVolume(s.volume - 0.05)
        elif key == "M" and not ev.get("repeat"):
            s.toggleMute()
        elif key == "B" and not ev.get("repeat"):
            s.toggleBeam()

    def _on_save_position(self, path, position, duration):
        row = self.db.file(path)
        if row is None:
            return
        if duration and duration > 0 and not row.duration:
            self.db.set_duration(path, float(duration))
        dur = duration or row.duration or 0.0
        if dur > 0 and position >= dur * WATCHED_FRACTION:
            self.db.set_position(path, 0.0, watched=True, played_at=time.time())
        else:
            self.db.set_position(path, position, played_at=time.time())
        self._playlist.refresh(path)

    def _on_session_finished(self, summary):
        self._load_generation += 1    # callbacks and retries belong to the retired player
        list_run = summary.get("list")  # its tab handles launch errors and window fallback
        if (not list_run and summary.get("direct") and summary.get("exit_code") == KMS_NO_HOST
                and not summary.get("connected") and not self._closed):
            # The host went away between the check and the start: play it in
            # a window instead, the same item from the same spot.
            self._no_host()
            self._loading = None
            self._restart_pending = False
            self._force_window = True
            QTimer.singleShot(0, self.playCurrent)
            return
        dur = summary.get("duration") or 0.0
        done = bool(summary.get("eof")) or (dur > 0 and summary.get("position", 0) >= dur * WATCHED_FRACTION)
        if not list_run and summary.get("exit_code") not in (0, None) and summary.get("error"):
            self.notice.emit(f"Player: {summary['error']}")
        self._loading = None
        self._was_eof = False
        if self._restart_pending:
            self._restart_pending = False
            # Let the session settle (finished is emitted from inside its handler).
            QTimer.singleShot(0, self.playCurrent)
            return
        # Advance, but never auto-start: the player's fullscreen close/reopen is a
        # whole-screen flash. Enter / Play starts the next one.
        if done and self._playlist.current_path() == summary.get("path"):
            nxt = self._playlist.current + 1
            if nxt < self._playlist.count:
                self._playlist.current = nxt

    # ---- shutdown ----
    def shutdown(self):
        self._closed = True             # late worker results are dropped
        self._deferred.clear()
        if self._session.running:
            self._session.stop()
            self._session.wait_finished(4000)
        self._probe_timer.stop()
        self._probe_pool.shutdown(wait=False, cancel_futures=True)
        self._persist_playlist()


def kms_host_alive(path, timeout=0.3):
    """True if something accepts a connection on the kms-host socket. The
    host takes a connection that sends nothing as a liveness check."""
    import socket
    if not os.path.exists(path):
        return False
    s = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    s.settimeout(timeout)
    try:
        s.connect(path)
        return True
    except OSError:
        return False
    finally:
        s.close()
