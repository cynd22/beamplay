// Tune mode knobs (in TuneContent): the 8 tune.go knobs with their values, a slider and -/+
// steppers each, plus "Save as shader…" and Reset. Save as shader opens a
// name field typed with the forwarded keys (nothing here takes focus; Enter
// saves it as a custom shader through saver.py, Esc cancels). The protocol only has relative steps
// (tune codes), so a slider release sends as many steps as it takes
// (beamOverlay.tuneTo); a knob whose start value is unknown has steppers only.
// Keys (forwarded; nothing here takes focus): Up/Down pick a knob
// (beamOverlay.tuneIndex), Left/Right step it; the tune keys Q/A W/S ... work
// as usual, T leaves.
import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

Item {
    id: pane
    property Style st: Style {}
    readonly property var ov: beamOverlay
    readonly property int current: ov.tuneIndex
    implicitHeight: col.implicitHeight
    implicitWidth: st.unit * 34

    function fmt(v, d) { return Number(v).toFixed(d) }

    ColumnLayout {
        id: col
        anchors.left: parent.left
        anchors.right: parent.right
        spacing: pane.st.gap

        Repeater {
            id: rows
            model: pane.ov.tuneRows
            delegate: Rectangle {
                id: row
                required property var modelData
                required property int index
                readonly property bool sel: index === pane.current
                Layout.fillWidth: true
                implicitHeight: Math.round(pane.st.unit * 1.9)
                radius: pane.st.radius
                color: sel ? pane.st.selected : "transparent"

                RowLayout {
                    anchors.fill: parent
                    anchors.leftMargin: pane.st.gapL
                    anchors.rightMargin: pane.st.gap
                    spacing: pane.st.gapL
                    OvText {
                        text: row.modelData.label
                        color: row.sel ? pane.st.accent : pane.st.text
                        Layout.preferredWidth: pane.st.unit * 9
                        elide: Text.ElideRight
                    }
                    OvButton {
                        st: pane.st
                        text: "−"
                        monoLabel: true
                        onClicked: { pane.ov.setTuneIndex(row.index); pane.ov.tuneStep(row.index, -1) }
                    }
                    OvSlider {
                        id: sl
                        st: pane.st
                        objectName: "tune_" + row.modelData.key
                        Layout.fillWidth: true
                        from: row.modelData.lo
                        to: row.modelData.hi
                        stepSize: row.modelData.step
                        enabled: row.modelData.known
                        opacity: enabled ? 1 : 0.35
                        liveValue: row.modelData.value
                        onPressedChanged: {
                            pane.ov.setTuneIndex(row.index)
                            if (!pressed) pane.ov.tuneTo(row.index, value)
                        }
                    }
                    OvButton {
                        st: pane.st
                        text: "+"
                        monoLabel: true
                        onClicked: { pane.ov.setTuneIndex(row.index); pane.ov.tuneStep(row.index, 1) }
                    }
                    OvText {
                        // While dragging: where the release will step to.
                        text: sl.pressed ? pane.fmt(sl.value, row.modelData.decimals) : row.modelData.text
                        color: row.modelData.confirmed ? pane.st.text : pane.st.textDim
                        mono: true
                        horizontalAlignment: Text.AlignRight
                        Layout.preferredWidth: pane.st.unit * 4.2
                    }
                }
            }
        }

        RowLayout {
            Layout.fillWidth: true
            Layout.topMargin: pane.st.gap
            spacing: pane.st.gap
            OvButton {
                st: pane.st
                objectName: "tuneSave"
                iconName: "document-save"
                text: "Save as shader…"
                visible: !pane.ov.nameEditing
                onClicked: pane.ov.tuneSaveAs()
            }
            OvButton {
                st: pane.st
                objectName: "tuneReset"
                iconName: "edit-undo"
                text: "Reset"
                onClicked: pane.ov.tuneReset()
            }
            Item { Layout.fillWidth: true }
            OvText {
                // The player's own answer (e.g. "SAVED …"), else whether it's tuned.
                text: backend.session.message || (pane.ov.tuned ? "tuned · not saved" : "")
                color: pane.st.accent
                small: true
                elide: Text.ElideLeft
                Layout.maximumWidth: pane.st.unit * 16
            }
        }
        // The name field (Save as shader…): typed with forwarded keys.
        Rectangle {
            objectName: "tuneNameRow"
            visible: pane.ov.nameEditing
            Layout.fillWidth: true
            implicitHeight: nameRow.implicitHeight + pane.st.gap * 2
            radius: pane.st.radius
            color: pane.st.selected
            RowLayout {
                id: nameRow
                anchors.fill: parent
                anchors.margins: pane.st.gap
                spacing: pane.st.gap
                OvText { text: "Name:"; color: pane.st.textDim }
                OvText {
                    objectName: "tuneNameText"
                    text: pane.ov.nameText + "▏"      // a steady caret: nothing blinks
                    color: pane.st.text
                    elide: Text.ElideLeft
                    Layout.fillWidth: true
                }
                OvButton {
                    st: pane.st
                    text: "Save"
                    iconName: "document-save"
                    onClicked: pane.ov.nameSave()
                }
                OvButton {
                    st: pane.st
                    text: "Cancel"
                    onClicked: pane.ov.nameCancel()
                }
            }
        }
        OvText {
            visible: pane.ov.nameEditing
            Layout.fillWidth: true
            text: "type a name  ·  Enter saves as a custom shader  ·  Esc cancels"
            color: pane.st.textFaint
            small: true
        }
        OvText {
            visible: pane.ov.tuneNote !== ""
            Layout.fillWidth: true
            text: pane.ov.tuneNote
            color: pane.st.textFaint
            small: true
            wrapMode: Text.Wrap
        }
    }
}
