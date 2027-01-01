// The playlist (bottom right of the library window): drag handle or move
// up/down to reorder, remove, clear.
// The "current" item is what Play / Enter starts; after a file ends the next
// one becomes current but is not started automatically.
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

ColumnLayout {
    id: pl
    spacing: 0
    signal addFilesRequested()

    QQC2.ToolBar {
        Layout.fillWidth: true
        RowLayout {
            anchors.fill: parent
            QQC2.ToolButton {
                text: "Play"
                icon.name: "media-playback-start"
                enabled: backend.playlist.count > 0 && !backend.session.running
                onClicked: backend.playIndex(list.currentIndex >= 0 ? list.currentIndex : Math.max(0, backend.playlist.current))
            }
            QQC2.ToolButton {
                text: "Move Up"
                icon.name: "go-up"
                display: QQC2.AbstractButton.IconOnly
                enabled: list.currentIndex > 0
                onClicked: { backend.playlist.move(list.currentIndex, list.currentIndex - 1); list.currentIndex -= 1 }
                QQC2.ToolTip.text: text
                QQC2.ToolTip.visible: hovered
            }
            QQC2.ToolButton {
                text: "Move Down"
                icon.name: "go-down"
                display: QQC2.AbstractButton.IconOnly
                enabled: list.currentIndex >= 0 && list.currentIndex < backend.playlist.count - 1
                onClicked: { backend.playlist.move(list.currentIndex, list.currentIndex + 1); list.currentIndex += 1 }
                QQC2.ToolTip.text: text
                QQC2.ToolTip.visible: hovered
            }
            QQC2.ToolButton {
                text: "Remove"
                icon.name: "list-remove"
                enabled: list.currentIndex >= 0
                onClicked: backend.playlist.remove(list.currentIndex)
            }
            QQC2.ToolButton {
                text: "Add Files…"
                icon.name: "list-add"
                onClicked: pl.addFilesRequested()
            }
            Item { Layout.fillWidth: true }
            QQC2.ToolButton {
                text: "Clear"
                icon.name: "edit-clear-all"
                enabled: backend.playlist.count > 0
                onClicked: backend.playlist.clear()
            }
        }
    }

    // Where a drop at y (in `list` coordinates) inserts: before the row under
    // it, or after it in the row's lower half; below the last row = the end.
    function insertionRow(y) {
        if (list.count === 0) return 0
        const cy = y + list.contentY
        const idx = list.indexAt(Kirigami.Units.gridUnit, cy)
        if (idx < 0) return cy < 0 ? 0 : list.count
        const it = list.itemAtIndex(idx)
        if (!it) return idx
        return (cy - it.y) > it.height / 2 ? idx + 1 : idx
    }
    // A drop of browser rows (paths) or Dolphin files/folders (URLs) at y.
    function dropAt(y, items) {
        return extras.insertAt(insertionRow(y), items)
    }
    // The y (in `list` coordinates) of the line shown before `row`.
    function indicatorY(row) {
        if (list.count === 0) return 0
        const it = list.itemAtIndex(Math.min(row, list.count - 1))
        if (!it) return row === 0 ? 0 : list.height
        return (row >= list.count ? it.y + it.height : it.y) - list.contentY
    }

    // Ctrl+2: keyboard focus to the list.
    function focusList() { list.forceActiveFocus() }

    // Scene position of row i at a fraction of its height: for tests.
    function rowScenePos(i, frac) {
        list.positionViewAtIndex(i, ListView.Contain)
        const it = list.itemAtIndex(i)
        return it ? it.mapToItem(null, it.width / 2, it.height * frac) : Qt.point(-1, -1)
    }
    function rowHeight() {
        const it = list.itemAtIndex(0)
        return it ? it.height : 0
    }

    Item {
        Layout.fillWidth: true
        Layout.fillHeight: true

    // Right click on empty space below the rows: the File actions.
    MouseArea {
        anchors.fill: parent
        acceptedButtons: Qt.RightButton
        onClicked: root.popupFileMenu()
    }

    QQC2.ScrollView {
        id: scroll
        anchors.fill: parent

        ListView {
            id: list
            objectName: "playlistList"
            model: backend.playlist
            clip: true
            focus: true
            activeFocusOnTab: true
            currentIndex: -1
            keyNavigationEnabled: true

            Kirigami.PlaceholderMessage {
                anchors.centerIn: parent
                width: parent.width - Kirigami.Units.gridUnit * 4
                visible: list.count === 0
                icon.name: "view-media-playlist"
                text: "The playlist is empty"
                explanation: "Open a video in the folder list above: it and the rest of its folder are queued here. Drag rows from the list, or files and folders from Dolphin, here to add them where you drop them."
            }

            Keys.onPressed: (event) => {
                if (event.key === Qt.Key_Return || event.key === Qt.Key_Enter) {
                    backend.goTo(list.currentIndex >= 0 ? list.currentIndex : backend.playlist.current)
                    event.accepted = true
                } else if (event.key === Qt.Key_Menu && list.currentItem) {
                    root.popupItemMenu([list.currentItem.path], list.currentIndex)
                    event.accepted = true
                } else if (event.key === Qt.Key_Delete && list.currentIndex >= 0) {
                    backend.playlist.remove(list.currentIndex)
                    event.accepted = true
                } else if ((event.modifiers & Qt.AltModifier) && event.key === Qt.Key_Up && list.currentIndex > 0) {
                    backend.playlist.move(list.currentIndex, list.currentIndex - 1)
                    list.currentIndex -= 1
                    event.accepted = true
                } else if ((event.modifiers & Qt.AltModifier) && event.key === Qt.Key_Down
                           && list.currentIndex >= 0 && list.currentIndex < list.count - 1) {
                    backend.playlist.move(list.currentIndex, list.currentIndex + 1)
                    list.currentIndex += 1
                    event.accepted = true
                }
            }

            delegate: QQC2.ItemDelegate {
                id: item
                required property int index
                required property string path
                required property string title
                required property string folder
                required property string durationText
                required property bool isCurrent
                required property real progress

                width: ListView.view.width
                highlighted: ListView.isCurrentItem
                onClicked: { list.currentIndex = index; list.forceActiveFocus() }
                // Double-click plays it (`load` into a running player).
                onDoubleClicked: backend.goTo(index)

                MouseArea {
                    anchors.fill: parent
                    acceptedButtons: Qt.RightButton
                    onClicked: {
                        list.currentIndex = item.index
                        root.popupItemMenu([item.path], item.index)
                    }
                }

                contentItem: RowLayout {
                    spacing: Kirigami.Units.largeSpacing
                    // The reorder grip: always shown, full strength, with a hint.
                    Kirigami.ListItemDragHandle {
                        objectName: "dragHandle"
                        listItem: item
                        listView: list
                        onMoveRequested: (oldIndex, newIndex) => backend.playlist.move(oldIndex, newIndex)
                        QQC2.ToolTip.text: "Drag to reorder (Alt+↑/↓)"
                        QQC2.ToolTip.visible: dragHover.hovered
                        QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
                        HoverHandler {
                            id: dragHover
                            cursorShape: Qt.SizeVerCursor
                        }
                    }
                    Kirigami.Icon {
                        source: item.isCurrent ? (backend.session.running ? "media-playback-playing" : "media-playback-start") : ""
                        Layout.preferredWidth: Kirigami.Units.iconSizes.smallMedium
                        Layout.preferredHeight: Kirigami.Units.iconSizes.smallMedium
                    }
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 0
                        QQC2.Label {
                            Layout.fillWidth: true
                            text: item.title
                            elide: Text.ElideRight
                            font.bold: item.isCurrent
                        }
                        QQC2.Label {
                            Layout.fillWidth: true
                            text: item.folder
                            elide: Text.ElideMiddle
                            opacity: 0.7
                            font: Kirigami.Theme.smallFont
                        }
                    }
                    QQC2.ProgressBar {
                        visible: item.progress > 0 && item.progress < 1
                        value: item.progress
                        Layout.preferredWidth: Kirigami.Units.gridUnit * 4
                    }
                    Kirigami.Icon {
                        visible: item.progress >= 1
                        source: "checkmark"
                        Layout.preferredWidth: Kirigami.Units.iconSizes.small
                        Layout.preferredHeight: Kirigami.Units.iconSizes.small
                    }
                    QQC2.Label {
                        text: item.durationText
                        opacity: 0.7
                    }
                    QQC2.ToolButton {
                        icon.name: "list-remove"
                        display: QQC2.AbstractButton.IconOnly
                        text: "Remove"
                        onClicked: backend.playlist.remove(item.index)
                    }
                }
            }
        }
    }

    // Drops: browser rows ("beamplay/cards", paths on the drag source) and
    // Dolphin files/folders (URLs) are inserted where they're dropped; a line
    // shows the spot meanwhile.
    DropArea {
        id: listDrop
        objectName: "playlistDrop"
        anchors.fill: parent
        keys: ["beamplay/cards", "text/uri-list"]
        property int row: -1
        onEntered: (ev) => row = pl.insertionRow(mapToItem(list, ev.x, ev.y).y)
        onPositionChanged: (ev) => row = pl.insertionRow(mapToItem(list, ev.x, ev.y).y)
        onExited: row = -1
        onDropped: (ev) => {
            const items = ev.source && ev.source.beamPaths ? ev.source.beamPaths : ev.urls
            pl.dropAt(mapToItem(list, ev.x, ev.y).y, items)
            row = -1
            ev.acceptProposedAction()
        }
        Rectangle {
            objectName: "dropIndicator"
            visible: listDrop.containsDrag && listDrop.row >= 0
            x: 0
            width: parent.width
            height: 2
            y: Math.max(0, Math.min(parent.height - height, pl.indicatorY(listDrop.row) - 1))
            color: Kirigami.Theme.highlightColor
        }
    }
    }
}
