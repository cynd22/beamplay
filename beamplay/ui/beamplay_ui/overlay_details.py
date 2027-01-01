"""The details page (/): timing and file details while a film plays in a
window. The player writes the rows (its `details` command), so this page and
the one it draws itself in direct display always say the same.

The page is one more surface for the desktop to blend over the film, so it
asks only once a second, and nothing at all while it is closed."""

from itertools import groupby

DETAILS_MS = 1000


class DetailsMixin:
    """State lives on the controller (_details, _details_rows, _details_timer;
    overlay.py __init__). Uses: overlay_bar.py (_set_toast), overlay_surfaces.py
    (_place_details)."""

    def set_details(self, on):
        on = bool(on)
        if on == self._details or (on and (self._leaving or not self.session.connected)):
            return
        self._details = on
        if on:
            self._poll_details()
            self._details_timer.start()
        else:
            self._close_details()
        self.detailsChanged.emit()

    def _close_details(self, immediate=False):
        self._details = False
        self._details_rows = []
        self._details_timer.stop()
        self.details_panel.hide(immediate=immediate)

    def _poll_details(self):
        self.session.client.details(callback=self._details_reply)

    def _details_reply(self, ok, err, msg):
        if not self._details:
            return                        # closed while the answer was under way
        rows = msg.get("details") if ok and isinstance(msg, dict) else None
        if not rows:
            self._set_toast(f"Details: {err or 'this player has none'}")
            self.set_details(False)
            return
        sections = [{"title": title, "rows": [{"name": str(r.get("name") or ""), "value": str(r.get("value") or "")}
                                              for r in group]}
                    for title, group in groupby(rows, key=lambda r: str(r.get("section") or ""))]
        if sections != self._details_rows:
            self._details_rows = sections
            self.detailsChanged.emit()
        self._place_details()
        self.details_panel.show()         # the first answer opens it, already filled in
