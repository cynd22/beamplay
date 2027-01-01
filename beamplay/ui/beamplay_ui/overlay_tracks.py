"""Audio / subtitle tracks and chapters: the track lists (probe cache, or
`inspect` in a thread), what status says is playing, A / S cycling, the menu's
track picks, and chapter steps (the player's `chapter`, or a local seek)."""

import os
import threading
import time

from PySide6.QtCore import Slot

TRACK_PENDING_S = 3.0        # a track switch may take this long to show in status


class TracksMixin:
    """OverlayController's tracks and chapters: state lives on the controller
    (_tracks, _audio_idx, _sub_idx, _track_pending, _tracks_inflight).

    Uses: overlay.py (_player_status, the signals), overlay_bar.py (_set_toast)."""

    def _get_chapters(self):
        # hello / loaded carry them (PlayerSession.chapters); status may not.
        sc = getattr(self.session, "chapters", None)
        raw = sc if isinstance(sc, list) and sc else (self._player_status.chapters or [])
        out = []
        for c in raw if isinstance(raw, list) else []:
            try:
                out.append({"start": float(c.get("start")), "title": str(c.get("title") or "")})
            except (AttributeError, TypeError, ValueError):
                continue
        return sorted(out, key=lambda c: c["start"])

    @Slot(float, result=str)
    def chapterAt(self, t):
        """Title of the chapter containing t ("Chapter n" if untitled, "" if none)."""
        ch = self._get_chapters()
        cur = None
        for n, c in enumerate(ch):
            if c["start"] <= t + 1e-6:
                cur = (n, c)
        if cur is None:
            return ""
        n, c = cur
        return c["title"] or f"Chapter {n + 1}"

    def _track_list(self, kind):
        lst = self._tracks.get("audio_tracks" if kind == "audio" else "subtitle_tracks") or []
        out = [t for t in lst if isinstance(t, dict) and isinstance(t.get("index"), int)]
        if kind == "sub":
            path = self.session.status.sidecar_subtitle_or(self._tracks.get("sidecar_subtitle"))
            if path:
                out.append({"index": "sidecar", "title": "Sidecar · " + os.path.basename(path), "bitmap": False})
        return out

    def _track_text(self, kind):
        """e.g. "eng · Stylized Subtitles 5/8" (position in the file's list)."""
        idx = self._audio_idx if kind == "audio" else self._sub_idx
        lst = self._track_list(kind)
        if kind == "sub" and idx is None:
            return "off" if lst else "—"
        if idx is None or not lst:
            return "—"
        pos = next((n for n, t in enumerate(lst) if t.get("index") == idx), None)
        if pos is None and idx == "sidecar":
            return "Sidecar"
        t = lst[pos] if pos is not None else {}
        bits = [b for b in (str(t.get("lang") or ""), str(t.get("title") or "")) if b]
        label = " · ".join(bits) or f"#{idx + 1}"
        return f"{label} {(pos if pos is not None else idx) + 1}/{len(lst)}"

    def _track_slot(self, kind):
        """The bar's track slot split: {"lang": "jpn", "name": "Stereo", "index": "1/2"}.
        The name is the track title, else its codec; "off" / "—" with no track."""
        idx = self._audio_idx if kind == "audio" else self._sub_idx
        lst = self._track_list(kind)
        if kind == "sub" and idx is None:
            return {"lang": "", "name": "off" if lst else "—", "index": f"–/{len(lst)}" if lst else ""}
        if idx is None or not lst:
            return {"lang": "", "name": "—", "index": ""}
        pos = next((n for n, t in enumerate(lst) if t.get("index") == idx), None)
        if pos is None and idx == "sidecar":
            return {"lang": "", "name": "Sidecar", "index": ""}
        t = lst[pos] if pos is not None else {}
        name = str(t.get("title") or "") or str(t.get("codec") or "") or f"#{idx + 1}"
        return {"lang": str(t.get("lang") or ""), "name": name,
                "index": f"{(pos if pos is not None else idx) + 1}/{len(lst)}"}

    def _refresh_tracks_from_status(self):
        """status audio_track / sub_track are authoritative (null sub = off)."""
        st = self.session.status
        changed = False
        now = time.monotonic()
        for kind, present, v, attr in (("audio", st.has_audio_track, st.audio_track, "_audio_idx"),
                                       ("sub", st.has_sub_track, st.sub_track, "_sub_idx")):
            if not present:
                continue
            if not (kind == "sub" and v == "sidecar"):
                v = int(v) if isinstance(v, (int, float)) and not isinstance(v, bool) and v >= 0 else None
            pend = self._track_pending.get(kind)
            if pend is not None:
                if v == pend[0] or now >= pend[1]:
                    self._track_pending.pop(kind, None)
                else:
                    continue            # switch requested, not landed yet
            if v != getattr(self, attr):
                setattr(self, attr, v)
                changed = True
        if changed:
            self.tracksChanged.emit()

    def _load_tracks(self):
        """Track lists from the probe cache (`inspect --json`) for the current file."""
        row = self.backend.db.file(self.session.path)
        self._tracks = (row.tracks if row and isinstance(row.tracks, dict) else {}) or {}
        chosen = self._tracks.get("chosen") or {}
        self._audio_idx = chosen.get("audio_track")
        self._sub_idx = chosen.get("subtitle_track")
        if self._audio_idx is None and self._tracks.get("audio_tracks"):
            self._audio_idx = 0
        self._refresh_tracks_from_status()
        self.tracksChanged.emit()

    def _probe_tracks(self):
        """No cached track list: inspect this one file in a thread (A/S pressed)."""
        path = self.session.path
        if not path or path in self._tracks_inflight:
            return
        self._tracks_inflight.add(path)
        from . import probe as probe_mod
        binary = self.backend.binary

        def job():
            res = probe_mod.run_inspect(binary, path, timeout=20)
            self._tracksProbed.emit(path, res)
        threading.Thread(target=job, daemon=True, name="tracks").start()

    def _on_tracks_probed(self, path, res):
        self._tracks_inflight.discard(path)
        if res is None or not res.ok:
            return
        row = self.backend.db.file(path)
        if row is not None and res.cacheable:
            self.backend.db.set_probe(path, row.size, row.mtime, res.duration, res.tracks, None)
        if path == self.session.path:
            self._tracks = res.tracks or {}
            self._refresh_tracks_from_status()
            self.tracksChanged.emit()
            self._set_toast("Tracks read: press again to switch")

    def _track_reply(self, kind, idx):
        def done(ok, err, _msg):
            if ok:
                # ok = the request is valid; the switch lands in a later status.
                # Show it now and let status confirm (or correct) it.
                self._track_pending[kind] = (idx, time.monotonic() + TRACK_PENDING_S)
                if kind == "audio":
                    self._audio_idx = idx
                else:
                    self._sub_idx = idx
                self.tracksChanged.emit()
                label = self._track_text(kind)
                # The a / s slot shows the switch (highlighted): no title event.
                self._set_toast(("Audio " if kind == "audio" else "Subtitles ") + label, event=False)
            elif err == "unsupported":
                self._set_toast(("Audio" if kind == "audio" else "Subtitle")
                                + " track switching isn't supported by this player yet")
            else:
                self._set_toast(f"{'Audio' if kind == 'audio' else 'Subtitles'}: {err}")
        return done

    def _need_tracks(self, kind):
        # Status may advertise a sidecar before inspect has read the embedded
        # tracks. A present list (even empty) means this kind was probed.
        key = "audio_tracks" if kind == "audio" else "subtitle_tracks"
        if key not in self._tracks:
            self._set_toast("Reading the track list…")
            self._probe_tracks()
            return True
        return False

    def cycle_audio(self):
        if self._need_tracks("audio"):
            return
        lst = [t["index"] for t in self._track_list("audio")]
        if len(lst) < 2:
            self._set_toast("No other audio track" if lst else "No audio tracks")
            return
        cur = lst.index(self._audio_idx) if self._audio_idx in lst else -1
        nxt = lst[(cur + 1) % len(lst)]
        self.session.client.audio_track(callback=self._track_reply("audio", nxt), index=nxt)

    def cycle_sub(self):
        """Text tracks in file order, then off. Bitmap tracks (PGS, VobSub) are
        skipped: the player can't render them."""
        if self._need_tracks("sub"):
            return
        lst = [t["index"] for t in self._track_list("sub") if not t.get("bitmap")]
        if not lst:
            self._set_toast("No text subtitle tracks" if self._track_list("sub") else "No subtitle tracks")
            return
        order = lst + [None]
        cur = order.index(self._sub_idx) if self._sub_idx in order else len(order) - 1
        nxt = order[(cur + 1) % len(order)]
        self.session.client.sub_track(callback=self._track_reply("sub", nxt), index=nxt)

    @Slot(int)
    def chapter(self, direction):
        """PageUp/PageDown, chapter buttons: the player's `chapter` command; the
        local seek below only if it replies ok=false because it doesn't know the
        command (an old player). Its own refusals ("no next chapter", during
        the A/B test) stand."""
        direction = -1 if direction < 0 else 1

        def done(ok, err, _msg):
            if ok:
                return
            e = (err or "").lower()
            if e == "unsupported" or e.startswith("unknown"):
                self._local_chapter(direction)
        self.session.client.chapter(callback=done, by=direction)

    def _local_chapter(self, direction):
        ch = self._get_chapters()
        if not ch:
            return
        pos = self.session.position
        if direction < 0:
            # Back to the previous chapter unless well into this one (2 s grace).
            prev = [c for c in ch if c["start"] < pos - 2.0]
            target = prev[-1]["start"] if prev else 0.0
        else:
            nxt = [c for c in ch if c["start"] > pos + 0.5]
            if not nxt:
                return
            target = nxt[0]["start"]
        self.session.seekTo(target)

    def _set_track(self, kind, idx):
        if kind == "audio":
            if idx == self._audio_idx:
                return
            self.session.client.audio_track(callback=self._track_reply("audio", idx), index=idx)
            return
        if idx is not None and any(t["index"] == idx and t.get("bitmap") for t in self._track_list("sub")):
            return
        if idx == self._sub_idx:
            return
        self.session.client.sub_track(callback=self._track_reply("sub", idx), index=idx)
