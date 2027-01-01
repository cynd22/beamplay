// The details page: sections of names and values, in the floating bar's
// colours and type. The rows come from the player (overlay_details.py).
import QtQuick
import QtQuick.Layouts

Rectangle {
    id: page
    readonly property BarStyle st: BarStyle {}
    // 38% of the screen, but never too narrow for its two columns.
    function widthFor(screenWidth) {
        return Math.round(Math.min(screenWidth - 2 * st.floatMargin, Math.max(620, screenWidth * 0.38)))
    }
    implicitHeight: column.implicitHeight + 2 * st.padX
    color: st.panel
    radius: st.radius
    border.width: 1
    border.color: st.border
    opacity: beamOverlay.detailsShown ? 1 : 0
    Behavior on opacity { NumberAnimation { duration: beamOverlay.fadeMs } }

    ColumnLayout {
        id: column
        // On a small or heavily scaled screen the page shrinks to fit: it has
        // no keyboard to scroll with.
        readonly property real room: page.height - 2 * page.st.padX
        scale: room > 0 && implicitHeight > room ? room / implicitHeight : 1
        transformOrigin: Item.TopLeft
        anchors { left: parent.left; right: parent.right; top: parent.top; margins: page.st.padX }
        spacing: page.st.rowGap

        Repeater {
            model: beamOverlay.detailSections
            ColumnLayout {
                id: section
                required property var modelData
                required property int index
                Layout.fillWidth: true
                Layout.topMargin: index > 0 ? page.st.padX : 0
                spacing: page.st.rowGap
                BarText {
                    text: section.modelData.title
                    size: page.st.sizeTitle
                    Layout.bottomMargin: page.st.rowGap
                }
                Repeater {
                    model: section.modelData.rows
                    RowLayout {
                        id: row
                        required property var modelData
                        Layout.fillWidth: true
                        spacing: page.st.slotGap
                        BarText {
                            text: row.modelData.name
                            size: page.st.sizeTiming
                            color: page.st.secondary
                            Layout.preferredWidth: Math.max(180, Math.round(page.width * 0.27))
                            Layout.alignment: Qt.AlignTop
                        }
                        // Values keep their capitals: paths and codec names need them.
                        BarText {
                            text: row.modelData.value
                            size: page.st.sizeTiming
                            color: page.st.primary
                            font.capitalization: Font.MixedCase
                            wrapMode: Text.Wrap
                            maximumLineCount: 4
                            elide: Text.ElideRight
                            Layout.fillWidth: true
                        }
                    }
                }
            }
        }
    }
}
