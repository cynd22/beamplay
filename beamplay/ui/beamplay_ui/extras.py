"""Features around the Backend, exposed to QML as `extras`.

  * config        Settings pages (config_client.ConfigController), config.toml only
  * shaders       the Shaders menus, per-folder/global choice, `look`, custom
                  shaders (shaders.py, custom_shaders.py)
  * source        the Source menu and Settings → Source: deband and deflicker
                  as the player's source layer, per folder (source_fixes.py)
  * shaderEditor  the shader editor: custom shaders and My config's look keys,
                  Duplicate as custom (shader_editor.py)
  * saver         leaving a player and "Save your shader changes?" (saver.py)
  * autobeam      Beam on automatically (autobeam.py)
  * layout        the library window's splitter and 16:9 box (layout.py)
  * stills        a still of where the video is up to (stills.py)
  * track memory  per-folder audio/subtitle track + audio offset (track_memory)
  * continue watching row and "next unwatched in this folder" (watching)
  * opening files: several paths, URLs from a FileDialog or a drop, hand-offs
    from a second launch (single_instance)
  * playlist next/previous, used by MPRIS
  * MPRIS, sleep inhibit and notification hold (system=True: session bus)

Kept out of backend.py so that file stays the core; the hooks in Backend are
`start_args_hooks` (`play` flags), `load_fields_hooks` and `before_switch`.
"""

import os
import subprocess
import sys
import time

from PySide6.QtCore import QObject, QProcess, QTimer, QUrl, Property, Signal, Slot

from . import keymap as keymap_mod
from . import probe as probe_mod
from . import watching
from .config_client import ConfigController
from .natsort import natural_key, path_key
from .scanner import is_video, scan
from .track_memory import (SeriesMemory, SeriesTracker, describe, folder_of, load_fields,
                           play_has_flag, start_args)


def to_path(u):
    if isinstance(u, QUrl):
        return u.toLocalFile() if u.isLocalFile() else ""
    s = str(u)
    if s.startswith("file:"):
        return QUrl(s).toLocalFile()
    return s


def given_key(path):
    """Order for paths opened or dropped together: natural order on the name,
    the folder breaking ties (Haruna sorts the same way, with QCollator's
    numeric mode). Dolphin's selection and drag order isn't reliable, so the
    order they arrive in never counts."""
    return (natural_key(os.path.basename(path)), path_key(os.path.dirname(path)))


def expand_paths(paths):
    """Paths given together, in natural order (given_key); a folder becomes its
    videos (recursive, natural order by path). Duplicates are dropped."""
    given = []
    for p in paths:
        if p:
            given.append(os.path.abspath(os.path.expanduser(p)))
    given.sort(key=given_key)
    out = []
    for p in given:
        if os.path.isdir(p):
            out += [f.path for f in scan(p)]
        elif os.path.isfile(p) and is_video(p):
            out.append(p)
    seen = set()
    return [p for p in out if not (p in seen or seen.add(p))]


