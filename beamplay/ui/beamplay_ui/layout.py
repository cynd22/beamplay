"""The library window's layout model (folder browser above playback controls):

    +--------------------------------------------+
    |  folder browser (full width)               |
    +============ draggable splitter ============+
    | 16:9 video box   |  playlist               |
    +--------------------------------------------+
    |  now-playing bar                           |

  * The splitter position is the browser's share of the space above the bar,
    clamped to [MIN_FRACTION, MAX_FRACTION] and saved in the db
    (`settings.layout_split`), so it survives a restart.
  * The video box is always 16:9 (`box_size`): as tall as the bottom half
    allows, at most BOX_MAX_SHARE of the width side by side. A still of
    another shape is letterboxed or pillarboxed inside it (`fit_rect`), black
    bars, never stretched.
  * Narrower than STACK_BELOW_PX (logical px) the box sits above the playlist
    instead of beside it (`stacked`).
"""

from PySide6.QtCore import QObject, Property, Signal, Slot

SETTING = "layout_split"
DEFAULT_FRACTION = 0.55
MIN_FRACTION = 0.15
MAX_FRACTION = 0.85
BOX_MAX_SHARE = 0.55            # side by side: the box takes at most this share of the width
STACK_BELOW_PX = 900
ASPECT = 16 / 9


def clamp_fraction(f):
    try:
        f = float(f)
    except (TypeError, ValueError):
        return DEFAULT_FRACTION
    if f != f:                   # NaN
        return DEFAULT_FRACTION
    return max(MIN_FRACTION, min(MAX_FRACTION, f))


def fit_rect(box_w, box_h, img_w, img_h):
    """Where an img_w x img_h picture sits in a box_w x box_h box, aspect kept:
    (x, y, w, h) in whole pixels, centred; bars fill the rest. A picture of
    unknown size fills the box."""
    if box_w <= 0 or box_h <= 0:
        return (0, 0, 0, 0)
    if img_w <= 0 or img_h <= 0:
        return (0, 0, int(box_w), int(box_h))
    scale = min(box_w / img_w, box_h / img_h)
    w, h = round(img_w * scale), round(img_h * scale)
    return (round((box_w - w) / 2), round((box_h - h) / 2), int(w), int(h))


def box_size(avail_w, avail_h, stacked=False):
    """The 16:9 box for a bottom area of avail_w x avail_h: (w, h)."""
    if avail_w <= 0 or avail_h <= 0:
        return (0, 0)
    max_w = avail_w if stacked else avail_w * BOX_MAX_SHARE
    w = min(max_w, avail_h * ASPECT)
    return (int(w), int(round(w / ASPECT)))


def stacked(width):
    return width < STACK_BELOW_PX


class LayoutModel(QObject):
    changed = Signal()

    def __init__(self, backend, parent=None):
        super().__init__(parent)
        self.backend = backend
        self._fraction = clamp_fraction(backend.setting(SETTING) or DEFAULT_FRACTION)

    def _get_fraction(self):
        return self._fraction

    @Slot(float)
    def setSplitFraction(self, f):
        """The splitter was dragged (saved once the drag ends)."""
        f = clamp_fraction(f)
        if abs(f - self._fraction) < 1e-4:
            return
        self._fraction = f
        self.backend.setSetting(SETTING, f"{f:.4f}")
        self.changed.emit()

    splitFraction = Property(float, _get_fraction, notify=changed)
    minFraction = Property(float, lambda self: MIN_FRACTION, constant=True)
    maxFraction = Property(float, lambda self: MAX_FRACTION, constant=True)
    stackBelow = Property(int, lambda self: STACK_BELOW_PX, constant=True)

    @Slot(float, float, float, float, result="QVariantList")
    def fit(self, box_w, box_h, img_w, img_h):
        return list(fit_rect(box_w, box_h, img_w, img_h))

    @Slot(float, float, bool, result="QVariantList")
    def box(self, avail_w, avail_h, stack):
        return list(box_size(avail_w, avail_h, stack))
