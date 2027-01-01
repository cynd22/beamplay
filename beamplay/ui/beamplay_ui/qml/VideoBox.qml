// The library window's video box. Always 16:9 (its size comes from layout.py's box());
// the still of the current or remembered spot (stills.py) is letterboxed or
// pillarboxed in it by layout.py's fit(), never stretched. Empty: black with a
// dim title. Below it, "Remembered spot m:ss". Double-click or Enter plays
// (resumes there with `play --start`). The still is hidden while a player
// plays unpaused (it is only grabbed while paused or after an exit).
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

Rectangle {
    id: box
    objectName: "videoBox"
    color: "black"
    activeFocusOnTab: true

    readonly property var session: backend.session
    readonly property bool live: session.connected
    readonly property string shownPath: session.running ? session.path
        : (backend.playlist.current >= 0 ? backend.playlist.currentPath : "")
    readonly property bool wanted: !live || session.paused
    readonly property real spot: {
        if (live || shownPath === "") return 0
        extras.continueItems                // re-read after a save
        return extras.rememberedPosition(shownPath)
    }
    // The picture's rect inside the box: [x, y, w, h].
    readonly property var fitted: extras.layout.fit(width, height, still.implicitWidth, still.implicitHeight)

    function play() {
        if (!session.running && backend.playlist.count > 0) backend.playCurrent()
    }

    Image {
        id: still
        objectName: "nowStill"
        source: {
            if (!box.wanted || box.shownPath === "") return ""
            extras.stills.revision
            return extras.stills.stillFor(box.shownPath)
        }
        visible: status === Image.Ready
        cache: false
        asynchronous: true
        smooth: true
        mipmap: true
        fillMode: Image.Stretch            // sized by fit() below: aspect kept, bars around
        x: box.fitted[0]
        y: box.fitted[1]
        width: box.fitted[2]
        height: box.fitted[3]
    }

    // Empty: black with a dim title.
    QQC2.Label {
        objectName: "videoBoxTitle"
        anchors.centerIn: parent
        width: parent.width - Kirigami.Units.gridUnit * 2
        visible: !still.visible
        horizontalAlignment: Text.AlignHCenter
        wrapMode: Text.Wrap
        maximumLineCount: 3
        elide: Text.ElideRight
        color: "#8c8c8c"
        opacity: 0.8
        font.pointSize: Kirigami.Theme.defaultFont.pointSize * 1.15
        text: box.shownPath !== "" ? root.fileName(box.shownPath)
            : (backend.playlist.count > 0 ? "" : "Nothing playing")
    }

    // Caption: the remembered spot, or what's going on.
    Rectangle {
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        height: caption.implicitHeight + Kirigami.Units.smallSpacing * 2
        color: Qt.rgba(0, 0, 0, 0.6)
        visible: caption.text !== ""
        RowLayout {
            id: caption
            readonly property string text: spotLabel.text + pendingLink.text
            anchors.fill: parent
            anchors.leftMargin: Kirigami.Units.smallSpacing * 2
            anchors.rightMargin: Kirigami.Units.smallSpacing * 2
            QQC2.Label {
                id: spotLabel
                objectName: "boxRememberedSpot"
                Layout.fillWidth: true
                color: "#c8c8c8"
                elide: Text.ElideRight
                text: box.live ? (box.session.paused ? "Paused · fullscreen" : "Playing · fullscreen")
                    : (box.session.running ? "Starting player…"
                       : (box.spot > 0 ? "Remembered spot " + root.formatTime(box.spot) : ""))
            }
            QQC2.Label {
                id: pendingLink
                objectName: "pendingShaderLink"
                visible: text !== ""
                text: extras.saver.pendingExists && !box.session.running ? "Unsaved tuned shader · Save…" : ""
                color: Kirigami.Theme.linkColor
                font.underline: pendingMouse.containsMouse
                MouseArea {
                    id: pendingMouse
                    anchors.fill: parent
                    hoverEnabled: true
                    cursorShape: Qt.PointingHandCursor
                    onClicked: extras.saver.askPending()
                }
            }
        }
    }

    MouseArea {
        anchors.fill: parent
        z: -1
        acceptedButtons: Qt.LeftButton
        onClicked: box.forceActiveFocus()
        onDoubleClicked: box.play()
    }
    Keys.onReturnPressed: box.play()
    Keys.onEnterPressed: box.play()

    // Focus ring (keyboard navigation).
    Rectangle {
        anchors.fill: parent
        color: "transparent"
        border.color: Kirigami.Theme.focusColor
        border.width: box.activeFocus ? 2 : 0
    }
}