class PlayerAdapter(QObject):
    """What MPRIS sees (see mpris.py for the interface)."""
    changed = Signal()
    seeked = Signal(float)

    def __init__(self, extras):
        super().__init__(extras)
        self.x = extras
        b = extras.backend
        s = b.session
        s.statusChanged.connect(self._on_status)
        s.runningChanged.connect(self.changed)
        s.connectedChanged.connect(self.changed)
        b.playlist.currentChanged.connect(self.changed)
        b.playlist.countChanged.connect(self.changed)
        self._last_pos = None
        self._last_t = None
        self._track_ids = {}           # media paths, independent of reusable playlist rows

    def _on_status(self):
        import time
        s = self.x.backend.session
        now, pos = time.monotonic(), s.position
        if self._last_pos is not None:
            expect = self._last_pos + (0 if s.paused else now - self._last_t)
            if abs(pos - expect) > 1.5:
                self.seeked.emit(pos)
        self._last_pos, self._last_t = pos, now
        self.changed.emit()

    def state(self):
        b = self.x.backend
        s, pl = b.session, b.playlist
        path = s.path if s.running and s.path else pl.current_path()
        if s.connected:
            status = "Paused" if (s.paused or s.eof) else "Playing"
        else:
            status = "Stopped"
        return {
            "status": status,
            "title": os.path.splitext(os.path.basename(path))[0] if path else "",
            "url": QUrl.fromLocalFile(path).toString() if path else "",
            "length": s.duration if s.connected else (b._file_info(path).get("duration") or 0.0) if path else 0.0,
            "position": s.position if s.connected else 0.0,
            "volume": s.volume,
            "track": self._track_ids.setdefault(path, len(self._track_ids)) if path else -1,
            "can_next": pl.current + 1 < pl.count,
            "can_prev": pl.current > 0,
            "can_play": pl.count > 0,
            "can_seek": s.connected,
        }

    def play(self):
        s = self.x.backend.session
        if s.connected:
            s.play()
        elif not s.running:
            self.x.backend.playCurrent()

    def pause(self):
        if self.x.backend.session.connected:
            self.x.backend.session.setPaused(True)

    def play_pause(self):
        s = self.x.backend.session
        if s.connected:
            s.playPause()
        else:
            self.play()

    def stop(self):
        self.x.backend.session.quit()

    def next(self):
        self.x.step(1)

    def previous(self):
        self.x.step(-1)

    def seek_by(self, seconds):
        self.x.backend.session.seekBy(seconds)

    def seek_to(self, seconds):
        self.x.backend.session.seekTo(seconds)

    def set_volume(self, v):
        self.x.backend.session.setVolume(v)

    def raise_(self):
        self.x.raiseRequested.emit()

    def quit(self):
        # Like every quit: a tuned look is saved first and named in the library.
        self.x.saver.requestQuit(False)

    def open_uri(self, uri):
        self.x.receivePaths([to_path(uri)], False)


RECENT_MAX = 10


def xdg_open(path):
    """Open a folder (or a file: the player log) with xdg-open (detached; never waits)."""
    try:
        subprocess.Popen(["xdg-open", path], stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL,
                         stderr=subprocess.DEVNULL, start_new_session=True)
        return True
    except OSError:
        return False


