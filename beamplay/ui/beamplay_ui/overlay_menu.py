"""The right-click context menu: where it goes (menu_layout; its
layer-shell margins are set in overlay_surfaces.py), opening and closing it, its submenus (Shaders drills into folder
groups as "shaders:<group>"), keyboard and pointer navigation, and what an
item does. The item lists are overlay_menu_items.py."""

from PySide6.QtCore import Slot

from . import keymap as keymap_mod

# The menu's submenus. "shaders" drills into its groups as "shaders:<group>"
# in the same submenu column (one level of nesting only): a presets folder,
# "custom/<subfolder>" or "more" (suggested #10 on); shaders.menu_group.
SUBMENUS = ("audio", "subs", "timing", "chapters", "shaders", "source")
# Menu items that keep the menu open (you nudge the offset several times).
_MENU_STAYS = {"audio_offset_down", "audio_offset_up", "audio_offset_down_big",
               "audio_offset_up_big", "audio_offset_reset"}


def menu_layout(px, py, main, sub, sub_y, screen):
    """Place the context menu at pointer (px, py) on a screen (w, h).

    main/sub: (w, h) of the main column and the open submenu ((0, 0) if none);
    sub_y: the submenu's row offset in the main column. The submenu opens to
    the right, or to the left when it doesn't fit. Everything is clamped onto
    the screen. Returns the surface rect (left, top, width, height) on the
    output and the two columns' positions inside it."""
    sw, sh = screen
    mw, mh = main
    bw, bh = sub
    has_sub = bw > 0 and bh > 0
    # Leave room for both columns, even with unrestricted media titles.
    mw = min(mw, sw // 2 if has_sub else sw)
    bw = min(bw, sw - mw)
    mh, bh = min(mh, sh), min(bh, sh)
    left = max(0, min(int(px), sw - mw))
    top = max(0, min(int(py), sh - mh))
    right = (left + mw + bw <= sw) or not has_sub
    if has_sub:
        stop = max(0, min(top + int(sub_y), sh - bh))
        if not right:
            left = max(left, bw)  # move the pair if neither side had enough room
        sl = left + mw if right else left - bw
        x0, y0 = min(left, sl), min(top, stop)
        x1, y1 = max(left + mw, sl + bw), max(top + mh, stop + bh)
    else:
        stop, sl = top, left
        x0, y0, x1, y1 = left, top, left + mw, top + mh
    return {"left": x0, "top": y0, "width": max(1, x1 - x0), "height": max(1, y1 - y0),
            "mainX": left - x0, "mainY": top - y0,
            "subX": (sl - x0) if has_sub else 0, "subY": (stop - y0) if has_sub else 0,
            "subRight": bool(right), "maxHeight": sh, "maxWidth": sw}


class MenuMixin:
    """OverlayController's context menu: state lives on the controller
    (_menu, _menu_sub, _menu_at, _menu_sizes, _menu_geom, _menu_idx,
    _menu_sub_idx, _menu_in_sub, _menu_snapshot).

    Uses: overlay.py (the signals), overlay_menu_items.py (_menu_main,
    _menu_subitems, _shader_group), overlay_surfaces.py (_screen_size,
    _apply_margins), overlay_bar.py (poke, _set_cursor), overlay_input.py
    (run: an item's action), overlay_tracks.py (_get_chapters, _probe_tracks,
    _set_track)."""

    @staticmethod
    def _selectable(items, i):
        return 0 <= i < len(items) and not items[i]["separator"] and items[i]["enabled"]

    def _menu_step(self, items, cur, d):
        n = len(items)
        i = cur
        for _ in range(n):
            i = (i + d + n) % n
            if self._selectable(items, i):
                return i
        return cur

    def _menu_nav(self, m, k, repeat):
        if k == "esc":
            self.closeMenu()              # Esc with the menu open does only that
            return True
        if m:
            return False
        main = self._menu_main()
        if k in ("up", "down"):
            self._menu_nav_vertical(main, -1 if k == "up" else 1)
        elif k == "right":
            if not self._menu_in_sub:
                self._enter_submenu(main)
            else:
                sub = self._menu_subitems()
                if self._selectable(sub, self._menu_sub_idx) and sub[self._menu_sub_idx]["submenu"]:
                    self._enter_shader_group(sub[self._menu_sub_idx]["id"])
        elif k == "left":
            if self._menu_in_sub and self._menu_sub.startswith("shaders:"):
                self._shader_group_back()
            elif self._menu_in_sub or self._menu_sub:
                self._menu_in_sub = False
                self.openSubmenu("")
        elif k == "enter":
            if repeat:
                return True
            self._menu_nav_enter(main)
        else:
            return False
        self.navChanged.emit()
        return True

    def _menu_nav_vertical(self, main, d):
        """Up (d -1) / Down (d 1): the next selectable row of the current
        column; moving off a submenu's row in the main column closes it."""
        if self._menu_in_sub:
            self._menu_sub_idx = self._menu_step(self._menu_subitems(), self._menu_sub_idx, d)
        else:
            self._menu_idx = self._menu_step(main, self._menu_idx, d)
            if self._menu_sub and main[self._menu_idx]["id"] != self._sub_root():
                self.openSubmenu("")

    def _menu_nav_enter(self, main):
        """Enter: a submenu (or Shaders folder) row opens it, any other row runs."""
        if self._menu_in_sub:
            sub = self._menu_subitems()
            if self._selectable(sub, self._menu_sub_idx):
                if sub[self._menu_sub_idx]["submenu"]:
                    self._enter_shader_group(sub[self._menu_sub_idx]["id"])
                else:
                    self.menuActivate(sub[self._menu_sub_idx]["id"])
        elif self._selectable(main, self._menu_idx):
            if main[self._menu_idx]["submenu"]:
                self._enter_submenu(main)
            else:
                self.menuActivate(main[self._menu_idx]["id"])

    def _sub_root(self):
        """The main-menu row an open submenu belongs to ("shaders:look" -> "shaders")."""
        return self._menu_sub.split(":", 1)[0]

    def _enter_shader_group(self, gid):
        """A folder row in Shaders: the column shows that folder (Left: back)."""
        self.openSubmenu(gid)
        if self._menu_sub == gid:
            self._menu_in_sub = True
            self._menu_sub_idx = self._menu_step(self._menu_subitems(), 0, 1)   # past "‹ back"

    def _shader_group_back(self):
        gid = self._menu_sub
        self.openSubmenu("shaders")
        self._menu_in_sub = True
        ids = [i["id"] for i in self._menu_subitems()]
        self._menu_sub_idx = ids.index(gid) if gid in ids else self._menu_step(self._menu_subitems(), -1, 1)

    def _enter_submenu(self, main):
        if not self._selectable(main, self._menu_idx) or not main[self._menu_idx]["submenu"]:
            return
        self.openSubmenu(main[self._menu_idx]["id"])
        if self._menu_sub:
            self._menu_in_sub = True
            self._menu_sub_idx = self._menu_step(self._menu_subitems(), -1, 1)

    @Slot(bool, int)
    def menuHover(self, in_sub, i):
        """The pointer is on a menu row: it becomes current; a submenu row
        opens its submenu (without entering it)."""
        if in_sub:
            if self._selectable(self._menu_subitems(), i):
                self._menu_in_sub, self._menu_sub_idx = True, i
        else:
            main = self._menu_main()
            if not 0 <= i < len(main) or main[i]["separator"]:
                return
            self._menu_in_sub, self._menu_idx = False, i
            self.openSubmenu(main[i]["id"] if main[i]["submenu"] else "")
        self.navChanged.emit()

    @Slot(bool, int)
    def menuClick(self, in_sub, i):
        """A click on a menu row."""
        items = self._menu_subitems() if in_sub else self._menu_main()
        if not self._selectable(items, i):
            return
        if in_sub:
            self._menu_in_sub, self._menu_sub_idx = True, i
        else:
            self._menu_in_sub, self._menu_idx = False, i
        self.navChanged.emit()
        if not in_sub and items[i]["submenu"]:
            self.openSubmenu(items[i]["id"])
        elif in_sub and items[i]["submenu"]:
            self._enter_shader_group(items[i]["id"])
            self.navChanged.emit()
        else:
            self.menuActivate(items[i]["id"])

    @Slot(float, float)
    def openMenu(self, x, y):
        """Open the menu with its top-left corner at (x, y) on the player's output."""
        if not self.session.connected or self._leaving:
            return
        self._menu_at = (max(0, int(x)), max(0, int(y)))
        self._menu_sub = ""
        self._menu_sizes = (self._menu_sizes[0], (0, 0), 0)
        self._click_timer.stop()
        was = self._menu
        self._menu = True
        self._relayout()
        self._menu_snapshot = None
        self._menu_items_maybe_changed()
        self.poke()
        self._hide_timer.stop()
        self._set_cursor(True)          # the pointer must show over the picture too
        self._menu_in_sub = False
        self._menu_sub_idx = -1
        self._menu_idx = self._menu_step(self._menu_main(), -1, 1)
        self.navChanged.emit()
        if not was:
            self.changed.emit()
        self.menuChanged.emit()
        self.menu.show()

    def open_menu_at_pointer(self):
        if self._pointer is not None:
            self.openMenu(*self._pointer)
        else:
            sw, sh = self._screen_size()
            self.openMenu(sw / 2 - 120, sh / 3)

    @Slot()
    def closeMenu(self):
        if not self._menu:
            return
        self._menu = False
        self._menu_in_sub = False
        self._menu_sub = ""
        self._menu_sizes = (self._menu_sizes[0], (0, 0), 0)
        self.changed.emit()
        self.menuChanged.emit()
        self.menu.hide()
        if self.session.connected and not self._leaving:
            self._hide_timer.start()

    @Slot(str)
    def openSubmenu(self, name):
        name = name if (name in SUBMENUS or self._shader_group(name) is not None) else ""
        if name == "shaders" and self.shaders is None:
            name = ""
        if name == "chapters" and not self._get_chapters():
            name = ""
        if name == "source" and self.fixes is None:
            name = ""
        if name in ("audio", "subs") and not self._tracks.get("audio_tracks") \
                and not self._tracks.get("subtitle_tracks"):
            self._probe_tracks()
        if name != self._menu_sub:
            self._menu_sub = name
            self._menu_sub_idx = -1
            if not name:
                self._menu_in_sub = False
                self._menu_sizes = (self._menu_sizes[0], (0, 0), 0)
            self._relayout()
            self._menu_snapshot = None
            self._menu_items_maybe_changed()
            self.menuChanged.emit()
            self.navChanged.emit()

    @Slot(float, float, float, float, float)
    def menuResized(self, main_w, main_h, sub_w, sub_h, sub_y):
        """QML reports the columns' sizes; the surface is placed from them."""
        sizes = ((int(round(main_w)), int(round(main_h))),
                 (int(round(sub_w)), int(round(sub_h))) if self._menu_sub else (0, 0),
                 int(round(sub_y)))
        if sizes != self._menu_sizes:
            self._menu_sizes = sizes
            if self._relayout():
                self.menuChanged.emit()

    def _relayout(self):
        main, sub, sub_y = self._menu_sizes
        g = menu_layout(self._menu_at[0], self._menu_at[1], main, sub, sub_y, self._screen_size())
        if g == self._menu_geom:
            return False
        self._menu_geom = g
        self._apply_margins()
        return True

    def _menu_items_maybe_changed(self):
        if not self._menu:
            self._menu_snapshot = None
            return
        snap = (self._menu_main(), self._menu_subitems())
        if snap != self._menu_snapshot:
            self._menu_snapshot = snap
            self.menuItemsChanged.emit()

    def _source_action(self, what):
        """A Source menu row: "deband", "deflicker" (toggle what plays),
        "<kind>_strength:<s>", "default"."""
        src = self.fixes
        if src is None:
            return
        if what == "default":
            src.useDefault()
        elif what in ("deband", "deflicker"):
            on = not src.state()[what]
            (src.setDeband if what == "deband" else src.setDeflicker)(on)
        elif what.startswith("deband_strength:"):
            src.setDebandStrength(what.split(":", 1)[1])
        elif what.startswith("deflicker_strength:"):
            src.setDeflickerStrength(what.split(":", 1)[1])

    @Slot(str)
    def menuActivate(self, item_id):
        """A menu item was clicked / Entered."""
        if not item_id or not self._menu:
            return
        if item_id in SUBMENUS:
            self.openSubmenu(item_id)
            return
        if item_id == "shaders_back":
            self._shader_group_back()
            self.navChanged.emit()
            return
        if item_id.startswith("shaders:"):
            self._enter_shader_group(item_id)
            self.navChanged.emit()
            return
        if item_id.startswith("shader:"):
            # Stays open so the check mark / "(restart)" shows; a restart closes it.
            path = item_id.split(":", 1)[1]
            if self.shaders is not None:
                if self.shaders.needsRestart(path):
                    self.closeMenu()
                self.shaders.choose(path)
            self._menu_items_maybe_changed()
            return
        if item_id.startswith("source:"):
            # Stays open so the checks show the new state.
            self._source_action(item_id.split(":", 1)[1])
            self._menu_items_maybe_changed()
            return
        stays = item_id in _MENU_STAYS
        if not stays:
            self.closeMenu()
        if item_id == "audio_offset_save_device":
            if self.audio_devices is not None:
                self.audio_devices.saveCurrent()
        elif item_id.startswith("audio:"):
            self._set_track("audio", int(item_id.split(":", 1)[1]))
        elif item_id == "sub:off":
            self._set_track("sub", None)
        elif item_id.startswith("sub:"):
            value = item_id.split(":", 1)[1]
            self._set_track("sub", "sidecar" if value == "sidecar" else int(value))
        elif item_id.startswith("chapter:"):
            ch = self._get_chapters()
            n = int(item_id.split(":", 1)[1])
            if 0 <= n < len(ch):
                self.session.seekTo(ch[n]["start"])
                self.poke()
        elif item_id in keymap_mod.ACTIONS:
            self.run(item_id)
        if stays:
            self._menu_items_maybe_changed()
