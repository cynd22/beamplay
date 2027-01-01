"""Leaving a player: Esc back to the library, quitting, and "Save your shader
changes?". Edited shaders can be saved with a name before quitting.

Saving needs the player alive (`tune` action save writes the player's current
effective look, PROTOCOL.md section 4), but the prompt lives in the library
window, which must never come up over the fullscreen player. So:

  * Leaving from fullscreen (Esc, L, a File action, Stop, Ctrl+Q / the menu's
    Quit there, MPRIS Quit) with status `tuned` true: *stash* first, i.e.
    `tune` save to the hidden PENDING file in the custom shaders dir with the
    default name, wait for the reply, then `quit`. Once the player is gone the
    library window comes up and asks for a name:
      Save        the file moves to `<slug>.toml` with `# name: <name>` and
                  becomes the folder's shader;
      Don't save  the pending file is deleted;
      Cancel      Esc / Stop: nothing is lost: the pending look stays and the
                  next start in that folder resumes with it (the prompt comes
                  back at the next exit). App quit: the app stays open.
  * Quitting from the library window itself (Ctrl+Q, Alt+F4, File → Quit, its
    "Quit beamplay?" prompt) while a tuned player runs: the prompt opens there
    first, with the player still alive. Save sends `tune` save with path
    `<slug>.toml` and the name, waits for the reply, then quits; Cancel aborts
    the quit (the player keeps playing).
  * Moving to another file (`load`) while tuned: stash, then `load`; the name
    is asked when that player exits.
  * The tune panel's "Save as shader…" saves live (`save_named`).

The `--start` resume, the still and the remembered spot need nothing here:
the session saves the position on exit and stills.py grabs the frame then.
"""

import os

from PySide6.QtCore import QObject, QTimer, Property, Signal, Slot

from . import custom_shaders as C

REPLY_TIMEOUT_MS = 4000


