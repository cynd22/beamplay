// The fullscreen context menu's content (no layer-shell here, so tests and
// render_overlay.py can load it in a plain Window). The main column and the
// open submenu sit where beamOverlay.menuGeometry says; their sizes go back to
// overlay_menu.py (menuResized), which places the surface on the output.
//
// Nothing here takes focus. Keys come forwarded by the player and overlay_menu.py
// moves the current rows (menuIndex, menuSubIndex, menuInSub): Up/Down move,
// Right/Enter open a submenu, Left closes it, Enter runs an item, Esc closes
// the menu. Any other key runs the keymap as usual (the menu shows those keys),
// e.g. ] while Audio timing is open. Hover and clicks go to menuHover/menuClick.
import QtQuick
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

Item {
    id: menu
    readonly property Style st: Style {}
    readonly property var ov: beamOverlay
    readonly property bool shown: ov.menuShown
    readonly property var geom: ov.menuGeometry
    readonly property string sub: ov.menuSub
    // "shaders:look" (a folder inside Shaders) belongs to the main row "shaders".
    readonly property string subRoot: sub.split(":")[0]
    readonly property bool inSub: ov.menuInSub

    implicitWidth: main.implicitWidth + (sub !== "" ? subCol.implicitWidth : 0)
    implicitHeight: Math.max(main.implicitHeight, subCol.visible ? subCol.implicitHeight : 0)
    opacity: shown ? 1 : 0
    Behavior on opacity { NumberAnimation { duration: menu.ov.fadeMs; easing.type: Easing.OutQuad } }

    function subRow() {
        for (let i = 0; i < main.items.length; i++)
            if (main.items[i].id === subRoot) return i
        return -1
    }
    function report() {
        const r = subRow()
        ov.menuResized(main.implicitWidth, main.implicitHeight,
                       sub !== "" ? subCol.implicitWidth : 0, sub !== "" ? subCol.implicitHeight : 0,
                       r >= 0 ? main.rowY(r) : 0)
    }
    onShownChanged: if (shown) Qt.callLater(report)
    onSubChanged: Qt.callLater(report)
    Component.onCompleted: if (shown) Qt.callLater(report)

    MenuColumn {
        id: main
        maxWidth: menu.sub !== "" ? Math.floor((menu.geom.maxWidth || 1920) / 2)
                                  : (menu.geom.maxWidth || 1920)
        objectName: "menuMain"
        st: menu.st
        maxHeight: menu.geom.maxHeight || 1080
        x: menu.geom.mainX || 0
        y: menu.geom.mainY || 0
        width: implicitWidth
        height: implicitHeight
        items: menu.ov.menuItems
        current: menu.ov.menuIndex
        focusedColumn: !menu.inSub
        openSub: menu.subRoot
        onImplicitWidthChanged: Qt.callLater(menu.report)
        onImplicitHeightChanged: Qt.callLater(menu.report)
        onHoveredRow: (i) => menu.ov.menuHover(false, i)
        onActivated: (id, i) => menu.ov.menuClick(false, i)
    }
    MenuColumn {
        id: subCol
        maxWidth: Math.max(0, (menu.geom.maxWidth || 1920) - main.implicitWidth)
        objectName: "menuSub"
        st: menu.st
        maxHeight: menu.geom.maxHeight || 1080
        visible: menu.sub !== ""
        x: menu.geom.subX || 0
        y: menu.geom.subY || 0
        width: implicitWidth
        height: implicitHeight
        items: menu.sub !== "" ? menu.ov.menuSubItems : []
        current: menu.ov.menuSubIndex
        focusedColumn: menu.inSub
        onImplicitWidthChanged: Qt.callLater(menu.report)
        onImplicitHeightChanged: Qt.callLater(menu.report)
        onHoveredRow: (i) => menu.ov.menuHover(true, i)
        onActivated: (id, i) => menu.ov.menuClick(true, i)
    }
}
