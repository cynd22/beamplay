// A transport button on the bar's seek row: previous, play, pause or next as
// a small drawn icon (no font glyphs, so a fallback font can never change the
// row's height). At rest the icon is secondary on the panel; hovered, a
// plate and a rim come up behind it and the icon goes primary; pressed, the
// plate gets a step stronger and the icon sinks a pixel (shape and position
// change, not only colour). Disabled (`enabled: false`, e.g. next on the
// last item): the icon goes dim and there is no hover or press. The bar shows `tip` in its title slot while hovered (a
// layer-shell surface this small has no room for a tooltip popup). Never
// takes focus.
import QtQuick
import QtQuick.Shapes

Item {
    id: btn
    property BarStyle st: BarStyle {}
    property string kind: "play"           // "prev" | "play" | "pause" | "next"
    property string name: ""               // accessible name ("Previous item")
    property string tip: ""
    readonly property bool hovered: enabled && ma.containsMouse
    readonly property bool pressed: enabled && ma.pressed
    readonly property color ink: !enabled ? st.dim : hovered ? st.primary : st.secondary
    signal clicked()

    implicitWidth: st.buttonWidth
    implicitHeight: st.buttonHeight

    Accessible.role: Accessible.Button
    Accessible.name: name
    Accessible.description: tip
    Accessible.onPressAction: btn.clicked()

    Rectangle {
        objectName: "buttonPlate"
        anchors.fill: parent
        radius: btn.st.buttonRadius
        color: btn.pressed ? btn.st.platePressed : btn.hovered ? btn.st.plate : "transparent"
        border.width: 1
        border.color: btn.hovered || btn.pressed ? btn.st.plateRim : "transparent"
    }

    // The icon, st.iconSize tall, centred; one pixel lower while pressed.
    Item {
        id: icon
        readonly property real s: btn.st.iconSize
        width: btn.kind === "pause" ? s * 0.8 : btn.kind === "play" ? s * 0.85 : s
        height: s
        x: Math.round((btn.width - width) / 2)
        y: Math.round((btn.height - height) / 2) + (btn.pressed ? 1 : 0)

        // prev / next: a bar at the outer edge and a triangle pointing to it.
        Rectangle {
            visible: btn.kind === "prev" || btn.kind === "next"
            width: Math.max(2, Math.round(icon.s * 0.18))
            height: icon.s
            x: btn.kind === "prev" ? 0 : icon.width - width
            color: btn.ink
        }
        // pause: two bars.
        Rectangle {
            visible: btn.kind === "pause"
            width: Math.round(icon.width * 0.34); height: icon.s; x: 0
            color: btn.ink
        }
        Rectangle {
            visible: btn.kind === "pause"
            width: Math.round(icon.width * 0.34); height: icon.s; x: icon.width - width
            color: btn.ink
        }
        // play / prev / next: one filled triangle.
        Shape {
            id: tri
            visible: btn.kind !== "pause"
            anchors.fill: parent
            preferredRendererType: Shape.CurveRenderer
            readonly property real bw: btn.kind === "play" ? 0 : Math.max(2, Math.round(icon.s * 0.18)) + 1
            ShapePath {
                id: tp
                strokeWidth: -1
                strokeColor: "transparent"
                fillColor: btn.ink
                // Pointing right (play, next) or left (prev), clear of the bar.
                readonly property bool left: btn.kind === "prev"
                readonly property real x0: left ? icon.width : 0
                readonly property real x1: left ? tri.bw : icon.width - tri.bw
                startX: x0; startY: 0
                PathLine { x: tp.x1; y: icon.s / 2 }
                PathLine { x: tp.x0; y: icon.s }
                PathLine { x: tp.x0; y: 0 }
            }
        }
    }

    MouseArea {
        id: ma
        anchors.fill: parent
        enabled: btn.enabled
        hoverEnabled: true
        acceptedButtons: Qt.LeftButton
        onClicked: btn.clicked()
    }
}
