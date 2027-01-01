// The folder browser (top of the library window; browser.py): Places on the
// left (Home, drives, recent folders, Continue watching), the path bar and a
// Dolphin-like list of the folder's subfolders, then its videos.
//
// Keys in the list: ↑/↓ Home/End PageUp/PageDown move, Enter or a
// double-click opens a folder or plays a video (with the rest of its folder
// queued after it), Backspace or Alt+↑ goes up, Alt+← back, Ctrl+A selects the
// videos, Menu opens the item menu. Click selects, Ctrl+click toggles,
// Shift+click selects a range. Rows (or the selection) drag onto the playlist.
// Keys the list doesn't use go to the player's keymap (Main.qml).
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

Item {
    id: fv
    readonly property var model: extras.browser.model
    property var selection: []            // selected rows
    property int anchorIndex: -1          // Shift+click range start
    readonly property alias currentIndex: list.currentIndex

    function isSelected(i) { return selection.indexOf(i) >= 0 }
    function select(i) {
        const n = list.count
        if (n === 0) { selection = []; return }
        i = Math.max(0, Math.min(n - 1, i))
        list.currentIndex = i
        selection = [i]
        anchorIndex = i
        list.positionViewAtIndex(i, ListView.Contain)
    }
    function clickSelect(i, modifiers) {
        if (modifiers & Qt.ShiftModifier && anchorIndex >= 0) {
            const lo = Math.min(anchorIndex, i), hi = Math.max(anchorIndex, i)
            const out = (modifiers & Qt.ControlModifier) ? selection.slice() : []
            for (let k = lo; k <= hi; k++) if (out.indexOf(k) < 0) out.push(k)
            selection = out
        } else if (modifiers & Qt.ControlModifier) {
            const out = selection.slice()
            const k = out.indexOf(i)
            if (k >= 0) out.splice(k, 1)
            else out.push(i)
            selection = out
            anchorIndex = i
        } else {
            selection = [i]
            anchorIndex = i
        }
        list.currentIndex = i
    }
    function selectAllVideos() {
        const out = []
        for (let i = 0; i < list.count; i++) if (fv.model.kindAt(i) === "file") out.push(i)
        selection = out
    }
    function selectedPaths() {
        return selection.slice().sort((a, b) => a - b).map(i => fv.model.pathAt(i)).filter(p => p)
    }
    // What a drag or the item menu acts on: the selection if row i is in it.
    function pathsFor(i) {
        return isSelected(i) ? selectedPaths() : [fv.model.pathAt(i)]
    }
    // Enter / double-click: a folder opens, a video plays (its later folder
    // siblings queued after it, backend.open).
    function activate(i) {
        const kind = fv.model.kindAt(i)
        if (kind === "dir") fv.model.setFolder(fv.model.pathAt(i))
        else if (kind === "file") backend.open(fv.model.pathAt(i))
    }
    function goUp() { fv.model.up() }
    function focusList() { list.forceActiveFocus() }
    // Scene position of row i's centre (scrolls it into view): for tests.
    // Scene position of the Places row named name ("place:<path>",
    // "continue:<path>"), or (-1, -1): for tests.
    function placeScenePos(name) {
        for (let i = 0; i < placesColumn.children.length; i++) {
            const c = placesColumn.children[i]
            if (c.objectName === name && c.visible) return c.mapToItem(null, c.width / 2, c.height / 2)
        }
        return Qt.point(-1, -1)
    }
    function rowScenePos(i) {
        list.positionViewAtIndex(i, ListView.Contain)
        const it = list.itemAtIndex(i)
        return it ? it.mapToItem(null, it.width / 2, it.height / 2) : Qt.point(-1, -1)
    }

    Connections {
        target: fv.model
        function onListed() {
            fv.selection = []
            fv.anchorIndex = -1
            list.currentIndex = fv.model.selectIndex
            if (list.currentIndex >= 0) {
                fv.selection = [list.currentIndex]
                fv.anchorIndex = list.currentIndex
                list.positionViewAtIndex(list.currentIndex, ListView.Contain)
            }
        }
    }

    RowLayout {
        anchors.fill: parent
        spacing: 0

        // ---- Places ----
        QQC2.ScrollView {
            id: placesScroll
            objectName: "browserPlaces"
            Layout.fillHeight: true
            Layout.preferredWidth: Math.min(Kirigami.Units.gridUnit * 14, fv.width * 0.3)
            QQC2.ScrollBar.horizontal.policy: QQC2.ScrollBar.AlwaysOff
            ColumnLayout {
                id: placesColumn
                width: placesScroll.availableWidth
                spacing: 0
                Kirigami.ListSectionHeader { text: "Places"; Layout.fillWidth: true }
                Repeater {
                    model: extras.browser.places
                    delegate: PlaceItem {
                        required property var modelData
                        objectName: "place:" + modelData.path
                        Layout.fillWidth: true
                        text: modelData.name
                        icon.name: modelData.icon
                        tip: modelData.path
                        highlighted: fv.model.folder === modelData.path
                        onClicked: fv.model.setFolder(modelData.path)
                    }
                }
                Kirigami.ListSectionHeader {
                    text: "Recent folders"
                    visible: extras.browser.recentFolders.length > 0
                    Layout.fillWidth: true
                }
                Repeater {
                    model: extras.browser.recentFolders
                    delegate: PlaceItem {
                        required property var modelData
                        Layout.fillWidth: true
                        text: modelData.name
                        icon.name: modelData.icon
                        tip: modelData.path
                        highlighted: fv.model.folder === modelData.path
                        onClicked: fv.model.setFolder(modelData.path)
                    }
                }
                Kirigami.ListSectionHeader {
                    text: "Continue watching"
                    visible: extras.continueItems.length > 0
                    Layout.fillWidth: true
                }
                // A click shows the file in its folder; a double-click plays
                // it from the remembered spot.
                Repeater {
                    model: extras.continueItems
                    delegate: PlaceItem {
                        required property var modelData
                        objectName: "continue:" + modelData.path
                        Layout.fillWidth: true
                        text: modelData.title
                        subtitle: modelData.folder
                        icon.name: "media-playback-start"
                        tip: modelData.path
                        progress: modelData.progress
                        onClicked: { fv.model.show(modelData.path); list.forceActiveFocus() }
                        onDoubleClicked: backend.open(modelData.path)
                    }
                }
                Item { Layout.fillHeight: true }
            }
        }
        Kirigami.Separator { Layout.fillHeight: true }

        ColumnLayout {
            Layout.fillWidth: true
            Layout.fillHeight: true
            spacing: 0

            // ---- path bar ----
            RowLayout {
                Layout.fillWidth: true
                Layout.margins: Kirigami.Units.smallSpacing
                spacing: Kirigami.Units.smallSpacing
                QQC2.ToolButton {
                    objectName: "browserBack"
                    icon.name: "go-previous"
                    text: "Back"
                    display: QQC2.AbstractButton.IconOnly
                    enabled: fv.model.canBack
                    onClicked: fv.model.back()
                    QQC2.ToolTip.text: "Back (Alt+←)"
                    QQC2.ToolTip.visible: hovered
                    QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
                }
                QQC2.ToolButton {
                    objectName: "browserUp"
                    icon.name: "go-up"
                    text: "Up"
                    display: QQC2.AbstractButton.IconOnly
                    enabled: fv.model.canUp
                    onClicked: fv.model.up()
                    QQC2.ToolTip.text: "Up a folder (Backspace, Alt+↑)"
                    QQC2.ToolTip.visible: hovered
                    QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
                }
                QQC2.TextField {
                    id: pathField
                    objectName: "browserPath"
                    Layout.fillWidth: true
                    text: fv.model.folder
                    selectByMouse: true
                    // Enter goes there; a path that isn't a folder puts the
                    // current one back.
                    onAccepted: {
                        if (!fv.model.setFolder(text)) text = Qt.binding(() => fv.model.folder)
                        list.forceActiveFocus()
                    }
                    onActiveFocusChanged: if (!activeFocus) text = Qt.binding(() => fv.model.folder)
                }
                QQC2.ToolButton {
                    icon.name: "view-refresh"
                    text: "Reload"
                    display: QQC2.AbstractButton.IconOnly
                    onClicked: fv.model.refresh()
                    QQC2.ToolTip.text: text
                    QQC2.ToolTip.visible: hovered
                    QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
                }
            }
            Kirigami.Separator { Layout.fillWidth: true }

            Item {
                Layout.fillWidth: true
                Layout.fillHeight: true

                // Right click on empty space: the File actions.
                MouseArea {
                    anchors.fill: parent
                    acceptedButtons: Qt.RightButton
                    onClicked: root.popupFileMenu()
                }

                Kirigami.PlaceholderMessage {
                    anchors.centerIn: parent
                    width: parent.width - Kirigami.Units.gridUnit * 4
                    // "Loading…" only for a slow folder (no flash for a quick one).
                    visible: list.count === 0 && (!fv.model.loading || slowLoad.slow)
                    icon.name: fv.model.error ? "dialog-warning" : "folder-videos"
                    text: fv.model.error ? fv.model.error
                        : fv.model.loading ? "Loading…" : "No folders or videos here"
                    Timer {
                        id: slowLoad
                        property bool slow: false
                        interval: 400
                        running: fv.model.loading
                        onRunningChanged: if (running) slow = false
                        onTriggered: slow = true
                    }
                }

                QQC2.ScrollView {
                    anchors.fill: parent
                    QQC2.ScrollBar.horizontal.policy: QQC2.ScrollBar.AlwaysOff
                    ListView {
                        id: list
                        objectName: "browserList"
                        model: fv.model
                        clip: true
                        focus: true
                        activeFocusOnTab: true
                        currentIndex: -1
                        reuseItems: true
                        highlightMoveDuration: 0
                        Component.onCompleted: forceActiveFocus()
                        onCurrentIndexChanged: fv.model.noteCurrent(currentIndex)

                        // The window takes Backspace / Alt+Left as "back"
                        // shortcuts; in the list they mean up / back a folder.
                        Keys.onShortcutOverride: (event) => {
                            const alt = event.modifiers & Qt.AltModifier
                            if ((event.key === Qt.Key_Backspace && !event.modifiers)
                                || (alt && (event.key === Qt.Key_Up || event.key === Qt.Key_Left)))
                                event.accepted = true
                        }
                        Keys.onPressed: (event) => {
                            const alt = event.modifiers & Qt.AltModifier
                            const page = Math.max(1, Math.floor(list.height / Math.max(1, Kirigami.Units.gridUnit * 2)))
                            const cur = list.currentIndex
                            if (event.key === Qt.Key_A && (event.modifiers & Qt.ControlModifier)) {
                                fv.selectAllVideos()
                            } else if (event.key === Qt.Key_Backspace || (alt && event.key === Qt.Key_Up)) {
                                fv.goUp()
                            } else if (alt && event.key === Qt.Key_Left) {
                                fv.model.back()
                            } else if (event.modifiers & (Qt.AltModifier | Qt.ControlModifier)) {
                                return
                            } else {
                                switch (event.key) {
                                case Qt.Key_Down: fv.select(cur < 0 ? 0 : cur + 1); break
                                case Qt.Key_Up: fv.select(cur < 0 ? 0 : cur - 1); break
                                case Qt.Key_Home: fv.select(0); break
                                case Qt.Key_End: fv.select(list.count - 1); break
                                case Qt.Key_PageDown: fv.select(cur + page); break
                                case Qt.Key_PageUp: fv.select(cur - page); break
                                case Qt.Key_Return:
                                case Qt.Key_Enter:
                                    if (cur < 0) return
                                    fv.activate(cur)
                                    break
                                case Qt.Key_Menu:
                                    if (cur >= 0) root.popupItemMenu(fv.pathsFor(cur), -1)
                                    else root.popupFileMenu()
                                    break
                                default: return
                                }
                            }
                            event.accepted = true
                        }

                        delegate: QQC2.ItemDelegate {
                            id: row
                            required property int index
                            required property string name
                            required property string path
                            required property string kind
                            required property string title
                            required property real progress
                            required property bool watched
                            objectName: "entry:" + name
                            width: ListView.view.width
                            highlighted: fv.isSelected(index)
                            hoverEnabled: true
                            QQC2.ToolTip.text: path
                            QQC2.ToolTip.visible: hovered && !mouse.dragging && nameLabel.truncated
                            QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay

                            MouseArea {
                                id: mouse
                                anchors.fill: parent
                                z: 10
                                acceptedButtons: Qt.LeftButton | Qt.RightButton
                                preventStealing: true
                                property point pressAt
                                property bool dragging: false
                                function scene(m) { return mouse.mapToItem(null, m.x, m.y) }
                                onPressed: (m) => {
                                    pressAt = Qt.point(m.x, m.y)
                                    dragging = false
                                    list.forceActiveFocus()
                                    if (m.button === Qt.RightButton && !fv.isSelected(row.index))
                                        fv.clickSelect(row.index, 0)
                                }
                                onPositionChanged: (m) => {
                                    if (!(m.buttons & Qt.LeftButton)) return
                                    if (!dragging) {
                                        const d = Math.abs(m.x - pressAt.x) + Math.abs(m.y - pressAt.y)
                                        if (d < Qt.styleHints.startDragDistance) return
                                        dragging = true
                                        if (!fv.isSelected(row.index)) fv.clickSelect(row.index, 0)
                                        root.startCardDrag(fv.pathsFor(row.index), scene(m))
                                    } else {
                                        root.moveCardDrag(scene(m))
                                    }
                                }
                                onReleased: if (dragging) { dragging = false; root.endCardDrag(true) }
                                onCanceled: if (dragging) { dragging = false; root.cardDragCanceled() }
                                onClicked: (m) => {
                                    if (m.button === Qt.RightButton) root.popupItemMenu(fv.pathsFor(row.index), -1)
                                    else fv.clickSelect(row.index, m.modifiers)
                                }
                                onDoubleClicked: (m) => { if (m.button === Qt.LeftButton) fv.activate(row.index) }
                            }

                            contentItem: RowLayout {
                                spacing: Kirigami.Units.largeSpacing
                                Kirigami.Icon {
                                    source: row.kind === "file" ? "video-x-generic" : "folder"
                                    Layout.preferredWidth: Kirigami.Units.iconSizes.smallMedium
                                    Layout.preferredHeight: Kirigami.Units.iconSizes.smallMedium
                                }
                                QQC2.Label {
                                    id: nameLabel
                                    Layout.fillWidth: true
                                    text: row.name
                                    elide: Text.ElideMiddle
                                }
                                QQC2.ProgressBar {
                                    visible: row.kind === "file" && !row.watched && row.progress > 0
                                    value: row.progress
                                    Layout.preferredWidth: Kirigami.Units.gridUnit * 4
                                }
                                Kirigami.Icon {
                                    visible: row.watched
                                    source: "checkmark"
                                    Layout.preferredWidth: Kirigami.Units.iconSizes.small
                                    Layout.preferredHeight: Kirigami.Units.iconSizes.small
                                    QQC2.ToolTip.text: "Watched"
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
