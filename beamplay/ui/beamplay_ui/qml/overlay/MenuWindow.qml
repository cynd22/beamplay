// Layer-shell surface for the fullscreen right-click menu: overlay layer,
// keyboard interactivity None, always (keys come forwarded by the player and
// overlay_menu.py moves the menu's current row), unmapped when closed. Anchored
// top-left; overlay_surfaces.py places it with the layer-shell margins (pointer
// position, clamped onto the output) and sizes it from
// beamOverlay.menuGeometry, which MenuContent's column sizes feed.
import QtQuick
import QtQuick.Window
import org.kde.layershell 1.0 as LayerShell

Window {
    id: win
    color: "transparent"
    visible: false
    title: "beamplay overlay menu"
    width: Math.max(1, beamOverlay.menuGeometry.width || content.implicitWidth)
    height: Math.max(1, beamOverlay.menuGeometry.height || content.implicitHeight)

    LayerShell.Window.scope: "beamplay-overlay"
    LayerShell.Window.layer: LayerShell.Window.LayerOverlay
    LayerShell.Window.anchors: LayerShell.Window.AnchorTop | LayerShell.Window.AnchorLeft
    LayerShell.Window.exclusionZone: -1
    LayerShell.Window.keyboardInteractivity: LayerShell.Window.KeyboardInteractivityNone
    LayerShell.Window.activateOnShow: false
    // Read back by the tests (0 = KeyboardInteractivityNone).
    readonly property int keyboardMode: LayerShell.Window.keyboardInteractivity

    MenuContent {
        id: content
        anchors.fill: parent
    }
}
