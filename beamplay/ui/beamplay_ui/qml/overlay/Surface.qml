// Dark translucent panel with a 1 px phosphor rim and a very faint static
// scanline texture (a tiled 1x3 image; nothing animates).
import QtQuick

Rectangle {
    id: surface
    property Style st: Style {}
    color: st.panel
    radius: st.radius
    border.width: 1
    border.color: st.edge

    Image {
        anchors.fill: parent
        anchors.margins: 1
        source: "scanline.png"
        fillMode: Image.Tile
        smooth: false
        opacity: surface.st.scanlines
    }
}
