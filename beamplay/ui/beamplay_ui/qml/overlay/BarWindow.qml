// The floating bar's layer-shell surface: anchored to the bottom edge only
// (so centred), BarStyle.widthShare of the output wide, floating
// BarStyle.floatMargin above the edge (overlay_surfaces.py sets that layer-shell
// margin from bottomMargin; QML can't build a QMargins). Transparent; the
// panel is a rounded Rectangle inside. Never takes the keyboard: keys stay
// with the player, which forwards them. overlay_bar.py maps/unmaps it.
import QtQuick
import QtQuick.Window
import org.kde.layershell 1.0 as LayerShell

Window {
    id: win
    color: "transparent"
    visible: false
    title: "beamplay overlay bar"
    readonly property BarStyle st: BarStyle {}
    // Read by overlay_surfaces.py (bar_margins, tune_margins).
    readonly property int bottomMargin: st.floatMargin
    height: content.implicitHeight
    width: Math.round((screen ? screen.width : 1920) * st.widthShare)

    LayerShell.Window.scope: "beamplay-overlay"
    LayerShell.Window.layer: LayerShell.Window.LayerOverlay
    LayerShell.Window.anchors: LayerShell.Window.AnchorBottom
    LayerShell.Window.exclusionZone: -1
    LayerShell.Window.keyboardInteractivity: LayerShell.Window.KeyboardInteractivityNone
    LayerShell.Window.activateOnShow: false
    // Read back by the tests (0 = KeyboardInteractivityNone).
    readonly property int keyboardMode: LayerShell.Window.keyboardInteractivity

    BarContent {
        id: content
        anchors.fill: parent
    }
}
