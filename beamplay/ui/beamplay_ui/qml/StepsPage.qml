// Settings → Hotkeys → Steps: how far the seek, volume and audio-offset keys
// move (playback_settings.StepsController, stored in library.db's settings).
// They apply at once, also in a running player; the key list below and the
// fullscreen menu's Audio timing items show them. The rows come from the
// constant `specs` and read their values from `shown`, so a change never
// rebuilds a spin box (that would drop the keyboard focus mid-edit). Each row
// names the keys bound to its actions now (`keyHints`, from the list below).
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

ColumnLayout {
    id: page
    readonly property var st: extras.steps
    property int labelWidth: Kirigami.Units.gridUnit * 10
    spacing: Kirigami.Units.smallSpacing
    Layout.fillWidth: true

    QQC2.Label {
        objectName: "stepsHeading"
        text: "Steps"
        font.bold: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        Accessible.role: Accessible.Heading
    }
    Repeater {
        objectName: "stepRows"
        model: page.st.specs
        delegate: RowLayout {
            id: row
            required property var modelData
            readonly property string sid: modelData.id
            readonly property bool isDefault: page.st.isDefault[sid] === true
            spacing: Kirigami.Units.largeSpacing
            Layout.fillWidth: true
            QQC2.Label {
                id: rowLabel
                text: row.modelData.label + ":"
                horizontalAlignment: Text.AlignRight
                Layout.preferredWidth: page.labelWidth
                elide: Text.ElideLeft
            }
            QQC2.SpinBox {
                objectName: "step_" + row.sid
                from: row.modelData.min
                to: row.modelData.max
                value: page.st.shown[row.sid]
                editable: true
                Layout.preferredWidth: Kirigami.Units.gridUnit * 7
                Accessible.name: row.modelData.label + " in " + row.modelData.unit
                onValueModified: page.st.setValue(row.sid, value)
            }
            QQC2.Label {
                text: row.modelData.unit
                opacity: 0.7
                Layout.preferredWidth: Kirigami.Units.gridUnit * 1.5
            }
            // Always laid out (disabled at the default), so the key hints line up.
            QQC2.ToolButton {
                objectName: "stepReset"
                icon.name: "edit-undo"
                text: "Reset " + row.modelData.label.toLowerCase() + " to " + row.modelData.default + " " + row.modelData.unit
                display: QQC2.AbstractButton.IconOnly
                enabled: !row.isDefault
                onClicked: page.st.reset(row.sid)
                QQC2.ToolTip.text: text
                QQC2.ToolTip.visible: hovered
            }
            QQC2.Label {
                objectName: "stepKeys"
                text: page.st.keyHints[row.sid] || ""
                opacity: 0.6
                font: Kirigami.Theme.smallFont
            }
            Item { Layout.fillWidth: true }
        }
    }
    QQC2.Label {
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        wrapMode: Text.Wrap
        opacity: 0.6
        font: Kirigami.Theme.smallFont
        text: "Saved at once and used from the next key press, also while playing. The keys are set in the list below."
    }
}
