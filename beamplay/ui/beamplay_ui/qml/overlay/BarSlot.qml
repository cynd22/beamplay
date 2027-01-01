// One track-row slot: label (a / s / shd / vol) and index fixed and always
// shown, the language code fixed, only the name scrolls (BarMarquee) when it
// doesn't fit. Label and index dim,
// language primary, name secondary; while `highlighted` (BarStyle.highlightMs
// after `key` changes, restarted by a new change) all of it is primary. The
// width comes from the row; nothing here changes it, so nothing shifts.
import QtQuick
import QtQuick.Layouts

Item {
    id: slot
    property BarStyle st: BarStyle {}
    property string label: ""
    property string lang: ""
    property string name: ""
    property string index: ""
    property string key: ""            // what "a change" is (track, shader, volume)
    property bool clickable: false
    property int highlightMs: st.highlightMs
    property bool highlighted: false
    property bool active: false        // the bar is shown and faded in: names may scroll
    readonly property real fixedWidth: lbl.implicitWidth + (lang !== "" ? lng.implicitWidth + st.labelGap : 0)
        + (index !== "" ? idx.implicitWidth + st.labelGap : 0) + st.labelGap
    signal clicked()

    implicitHeight: lbl.implicitHeight
    implicitWidth: fixedWidth + nm.implicitWidth

    // Armed once the first values have settled, so the bar coming up (or the
    // bindings filling in) isn't "a change".
    property bool armed: false
    Component.onCompleted: Qt.callLater(() => slot.armed = true)
    onKeyChanged: if (armed) { highlighted = true; hl.restart() }
    Timer { id: hl; interval: slot.highlightMs; onTriggered: slot.highlighted = false }

    RowLayout {
        anchors.fill: parent
        spacing: slot.st.labelGap
        BarText { id: lbl; st: slot.st; text: slot.label; color: slot.highlighted ? slot.st.primary : slot.st.dim }
        BarText { id: lng; st: slot.st; text: slot.lang; visible: text !== ""; color: slot.st.primary }
        BarMarquee {
            id: nm
            objectName: "slotName"
            st: slot.st
            text: slot.name
            active: slot.active
            color: slot.highlighted ? slot.st.primary : slot.st.secondary
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            Layout.preferredWidth: 0
            Layout.fillHeight: true
        }
        BarText {
            id: idx
            st: slot.st
            text: slot.index
            visible: text !== ""
            color: slot.highlighted ? slot.st.primary : slot.st.dim
        }
    }
    MouseArea {
        anchors.fill: parent
        enabled: slot.clickable
        acceptedButtons: Qt.LeftButton
        onClicked: slot.clicked()
    }
}
