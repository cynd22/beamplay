// Overlay palette and metrics. Dim on purpose: SDR white is 270 nits on
// an HDR desktop, so text sits at mid grey / soft phosphor green and the
// panels are dark and translucent. No colour here should ever fill the screen.
import QtQuick
import org.kde.kirigami as Kirigami

QtObject {
    readonly property color panel: Qt.rgba(0.040, 0.055, 0.048, 0.86)
    readonly property color panelSolid: "#0b0f0d"
    readonly property color edge: Qt.rgba(0.43, 0.72, 0.54, 0.16)     // 1 px phosphor rim
    readonly property color text: "#9fada4"
    readonly property color textDim: "#68766d"
    readonly property color textFaint: "#4a554e"
    readonly property color accent: "#6fb98a"                          // P1-ish phosphor, desaturated
    readonly property color accentDim: "#3f6a51"
    readonly property color track: "#222b26"
    readonly property color hover: Qt.rgba(0.43, 0.72, 0.54, 0.08)
    readonly property color selected: Qt.rgba(0.43, 0.72, 0.54, 0.16)
    readonly property color warn: "#b39a62"                            // misses, refusals: muted amber

    readonly property int unit: Kirigami.Units.gridUnit
    readonly property int gap: Kirigami.Units.smallSpacing
    readonly property int gapL: Kirigami.Units.largeSpacing
    readonly property int radius: Kirigami.Units.cornerRadius
    readonly property string mono: "monospace"
    readonly property real scanlines: 0.05                             // texture strength
}
