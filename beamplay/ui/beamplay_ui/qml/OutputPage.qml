// Settings → Display → Output (playback_settings.OutputPicker): the outputs
// `beamplay probe --json` reports (KScreen, read-only: no window, no GPU),
// with mode and HDR. Picking one writes config.toml's `output` and the
// overlay's output together. The player needs HDR on its output; a warning
// says so when the chosen one has it off.
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

ColumnLayout {
    id: page
    readonly property var op: extras.outputs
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

    Component.onCompleted: if (!op.loaded && !op.loading) op.refresh()

    RowLayout {
        spacing: Kirigami.Units.largeSpacing
        Layout.fillWidth: true
        QQC2.Label {
            text: "Output:"
            horizontalAlignment: Text.AlignRight
            Layout.preferredWidth: page.labelWidth
        }
        QQC2.ComboBox {
            id: box
            objectName: "outputBox"
            model: page.op.labels
            currentIndex: page.op.currentIndex
            onActivated: (i) => page.op.choose(i)
            Layout.preferredWidth: Kirigami.Units.gridUnit * 22
            Accessible.name: "Output for the player and its overlay"
        }
        QQC2.BusyIndicator {
            running: page.op.loading
            visible: running
            Layout.preferredHeight: Kirigami.Units.iconSizes.smallMedium
            Layout.preferredWidth: Layout.preferredHeight
        }
        QQC2.ToolButton {
            icon.name: "view-refresh"
            text: "Look for outputs again"
            display: QQC2.AbstractButton.IconOnly
            enabled: !page.op.loading
            onClicked: page.op.refresh()
            QQC2.ToolTip.text: text
            QQC2.ToolTip.visible: hovered
        }
        Item { Layout.fillWidth: true }
    }
    Kirigami.InlineMessage {
        objectName: "outputWarning"
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        type: Kirigami.MessageType.Warning
        visible: page.op.warning !== ""
        text: page.op.warning
    }
    QQC2.Label {
        visible: page.op.error !== ""
        text: "Couldn't list the outputs: " + page.op.error
        color: Kirigami.Theme.negativeTextColor
        wrapMode: Text.Wrap
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
    }
    QQC2.Label {
        text: page.op.note + " The player needs HDR on its output; it never changes display settings itself."
        opacity: 0.6
        font: Kirigami.Theme.smallFont
        wrapMode: Text.Wrap
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
    }
    QQC2.Label {
        objectName: "createsConfig"
        visible: page.createsConfig !== ""
        // "".arg() warns "Argument missing" while the label is hidden.
        text: page.createsConfig === "" ? "" : page.createsConfig.arg("picking an output")
        opacity: 0.7
        font: Kirigami.Theme.smallFont
        wrapMode: Text.Wrap
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
    }
}
