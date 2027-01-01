// Text in the overlay palette. `mono` switches to tabular monospace (readouts,
// times); `small` to the small font size. Plasma's fonts otherwise.
import QtQuick
import org.kde.kirigami as Kirigami

Text {
    property bool mono: false
    property bool small: false
    color: "#9fada4"
    font.family: mono ? "monospace" : Kirigami.Theme.defaultFont.family
    // Small is derived from the default size rather than Theme.smallFont, which
    // comes out larger than the default without the Plasma platform theme.
    // Monospace runs large next to the UI face at the same point size.
    font.pointSize: Kirigami.Theme.defaultFont.pointSize * (small ? 0.88 : (mono ? 0.94 : 1))
    font.features: { "tnum": 1 }
}
