// Root of the fullscreen overlay: four layer-shell windows over the player.
//
// Loaded with QQmlComponent.Asynchronous (app.py / overlay_app.py): a
// synchronous load that imports org.kde.kirigami deadlocks on the GIL with
// PySide6/Qt 6.12. Every module the overlay files use is imported HERE,
// including org.kde.layershell, so nothing pulls a plugin in later.
//
// All four windows (bar, the tune panel on the right edge, right-click menu,
// details) start unmapped; overlay.OverlayController shows/hides them. There is no
// pause panel: pausing only shows the bar.
import QtQuick
import QtQuick.Window
import QtQuick.Layouts
import QtQuick.Shapes
import QtQuick.Templates as T
import org.kde.kirigami as Kirigami
import org.kde.layershell 1.0 as LayerShell

QtObject {
    id: root
    property var barWindow: BarWindow {}
    // The tune panel clears the floating bar: its height plus its float margin.
    property var tuneWindow: TuneWindow { barHeight: root.barWindow ? root.barWindow.height + root.barWindow.bottomMargin : 0 }
    property var menuWindow: MenuWindow {}
    property var detailsWindow: DetailsWindow {}
}
