// Free text in a fixed-width, clipped box. Text that fits sits still
// (left- or right-aligned). Text that overflows scrolls, calmly, only while
// `active` (the bar shown and fully faded in): a pause at the start, one
// logical px per step at BarStyle.marqueeSpeed px/s to the end, a pause, and
// back the same way. Never shrinks the font, never changes its own size.
//
// KWin may stall on overlay updates: a plain Timer moves the text by
// whole logical pixels, so the bar repaints only when the text actually moves
// (~marqueeSpeed times a second) and never drives a per-frame animation; the
// only change is the text item's x inside this clipped box. Stopped (text
// back at the start) whenever `active` goes false.
import QtQuick

Item {
    id: mq
    property BarStyle st: BarStyle {}
    property string text: ""
    property color color: st.primary
    property int size: st.sizeTracks
    property bool alignRight: false
    property bool active: false
    property int speed: st.marqueeSpeed          // logical px per second
    property int pauseMs: st.marqueePauseMs      // at each end
    readonly property real overflow: Math.max(0, Math.ceil(label.implicitWidth) - width)
    readonly property bool overflowing: overflow > 0
    readonly property bool scrolling: ticker.running
    readonly property real offset: label.x
    property int phase: 0          // 0 pause at start, 1 forward, 2 pause at end, 3 back
    property real pos: 0           // how far scrolled, 0..overflow

    implicitHeight: label.implicitHeight
    implicitWidth: label.implicitWidth
    clip: true

    function reset() {
        phase = 0
        pos = 0
        if (ticker.running) ticker.restart()
    }
    onTextChanged: reset()
    onWidthChanged: reset()

    BarText {
        id: label
        objectName: "marqueeText"
        st: mq.st
        size: mq.size
        text: mq.text
        color: mq.color
        y: Math.round((mq.height - height) / 2)
        x: mq.overflowing ? -mq.pos : (mq.alignRight ? mq.width - implicitWidth : 0)
    }

    Timer {
        id: ticker
        running: mq.active && mq.overflowing && mq.visible
        repeat: true
        interval: mq.phase === 0 || mq.phase === 2 ? mq.pauseMs : Math.max(10, Math.round(1000 / mq.speed))
        onRunningChanged: if (!running) { mq.phase = 0; mq.pos = 0 }
        onTriggered: {
            if (mq.phase === 0) {
                mq.phase = 1
            } else if (mq.phase === 1) {
                mq.pos = Math.min(mq.overflow, mq.pos + 1)
                if (mq.pos >= mq.overflow) mq.phase = 2
            } else if (mq.phase === 2) {
                mq.phase = 3
            } else {
                mq.pos = Math.max(0, mq.pos - 1)
                if (mq.pos <= 0) mq.phase = 0
            }
        }
    }
}
