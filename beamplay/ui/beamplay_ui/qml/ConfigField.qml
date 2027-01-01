// One `beamplay config` key: label, editor by kind, reset, inline error.
// Values are written through `beamplay config set` (config_client.py); the
// player's validation error for this key shows under the editor.
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

ColumnLayout {
    id: f
    required property var spec          // {key, label, kind, options?, unit?, help?}
    property int labelWidth: Kirigami.Units.gridUnit * 10
    readonly property var cfg: extras.config
    readonly property string key: spec.key
    readonly property string kind: spec.kind || "text"
    readonly property string stored: { cfg.revision; return cfg.text(key) }
    readonly property string error: { cfg.revision; return cfg.errorFor(key) }
    readonly property bool atDefault: { cfg.revision; return cfg.isDefault(key) }

    spacing: 0
    Layout.fillWidth: true

    function commit(t) {
        if (t !== f.stored || f.error !== "") cfg.setValue(f.key, t)
    }
    onStoredChanged: if (kind !== "bool" && kind !== "enum") textField.text = stored

    RowLayout {
        spacing: Kirigami.Units.largeSpacing
        Layout.fillWidth: true

        QQC2.Label {
            text: f.spec.label + ":"
            horizontalAlignment: Text.AlignRight
            Layout.preferredWidth: f.labelWidth
            elide: Text.ElideLeft
        }
        QQC2.Switch {
            id: sw
            visible: f.kind === "bool"
            checked: { f.cfg.revision; return f.cfg.flag(f.key) }
            onToggled: f.cfg.setValue(f.key, checked ? "true" : "false")
        }
        QQC2.ComboBox {
            id: combo
            visible: f.kind === "enum"
            // A value the page doesn't know (newer player) stays selectable.
            readonly property var opts: {
                const o = (f.spec.options || []).slice()
                if (f.stored !== "" && o.indexOf(f.stored) < 0) o.push(f.stored)
                return o
            }
            model: opts
            currentIndex: Math.max(0, opts.indexOf(f.stored))
            onActivated: (i) => f.commit(model[i])
        }
        QQC2.TextField {
            id: textField
            visible: f.kind !== "bool" && f.kind !== "enum"
            Layout.preferredWidth: f.kind === "text" ? Kirigami.Units.gridUnit * 14 : Kirigami.Units.gridUnit * 7
            inputMethodHints: f.kind === "text" ? Qt.ImhNone : Qt.ImhFormattedNumbersOnly
            placeholderText: { f.cfg.revision; return f.cfg.defaultText(f.key) }
            Component.onCompleted: text = f.stored
            onEditingFinished: f.commit(text.trim())
        }
        QQC2.Label {
            visible: !!f.spec.unit && textField.visible
            text: f.spec.unit || ""
            opacity: 0.7
        }
        QQC2.ToolButton {
            icon.name: "edit-undo"
            text: "Reset to default"
            display: QQC2.AbstractButton.IconOnly
            visible: !f.atDefault
            onClicked: f.cfg.resetKey(f.key)
            QQC2.ToolTip.text: "Reset to default (" + f.cfg.defaultText(f.key) + ")"
            QQC2.ToolTip.visible: hovered
        }
        Item { Layout.fillWidth: true }
    }
    QQC2.Label {
        visible: f.error !== ""
        text: f.error
        color: Kirigami.Theme.negativeTextColor
        wrapMode: Text.Wrap
        Layout.fillWidth: true
        Layout.leftMargin: f.labelWidth + Kirigami.Units.largeSpacing
    }
    QQC2.Label {
        visible: !!f.spec.help
        text: f.spec.help || ""
        opacity: 0.6
        font: Kirigami.Theme.smallFont
        wrapMode: Text.Wrap
        Layout.fillWidth: true
        Layout.leftMargin: f.labelWidth + Kirigami.Units.largeSpacing
    }
}
