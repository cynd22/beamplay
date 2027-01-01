// The tune panel's content (tune mode only): "TUNE <title>", the knobs
// (TunePane) and a key hint. Nothing here takes focus: keys come forwarded
// and overlay_tune.py moves the current knob. No layer-shell here (see
// BarContent), so tests and render_overlay.py load it in a plain Window.
//
// Fade: opacity only, beamOverlay.fadeMs (<= 150 ms); overlay_surfaces.py unmaps the
// window once the fade-out has run.
import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

Item {
    id: panel
    readonly property Style st: Style {}
    readonly property var ov: beamOverlay
    readonly property bool shown: ov.tuneMode

    // The window sets the size (28% of the output, full height); these are
    // for a plain Window (previews).
    implicitWidth: 30 * st.unit
    implicitHeight: 40 * st.unit
    opacity: shown ? 1 : 0
    Behavior on opacity { NumberAnimation { duration: panel.ov.fadeMs; easing.type: Easing.OutQuad } }

    // A click on the panel while the context menu is open closes the menu.
    PointHandler {
        acceptedButtons: Qt.AllButtons
        onActiveChanged: if (active && panel.ov.menuShown) panel.ov.closeMenu()
    }

    function fileName(p) {
        const s = String(p || "")
        const base = s.substring(s.lastIndexOf("/") + 1)
        const dot = base.lastIndexOf(".")
        return dot > 0 ? base.substring(0, dot) : base
    }

    Surface {
        st: panel.st
        anchors.fill: parent

        ColumnLayout {
            anchors.fill: parent
            anchors.margins: panel.st.gapL * 2
            spacing: panel.st.gapL

            RowLayout {
                Layout.fillWidth: true
                OvText {
                    text: "TUNE"
                    color: panel.st.accent
                    mono: true
                    font.letterSpacing: 2
                    small: true
                }
                OvText {
                    Layout.fillWidth: true
                    Layout.leftMargin: panel.st.gapL
                    text: panel.fileName(backend.session.path)
                    color: panel.st.text
                    elide: Text.ElideRight
                }
            }
            Rectangle {
                Layout.fillWidth: true
                Layout.preferredHeight: 1
                color: panel.st.edge
            }
            TunePane {
                st: panel.st
                Layout.fillWidth: true
                Layout.fillHeight: true
            }
            OvText {
                Layout.fillWidth: true
                wrapMode: Text.WordWrap
                text: "↑/↓ knob  ·  ←/→ step  ·  the tune keys work here too  ·  T close"
                color: panel.st.textFaint
                small: true
            }
        }
    }
}
