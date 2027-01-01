// One row of the browser's Places column: icon, name, an optional second
// line and resume bar (Continue watching), the full path as a tooltip.
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

QQC2.ItemDelegate {
    id: item
    property string subtitle: ""
    property string tip: ""
    property real progress: 0
    hoverEnabled: true
    QQC2.ToolTip.text: tip
    QQC2.ToolTip.visible: hovered && tip !== ""
    QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay

    contentItem: RowLayout {
        spacing: Kirigami.Units.smallSpacing
        Kirigami.Icon {
            source: item.icon.name
            Layout.preferredWidth: Kirigami.Units.iconSizes.smallMedium
            Layout.preferredHeight: Kirigami.Units.iconSizes.smallMedium
        }
        ColumnLayout {
            Layout.fillWidth: true
            spacing: 0
            QQC2.Label {
                Layout.fillWidth: true
                text: item.text
                elide: Text.ElideRight
            }
            QQC2.Label {
                Layout.fillWidth: true
                visible: item.subtitle !== ""
                text: item.subtitle
                elide: Text.ElideMiddle
                opacity: 0.7
                font: Kirigami.Theme.smallFont
            }
            // The resume spot: a thin track with the watched share filled.
            Rectangle {
                visible: item.progress > 0
                Layout.fillWidth: true
                Layout.topMargin: 2
                Layout.preferredHeight: 3
                radius: 1
                color: Qt.rgba(Kirigami.Theme.textColor.r, Kirigami.Theme.textColor.g,
                               Kirigami.Theme.textColor.b, 0.15)
                Rectangle {
                    width: parent.width * Math.min(1, item.progress)
                    height: parent.height
                    radius: 1
                    color: Kirigami.Theme.highlightColor
                }
            }
        }
    }
}
