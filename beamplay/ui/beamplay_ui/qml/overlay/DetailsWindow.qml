// Layer-shell surface for the details page (/), top right, as tall as its
// rows. Like the other surfaces it never takes the keyboard: the player
// forwards the key that closes it. overlay_surfaces.py sets the margins.
import QtQuick
import QtQuick.Window
import org.kde.layershell 1.0 as LayerShell

Window {
    id: win
    color: "transparent"
    visible: false
    title: "beamplay overlay details"
    readonly property int edgeMargin: content.st.floatMargin
    width: content.widthFor(screen ? screen.width : 1920)
    height: Math.min(content.implicitHeight, (screen ? screen.height : 1080) - 2 * edgeMargin)

    LayerShell.Window.scope: "beamplay-overlay"
    LayerShell.Window.layer: LayerShell.Window.LayerOverlay
    LayerShell.Window.anchors: LayerShell.Window.AnchorRight | LayerShell.Window.AnchorTop
    LayerShell.Window.exclusionZone: -1
    LayerShell.Window.keyboardInteractivity: LayerShell.Window.KeyboardInteractivityNone
    LayerShell.Window.activateOnShow: false
    // Read back by the tests (0 = KeyboardInteractivityNone).
    readonly property int keyboardMode: LayerShell.Window.keyboardInteractivity

    DetailsContent {
        id: content
        objectName: "detailsContent"
        anchors.fill: parent
    }
}