class Extras(QObject):
    raiseRequested = Signal()
    continueChanged = Signal()
    memoryChanged = Signal()

    def __init__(self, backend, system=False, bus="SESSION", offset_flag=None,
                 presets_root=None, config_sync=False, parent=None, keys_path=None,
                 user_config=None, stills_dir=None, still_command=None, restart_delay_ms=None,
                 custom_root=None, quit_fn=None, look_flag=None, browser_home=None,
                 drive_bases=None, source_flag=None):
        super().__init__(parent or backend)
        self.backend = backend
        self.db = backend.db
        s = backend.session

        from .config_metadata import MetadataCache
        metadata = MetadataCache()
        self._config = ConfigController(lambda: backend.binary, backend.db, presets_root,
                                        parent=self, sync=config_sync, user_config=user_config,
                                        custom_fn=lambda: self._shaders.custom, metadata=metadata)
        backend.binaryChanged.connect(self._config.reload)
        self._config.notice.connect(backend.notice)
        from .autobeam import AutoBeam
        from .layout import LayoutModel
        from .saver import ShaderSaver
        from .shaders import RESTART_DELAY_MS, ShaderController
        from .stills import StillGrabber
        self._shaders = ShaderController(backend, self._config, presets_root, self,
                                         restart_delay_ms=restart_delay_ms or RESTART_DELAY_MS,
                                         custom_root=custom_root)
        self._shaders.toast.connect(self._shader_notice)
        self._config.presetChanged.connect(self._shaders.changed)
        # After the shaders: on a `load` the folder's shader goes first and
        # the source layer follows (the player queues it behind the look).
        from .source_fixes import SourceController
        self._source = SourceController(backend, self, has_flag=source_flag, metadata=metadata)
        self._source.toast.connect(backend.notice)
        self._source.memoryChanged.connect(lambda: self.memoryChanged.emit())
        from .shader_editor import ShaderEditor
        self._editor = ShaderEditor(lambda: backend.binary, backend.db, presets_root, parent=self,
                                    sync=config_sync, user_config=user_config, custom_root=custom_root,
                                    shaders=self._shaders, settings=self._config, metadata=metadata)
        self._config.changed.connect(self._editor.changed)
        self._config.changed.connect(self._source.changed)
        self._editor.notice.connect(backend.notice)
        self._stills = StillGrabber(s, stills_dir, parent=self, command=still_command)
        if quit_fn is None:
            from PySide6.QtGui import QGuiApplication
            quit_fn = QGuiApplication.quit
        self._saver = ShaderSaver(backend, self._shaders, self, quit_fn=quit_fn)
        self._saver.notice.connect(backend.notice)
        self._saver.raiseRequested.connect(self.raiseRequested)
        backend.before_switch = self._saver.before_load
        self._autobeam = AutoBeam(backend, self)
        self._layout = LayoutModel(backend, self)

        self.memory = SeriesMemory(backend.db)
        backend.default_offset_fn = self._default_offset
        self.tracker = SeriesTracker(s, self.memory, self._tracks_for, self,
                                     base_fn=self._default_offset)
        self.tracker.memoryChanged.connect(lambda _f: self.memoryChanged.emit())
        self._offset_flag = offset_flag
        self._look_flag = look_flag            # None: ask `play --help` (cached)
        backend.start_args_hooks.append(self._start_args)

        from .browser import Browser
        self._browser = Browser(backend.db, self, bases=drive_bases, home=browser_home)
        self._continue = []
        self._recent = []
        self.open_folder_fn = xdg_open          # tests replace it
        self._report = None                     # the running `beamplay report`
        self._closed = False
        self._refresh = QTimer(self, singleShot=True, interval=200)
        self._refresh.timeout.connect(self._rebuild_continue)
        s.finished.connect(lambda _s: self._refresh.start())
        s.savePosition.connect(lambda *_: self._refresh.start())
        self._rebuild_continue()

        backend.load_fields_hooks.append(self._load_fields)
        s.loaded.connect(lambda _m: self._refresh.start())

        from .hotkeys import HotkeysController
        from .playback_settings import AudioDevices, OutputPicker, StepsController
        self._steps = StepsController(backend.db, self)
        self._hotkeys = HotkeysController(keys_path, self, steps_fn=self._steps.values, shaders=self._shaders)
        self._steps.changed.connect(self._hotkeys.changed)
        # The Steps rows name the keys that move by each step (the bindings
        # on the Hotkeys page below them), so they follow a rebind.
        self._steps.set_keys_for(self._hotkeys.keys_for)
        self._hotkeys.changed.connect(self._steps.keysChanged)
        self._audio_devices = AudioDevices(backend, self._config, self, memory=self.memory)
        self._outputs = OutputPicker(backend, self._config, self)

        from .direct_playlist import DirectPlaylist
        self._direct_list = DirectPlaylist(self)

        from .notifications import NotificationHold
        self._notifications = NotificationHold(backend, self)

        self.adapter = PlayerAdapter(self)
        self.mpris = None
        self.inhibitor = None
        self.instance = None
        if system:
            self.start_system(bus)

    # ---- system services (session bus) ----
    def start_system(self, bus="SESSION"):
        from .inhibit import Inhibitor
        from .mpris import Mpris
        self._notifications.start(bus)
        try:
            self.mpris = Mpris(self.adapter, bus, self)
        except Exception as e:  # noqa: BLE001 - optional
            print(f"beamplay-ui: MPRIS unavailable: {e}", file=sys.stderr)
        try:
            self.inhibitor = Inhibitor(bus, self)
            s = self.backend.session
            for sig in (s.statusChanged, s.connectedChanged, s.runningChanged):
                sig.connect(self._update_inhibit)
        except Exception as e:  # noqa: BLE001 - optional
            print(f"beamplay-ui: inhibit unavailable: {e}", file=sys.stderr)

    def _update_inhibit(self):
        if self.inhibitor is None:
            return
        s = self.backend.session
        try:
            self.inhibitor.set_playing(bool(s.running and s.connected and not s.paused and not s.eof))
        except Exception as e:  # noqa: BLE001 - never break playback over this
            print(f"beamplay-ui: inhibit: {e}", file=sys.stderr)

    def attach_instance_server(self, server):
        self.instance = server
        server.pathsReceived.connect(self._on_handoff)

    def _on_handoff(self, paths, no_play):
        self.raiseRequested.emit()
        if paths:
            self.receivePaths(paths, no_play)

    def shutdown(self):
        self._direct_list.shutdown()
        self._closed = True
        self._refresh.stop()
        self._browser.shutdown()
        self._notifications.close()
        inh, self.inhibitor = self.inhibitor, None      # no re-inhibit while stopping
        if inh is not None:
            inh.close()
        if self.mpris is not None:
            self.mpris.close()
        if self.instance is not None:
            self.instance.close()
            self.instance = None
        self._config.shutdown()
        self._editor.shutdown()
        self._stills.shutdown()

    # ---- config ----
    config = Property(QObject, lambda self: self._config, constant=True)
    shaders = Property(QObject, lambda self: self._shaders, constant=True)
    shaderEditor = Property(QObject, lambda self: self._editor, constant=True)
    stills = Property(QObject, lambda self: self._stills, constant=True)
    saver = Property(QObject, lambda self: self._saver, constant=True)
    autobeam = Property(QObject, lambda self: self._autobeam, constant=True)
    notifications = Property(QObject, lambda self: self._notifications, constant=True)
    layout = Property(QObject, lambda self: self._layout, constant=True)
    directList = Property(QObject, lambda self: self._direct_list, constant=True)
    browser = Property(QObject, lambda self: self._browser, constant=True)
    source = Property(QObject, lambda self: self._source, constant=True)

    @Slot(bool)
    def requestQuit(self, here=False):
        """Every app quit (Ctrl+Q, Alt+F4, the menus, MPRIS): saver.py's flow."""
        self._saver.requestQuit(here)

    @Slot(result=bool)
    def openPlayerLog(self):
        """View → Open player log: the newest player log (session.py), opened
        with xdg-open."""
        from .session import newest_log
        path = newest_log(getattr(self.backend.session, "log_dir", None))
        if not path:
            self.backend.notice.emit("No player log yet")
            return False
        return bool(self.open_folder_fn(path))

    @Slot(result=bool)
    def makeReport(self):
        """View → Make a problem report: `beamplay report` writes the system's
        details and the newest log, names withheld, beside the logs; then it
        opens for reading through."""
        from . import paths
        if self._report is not None:
            return False
        folder = os.fspath(getattr(self.backend.session, "log_dir", None) or paths.player_logs_dir())
        os.makedirs(folder, mode=0o700, exist_ok=True)
        out = os.path.join(folder, time.strftime("report-%Y%m%d-%H%M%S.txt"))
        args = ["report", "--out", out]
        if self.backend.session.running:
            args.insert(1, "--no-gpu")    # opening the GPU could cost the film a refresh
        log = getattr(self.backend.session, "log_path", "")
        if log and os.path.isfile(log):
            args.append(log)              # this session's run, not merely the newest file
        proc = self._report = QProcess(self)

        def finished(code, _status):
            self._report = None
            proc.deleteLater()
            if code == 0 and os.path.isfile(out):
                self.backend.notice.emit("Problem report saved. Read it through before you post it")
                self.open_folder_fn(out)
            else:
                self.backend.notice.emit("No problem report: the player could not write one")

        def failed(error):
            if error == QProcess.ProcessError.FailedToStart:
                finished(-1, None)
        proc.finished.connect(finished)
        proc.errorOccurred.connect(failed)
        proc.start(self.backend.binary, args)
        return True

    @Slot()
    def stopPlayback(self):
        """Stop (the bar): like Esc, a tuned
        look is stashed first and named once the player is gone."""
        self._saver.leave_player()

    def _shader_notice(self, text):
        # The overlay shows the same text on the bar while fullscreen.
        self.backend.notice.emit(text if text.lower().startswith(("shader", "this", "no ", "default"))
                                 else "Shader: " + text)

    hotkeys = Property(QObject, lambda self: self._hotkeys, constant=True)
    steps = Property(QObject, lambda self: self._steps, constant=True)
    audioDevices = Property(QObject, lambda self: self._audio_devices, constant=True)
    outputs = Property(QObject, lambda self: self._outputs, constant=True)

    def _default_offset(self):
        """audio_offset_seconds (the base of a device without its own offset)."""
        try:
            return float(self._config.text("audio_offset_seconds") or 0.0)
        except ValueError:
            return 0.0

    def _current_base(self):
        """The open device's base offset (status), else the default."""
        return self.backend.offset_base()

    # ---- start flags ----
    def _tracks_for(self, path):
        row = self.db.file(path) if path else None
        return row.tracks if row else None

    def _tracks_or_probe(self, path, mem):
        tracks = self._tracks_for(path)
        if tracks is None and mem and (mem.get("audio") or mem.get("sub")):
            # Starting this file now: a quick foreground inspect, normal priority.
            res = probe_mod.run_inspect(self.backend.binary, path, timeout=5, low=False)
            if res.ok:
                tracks = res.tracks
                row = self.db.file(path)
                if row is not None:
                    self.db.set_probe(path, row.size, row.mtime, res.duration, res.tracks, None)
        return tracks

    def _memory_for(self, path):
        """Folder memory, with the playlist's carried offset in place of the
        folder's offset when there is one (advancing within the playlist)."""
        mem = self.memory.get(folder_of(path))
        carry = self.backend.carried_offset()
        if carry is not None:
            mem = dict(mem or {"audio": None, "sub": None})
            mem["audio_offset"] = carry
        return mem

    def _load_fields(self, path):
        mem = self._memory_for(path)
        return load_fields(mem, self._tracks_or_probe(path, mem), base=self._current_base())

    def _start_args(self, path):
        args = []
        look = self._shaders.start_look(path)
        if look:
            has_look = self._look_flag
            if has_look is None:
                has_look = play_has_flag(self.backend.binary, "look")
            # Over config.toml (PROTOCOL.md section 4). A player built before
            # --look only knows --config, where the shader replaces config.toml.
            args += ["--look" if has_look else "--config", look]
        # Supply a monitor only when the config leaves it open.
        if self._config.needs_output_for_start():
            args += ["--output", self._outputs.for_start()]
        mem = self._memory_for(path)
        if mem:
            tracks = self._tracks_or_probe(path, mem)
            flag = self._offset_flag
            if flag is None and mem.get("audio_offset") is not None:
                # The folder's correction goes on top of the device's offset
                # (--audio-offset-extra); an older player only has the absolute flag.
                if play_has_flag(self.backend.binary, "audio-offset-extra"):
                    flag = "extra"
                elif play_has_flag(self.backend.binary, "audio-offset-seconds"):
                    flag = "seconds"
                else:
                    flag = False
            more, late = start_args(mem, tracks, offset_flag=flag if flag else False,
                                    base=self._default_offset())
            args += more
            if late is not None:
                self.tracker.arm_late_offset(late)
        return args + self._source.start_args(path)

    # ---- track memory ----
    @Slot(str)
    def forgetFolder(self, folder_or_file):
        f = folder_or_file
        if f and not os.path.isdir(f) and not self.memory.get(f) and self._shaders.memory.get(f) is None \
                and not self._source.memory.get(f):
            f = folder_of(f)
        self.tracker.forget(f)
        self._source.forget(f)
        if self._shaders.memory.get(f) is not None:
            self._shaders.memory.forget(f)          # its shader too
            self._shaders.changed.emit()
        self.memoryChanged.emit()
        self.backend.notice.emit(f"Forgot what was remembered for {os.path.basename(f) or f}")

    @Slot(str, result=str)
    def memorySummary(self, folder_or_file):
        f = folder_or_file if os.path.isdir(folder_or_file) else folder_of(folder_or_file)
        return self._summary(f)

    def _summary(self, f):
        m = self.memory.get(f)
        bits = []
        sh = self._shaders.memory.get(f)
        if sh is not None:
            bits.append("shader " + self._shaders.title_of(sh))
        src = self._source.describe(self._source.memory.get(f))
        if src:
            bits.append(src)
        if not m:
            return ", ".join(bits)
        if m.get("audio"):
            bits.append("audio " + describe(m["audio"]))
        if m.get("sub"):
            bits.append("subtitles " + describe(m["sub"]))
        if m.get("audio_offset") is not None:
            bits.append(f"offset {m['audio_offset'] * 1000:+.0f} ms (on top of the device's)")
        return ", ".join(bits)

    def _remembered(self):
        out = []
        folders = list(self.memory.folders())
        folders += [f for f in self._shaders.memory.folders() if f not in folders]
        folders += [f for f in self._source.memory.folders() if f not in folders]
        for f in sorted(folders, key=lambda f: (os.path.basename(f).casefold(), f)):
            out.append({"folder": f, "name": os.path.basename(f) or f, "summary": self._summary(f)})
        return out

    rememberedFolders = Property("QVariantList", _remembered, notify=memoryChanged)

    # ---- continue watching ----
    def _rebuild_continue(self):
        if self._closed:
            return
        files = self.db.files(played_only=True)
        rows = watching.continue_watching(files)
        self._continue = [self.backend._card(r) for r in rows]
        played = sorted((r for r in files if r.last_played), key=lambda r: r.last_played, reverse=True)
        self._recent = [{"path": r.path, "title": os.path.splitext(os.path.basename(r.path))[0],
                         "folder": os.path.basename(os.path.dirname(r.path))}
                        for r in played[:RECENT_MAX] if os.path.exists(r.path)]
        self._browser.set_recent(files)
        self._browser.model.refresh_marks()
        self.continueChanged.emit()

    continueItems = Property("QVariantList", lambda self: self._continue, notify=continueChanged)
    # Last RECENT_MAX played files, newest first (File → Recent).
    recentItems = Property("QVariantList", lambda self: self._recent, notify=continueChanged)
    # keys.default.toml's first key per action: the File menu's shortcuts when
    # no overlay (and so no live keys.toml) exists, i.e. in tests.
    defaultKeyTexts = Property("QVariantMap", lambda self: keymap_mod.build().key_texts(), constant=True)

    @Slot(str, result=float)
    def rememberedPosition(self, path):
        """The db's resume position for path (0 if none): "remembered spot"."""
        if self._closed or not path:
            return 0.0                  # shutting down: the db may be closed already
        row = self.db.file(path)
        return float(row.last_position) if row else 0.0

    @Slot(str, result=str)
    def nextUnwatched(self, folder_or_file):
        f = folder_or_file if os.path.isdir(folder_or_file) else folder_of(folder_or_file)
        rows = {r.path: r for r in self.db.files_in(f) if os.path.dirname(r.path) == f}
        return watching.next_unwatched(f, rows)

    @Slot(str)
    def playNextUnwatched(self, folder_or_file):
        p = self.nextUnwatched(folder_or_file)
        if p:
            self.backend.open(p)
        else:
            self.backend.notice.emit("Everything in this folder is watched.")

    # ---- opening ----
    @Slot("QVariantList")
    def openUrls(self, urls):
        self.openPaths([to_path(u) for u in urls])

    @Slot("QVariantList")
    def addUrls(self, urls):
        self.addPaths([to_path(u) for u in urls])

    def openPaths(self, paths, play=True):
        """One file: it and its later folder siblings. Several: those, in
        natural order (expand_paths). A folder: its videos in natural order. A
        fresh start: the folder memory applies, not the playlist's carried
        offset. While a player runs the new first item is `load`ed into it."""
        given = [p for p in paths if p]
        files = expand_paths(given)
        if not files:
            if given:
                self.backend.notice.emit("No playable video in what was opened.")
            return []
        self.backend.start_fresh()
        if len(given) == 1 and len(files) == 1 and not os.path.isdir(given[0]):
            items = self.backend.queue_autoload(files[0])
        else:
            for p in files:
                self._ensure_row(p)
            self.backend.playlist.set_items(files, 0)
            items = files
        if play:
            self.backend.play_queue_start()
        return items

    @Slot("QVariant")
    def openFolder(self, url):
        """File → Open Folder…: the folder's videos (recursive, natural order), played."""
        p = to_path(url)
        if not p or not os.path.isdir(p):
            self.backend.notice.emit(f"Not a folder: {p}")
            return []
        return self.openPaths([p])

    @Slot(int, "QVariantList", result=int)
    def insertAt(self, row, items):
        """A drop on the playlist: URLs (Dolphin) or paths (browser rows), files
        and folders, inserted before `row`. Returns how many were added."""
        files = expand_paths([to_path(u) for u in items])
        added = self.backend.insert_paths(row, files)
        if added:
            self.backend.notice.emit(f"Added {len(added)} to the playlist" if len(added) > 1
                                     else f"Added {os.path.basename(added[0])} to the playlist")
        elif items:
            self.backend.notice.emit("No playable video to add.")
        return len(added)

    @Slot("QVariantList")
    def playNext(self, items):
        """Browser "Play Next": insert after the current playlist item."""
        files = expand_paths([to_path(u) for u in items])
        return self.backend.insert_paths(self.backend.play_next_row(), files)

    @Slot("QVariantList")
    def enqueuePaths(self, items):
        """Browser "Add to Playlist" on a selection: appended, in natural order."""
        files = expand_paths([to_path(u) for u in items])
        return self.backend.insert_paths(self.backend.playlist.count, files)

    @Slot("QVariantList", bool)
    def setWatched(self, items, watched):
        """Files, or the videos directly in a folder (the browser's folder rows)."""
        files = self._direct_videos(items)
        for p in files:
            self._ensure_row(p)          # a file never played has no row yet
        self.backend.set_watched(files, watched)
        self._refresh.start()

    @Slot("QVariantList", result=bool)
    def allWatched(self, items):
        rows = [self.db.file(p) for p in self._direct_videos(items)]
        return bool(rows) and all(r is not None and r.watched for r in rows)

    def _direct_videos(self, items):
        """Videos given, and those directly in given folders (not recursive: a
        right click on a drive mustn't walk it on the GUI thread)."""
        from .browser import list_folder
        out = []
        for u in items:
            p = to_path(u)
            if p and os.path.isdir(p):
                try:
                    out += [os.path.join(p, n) for n in list_folder(p)[1]]
                except OSError:
                    pass
            elif p and is_video(p):
                out.append(os.path.abspath(p))
        return out

    @Slot(str, result=bool)
    def isFolder(self, path):
        return bool(path) and os.path.isdir(to_path(path))

    @Slot(str, result=bool)
    def openContainingFolder(self, path):
        p = to_path(path)
        folder = p if os.path.isdir(p) else os.path.dirname(p)
        if not folder or not os.path.isdir(folder):
            self.backend.notice.emit(f"No folder for {p}")
            return False
        return bool(self.open_folder_fn(folder))

    def addPaths(self, paths):
        files = expand_paths(paths)
        new_rows = []
        for p in files:
            self._ensure_row(p, new_rows)
        self.db.ensure_files(new_rows)
        # One model insertion/persistence for the whole drop. Appending each
        # file rewrites every preceding playlist row for each added file.
        self.backend.playlist.insert(self.backend.playlist.count, files)
        if files:
            self.backend.notice.emit(f"Added {len(files)} to the playlist" if len(files) > 1
                                     else f"Added {os.path.basename(files[0])} to the playlist")
        elif paths:
            self.backend.notice.emit("No playable video to add.")
        return files

    def _ensure_row(self, p, pending=None):
        """Record an unseen file, or collect it for a caller's batch write."""
        if self.db.file(p) is None:
            try:
                st = os.stat(p)
                if pending is None:
                    self.db.ensure_file(p, st.st_size, st.st_mtime)
                else:
                    pending.append((p, st.st_size, st.st_mtime))
            except OSError:
                pass

    @Slot("QVariantList", bool)
    def receivePaths(self, paths, no_play=False):
        """Hand-off from a second launch or a drop: while something plays, add to
        the playlist (don't yank the running file away); otherwise open."""
        paths = [to_path(p) for p in paths]
        if self.backend.session.running:
            self.addPaths(paths)
        else:
            self.openPaths(paths, play=not no_play)

    @Slot("QVariantList")
    def dropUrls(self, urls):
        self.receivePaths(list(urls), False)

    # ---- playlist stepping ----
    @Slot(int)
    def step(self, delta):
        """MPRIS Next/Previous: while playing, `load` the new item (restart if
        the player refuses); while stopped, only move the cursor."""
        pl = self.backend.playlist
        self.backend.go_to(pl.current + delta, start_if_stopped=False)
