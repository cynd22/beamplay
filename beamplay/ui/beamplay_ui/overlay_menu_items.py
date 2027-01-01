"""The context menu's item lists: the main column and each submenu (audio,
subtitles, audio timing, chapters, Shaders and its groups, Source), as the
dicts Menu.qml draws."""

from . import keymap as keymap_mod
from .overlay_text import clock, offset_ms_text
from .shaders import MORE_GROUP, SUGGESTED_KEYS
from .source_fixes import STRENGTH_LABELS, STRENGTHS


class MenuItemsMixin:
    """OverlayController's menu items (built fresh on each call; they only read state).

    Uses: overlay.py (_player_status), overlay_tracks.py (_get_chapters, chapterAt,
    _track_list, _track_text)."""

    def _item(self, id_, text, action=None, **kw):
        d = {"id": id_, "text": text, "key": self.keymap.key_text(action) if action else "",
             "enabled": True, "checkable": False, "checked": False, "submenu": False,
             "separator": False, "detail": "", "sub": "", "heading": False}
        d.update(kw)
        return d

    @staticmethod
    def _sep():
        return {"id": "", "text": "", "key": "", "enabled": False, "checkable": False,
                "checked": False, "submenu": False, "separator": True, "detail": "", "sub": "",
                "heading": False}

    def _shader_group(self, name):
        """The group a "shaders:<id>" submenu name means (a base folder,
        "custom/<folder>" or "more"), or None."""
        if self.shaders is None or not name.startswith("shaders:"):
            return None
        return self.shaders.menu_group(name.split(":", 1)[1])

    def _shader_key_action(self, path):
        """The keymap action whose key a shader row shows: its own "Shader:
        <name>" hotkey if bound, else its 1-9 key, else None."""
        sh = self.shaders
        ref = sh.ref_of(path)
        if ref is not None and self.keymap.key_text(keymap_mod.SHADER_PREFIX + ref):
            return keymap_mod.SHADER_PREFIX + ref
        n = sh.number_of(path)
        return f"shader_{n}" if n else None

    def _shader_items(self, name):
        """Shaders: the cycle/default keys, Custom (top level inline, each
        subfolder a row that opens it), Suggested #1-9 (title, the `why` as a
        dim second line, keys 1-9) and "More suggested" for #10 on, then All
        as one row per folder; or one group's shaders ("shaders:<id>", each
        with its why). Check = active; "(restart)" = the player said this one
        needs a restart (choosing it again restarts)."""
        sh = self.shaders
        act = sh.active_path()

        def shader(path, text, sub=""):
            return self._item("shader:" + path, text, self._shader_key_action(path), checkable=True,
                              checked=path == act, detail="(restart)" if sh.needsRestart(path) else "",
                              sub=sub)

        def group_row(gid, label, items):
            on = any(e["path"] == act for e in items)
            return self._item("shaders:" + gid, label, submenu=True, checkable=True, checked=on,
                              detail=str(len(items)))
        if name != "shaders":
            g = self._shader_group(name) or {"label": "", "items": []}
            out = [self._item("shaders_back", "‹  " + g["label"], detail="back")]
            for e in g["items"]:
                out.append(shader(e["path"], e["title"], sh.why_of(e["path"])))
            return out
        default = sh.chosen_for(sh._current_file())
        out = [self._item("shader_next", "Next shader", "shader_next"),
               self._item("shader_prev", "Previous shader", "shader_prev"),
               self._item("shader_default", "Default shader", "shader_default",
                          detail=sh.title_of(default)),
               self._sep()]
        if sh.custom:
            out.append(self._item("", "Custom", enabled=False, heading=True))
            for e in sh.custom:
                if not e.get("folder"):
                    out.append(shader(e["path"], e["title"], e.get("why") or ""))
            for g in sh.custom_folders():
                out.append(group_row(g["id"], g["label"], g["items"]))
            out.append(self._sep())
        out.append(self._item("", "Suggested", enabled=False, heading=True))
        for e in sh.suggested[:SUGGESTED_KEYS]:
            out.append(shader(e["path"], e["title"], e["why"]))
        more = sh.more_suggested()
        if more:
            out.append(group_row(MORE_GROUP, "More suggested", more))
        out += [self._sep(),
                self._item("shader:", "My config (config.toml)", self._shader_key_action(""),
                           checkable=True, checked=act == "",
                           detail="(restart)" if sh.needsRestart("") else ""),
                self._item("", "All", enabled=False, heading=True)]
        for g in sh.groups:
            out.append(group_row(g["id"], g["label"], g["items"]))
        return out

    def _menu_main(self):
        s = self.session
        pl = self.backend.playlist
        paused = s.paused or s.eof
        off = self._player_status.audio_offset
        items = [
            # At the end of the file Play plays it again (play_pause).
            self._item("pause", "Play from the start" if s.eof else "Play" if paused else "Pause", "pause"),
            self._sep(),
            self._item("audio", "Audio track", submenu=True, detail=self._track_text("audio")),
            self._item("subs", "Subtitles", submenu=True, detail=self._track_text("sub")),
            self._item("timing", "Audio timing", submenu=True, detail=offset_ms_text(off)),
        ]
        if self._get_chapters():
            items.append(self._item("chapters", "Chapters", submenu=True,
                                    detail=self.chapterAt(s.position)))
        if self.shaders is not None:
            items.append(self._item("shaders", "Shaders", submenu=True,
                                    detail=self.shaders.label_of(self.shaders.active_path())))
        if self.fixes is not None:
            items.append(self._item("source", "Source", submenu=True,
                                    detail=self._source_marks() or "off"))
        items += [
            self._item("skip_opening", "Skip opening", "skip_opening"),
            self._item("screenshot", "Save source screenshot", "screenshot"),
            self._sep(),
            self._item("playlist_next", "Next item", "playlist_next", enabled=pl.current + 1 < pl.count),
            # Previous restarts first when well into the item (prev_item); say which.
            self._item("playlist_prev", "Back to the start" if self.prev_restarts() else "Previous item",
                       "playlist_prev"),
            self._sep(),
            self._item("open_file", "Open File…", "open_file"),
            self._item("open_folder", "Open Folder…", "open_folder"),
            self._item("add_to_playlist", "Add to Playlist…", "add_to_playlist"),
            self._sep(),
            self._item("details", "Details", "details", checkable=True, checked=self._details),
            self._item("tune_mode", "Tune mode", "tune_mode", checkable=True, checked=self._tune),
            self._item("show_library", "Show library", "show_library"),
            self._item("quit", "Quit", "quit"),
        ]
        return items

    @staticmethod
    def _track_label(t, n):
        bits = [b for b in (str(t.get("lang") or ""), str(t.get("title") or "")) if b]
        return f"{n + 1}. " + (" · ".join(bits) or f"Track {n + 1}")

    def _menu_subitems(self):
        name = self._menu_sub
        if self.shaders is not None and (name == "shaders" or name.startswith("shaders:")):
            return self._shader_items(name)
        if name == "audio":
            return self._audio_items()
        if name == "subs":
            return self._subs_items()
        if name == "timing":
            return self._timing_items()
        if name == "chapters":
            return self._chapter_items()
        if name == "source" and self.fixes is not None:
            return self._source_items()
        return []

    def _source_items(self):
        """Source: deband and deflicker, each on/off and a strength (picking
        one turns it on; Custom is Settings → Source's numbers), remembered
        for this folder; "Use default for this folder" forgets that. The
        checks show what plays (status `source`)."""
        st = self.fixes.state()
        out = []
        for kind, label in (("deband", "Deband"), ("deflicker", "Deflicker")):
            detail = "failed: " + st["error"] if kind == "deband" and st["error"] else ""
            out.append(self._item(f"source:{kind}", label, checkable=True, checked=st[kind],
                                  detail=detail))
            for s in STRENGTHS:
                out.append(self._item(f"source:{kind}_strength:{s}", "    " + STRENGTH_LABELS[s],
                                      checkable=True, checked=st[kind] and st[kind + "_strength"] == s,
                                      detail="Settings" if s == "custom" else ""))
            out.append(self._sep())
        out.append(self._item("source:default", "Use default for this folder", enabled=st["own"],
                              detail="" if st["own"] else "in use"))
        return out

    def _audio_items(self):
        out = [self._item("audio_track_next", "Next audio track", "audio_track_next"), self._sep()]
        lst = self._track_list("audio")
        if not lst:
            out.append(self._item("", "Reading tracks…" if self._tracks_inflight else "No audio tracks",
                                  enabled=False))
        for n, t in enumerate(lst):
            out.append(self._item(f"audio:{t['index']}", self._track_label(t, n),
                                  checkable=True, checked=t["index"] == self._audio_idx))
        return out

    def _subs_items(self):
        out = [self._item("sub_track_next", "Next subtitle track", "sub_track_next"), self._sep(),
               self._item("sub:off", "Off", checkable=True, checked=self._sub_idx is None)]
        for n, t in enumerate(self._track_list("sub")):
            bitmap = bool(t.get("bitmap"))
            out.append(self._item(f"sub:{t['index']}", self._track_label(t, n),
                                  checkable=True, checked=t["index"] == self._sub_idx,
                                  enabled=not bitmap, detail="bitmap, not supported" if bitmap else ""))
        return out

    def _timing_items(self):
        off = self._player_status.audio_offset
        base = self._player_status.audio_offset_base
        st = self._steps()
        small, big = round(st["offset"], 6), round(st["offset_big"], 6)
        out = [self._item("", "Current: " + offset_ms_text(off), enabled=False)]
        if base is not None:
            # The precedence, spelled out: the device's own offset (Settings →
            # Audio), plus this folder's correction (what the keys change).
            dev = _short_device(self._player_status.audio_device or "this device")
            out.append(self._item("", f"{dev}: {offset_ms_text(base)} + folder "
                                  + offset_ms_text(float(off or 0.0) - float(base)), enabled=False))
        return out + [
            self._sep(),
            self._item("audio_offset_down", offset_ms_text(-small), "audio_offset_down"),
            self._item("audio_offset_up", offset_ms_text(small), "audio_offset_up"),
            self._item("audio_offset_down_big", offset_ms_text(-big), "audio_offset_down_big"),
            self._item("audio_offset_up_big", offset_ms_text(big), "audio_offset_up_big"),
            self._item("audio_offset_reset", "Reset to the device's offset", "audio_offset_reset",
                       detail=offset_ms_text(base) if base is not None else ""),
            self._item("audio_offset_save_device", "Save as offset for "
                       + _short_device(self._player_status.audio_device or "this device"),
                       enabled=self.audio_devices is not None and bool(self._player_status.audio_device)
                       and self._player_status.has_audio_offset,
                       detail="Reset this folder's correction to 0"),
        ]

    def _chapter_items(self):
        ch = self._get_chapters()
        pos = self.session.position
        cur = max([n for n, c in enumerate(ch) if c["start"] <= pos + 1e-6] or [-1])
        out = [self._item("chapter_prev", "Previous chapter", "chapter_prev"),
               self._item("chapter_next", "Next chapter", "chapter_next"), self._sep()]
        for n, c in enumerate(ch):
            out.append(self._item(f"chapter:{n}", c["title"] or f"Chapter {n + 1}", checkable=True,
                                  checked=n == cur, detail=clock(c["start"])))
        return out


DEVICE_CHARS = 32


def _short_device(name, limit=DEVICE_CHARS):
    """A device name cut in the middle to `limit` characters: ALSA/PipeWire
    names run long, and the menu column sizes itself to its widest text."""
    name = str(name)
    if len(name) <= limit:
        return name
    head = (limit - 1) // 2
    return name[:head] + "…" + name[len(name) - (limit - 1 - head):]
