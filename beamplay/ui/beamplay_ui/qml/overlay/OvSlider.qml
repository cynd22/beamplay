// Thin slider (seek, volume, tune) in the overlay palette. `ticks` are
// positions in [from, to] drawn as hairlines (chapters). `hoverValue` is the
// value under the pointer (-1 when not hovered), for chapter titles.
//
// Coalescing (README "Overhead"): liveValue arrives with every status (~10 Hz)
// but the shown value is rounded to whole pixels of the track, so the handle
// only moves, and the bar only repaints, when the picture would change.
import QtQuick
import QtQuick.Templates as T

T.Slider {
    id: sl
    property Style st: Style {}
    property var ticks: []
    property real liveValue: 0            // value to show while not dragging
    readonly property real quantum: (to - from) / Math.max(1, availableWidth)
    readonly property real hoverValue: hover.hovered && availableWidth > 0
        ? from + Math.max(0, Math.min(1, (hover.point.position.x - leftPadding) / availableWidth)) * (to - from)
        : -1

    focusPolicy: Qt.NoFocus
    hoverEnabled: true
    live: true
    value: pressed ? value : (quantum > 0 ? Math.round(liveValue / quantum) * quantum : liveValue)
    implicitHeight: st.unit
    implicitWidth: st.unit * 8

    HoverHandler { id: hover }

    background: Item {
        x: sl.leftPadding
        y: sl.topPadding + sl.availableHeight / 2 - height / 2
        width: sl.availableWidth
        height: sl.hovered || sl.pressed ? 6 : 4
        Rectangle {
            anchors.fill: parent
            radius: height / 2
            color: sl.st.track
        }
        Rectangle {
            width: sl.visualPosition * parent.width
            height: parent.height
            radius: height / 2
            color: sl.st.accentDim
        }
        Repeater {
            model: sl.to > sl.from ? sl.ticks : []
            Rectangle {
                required property var modelData
                x: Math.round((modelData - sl.from) / (sl.to - sl.from) * parent.width)
                y: -2
                width: 1
                height: parent.height + 4
                color: sl.st.textDim
                visible: modelData > sl.from && modelData < sl.to
            }
        }
    }
    handle: Rectangle {
        x: sl.leftPadding + sl.visualPosition * (sl.availableWidth - width)
        y: sl.topPadding + sl.availableHeight / 2 - height / 2
        width: sl.hovered || sl.pressed ? 12 : 8
        height: width
        radius: width / 2
        color: sl.st.accent
    }
}
