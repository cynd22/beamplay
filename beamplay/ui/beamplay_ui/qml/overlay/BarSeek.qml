// The bar's seek strip: a 1 px line, the played part 1.5 px in primary at
// 55 %, a 2 px playhead, 1 px chapter marks. No knob. The hit area is an
// invisible strip (BarStyle.seekHit) centred on the line; click and drag seek.
// hoverValue is the time under the pointer (-1 when not hovered), for the
// chapter title. Never takes focus (no focus items here).
//
// Coalescing (README "Overhead"): liveValue arrives with every status
// (~10 Hz); the shown value is rounded to whole pixels, so the strip only
// repaints when the picture would change.
import QtQuick

Item {
    id: sk
    property BarStyle st: BarStyle {}
    property real from: 0
    property real to: 1
    property real liveValue: 0
    property var ticks: []
    property real dragValue: 0
    readonly property bool pressed: ma.pressed
    readonly property real quantum: (to - from) / Math.max(1, width)
    readonly property real value: pressed ? dragValue
        : (quantum > 0 ? Math.round(liveValue / quantum) * quantum : liveValue)
    readonly property real position: to > from ? Math.max(0, Math.min(1, (value - from) / (to - from))) : 0
    readonly property real hoverValue: ma.containsMouse && width > 0 ? valueAt(ma.mouseX) : -1
    signal seekRequested(real value)

    function valueAt(x) {
        return from + Math.max(0, Math.min(1, x / Math.max(1, width))) * (to - from)
    }

    implicitHeight: st.seekHit
    implicitWidth: 200

    Rectangle {                       // the line
        id: base
        width: parent.width
        height: 1
        y: Math.round(parent.height / 2)
        color: sk.st.line
    }
    Rectangle {                       // played
        width: sk.position * parent.width
        height: sk.st.playedHeight
        y: base.y + 0.5 - height / 2
        color: sk.st.primary
        opacity: sk.st.playedOpacity
        antialiasing: true
    }
    Repeater {                        // chapter starts
        model: sk.to > sk.from ? sk.ticks : []
        Rectangle {
            required property var modelData
            objectName: "chapterMark"
            visible: modelData > sk.from && modelData < sk.to
            x: Math.round((modelData - sk.from) / (sk.to - sk.from) * sk.width)
            y: base.y + 0.5 - height / 2
            width: 1
            height: sk.st.chapterHeight
            color: sk.st.dim
        }
    }
    Rectangle {                       // playhead
        objectName: "playhead"
        x: Math.round(sk.position * (sk.width - width))
        y: base.y + 0.5 - height / 2
        width: 2
        height: sk.st.playheadHeight
        color: sk.st.primary
    }
    MouseArea {
        id: ma
        anchors.fill: parent
        hoverEnabled: true
        preventStealing: true
        acceptedButtons: Qt.LeftButton
        onPressed: mouse => sk.dragValue = sk.valueAt(mouse.x)
        onPositionChanged: mouse => { if (pressed) sk.dragValue = sk.valueAt(mouse.x) }
        onReleased: mouse => sk.seekRequested(sk.valueAt(mouse.x))
    }
}