class ShaderSaver(QObject):
    promptChanged = Signal()
    pendingChanged = Signal()
    raiseRequested = Signal()          # the player is gone: the library window takes over
    done = Signal(str)                 # "save" | "discard" | "cancel" (each answered prompt)
    notice = Signal(str)

    def __init__(self, backend, shaders, parent=None, root=None, quit_fn=None,
                 reply_timeout_ms=REPLY_TIMEOUT_MS):
        super().__init__(parent)
        self.backend = backend
        self.session = backend.session
        self.shaders = shaders
        self.root = root if root is not None else shaders.custom_root
        self._quit_fn = quit_fn or (lambda: None)
        self._timeout = reply_timeout_ms
        self._prompt = None            # {"kind": pending|app-pending|app-live, "name": default}
        self._pending = None           # {"folder", "path", "name"}
        self._after_exit = []          # callbacks once the player is gone
        self._busy = False             # a save request is in flight
        self._cancel_saves = set()      # requests belong to this player run
        self.session.finished.connect(self._on_finished)

    # ---- state ----
    def tuned(self):
        s = self.session
        return bool(s.connected and s.status.tuned is True)

    def _folder(self):
        p = self.session.path or self.backend.playlist.current_path() or ""
        return os.path.dirname(os.path.abspath(p)) if p else ""

    def default_name(self):
        base = self.shaders.active_path()
        if self._pending and base == self._pending["path"]:
            return self._pending["name"]
        title = self.shaders.title_of(base)
        if not base:
            title = "My config"
        if title.endswith("(tuned)"):
            title = title[:-len("(tuned)")].rstrip()     # e.g. "SD 480 (tuned)": not twice
        return f"{title} (tuned)"

    promptOpen = Property(bool, lambda self: self._prompt is not None, notify=promptChanged)
    promptKind = Property(str, lambda self: (self._prompt or {}).get("kind", ""), notify=promptChanged)
    promptName = Property(str, lambda self: (self._prompt or {}).get("name", ""), notify=promptChanged)
    pendingExists = Property(bool, lambda self: self._pending is not None, notify=pendingChanged)
    pendingName = Property(str, lambda self: (self._pending or {}).get("name", ""), notify=pendingChanged)

    def _set_pending(self, p):
        self._pending = p
        self.shaders.pending = (p["folder"], p["path"]) if p else None
        self.pendingChanged.emit()
        self.shaders.changed.emit()

    # ---- the player's `tune` save ----
    def save_to(self, path, name, then):
        """Reply/timeout calls then(ok, err) once; process exit cancels it."""
        try:
            os.makedirs(os.path.dirname(path), exist_ok=True)
        except OSError as e:
            then(False, str(e))
            return
        fired = []

        def cancel():
            if fired:
                return
            fired.append(1)
            timer.stop()
            timer.deleteLater()
            self._cancel_saves.discard(cancel)
            self._busy = bool(self._cancel_saves)

        def finish(ok, err):
            if fired:
                return
            cancel()
            then(ok, err)
        timer = QTimer(self, singleShot=True, interval=self._timeout)
        timer.timeout.connect(lambda: finish(False, "the player didn't answer"))
        self._cancel_saves.add(cancel)
        self._busy = True
        if self.session.client.tune(callback=lambda ok, err, _m: finish(ok, err),
                             action="save", path=path, name=name) is None:
            finish(False, "no player")
            return
        if not fired:                 # scripted/failed sends can answer synchronously
            timer.start()

    def stash(self, then):
        """Tuned: save to PENDING first (the player must be alive), then then()."""
        if not self.tuned():
            then()
            return
        path, name, folder = C.pending_path(self.root), self.default_name(), self._folder()

        def done(ok, err):
            if ok and not os.path.isfile(path):
                # A player from before PROTOCOL.md section 4 ignores `path`.
                self.notice.emit("Shader changes not saved: this player can't save to a path (rebuild beamplay)")
            elif ok:
                self._set_pending({"folder": folder, "path": path, "name": name})
            else:
                self.notice.emit(f"Shader changes not saved: {err or 'refused'}")
            then()
        self.save_to(path, name, done)

    @Slot(str)
    def save_named(self, name):
        """Tune panel "Save as shader…": save live under name, select it here."""
        if self._busy:
            self.notice.emit("Shader not saved: another save is still in progress; try again")
            return
        name = " ".join(str(name or "").split()) or self.default_name()
        path, folder = C.unique_path(name, self.root), self._folder()

        def done(ok, err):
            if ok and not os.path.isfile(path):
                self.notice.emit("Shader not saved: this player can't save to a path (rebuild beamplay)")
            elif ok:
                self._adopt(path, folder)
                self.notice.emit(f"Saved shader “{name}”")
            else:
                self.notice.emit(f"Shader not saved: {err or 'refused'}")
        self.save_to(path, name, done)

    def _adopt(self, path, folder):
        """A newly saved custom shader becomes the folder's shader."""
        if folder:
            self.shaders.memory.set(folder, path)
        self.shaders.refresh_custom()
        self.shaders.changed.emit()

    # ---- leaving / quitting ----
    def leave_player(self, after=None):
        """Esc and friends: position saved, stash if tuned, `quit`; once the
        player is gone: raise the library (and ask for a name if stashed)."""
        s = self.session
        if not s.running:
            if after is not None:
                after()
            return
        save = getattr(s, "save_now", None)
        if save is not None:
            save()
        self._after_exit.append(lambda: self.raiseRequested.emit())
        if after is not None:
            self._after_exit.append(after)
        self.stash(s.stop)

    @Slot(bool)
    def requestQuit(self, here=False):
        """Ctrl+Q, Alt+F4 on the library, the menus' Quit, MPRIS Quit. here: the
        library window is in front (its own key, close button or menu)."""
        if self._prompt is not None or self._busy:
            return                          # already asking, or a save is in flight
        if self.tuned():
            if here:
                self._open("app-live")
            else:
                self._after_exit.append(lambda: self._ask_after_exit("app-pending"))
                self.stash(self.session.stop)
            return
        if self._pending is not None:
            if self.session.running and not here:
                self._after_exit.append(lambda: self._ask_after_exit("app-pending"))
                self.session.stop()
            else:
                self._open("app-pending")
            return
        self._quit_fn()

    def before_load(self, then):
        """Backend hook: moving to another file while tuned stashes first."""
        self.stash(then)

    def _ask_after_exit(self, kind):
        if self._pending is not None:
            self._open(kind)
        elif kind.startswith("app"):
            self._quit_fn()

    def _on_finished(self, _summary):
        if self._cancel_saves:
            # Neither a timeout nor a late reply may stop/load a later run of
            # the shared session. Cancel before handling exit continuations.
            for cancel in tuple(self._cancel_saves):
                cancel()
            self.notice.emit("Shader changes not saved: the player exited before answering")
        todo, self._after_exit = self._after_exit, []
        for fn in todo:
            fn()
        if self._pending is not None and self._prompt is None:
            self.raiseRequested.emit()
            self._open("pending")

    # ---- the prompt ----
    def _open(self, kind):
        name = self._pending["name"] if kind != "app-live" and self._pending else self.default_name()
        self._prompt = {"kind": kind, "name": name}
        self.promptChanged.emit()

    def _close(self, result):
        self._prompt = None
        self.promptChanged.emit()
        self.done.emit(result)

    @Slot(str)
    def promptSave(self, name):
        if self._prompt is None or self._busy:
            return
        kind = self._prompt["kind"]
        name = " ".join(str(name or "").split()) or self._prompt["name"]
        if kind == "app-live":
            path, folder = C.unique_path(name, self.root), self._folder()

            def done(ok, err):
                if ok and not os.path.isfile(path):
                    ok, err = False, "this player can't save to a path (rebuild beamplay)"
                if not ok:
                    self.notice.emit(f"Shader not saved: {err or 'refused'}")
                    return                  # the prompt stays: Don't save / Cancel remain
                self._adopt(path, folder)
                self._close("save")
                self._quit_fn()
            self.save_to(path, name, done)
            return
        p = self._pending
        if p is None or not os.path.isfile(p["path"]):
            self.notice.emit("The unsaved shader is gone")
            self._set_pending(None)
            self._close("discard")
            return
        try:
            dst = C.finalize(p["path"], name, self.root)
        except OSError as e:
            self.notice.emit(f"Shader not saved: {e}")
            return
        self._set_pending(None)
        self._adopt(dst, p["folder"])
        self.notice.emit(f"Saved shader “{name}”")
        self._close("save")
        if kind == "app-pending":
            self._quit_fn()

    @Slot()
    def promptDiscard(self):
        if self._prompt is None or self._busy:
            return
        kind = self._prompt["kind"]
        if self._pending is not None and kind != "app-live":
            try:
                os.unlink(self._pending["path"])
            except OSError:
                pass
            self._set_pending(None)
        self._close("discard")
        if kind.startswith("app"):
            self._quit_fn()

    @Slot()
    def promptCancel(self):
        if self._prompt is None or self._busy:
            return
        self._close("cancel")

    @Slot()
    def askPending(self):
        """The library's "Save tuned shader…" link: ask again for a pending look."""
        if self._pending is not None and self._prompt is None:
            self._open("pending")
