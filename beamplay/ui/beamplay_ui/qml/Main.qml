// Root of the beamplay library window.
//
// Loaded with QQmlComponent.Asynchronous from app.py: a synchronous load that
// imports org.kde.kirigami deadlocks on the GIL with PySide6/Qt 6.12. Every QML
// module the UI uses is imported HERE so no other file pulls a new plugin in
// later (and possibly synchronously). Keep it that way when adding imports.
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import QtQuick.Dialogs
import org.kde.kirigami as Kirigami

Kirigami.ApplicationWindow {
    id: root

    title: backend.session.running ? fileName(backend.session.path) + " — beamplay" : "beamplay"
    width: Kirigami.Units.gridUnit * 72
    height: Kirigami.Units.gridUnit * 46
    minimumWidth: Kirigami.Units.gridUnit * 30
    minimumHeight: Kirigami.Units.gridUnit * 20
    visible: true

    function fileName(p) {
        const s = String(p || "")
        const base = s.substring(s.lastIndexOf("/") + 1)
        const dot = base.lastIndexOf(".")
        return dot > 0 ? base.substring(0, dot) : base
    }
    function formatTime(t) {
        if (!(t >= 0)) return "0:00"
        t = Math.round(t)
        const h = Math.floor(t / 3600), m = Math.floor((t % 3600) / 60), s = t % 60
        const ss = (s < 10 ? "0" : "") + s
        return h > 0 ? h + ":" + (m < 10 ? "0" : "") + m + ":" + ss : m + ":" + ss
    }

    readonly property int settingsIndex: settingsTab.QQC2.TabBar.index
    readonly property bool onDirectTab: tabs.currentIndex === directTab.QQC2.TabBar.index
    property alias currentTab: tabs.currentIndex

    // Shortcut texts: live from keys.toml through the overlay (Settings →
    // Hotkeys rebinds them), the defaults when there is no overlay (tests).
    readonly property var keyTexts: typeof beamOverlay !== "undefined" && beamOverlay
        ? beamOverlay.keyTexts : extras.defaultKeyTexts
    function keyFor(action) { return root.keyTexts[action] || "" }
    function withKey(text, action) {
        const k = keyFor(action)
        return k ? text + " (" + k + ")" : text
    }

    // ---- File actions: menu bar, toolbar, context menus, fullscreen menu ----
    // Dialogs open through openDialog(); tests turn nativeDialogs off and read
    // lastDialog instead of opening a portal dialog.
    property bool nativeDialogs: true
    property string lastDialog: ""
    function openDialog(kind) {
        lastDialog = kind
        if (!nativeDialogs) return
        switch (kind) {
        case "open_file": openFileDialog.open(); break
        case "open_files": openFilesDialog.open(); break
        case "open_folder": openFolderDialog.open(); break
        case "add_to_playlist": addDialog.open(); break
        }
    }
    // What each dialog does with its result.
    function dialogAccepted(kind, urls) {
        switch (kind) {
        case "open_file":
        case "open_files": extras.openUrls(urls); break
        case "open_folder": if (urls.length > 0) extras.openFolder(urls[0]); break
        case "add_to_playlist":
            if (root.onDirectTab) extras.directList.add(urls)
            else extras.addUrls(urls)
            break
        }
    }
    // A File action by its keymap name (the fullscreen menu and keys use these too).
    function fileAction(kind) {
        if (kind === "settings") tabs.currentIndex = root.settingsIndex
        else if (kind === "quit") extras.requestQuit(true)
        else openDialog(kind)
    }

    QQC2.Action {
        id: actOpenFile
        objectName: "actOpenFile"
        text: "Open File…"
        icon.name: "document-open"
        shortcut: root.keyFor("open_file")
        onTriggered: root.fileAction("open_file")
    }
    QQC2.Action {
        id: actOpenFiles
        objectName: "actOpenFiles"
        text: "Open Files…"
        icon.name: "document-open"
        shortcut: root.keyFor("open_files")
        onTriggered: root.fileAction("open_files")
    }
    QQC2.Action {
        id: actOpenFolder
        objectName: "actOpenFolder"
        text: "Open Folder…"
        icon.name: "folder-open"
        shortcut: root.keyFor("open_folder")
        onTriggered: root.fileAction("open_folder")
    }
    QQC2.Action {
        id: actAddToPlaylist
        objectName: "actAddToPlaylist"
        enabled: !root.onDirectTab || (!extras.directList.busy && !backend.session.running)
        text: "Add to Playlist…"
        icon.name: "list-add"
        shortcut: root.keyFor("add_to_playlist")
        onTriggered: root.fileAction("add_to_playlist")
    }
    QQC2.Action {
        id: actSettings
        objectName: "actSettings"
        text: "Settings"
        icon.name: "configure"
        shortcut: root.keyFor("settings")
        onTriggered: root.fileAction("settings")
    }
    QQC2.Action {
        id: actQuit
        objectName: "actQuit"
        text: "Quit"
        icon.name: "application-exit"
        shortcut: root.keyFor("quit")
        onTriggered: root.fileAction("quit")
    }

    // Right click on empty space in the browser or the playlist.
    QQC2.Menu {
        id: fileContextMenu
        objectName: "fileContextMenu"
        QQC2.MenuItem { action: actOpenFile }
        QQC2.MenuItem { action: actOpenFiles }
        QQC2.MenuItem { action: actOpenFolder }
        QQC2.MenuSeparator {}
        QQC2.MenuItem { action: actAddToPlaylist }
    }
    function popupFileMenu() { fileContextMenu.popup() }

    // Right click on a browser row (or a selection) or a playlist row.
    ItemMenu {
        id: itemMenu
        objectName: "itemMenu"
    }
    function popupItemMenu(paths, playlistRow) { itemMenu.popupFor(paths, playlistRow) }

    // ---- dragging browser rows (an internal drag; see FolderView) ----
    property var dragPaths: []
    function startCardDrag(paths, scenePos) {
        dragPaths = paths
        moveCardDrag(scenePos)
        dragProxy.Drag.active = true
    }
    function moveCardDrag(scenePos) {
        dragProxy.x = scenePos.x - dragProxy.width / 2
        dragProxy.y = scenePos.y - dragProxy.height / 2
    }
    function endCardDrag(drop) {
        if (!dragProxy.Drag.active) return
        if (drop) dragProxy.Drag.drop()
        dragProxy.Drag.active = false
        dragPaths = []
    }
    function cardDragCanceled() { endCardDrag(false) }
    readonly property bool cardDragging: dragPaths.length > 0

    // Rename / delete a custom shader (View ▸ Shaders, Settings → Picture).
    function renameShader(path, title) { renamePrompt.ask(path, title) }
    function deleteShader(path, title) { deletePrompt.ask(path, title) }
    // The shader editor (ShaderEditor.qml) on path ("" = My config).
    function editShader(path) { shaderEditorDialog.edit(path) }

    pageStack.globalToolBar.style: Kirigami.ApplicationHeaderStyle.None
    pageStack.initialPage: Kirigami.Page {
        id: mainPage
        padding: 0
        title: "beamplay"
        globalToolBarStyle: Kirigami.ApplicationHeaderStyle.None
        // Keys no control here used go to the player's keymap (overlay_input.py).
        Keys.onPressed: (event) => {
            if (!root.onDirectTab && typeof beamOverlay !== "undefined")
                event.accepted = beamOverlay.libraryKey(event.key, event.modifiers, event.text, event.isAutoRepeat)
        }

        // A real menu bar (File, View) over the toolbar. Inside the page
        // header, not ApplicationWindow.menuBar, which Kirigami overlaps
        // with the page header.
        header: ColumnLayout {
            spacing: 0
            QQC2.MenuBar {
                id: menuBar
                objectName: "menuBar"
                Layout.fillWidth: true
                QQC2.Menu {
                    id: fileMenu
                    objectName: "fileMenu"
                    title: "&File"
                    QQC2.MenuItem { action: actOpenFile }
                    QQC2.MenuItem { action: actOpenFiles }
                    QQC2.MenuItem { action: actOpenFolder }
                    QQC2.MenuSeparator {}
                    QQC2.MenuItem { action: actAddToPlaylist }
                    QQC2.MenuSeparator {}
                    QQC2.Menu {
                        id: recentMenu
                        objectName: "recentMenu"
                        title: "Recent"
                        icon.name: "document-open-recent"
                        enabled: extras.recentItems.length > 0
                        Instantiator {
                            model: extras.recentItems
                            delegate: QQC2.MenuItem {
                                required property var modelData
                                text: modelData.title + "  —  " + modelData.folder
                                onTriggered: backend.open(modelData.path)
                            }
                            onObjectAdded: (index, object) => recentMenu.insertItem(index, object)
                            onObjectRemoved: (index, object) => recentMenu.removeItem(object)
                        }
                    }
                    QQC2.MenuSeparator {}
                    QQC2.MenuItem { action: actSettings }
                    QQC2.MenuItem { action: actQuit }
                }
                QQC2.Menu {
                    objectName: "viewMenu"
                    title: "&View"
                    QQC2.MenuItem {
                        text: "Folders and Playlist"
                        icon.name: "folder-videos"
                        checkable: true
                        checked: tabs.currentIndex === 0
                        onTriggered: tabs.currentIndex = 0
                    }
                    QQC2.MenuItem {
                        text: "Direct playlist"
                        icon.name: "video-display"
                        checkable: true
                        checked: root.onDirectTab
                        onTriggered: tabs.currentIndex = directTab.QQC2.TabBar.index
                    }
                    QQC2.MenuItem {
                        text: "Settings"
                        icon.name: "configure"
                        checkable: true
                        checked: tabs.currentIndex === root.settingsIndex
                        onTriggered: tabs.currentIndex = root.settingsIndex
                    }
                    QQC2.MenuSeparator {}
                    QQC2.MenuItem {
                        objectName: "directDisplayMenu"
                        text: "Direct display (skip the desktop)"
                        icon.name: "video-display"
                        checkable: true
                        checked: backend.directDisplay
                        onTriggered: { backend.setDirectDisplay(checked); checked = Qt.binding(() => backend.directDisplay) }
                    }
                    QQC2.MenuSeparator {}
                    // Shaders: Custom (the user's: the top level inline, each
                    // subfolder a submenu), Suggested #1-9 with their key
                    // number and "More suggested" for #10 on, My config, then
                    // All by folder; every item's why/description is its
                    // tooltip. Rename/Delete for the custom ones. Choosing one
                    // while a player runs switches it live (`look`);
                    // "(restart)" items restart the player only when chosen
                    // again (shaders.py).
                    QQC2.Menu {
                        id: shadersMenu
                        objectName: "shadersMenu"
                        title: "Shaders"
                        icon.name: "color-management"
                        function indexOf(item) {
                            for (let i = 0; i < count; i++) if (itemAt(i) === item) return i
                            return count
                        }
                        QQC2.MenuItem { id: customHeading; text: "Custom"; enabled: false }
                        QQC2.MenuItem {
                            id: customNone
                            text: extras.shaders.customItems.length === 0 ? "None yet: tune, then Save as shader…" : ""
                            enabled: false
                            height: text !== "" ? implicitHeight : 0
                            visible: text !== ""
                        }
                        QQC2.MenuSeparator { id: suggestedSep }
                        QQC2.MenuItem { id: suggestedHeading; text: "Suggested"; enabled: false }
                        QQC2.MenuSeparator { id: mySep }
                        QQC2.MenuItem {
                            objectName: "shaderItem:"
                            text: "My config (config.toml)" + (extras.shaders.myConfigRestart ? "  (restart)" : "")
                            checkable: true
                            checked: extras.shaders.myConfigChecked
                            onTriggered: extras.shaders.choose("")
                        }
                        QQC2.MenuItem { id: allHeading; text: "All"; enabled: false }
                        QQC2.MenuSeparator { id: manageSep }
                        QQC2.MenuItem {
                            objectName: "editShaderMenu"
                            text: "Edit Shader…"
                            icon.name: "document-edit"
                            onTriggered: root.editShader(extras.shaders.activePath)
                        }
                        QQC2.Menu {
                            id: renameMenu
                            objectName: "renameShaderMenu"
                            title: "Rename Custom Shader"
                            icon.name: "edit-rename"
                            enabled: extras.shaders.customItems.length > 0
                            Instantiator {
                                model: extras.shaders.customItems
                                delegate: QQC2.MenuItem {
                                    required property var modelData
                                    text: modelData.label + "…"
                                    onTriggered: root.renameShader(modelData.path, modelData.title)
                                }
                                onObjectAdded: (index, object) => renameMenu.insertItem(index, object)
                                onObjectRemoved: (index, object) => renameMenu.removeItem(object)
                            }
                        }
                        QQC2.Menu {
                            id: deleteMenu
                            objectName: "deleteShaderMenu"
                            title: "Delete Custom Shader"
                            icon.name: "edit-delete"
                            enabled: extras.shaders.customItems.length > 0
                            Instantiator {
                                model: extras.shaders.customItems
                                delegate: QQC2.MenuItem {
                                    required property var modelData
                                    text: modelData.label + "…"
                                    onTriggered: root.deleteShader(modelData.path, modelData.title)
                                }
                                onObjectAdded: (index, object) => deleteMenu.insertItem(index, object)
                                onObjectRemoved: (index, object) => deleteMenu.removeItem(object)
                            }
                        }
                        Instantiator {
                            model: extras.shaders.customTopItems
                            delegate: ShaderMenuItem {}
                            onObjectAdded: (index, object) => shadersMenu.insertItem(shadersMenu.indexOf(customHeading) + 1 + index, object)
                            onObjectRemoved: (index, object) => shadersMenu.removeItem(object)
                        }
                        // A custom subfolder: a submenu after the top-level ones.
                        Instantiator {
                            model: extras.shaders.customFolderItems
                            delegate: QQC2.Menu {
                                id: customFolderMenu
                                required property var modelData
                                objectName: "customFolderMenu:" + modelData.id
                                title: modelData.label
                                Instantiator {
                                    model: customFolderMenu.modelData.items
                                    delegate: ShaderMenuItem {}
                                    onObjectAdded: (index, object) => customFolderMenu.insertItem(index, object)
                                    onObjectRemoved: (index, object) => customFolderMenu.removeItem(object)
                                }
                            }
                            onObjectAdded: (index, object) => shadersMenu.insertMenu(shadersMenu.indexOf(suggestedSep), object)
                            onObjectRemoved: (index, object) => shadersMenu.removeMenu(object)
                        }
                        Instantiator {
                            model: extras.shaders.suggestedItems
                            delegate: ShaderMenuItem {}
                            onObjectAdded: (index, object) => shadersMenu.insertItem(shadersMenu.indexOf(suggestedHeading) + 1 + index, object)
                            onObjectRemoved: (index, object) => shadersMenu.removeItem(object)
                        }
                        // Suggested #10 on (no number key): one submenu, only when there are any.
                        Instantiator {
                            model: extras.shaders.moreSuggestedItems.length > 0 ? 1 : 0
                            delegate: QQC2.Menu {
                                id: moreMenu
                                objectName: "moreSuggestedMenu"
                                title: "More suggested"
                                Instantiator {
                                    model: extras.shaders.moreSuggestedItems
                                    delegate: ShaderMenuItem {}
                                    onObjectAdded: (index, object) => moreMenu.insertItem(index, object)
                                    onObjectRemoved: (index, object) => moreMenu.removeItem(object)
                                }
                            }
                            onObjectAdded: (index, object) => shadersMenu.insertMenu(shadersMenu.indexOf(mySep), object)
                            onObjectRemoved: (index, object) => shadersMenu.removeMenu(object)
                        }
                        Instantiator {
                            model: extras.shaders.groupItems
                            delegate: QQC2.Menu {
                                id: groupMenu
                                required property var modelData
                                title: modelData.label
                                Instantiator {
                                    model: groupMenu.modelData.items
                                    delegate: ShaderMenuItem { namePrefix: "allShaderItem:" }
                                    onObjectAdded: (index, object) => groupMenu.insertItem(index, object)
                                    onObjectRemoved: (index, object) => groupMenu.removeItem(object)
                                }
                            }
                            onObjectAdded: (index, object) => shadersMenu.insertMenu(shadersMenu.indexOf(manageSep), object)
                            onObjectRemoved: (index, object) => shadersMenu.removeMenu(object)
                        }
                    }
                    QQC2.MenuSeparator {}
                    // The newest player log ($XDG_STATE_HOME/beamplay/logs), xdg-open.
                    QQC2.MenuItem {
                        objectName: "openPlayerLog"
                        text: "Open player log"
                        icon.name: "text-x-log"
                        onTriggered: extras.openPlayerLog()
                    }
                    // The same log with names withheld, and the system's details.
                    QQC2.MenuItem {
                        objectName: "makeReport"
                        text: "Make a problem report"
                        icon.name: "tools-report-bug"
                        onTriggered: extras.makeReport()
                    }
                }
            }
            QQC2.ToolBar {
                Layout.fillWidth: true
                RowLayout {
                    anchors.fill: parent
                    spacing: Kirigami.Units.smallSpacing

                    // Folders (with the playlist and the video box) | Settings.
                    QQC2.TabBar {
                        id: tabs
                        Layout.fillHeight: true
                        QQC2.TabButton {
                            text: backend.playlist.count > 0 ? "Folders · Playlist (" + backend.playlist.count + ")" : "Folders"
                            icon.name: "folder-videos"
                            width: implicitWidth
                        }
                        QQC2.TabButton {
                            id: directTab
                            objectName: "directPlaylistTab"
                            text: "Direct playlist"
                            icon.name: "video-display"
                            width: implicitWidth
                            DropArea {
                                anchors.fill: parent
                                keys: ["beamplay/cards", "text/uri-list"]
                                enabled: !extras.directList.busy && !backend.session.running
                                onDropped: (ev) => {
                                    extras.directList.add(ev.source && ev.source.beamPaths ? ev.source.beamPaths : ev.urls)
                                    tabs.currentIndex = directTab.QQC2.TabBar.index
                                    ev.acceptProposedAction()
                                }
                            }
                        }
                        QQC2.TabButton {
                            id: settingsTab
                            objectName: "settingsTab"
                            text: "Settings"
                            icon.name: "configure"
                            width: implicitWidth
                        }
                    }
                    Item { Layout.fillWidth: true }
                    // The one switch for how films reach the monitor (docs/kms.md).
                    QQC2.Switch {
                        objectName: "directSwitch"
                        visible: !root.onDirectTab
                        text: "Direct display"
                        checked: backend.directDisplay
                        onToggled: { backend.setDirectDisplay(checked); checked = Qt.binding(() => backend.directDisplay) }
                        QQC2.ToolTip.text: "Recommended with the beam on. Skips the desktop: beamplay takes the monitor and hands each refresh straight to the display. The beam needs a new picture every refresh, and this leaves more time to deliver it. Nothing else can show on that monitor while it plays; Esc comes back."
                        QQC2.ToolTip.visible: hovered
                        QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
                    }
                    QQC2.ToolSeparator { visible: !root.onDirectTab }
                    QQC2.ToolButton {
                        objectName: "toolOpen"
                        visible: !root.onDirectTab
                        action: actOpenFile
                        text: "Open"
                        QQC2.ToolTip.text: root.withKey("Open a file and queue the rest of its folder", "open_file")
                        QQC2.ToolTip.visible: hovered
                        QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
                    }
                    QQC2.ToolButton {
                        objectName: "toolOpenFolder"
                        visible: !root.onDirectTab
                        action: actOpenFolder
                        text: "Open Folder"
                        QQC2.ToolTip.text: root.withKey("Play a whole folder in order", "open_folder")
                        QQC2.ToolTip.visible: hovered
                        QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
                    }
                    QQC2.ToolButton {
                        objectName: "toolAdd"
                        visible: !root.onDirectTab
                        action: actAddToPlaylist
                        text: "Add to Playlist"
                        QQC2.ToolTip.text: root.withKey("Add files to the end of the playlist", "add_to_playlist")
                        QQC2.ToolTip.visible: hovered
                        QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
                    }
                    QQC2.ToolSeparator { visible: !root.onDirectTab }
                    QQC2.ToolButton {
                        objectName: "toolSettings"
                        visible: !root.onDirectTab
                        action: actSettings
                        display: QQC2.AbstractButton.IconOnly
                        QQC2.ToolTip.text: root.withKey("Settings", "settings")
                        QQC2.ToolTip.visible: hovered
                        QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
                    }
                }
            }
        }

        Item {
            anchors.fill: parent

            // The layout (layout.py): the folder browser on top, a draggable
            // splitter (its position is remembered), the 16:9 video box and
            // the playlist below; narrow windows stack the box above the list.
            QQC2.SplitView {
                id: mainSplit
                objectName: "mainSplit"
                anchors.fill: parent
                orientation: Qt.Vertical
                visible: tabs.currentIndex === 0
                readonly property real fraction: extras.layout.splitFraction
                // The browser's share of the height (set, not bound: the
                // handle drag sets the preferred height itself). Dragging the
                // handle saves the new share when it ends; a resize keeps it.
                function applyFraction() {
                    if (!resizing && height > 0)
                        folderView.QQC2.SplitView.preferredHeight = Math.round(height * fraction)
                }
                onHeightChanged: applyFraction()
                onFractionChanged: applyFraction()
                Component.onCompleted: applyFraction()
                onResizingChanged: if (!resizing && height > 0) extras.layout.setSplitFraction(folderView.height / height)
                // The divider: a highlight-coloured rule in a wider grab area.
                handle: Item {
                    implicitHeight: Kirigami.Units.smallSpacing * 3
                    Rectangle {
                        anchors.verticalCenter: parent.verticalCenter
                        width: parent.width
                        height: 2
                        color: Kirigami.Theme.highlightColor
                        opacity: parent.QQC2.SplitHandle.pressed || parent.QQC2.SplitHandle.hovered ? 1 : 0.65
                    }
                    HoverHandler { cursorShape: Qt.SplitVCursor }
                }

                FolderView {
                    id: folderView
                    objectName: "folderView"
                    QQC2.SplitView.minimumHeight: Math.round(mainSplit.height * extras.layout.minFraction)
                    QQC2.SplitView.maximumHeight: Math.round(mainSplit.height * extras.layout.maxFraction)
                }

                Item {
                    id: bottom
                    objectName: "bottomPane"
                    QQC2.SplitView.fillHeight: true
                    readonly property bool stacked: width < extras.layout.stackBelow
                    readonly property int gap: Kirigami.Units.largeSpacing
                    // [w, h] of the 16:9 box for the space it has.
                    readonly property var boxSize: stacked
                        ? extras.layout.box(width - gap * 2, (height - gap * 2) * 0.5, true)
                        : extras.layout.box(width - gap * 2, height - gap * 2, false)

                    VideoBox {
                        id: videoBox
                        x: bottom.stacked ? Math.round((bottom.width - width) / 2) : bottom.gap
                        y: bottom.gap
                        width: bottom.boxSize[0]
                        height: bottom.boxSize[1]
                    }
                    PlaylistView {
                        id: playlistView
                        objectName: "playlistView"
                        x: bottom.stacked ? 0 : videoBox.x + videoBox.width + bottom.gap
                        y: bottom.stacked ? videoBox.y + videoBox.height + bottom.gap : bottom.gap
                        width: bottom.width - x
                        height: bottom.height - y
                        onAddFilesRequested: root.openDialog("add_to_playlist")
                    }
                }
            }
            Loader {
                anchors.fill: parent
                active: root.onDirectTab
                asynchronous: true
                source: "DirectPlaylistView.qml"
            }
            SettingsView {
                id: settingsView
                anchors.fill: parent
                visible: tabs.currentIndex === root.settingsIndex
            }
        }

        footer: NowPlayingBar { visible: !root.onDirectTab }
    }

    Shortcut {
        sequences: ["Ctrl+1"]
        onActivated: { tabs.currentIndex = 0; folderView.focusList() }
    }
    Shortcut {
        sequences: ["Ctrl+2"]
        onActivated: { tabs.currentIndex = 0; playlistView.focusList() }
    }
    Shortcut {
        sequences: ["Ctrl+3", StandardKey.Preferences]
        onActivated: tabs.currentIndex = root.settingsIndex
    }

    readonly property var videoFilters: ["Videos (*.mkv *.mp4 *.m4v *.webm *.avi *.mov *.ts *.m2ts *.mts *.mpg *.mpeg *.ogv *.ogm *.wmv *.flv *.vob *.3gp)", "All files (*)"]
    FileDialog {
        id: openFileDialog
        title: "Open a video"
        fileMode: FileDialog.OpenFile
        nameFilters: root.videoFilters
        onAccepted: root.dialogAccepted("open_file", [selectedFile])
    }
    FileDialog {
        id: openFilesDialog
        title: "Open videos"
        fileMode: FileDialog.OpenFiles
        nameFilters: root.videoFilters
        onAccepted: root.dialogAccepted("open_files", selectedFiles)
    }
    FolderDialog {
        id: openFolderDialog
        title: "Open a folder of videos"
        onAccepted: root.dialogAccepted("open_folder", [selectedFolder])
    }
    FileDialog {
        id: addDialog
        title: "Add videos to the playlist"
        fileMode: FileDialog.OpenFiles
        nameFilters: root.videoFilters
        onAccepted: root.dialogAccepted("add_to_playlist", selectedFiles)
    }

    // Files dropped from Dolphin outside the playlist are opened (or added, if
    // the player is running). The playlist has its own drop area, on top of
    // this one (z), that inserts at the drop position; browser rows dragged
    // inside the window carry "beamplay/cards" and never reach this one.
    DropArea {
        id: drop
        anchors.fill: parent
        z: -1
        keys: ["text/uri-list"]
        onDropped: (ev) => {
            if (!ev.hasUrls) return
            extras.dropUrls(ev.urls)
            ev.acceptProposedAction()
        }
    }
    Item {
        anchors.fill: parent
        z: 999
        visible: drop.containsDrag
        Rectangle {
            anchors.fill: parent
            color: Qt.rgba(Kirigami.Theme.highlightColor.r, Kirigami.Theme.highlightColor.g,
                           Kirigami.Theme.highlightColor.b, 0.15)
            border.color: Kirigami.Theme.highlightColor
            border.width: 2
            Kirigami.Heading {
                anchors.centerIn: parent
                text: backend.session.running ? "Drop to add to the playlist" : "Drop to play"
            }
        }
    }

    // The drag cue for browser rows: follows the pointer; its Drag reaches the
    // Playlist tab and list drop areas (key "beamplay/cards").
    Rectangle {
        id: dragProxy
        objectName: "dragProxy"
        readonly property var beamPaths: root.dragPaths
        visible: Drag.active
        z: 1000
        width: dragLabel.implicitWidth + Kirigami.Units.largeSpacing * 2
        height: dragLabel.implicitHeight + Kirigami.Units.smallSpacing * 2
        radius: Kirigami.Units.cornerRadius
        color: Kirigami.Theme.highlightColor
        opacity: 0.9
        Drag.keys: ["beamplay/cards"]
        Drag.hotSpot.x: width / 2
        Drag.hotSpot.y: height / 2
        QQC2.Label {
            id: dragLabel
            anchors.centerIn: parent
            color: Kirigami.Theme.highlightedTextColor
            text: root.dragPaths.length === 1 ? root.fileName(root.dragPaths[0])
                : root.dragPaths.length + " videos"
        }
    }

    Connections {
        target: extras
        function onRaiseRequested() { root.raiseWindow() }
    }

    Connections {
        target: backend
        function onNotice(text) {
            root.showPassiveNotification(text, "long")
        }
    }

    // Esc in fullscreen (overlay.py back_to_library): the player saves the
    // position (and a tuned look, saver.py) and quits; once it has exited this
    // window comes up with the still of that spot. Nothing raises or
    // activates a window while the player is fullscreen: it would take the
    // focus from the player and let Plasma's panels over it.
    // Closing the window (Alt+F4) and Quit go through extras.requestQuit,
    // which asks "Save your shader changes?" first when the look was tuned.
    onClosing: (close) => {
        close.accepted = false
        extras.requestQuit(true)
    }
    readonly property bool overlayFullscreen: typeof beamOverlay !== "undefined" && beamOverlay
        ? beamOverlay.fullscreenActive : false
    function raiseWindow() {
        if (root.overlayFullscreen) return
        if (root.visibility === Window.Minimized) root.showNormal()
        root.show()
        root.raise()
        root.requestActivate()
    }
    onActiveChanged: if (typeof beamOverlay !== "undefined" && beamOverlay) beamOverlay.setLibraryActive(active)
    Component.onCompleted: if (typeof beamOverlay !== "undefined" && beamOverlay) beamOverlay.setLibraryActive(active)
    Connections {
        target: typeof beamOverlay !== "undefined" ? beamOverlay : null
        ignoreUnknownSignals: true      // no overlay (tests): target is null
        function onRaiseLibrary() { root.raiseWindow() }
        function onQuitRequested() { root.askQuit() }
        // A File action from the fullscreen menu or keys: the player has
        // quit already; the dialog opens here, never over the player.
        function onFileDialogRequested(kind) {
            root.raiseWindow()
            root.fileAction(kind)
        }
    }
    // Esc in this window asks "Quit beamplay?"; it never
    // quits by itself, and Ctrl+Q / Alt+F4 quit without asking. A Shortcut,
    // not Keys: the page stack swallows Esc before it reaches mainPage's key
    // handler. An open menu or dialog takes Esc first (it blocks or overrides
    // the shortcut), a text field being edited loses focus first, and with
    // one of our prompts up the shortcut is off so its own Esc (= Cancel) wins.
    function askQuit() {
        if (!quitPrompt.opened && !savePrompt.visible) quitPrompt.open()
    }
    Shortcut {
        objectName: "quitShortcut"
        sequences: ["Esc"]
        enabled: !quitPrompt.visible && !savePrompt.visible
                 && !renamePrompt.visible && !deletePrompt.visible
                 && !shaderEditorDialog.visible
        onActivated: {
            // A text field being edited (Settings): Esc leaves the field first.
            const f = root.activeFocusItem
            if ((f instanceof TextInput || f instanceof TextEdit) && !f.readOnly) {
                f.focus = false
                return
            }
            // `back` (Esc, pinned) through the keymap; no overlay (tests): directly.
            if (typeof beamOverlay !== "undefined" && beamOverlay)
                beamOverlay.libraryKey(Qt.Key_Escape, 0, "", false)
            else
                root.askQuit()
        }
    }
    Kirigami.PromptDialog {
        id: quitPrompt
        objectName: "quitPrompt"
        readonly property bool playing: backend.session.running
        title: "Quit beamplay?"
        subtitle: playing ? "A player is running." : ""
        standardButtons: QQC2.Dialog.Cancel
        customFooterActions: [
            Kirigami.Action {
                text: "Stop playback"
                icon.name: "media-playback-stop"
                visible: quitPrompt.playing
                enabled: quitPrompt.playing
                onTriggered: { quitPrompt.close(); extras.stopPlayback() }
            },
            Kirigami.Action {
                text: "Quit"
                icon.name: "application-exit"
                onTriggered: { quitPrompt.close(); extras.requestQuit(true) }
            }
        ]
        // Cancel is the default; Esc and Enter cancel, never quit.
        onOpened: {
            const cancel = standardButton(QQC2.Dialog.Cancel)
            if (cancel) cancel.forceActiveFocus()
        }
        // Enter presses the focused button (Cancel unless Tab moved it); the
        // buttons only take Space by themselves. Inside the dialog: a modal
        // popup blocks the window's shortcuts.
        Shortcut {
            sequences: ["Return", "Enter"]
            enabled: quitPrompt.opened
            onActivated: {
                const b = root.activeFocusItem
                if (b instanceof QQC2.AbstractButton && b.enabled) b.click()
                else quitPrompt.reject()
            }
        }
    }

    // "Save your shader changes?" (saver.py): after Esc it opens once the
    // player is gone (the look was saved before it quit); for a quit from
    // this window it opens while the player still runs. Cancel keeps the
    // tuned look (after Esc: the next start in that folder resumes with it;
    // for a quit: the app stays open).
    Kirigami.Dialog {
        id: savePrompt
        objectName: "savePrompt"
        readonly property var saver: extras.saver
        title: "Save your shader changes?"
        padding: Kirigami.Units.largeSpacing
        standardButtons: QQC2.Dialog.NoButton
        closePolicy: QQC2.Popup.CloseOnEscape
        // answered: the saver closed its prompt (sync below), so closing the
        // dialog is not a Cancel. A button only asks the saver; the dialog
        // closes when the saver's prompt does. A refused save keeps the
        // prompt, so a later Esc must still cancel it, and an Esc the saver
        // can't take yet (a save in flight) reopens the dialog: a closed
        // dialog over an open prompt would swallow every later Quit.
        property bool answered: false
        function sync() {
            if (saver.promptOpen && !opened) {
                nameField.text = saver.promptName
                answered = false
                open()
            } else if (!saver.promptOpen && opened) {
                answered = true
                close()
            }
        }
        function answer(what) {
            if (what === "save") saver.promptSave(nameField.text)
            else if (what === "discard") saver.promptDiscard()
            else saver.promptCancel()
        }
        onClosed: {
            if (!answered) answer("cancel")
            if (saver.promptOpen) Qt.callLater(() => {
                if (saver.promptOpen && !savePrompt.opened) { answered = false; savePrompt.open() }
            })
        }
        onOpened: { nameField.forceActiveFocus(); nameField.selectAll() }
        Connections {
            target: extras.saver
            function onPromptChanged() { savePrompt.sync() }
        }
        Component.onCompleted: sync()

        ColumnLayout {
            spacing: Kirigami.Units.largeSpacing
            QQC2.Label {
                Layout.fillWidth: true
                Layout.preferredWidth: Kirigami.Units.gridUnit * 24
                wrapMode: Text.Wrap
                text: "You tuned the picture with the tune tools. Save it as a custom shader (Shaders ▸ Custom); the base shaders are never changed."
            }
            RowLayout {
                QQC2.Label { text: "Name:" }
                QQC2.TextField {
                    id: nameField
                    objectName: "saveName"
                    Layout.fillWidth: true
                    onAccepted: savePrompt.answer("save")
                }
            }
            RowLayout {
                Layout.alignment: Qt.AlignRight
                QQC2.Button {
                    objectName: "saveSave"
                    text: "Save"
                    icon.name: "document-save"
                    enabled: nameField.text.trim() !== ""
                    onClicked: savePrompt.answer("save")
                }
                QQC2.Button {
                    objectName: "saveDiscard"
                    text: "Don't save"
                    icon.name: "edit-delete"
                    onClicked: savePrompt.answer("discard")
                }
                QQC2.Button {
                    objectName: "saveCancel"
                    text: "Cancel"
                    icon.name: "dialog-cancel"
                    onClicked: savePrompt.answer("cancel")
                }
            }
        }
    }

    ShaderEditor { id: shaderEditorDialog }

    Kirigami.PromptDialog {
        id: renamePrompt
        objectName: "renamePrompt"
        title: "Rename shader"
        property string path: ""
        function ask(p, t) { path = p; renameField.text = t; open(); renameField.forceActiveFocus(); renameField.selectAll() }
        standardButtons: QQC2.Dialog.Ok | QQC2.Dialog.Cancel
        onAccepted: if (renameField.text.trim() !== "") extras.shaders.renameCustom(path, renameField.text)
        QQC2.TextField {
            id: renameField
            objectName: "renameField"
            onAccepted: renamePrompt.accept()
        }
    }

    Kirigami.PromptDialog {
        id: deletePrompt
        objectName: "deletePrompt"
        property string path: ""
        property string name: ""
        function ask(p, t) { path = p; name = t; open() }
        title: "Delete shader?"
        subtitle: "“" + name + "” will be deleted. Folders that used it go back to the default shader."
        standardButtons: QQC2.Dialog.Cancel
        customFooterActions: [
            Kirigami.Action {
                text: "Delete"
                icon.name: "edit-delete"
                onTriggered: { deletePrompt.close(); extras.shaders.deleteCustom(deletePrompt.path) }
            }
        ]
    }
}
