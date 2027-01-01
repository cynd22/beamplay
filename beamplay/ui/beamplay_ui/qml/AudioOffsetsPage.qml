// Settings → Audio → offsets per device (playback_settings.AudioDevices).
// The player starts with the device's offset (its audio_device_offset in
// config.toml, else the default audio offset) plus the folder's correction
// (Remembered per folder). Devices are the ones config.toml names and the
// ones the player reported while playing (status audio_device). A save
// rebuilds the rows (config.toml changed); FocusKeeper puts the keyboard
// focus back on the same device's control.
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

ColumnLayout {
    id: page
    readonly property var ad: extras.audioDevices
    property int labelWidth: Kirigami.Units.gridUnit * 10
    spacing: Kirigami.Units.smallSpacing
    Layout.fillWidth: true

    // Saving here is often the first edit: say that it creates config.toml,
    // which changes plain `beamplay play`'s window (Window section).
    readonly property string createsConfig: {
        if (!extras.config.loaded || extras.config.exists)
            return ""
        const size = (extras.config.defaultText("width") || "3840") + "×" + (extras.config.defaultText("height") || "2160")
        return "There's no config.toml yet: %1 creates it."
            + (size === "1280×720" ? "" : " Plain `beamplay play` then opens a " + size
               + " window (Window below) instead of 1280×720; the library is unaffected.")
    }

    FocusKeeper { id: keeper; page: page }
    Connections {
        target: page.ad
        function onChanged() { keeper.restore() }
    }

    QQC2.Label {
        objectName: "offsetPrecedence"
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        wrapMode: Text.Wrap
        opacity: 0.7
        text: "Offset at start = the device's offset (below; a device without one uses the default above, now "
              + page.ad.defaultText + ") + the folder's correction (the audio offset nudges you made while playing in that folder, "
              + "Remembered per folder). So give a device its latency here (e.g. Bluetooth headphones); a "
              + "folder's correction stays the same on every device. The default above is in seconds, the "
              + "device offsets below in milliseconds (1 s = 1000 ms)."
    }
    QQC2.Label {
        objectName: "offsetNow"
        visible: text !== ""
        text: page.ad.summary
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        wrapMode: Text.Wrap
        font.bold: true
    }

    QQC2.Label {
        objectName: "createsConfig"
        visible: page.createsConfig !== ""
        // "".arg() warns "Argument missing" while the label is hidden.
        text: page.createsConfig === "" ? "" : page.createsConfig.arg("saving a device offset")
        opacity: 0.7
        font: Kirigami.Theme.smallFont
        wrapMode: Text.Wrap
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
    }
    Repeater {
        objectName: "deviceRows"
        model: page.ad.rows
        delegate: ColumnLayout {
            id: row
            required property var modelData
            required property int index
            spacing: 0
            Layout.fillWidth: true
            RowLayout {
                spacing: Kirigami.Units.largeSpacing
                Layout.fillWidth: true
                QQC2.Label {
                    text: row.index === 0 ? "Devices:" : ""
                    horizontalAlignment: Text.AlignRight
                    Layout.preferredWidth: page.labelWidth
                }
                // The name is cut, never "(playing now)": it has a label of its own.
                RowLayout {
                    spacing: Kirigami.Units.smallSpacing
                    Layout.preferredWidth: Kirigami.Units.gridUnit * 14
                    Layout.maximumWidth: Kirigami.Units.gridUnit * 14
                    QQC2.Label {
                        text: row.modelData.name
                        font.bold: row.modelData.current
                        elide: Text.ElideMiddle
                        Layout.fillWidth: true
                        Layout.minimumWidth: Kirigami.Units.gridUnit * 4
                        QQC2.ToolTip.text: row.modelData.name
                        QQC2.ToolTip.visible: truncated && hov.hovered
                        HoverHandler { id: hov }
                    }
                    QQC2.Label {
                        objectName: "devicePlaying"
                        visible: row.modelData.current
                        text: "(playing now)"
                        font.bold: true
                    }
                }
                QQC2.TextField {
                    readonly property string focusKey: "dev/" + row.modelData.name + "/field"
                    objectName: "deviceOffset"
                    Layout.preferredWidth: Kirigami.Units.gridUnit * 6
                    inputMethodHints: Qt.ImhFormattedNumbersOnly
                    validator: DoubleValidator { bottom: -10000; top: 10000; decimals: 1; notation: DoubleValidator.StandardNotation }
                    text: row.modelData.saved ? String(row.modelData.ms) : ""
                    placeholderText: row.modelData.saved ? "" : String(row.modelData.ms)
                    Accessible.name: "Audio offset for " + row.modelData.name + " in milliseconds"
                                     + (row.modelData.current ? ", playing now" : "")
                    onEditingFinished: {
                        const t = text.trim()
                        if (t === "" && !row.modelData.saved) return
                        if (t === "") { page.ad.removeOffset(row.modelData.name); return }
                        const v = Number(t)
                        if (!isNaN(v) && (!row.modelData.saved || v !== row.modelData.ms))
                            page.ad.setOffsetMs(row.modelData.name, v)
                    }
                }
                QQC2.Label {
                    text: "ms"
                    opacity: 0.7
                }
                QQC2.Label {
                    text: row.modelData.saved ? "" : "uses the default"
                    opacity: 0.6
                    font: Kirigami.Theme.smallFont
                }
                QQC2.ToolButton {
                    readonly property string focusKey: "dev/" + row.modelData.name + "/remove"
                    visible: row.modelData.saved
                    icon.name: "edit-delete"
                    text: "Remove the offset for " + row.modelData.name
                    display: QQC2.AbstractButton.IconOnly
                    onClicked: {
                        keeper.moveTo("dev/" + row.modelData.name + "/field")   // this button goes
                        page.ad.removeOffset(row.modelData.name)
                    }
                    QQC2.ToolTip.text: "Remove (back to the default)"
                    QQC2.ToolTip.visible: hovered
                }
                QQC2.ToolButton {
                    visible: !row.modelData.saved && !row.modelData.current
                    icon.name: "edit-clear-history"
                    text: "Forget " + row.modelData.name
                    display: QQC2.AbstractButton.IconOnly
                    onClicked: {
                        // The row goes: on to the next device's field, else the previous one's.
                        const rows = page.ad.rows
                        const near = row.index + 1 < rows.length ? rows[row.index + 1] : row.index > 0 ? rows[row.index - 1] : null
                        if (near)
                            keeper.moveTo("dev/" + near.name + "/field")
                        page.ad.forget(row.modelData.name)
                    }
                    QQC2.ToolTip.text: "Forget this device (it comes back when it plays)"
                    QQC2.ToolTip.visible: hovered
                }
                Item { Layout.fillWidth: true }
            }
            QQC2.Label {
                visible: row.modelData.error !== ""
                text: row.modelData.error
                color: Kirigami.Theme.negativeTextColor
                wrapMode: Text.Wrap
                Layout.fillWidth: true
                Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
            }
        }
    }
    QQC2.Label {
        visible: page.ad.rows.length === 0
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        wrapMode: Text.Wrap
        opacity: 0.7
        text: "No devices yet. The player reports its audio device while it plays; then it shows up here and you can give it an offset."
    }
}
