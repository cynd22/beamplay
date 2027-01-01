// Advanced: every key the pages above don't show, as raw key = value (spelled
// as in the file, quotes included for strings), plus "set any key" for keys
// the player knows but `get` doesn't list (e.g. audio_device_offset."name").
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

ColumnLayout {
    id: adv
    property int labelWidth: Kirigami.Units.gridUnit * 10
    readonly property var cfg: extras.config
    spacing: Kirigami.Units.smallSpacing
    Layout.fillWidth: true

    QQC2.Label {
        Layout.fillWidth: true
        wrapMode: Text.Wrap
        opacity: 0.7
        text: "Your other config.toml keys, raw as the file spells them (strings in quotes), e.g. per-device audio offsets. Look keys belong to the shaders and are not set here."
    }

    Repeater {
        model: adv.cfg.advancedKeys
        delegate: ColumnLayout {
            id: row
            required property string modelData
            readonly property string stored: { adv.cfg.revision; return adv.cfg.raw(modelData) }
            readonly property string error: { adv.cfg.revision; return adv.cfg.errorFor(modelData) }
            readonly property bool atDefault: { adv.cfg.revision; return adv.cfg.isDefault(modelData) }
            spacing: 0
            Layout.fillWidth: true
            onStoredChanged: field.text = stored

            RowLayout {
                spacing: Kirigami.Units.largeSpacing
                QQC2.Label {
                    text: row.modelData
                    font.family: "monospace"
                    horizontalAlignment: Text.AlignRight
                    Layout.preferredWidth: adv.labelWidth
                    elide: Text.ElideLeft
                }
                QQC2.TextField {
                    id: field
                    font.family: "monospace"
                    Layout.preferredWidth: Kirigami.Units.gridUnit * 10
                    placeholderText: { adv.cfg.revision; return adv.cfg.defaultRaw(row.modelData) }
                    Component.onCompleted: text = row.stored
                    onEditingFinished: if (text.trim() !== row.stored || row.error !== "") adv.cfg.setRaw(row.modelData, text)
                }
                QQC2.Label {
                    text: "live"
                    visible: { adv.cfg.revision; return adv.cfg.isLive(row.modelData) }
                    opacity: 0.6
                    font: Kirigami.Theme.smallFont
                }
                QQC2.ToolButton {
                    icon.name: "edit-undo"
                    text: "Reset to default"
                    display: QQC2.AbstractButton.IconOnly
                    visible: !row.atDefault
                    onClicked: adv.cfg.resetKey(row.modelData)
                    QQC2.ToolTip.text: "Reset to " + adv.cfg.defaultRaw(row.modelData)
                    QQC2.ToolTip.visible: hovered
                }
                Item { Layout.fillWidth: true }
            }
            QQC2.Label {
                visible: row.error !== ""
                text: row.error
                color: Kirigami.Theme.negativeTextColor
                wrapMode: Text.Wrap
                Layout.fillWidth: true
                Layout.leftMargin: adv.labelWidth + Kirigami.Units.largeSpacing
            }
        }
    }

    Kirigami.Separator { Layout.fillWidth: true }
    RowLayout {
        spacing: Kirigami.Units.largeSpacing
        QQC2.Label {
            text: "Set any key:"
            horizontalAlignment: Text.AlignRight
            Layout.preferredWidth: adv.labelWidth
        }
        QQC2.TextField {
            id: anyKey
            font.family: "monospace"
            placeholderText: "key"
            Layout.preferredWidth: Kirigami.Units.gridUnit * 10
        }
        QQC2.Label { text: "=" }
        QQC2.TextField {
            id: anyValue
            font.family: "monospace"
            placeholderText: "value"
            Layout.preferredWidth: Kirigami.Units.gridUnit * 8
            onAccepted: setAny.clicked()
        }
        QQC2.Button {
            id: setAny
            text: "Set"
            enabled: anyKey.text.trim() !== ""
            onClicked: adv.cfg.setRaw(anyKey.text, anyValue.text)
        }
        Item { Layout.fillWidth: true }
    }
    QQC2.Label {
        readonly property string err: { adv.cfg.revision; return adv.cfg.errorFor(anyKey.text.trim()) }
        visible: err !== "" && adv.cfg.advancedKeys.indexOf(anyKey.text.trim()) < 0
        text: err
        color: Kirigami.Theme.negativeTextColor
        wrapMode: Text.Wrap
        Layout.fillWidth: true
        Layout.leftMargin: adv.labelWidth + Kirigami.Units.largeSpacing
    }
}
