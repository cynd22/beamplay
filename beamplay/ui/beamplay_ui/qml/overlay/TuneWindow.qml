// Right-hand layer-shell surface for tune mode (T), and nothing else (there
// is no pause panel): anchored right + top + bottom (full
// height minus margins), 28% of the output's width. overlay_surfaces.py sets the
// layer-shell margins (QML can't build a QMargins): a gap from the edges and
// the bar's height at the bottom.
//
// Never takes the keyboard (interactivity None, always): a focused layer
// surface moves focus off the fullscreen player and KWin then lets Plasma's
// panels over it. Keys come forwarded by the player; overlay_input.py routes them to
// the knobs. Mouse input works without focus. overlay_tune.py maps/unmaps it after
// the content's opacity fade (FADE_MS).
import QtQuick
import QtQuick.Window
import org.kde.layershell 1.0 as LayerShell

Window {
    id: win
    color: "transparent"
    visible: false
    title: "beamplay overlay tune"
    // Read by overlay_surfaces.py for the margins; the bar's height comes from the bar window.
    readonly property int edgeMargin: content.st.unit
    property int barHeight: 0
    width: Math.round((screen ? screen.width : 1920) * 0.28)
    // With top + bottom anchors the compositor sets the height; this is what
    // an offscreen run (tests, renders) shows.
    height: (screen ? screen.height : 1080) - edgeMargin * 2 - barHeight

    LayerShell.Window.scope: "beamplay-overlay"
    LayerShell.Window.layer: LayerShell.Window.LayerOverlay
    LayerShell.Window.anchors: LayerShell.Window.AnchorRight | LayerShell.Window.AnchorTop
                               | LayerShell.Window.AnchorBottom
    LayerShell.Window.exclusionZone: -1
    LayerShell.Window.keyboardInteractivity: LayerShell.Window.KeyboardInteractivityNone
    LayerShell.Window.activateOnShow: false
    // Read back by the tests (0 = KeyboardInteractivityNone).
    readonly property int keyboardMode: LayerShell.Window.keyboardInteractivity
    readonly property int anchorMask: LayerShell.Window.anchors
    readonly property real contentOpacity: content.opacity

    // The context property is `beamOverlay`: inside a Window, `overlay` is
    // the popup layer.
    TuneContent {
        objectName: "tuneContent"
        id: content
        anchors.fill: parent
    }
}
