// One column of the fullscreen context menu (the main menu or an open
// submenu): rows from overlay_menu_items.py's item dicts {id, text, key, enabled,
// checkable, checked, submenu, separator, detail, sub, heading}. `sub` is a
// dim second line (a suggested shader's why), elided to the column width;
// `heading` is a section title (Suggested, All). Static hover tint, no
// animation. The current row comes from overlay_menu.py (forwarded keys).
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

Surface {
    id: col
    property var items: []
    property int current: -1
    property bool focusedColumn: false
    property string openSub: ""            // id of the submenu row shown open
    property real maxHeight: 1080
    property real maxWidth: 1920
    readonly property int rowHeight: Math.round(st.unit * 1.7)
    signal activated(string id, int index)
    signal hoveredRow(int index)

    // Wider when rows carry a second line (the suggested shaders' why), so it reads.
    readonly property bool hasSubLines: items.some((i) => (i.sub || "") !== "")
    implicitWidth: Math.min(maxWidth, Math.max(st.unit * (hasSubLines ? 24 : 13),
                                              rows.implicitWidth + st.gap * 2))
    implicitHeight: Math.min(maxHeight, rows.implicitHeight + st.gap * 2)

    function rowY(i) {
        const it = rep.itemAt(i)
        return it ? it.y + viewport.y - viewport.contentY : 0
    }
    function ensureCurrentVisible() {
        const it = rep.itemAt(current)
        if (!it) return
        let y = viewport.contentY
        if (it.y < y) y = it.y
        else if (it.y + it.height > y + viewport.height)
            y = it.y + it.height - viewport.height
        viewport.contentY = Math.max(0, Math.min(y, viewport.contentHeight - viewport.height))
    }
    onCurrentChanged: Qt.callLater(ensureCurrentVisible)
    onHeightChanged: Qt.callLater(ensureCurrentVisible)
    // Status updates change labels/checks while a mouse press may be held.
    // Keep the delegates when the ordered row identities are unchanged;
    // rebuilding a TapHandler here would discard that press.
    ListModel { id: rowModel }
    onItemsChanged: {
        const sameRows = rowModel.count === items.length && items.every((it, i) => {
            const old = rowModel.get(i)
            return old.id === it.id && old.separator === it.separator
                && old.heading === it.heading
        })
        if (sameRows) {
            for (let i = 0; i < items.length; i++) rowModel.set(i, items[i])
        } else {
            rowModel.clear()
            for (const it of items) rowModel.append(it)
            viewport.contentY = 0
        }
        Qt.callLater(ensureCurrentVisible)
    }
    Flickable {
        id: viewport
        objectName: "menuViewport"
        x: col.st.gap
        y: col.st.gap
        width: col.width - col.st.gap * 2
        height: Math.max(0, col.height - col.st.gap * 2)
        contentWidth: width
        contentHeight: rows.implicitHeight
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        flickableDirection: Flickable.VerticalFlick
        QQC2.ScrollBar.vertical: QQC2.ScrollBar { id: scrollBar }
        WheelHandler {
            onWheel: (event) => {
                const delta = event.pixelDelta.y || event.angleDelta.y / 120 * col.rowHeight * 3
                viewport.contentY = Math.max(0, Math.min(viewport.contentY - delta,
                                              viewport.contentHeight - viewport.height))
                event.accepted = true
            }
        }
        ColumnLayout {
            id: rows
            width: viewport.width - (scrollBar.visible ? scrollBar.width : 0)
            spacing: 0
            onImplicitHeightChanged: Qt.callLater(col.ensureCurrentVisible)

            Repeater {
                id: rep
                model: rowModel
                delegate: Item {
                    id: row
                    required property var model
                    readonly property var modelData: model
                    required property int index
                    readonly property bool sep: !!modelData.separator
                    readonly property bool on: col.current === index && !sep && !!modelData.enabled
                    readonly property bool heading: !!modelData.heading
                    readonly property bool twoLines: !sep && (modelData.sub || "") !== ""
                    Layout.fillWidth: true
                    implicitHeight: sep ? col.st.gapL + 1
                        : (twoLines ? Math.round(col.rowHeight * 0.85) + subLine.implicitHeight + col.st.gap : col.rowHeight)
                    implicitWidth: sep ? 0 : line.implicitWidth + col.st.gapL * 2
                    objectName: "menuRow:" + (modelData.id || "")

                    Rectangle {
                        visible: row.sep
                        anchors.verticalCenter: parent.verticalCenter
                        x: col.st.gapL
                        width: parent.width - col.st.gapL * 2
                        height: 1
                        color: col.st.edge
                    }
                    Rectangle {
                        visible: !row.sep
                        anchors.fill: parent
                        radius: col.st.radius
                        color: row.on ? (col.focusedColumn ? col.st.selected : col.st.hover)
                             : (col.openSub !== "" && col.openSub === row.modelData.id ? col.st.hover : "transparent")
                    }
                    RowLayout {
                        id: line
                        visible: !row.sep
                        anchors.left: parent.left
                        anchors.right: parent.right
                        anchors.top: parent.top
                        height: row.twoLines ? Math.round(col.rowHeight * 0.85) : col.rowHeight
                        anchors.leftMargin: col.st.gapL
                        anchors.rightMargin: col.st.gapL
                        spacing: col.st.gapL
                        readonly property color tint: !row.modelData.enabled ? col.st.textFaint
                            : (row.on ? col.st.text : col.st.textDim)

                        Item {
                            Layout.preferredWidth: Kirigami.Units.iconSizes.small
                            Layout.preferredHeight: Kirigami.Units.iconSizes.small
                            Kirigami.Icon {
                                anchors.fill: parent
                                visible: !!row.modelData.checked
                                source: "checkmark"
                                isMask: true
                                color: col.st.accent
                            }
                        }
                        OvText {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            Layout.maximumWidth: implicitWidth
                            elide: Text.ElideRight
                            text: row.modelData.text || ""
                            color: row.heading ? col.st.accentDim : line.tint
                            mono: row.heading
                            small: row.heading
                            font.letterSpacing: row.heading ? 1 : 0
                            font.capitalization: row.heading ? Font.AllUppercase : Font.MixedCase
                        }
                        OvText {
                            visible: text !== ""
                            text: row.modelData.detail || ""
                            color: col.st.textFaint
                            small: true
                            elide: Text.ElideRight
                            Layout.maximumWidth: col.st.unit * 12
                        }
                        Item { Layout.fillWidth: true; Layout.minimumWidth: col.st.gapL }
                        OvText {
                            visible: text !== ""
                            text: row.modelData.key || ""
                            color: col.st.textFaint
                            mono: true
                            small: true
                        }
                        OvText {
                            visible: !!row.modelData.submenu
                            text: "▸"
                            color: line.tint
                            small: true
                        }
                    }
                    OvText {
                        id: subLine
                        visible: row.twoLines
                        x: col.st.gapL * 2 + Kirigami.Units.iconSizes.small
                        y: Math.round(col.rowHeight * 0.85) - col.st.gap
                        width: row.width - x - col.st.gapL
                        text: row.modelData.sub || ""
                        color: col.st.textFaint
                        small: true
                        elide: Text.ElideRight
                    }
                    HoverHandler {
                        enabled: !row.sep
                        onHoveredChanged: if (hovered) col.hoveredRow(row.index)
                    }
                    TapHandler {
                        enabled: !row.sep && !!row.modelData.enabled
                        onTapped: col.activated(row.modelData.id, row.index)
                    }
                }
            }
        }
    }
}
