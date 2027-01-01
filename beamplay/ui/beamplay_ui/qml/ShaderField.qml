// One look key in the shader editor (shader_editor.py): label, editor by
// kind (or the value as text when read-only), where the value comes from in
// words, "use My config's value" / "reset to default", inline error, help.
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

ColumnLayout {
    id: f
    required property var spec          // {key, label, kind, options?, unit?, help?, readonly, restart}
    property int labelWidth: Kirigami.Units.gridUnit * 10
    readonly property var ed: extras.shaderEditor
    readonly property string key: spec.key
    readonly property string kind: spec.kind || "text"
    readonly property bool canEdit: ed.editable && !spec.readonly
    readonly property string stored: { ed.revision; return ed.text(key) }
    readonly property string error: { ed.revision; return ed.errorFor(key) }
    readonly property bool isSet: { ed.revision; return ed.isSet(key) }
    readonly property string source: { ed.revision; return ed.sourceText(key) }
    readonly property string labelText: spec.label + (spec.restart ? " (restart)" : "")
    readonly property bool mine: ed.targetKind === "mine"
    // For a screen reader: the error first, then where the value comes from
    // and the help with its range (the labels below aren't linked to the control).
    readonly property string description: [error !== "" ? "Not saved: " + error : "", source, spec.help || ""]
                                          .filter(s => s !== "").join(". ")

    objectName: "shaderField:" + key
    // The control for this key (tests and focus): switch, combo or text field.
    readonly property Item control: kind === "bool" ? sw : kind === "enum" ? combo : textField
    readonly property Item unsetButton: unsetBtn
    spacing: 0
    Layout.fillWidth: true

    function commit(t) {
        // Only a changed value is written: tabbing past an inherited value
        // must not pin it into the shader.
        if (t !== f.stored || f.error !== "") ed.setValue(f.key, t)
    }
    onStoredChanged: if (textField.visible) textField.text = stored

    RowLayout {
        spacing: Kirigami.Units.largeSpacing
        Layout.fillWidth: true

        QQC2.Label {
            id: lbl
            text: f.labelText + ":"
            horizontalAlignment: Text.AlignRight
            Layout.preferredWidth: f.labelWidth
            elide: Text.ElideLeft
        }
        QQC2.Switch {
            id: sw
            objectName: "edit:" + f.key
            visible: f.canEdit && f.kind === "bool"
            checked: { f.ed.revision; return f.ed.flag(f.key) }
            text: checked ? "on" : "off"
            onToggled: f.ed.setValue(f.key, checked ? "true" : "false")
            Accessible.name: f.labelText
            Accessible.description: f.description
        }
        QQC2.ComboBox {
            id: combo
            objectName: "edit:" + f.key
            visible: f.canEdit && f.kind === "enum"
            // A value the page doesn't know (newer player) stays selectable.
            readonly property var opts: {
                const o = (f.spec.options || []).slice()
                if (f.stored !== "" && o.indexOf(f.stored) < 0) o.push(f.stored)
                return o
            }
            model: opts
            currentIndex: Math.max(0, opts.indexOf(f.stored))
            onActivated: (i) => f.commit(model[i])
            Accessible.name: f.labelText
            Accessible.description: f.description
        }
        QQC2.TextField {
            id: textField
            objectName: "edit:" + f.key
            visible: f.canEdit && f.kind !== "bool" && f.kind !== "enum"
            Layout.preferredWidth: f.kind === "text" ? Kirigami.Units.gridUnit * 14 : Kirigami.Units.gridUnit * 7
            inputMethodHints: f.kind === "text" ? Qt.ImhNone : Qt.ImhFormattedNumbersOnly
            Component.onCompleted: text = f.stored
            onEditingFinished: f.commit(text.trim())
            Accessible.name: f.labelText
            Accessible.description: f.description
        }
        QQC2.Label {
            // Read-only (a base shader, or a key the editor doesn't change).
            objectName: "value:" + f.key
            visible: !f.canEdit
            text: f.kind === "bool" ? (f.stored === "true" ? "on" : "off") : f.stored
            font.bold: true
            Layout.minimumWidth: Kirigami.Units.gridUnit * 4
            Accessible.name: f.labelText + ": " + text
            Accessible.description: f.description
        }
        QQC2.Label {
            visible: !!f.spec.unit && f.kind !== "bool" && f.kind !== "enum"
            text: f.spec.unit || ""
            opacity: 0.7
        }
        QQC2.Label {
            // Where the value comes from, in words (italic too, never colour alone).
            objectName: "source:" + f.key
            text: f.source
            font.italic: !f.isSet
            opacity: 0.7
        }
        QQC2.ToolButton {
            id: unsetBtn
            objectName: "unset:" + f.key
            icon.name: "edit-undo"
            text: f.mine ? "Reset to default" : "Use My config's value"
            display: QQC2.AbstractButton.IconOnly
            visible: f.canEdit && f.isSet
            onClicked: f.ed.unsetKey(f.key)
            Accessible.name: text + " for " + f.spec.label
            QQC2.ToolTip.text: (f.mine ? "Remove from config.toml: back to the default (" : "Remove from this shader: use My config's value (")
                               + f.ed.inheritedText(f.key) + ")"
            QQC2.ToolTip.visible: hovered || activeFocus
            QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
        }
        Item { Layout.fillWidth: true }
    }
    QQC2.Label {
        objectName: "error:" + f.key
        visible: f.error !== ""
        text: "Not saved: " + f.error
        color: Kirigami.Theme.negativeTextColor
        wrapMode: Text.Wrap
        Layout.fillWidth: true
        Layout.leftMargin: f.labelWidth + Kirigami.Units.largeSpacing
    }
    QQC2.Label {
        visible: !!f.spec.help
        text: f.spec.help || ""
        opacity: 0.7                    // as the app's other notes: readable on the light theme
        font: Kirigami.Theme.smallFont
        wrapMode: Text.Wrap
        Layout.fillWidth: true
        Layout.leftMargin: f.labelWidth + Kirigami.Units.largeSpacing
    }
}
