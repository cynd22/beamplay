// Right-click menu for browser rows (one or a selection; videos or folders)
// and playlist rows.
// One instance lives in Main.qml; popupFor() fills it and opens it at the pointer.
import QtQuick
import QtQuick.Controls as QQC2
import org.kde.kirigami as Kirigami

QQC2.Menu {
    id: menu
    property var paths: []
    property int playlistRow: -1          // >= 0: opened on a playlist row
    property bool watched: false
    property string remembered: ""
    readonly property string first: paths.length > 0 ? paths[0] : ""
    readonly property bool inPlaylist: playlistRow >= 0
    readonly property string countText: paths.length > 1 ? " (" + paths.length + ")" : ""

    function popupFor(ps, row) {
        paths = ps
        playlistRow = row === undefined ? -1 : row
        watched = extras.allWatched(ps)
        remembered = ps.length > 0 ? extras.memorySummary(ps[0]) : ""
        popup()
    }

    // Each item calls run(), so tests can drive the same paths.
    function run(what) {
        switch (what) {
        case "play":
            if (inPlaylist) backend.goTo(playlistRow)
            else if (paths.length > 1 || extras.isFolder(first)) extras.openUrls(paths)
            else backend.open(first)
            break
        case "playNext":
            if (inPlaylist) backend.moveToNext(playlistRow)
            else extras.playNext(paths)
            break
        case "direct": extras.directList.add(paths); break
        case "add": extras.enqueuePaths(paths); break
        case "remove": backend.playlist.remove(playlistRow); break
        case "folder": extras.openContainingFolder(first); break
        case "watched": extras.setWatched(paths, !watched); break
        case "nextUnwatched": extras.playNextUnwatched(first); break
        case "forget": extras.forgetFolder(first); break
        }
    }

    QQC2.MenuItem {
        text: menu.paths.length > 1 && !menu.inPlaylist ? "Play" + menu.countText : "Play"
        icon.name: "media-playback-start"
        onTriggered: menu.run("play")
    }
    QQC2.MenuItem {
        text: "Play Next" + menu.countText
        icon.name: "media-playlist-append"
        enabled: !menu.inPlaylist || menu.playlistRow !== backend.playlist.current
        onTriggered: menu.run("playNext")
    }
    QQC2.MenuItem {
        visible: !menu.inPlaylist
        height: visible ? implicitHeight : 0
        text: "Add to Playlist" + menu.countText
        icon.name: "list-add"
        onTriggered: menu.run("add")
    }
    QQC2.MenuItem {
        text: "Add to Direct Playlist" + menu.countText
        icon.name: "video-display"
        enabled: !extras.directList.busy && !backend.session.running
        onTriggered: menu.run("direct")
    }
    QQC2.MenuItem {
        visible: menu.inPlaylist
        height: visible ? implicitHeight : 0
        text: "Remove from Playlist"
        icon.name: "list-remove"
        onTriggered: menu.run("remove")
    }
    QQC2.MenuSeparator {}
    QQC2.MenuItem {
        text: "Open Containing Folder"
        icon.name: "document-open-folder"
        onTriggered: menu.run("folder")
    }
    QQC2.MenuItem {
        text: (menu.watched ? "Mark Unwatched" : "Mark Watched") + menu.countText
        icon.name: menu.watched ? "edit-undo" : "checkmark"
        onTriggered: menu.run("watched")
    }
    QQC2.MenuItem {
        visible: !menu.inPlaylist
        height: visible ? implicitHeight : 0
        text: "Play Next Unwatched in Folder"
        icon.name: "media-skip-forward"
        onTriggered: menu.run("nextUnwatched")
    }
    QQC2.MenuItem {
        text: menu.remembered ? "Forget Remembered Tracks (" + menu.remembered + ")" : "Forget Remembered Tracks"
        icon.name: "edit-clear-history"
        enabled: menu.remembered !== ""
        onTriggered: menu.run("forget")
    }
}
