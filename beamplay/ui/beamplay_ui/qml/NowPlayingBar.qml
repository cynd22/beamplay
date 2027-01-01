// Footer: what's playing (or up next) with play/pause, seek (chapter ticks,
// chapter title on hover) and stop.
//
// Overhead (README): status arrives ~10 Hz, but this window usually sits on
// the other monitor. While it isn't the active window the position, time and
// message update at most once a second; while it is, at status rate, with the
// slider rounded to whole pixels so an unchanged picture never repaints.
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

QQC2.ToolBar {
    id: bar
    readonly property var session: backend.session
    readonly property bool live: session.connected
    property bool windowActive: Window.active       // tests override it
    readonly property var chapters: session.chapters
    position: QQC2.ToolBar.Footer

    // Throttled copies of the per-status values.
    property real shownPosition: 0
    property string shownMessage: ""
    property double lastSync: 0
    property int syncs: 0                       // read by the tests
    readonly property int inactiveIntervalMs: 1000

    function sync(force) {
        const now = Date.now()
        if (!force && !bar.windowActive && now - bar.lastSync < bar.inactiveIntervalMs) {
            // Skipped: make sure the last value still shows within the interval.
            if (!trailing.running) {
                trailing.interval = Math.max(1, bar.inactiveIntervalMs - (now - bar.lastSync))
                trailing.start()
            }
            return
        }
        trailing.stop()
        bar.lastSync = now
        const px = Math.max(1, seek.availableWidth)
        const q = Math.max(1, bar.session.duration) / px
        const pos = Math.round(bar.session.position / q) * q
        if (pos !== bar.shownPosition) bar.shownPosition = pos
        const msg = bar.session.message
        if (msg !== bar.shownMessage) bar.shownMessage = msg
        bar.syncs += 1
    }
    Connections {
        target: bar.session
        function onStatusChanged() { bar.sync(false) }
        function onConnectedChanged() { bar.sync(true) }
    }
    onWindowActiveChanged: sync(true)
    Timer {
        id: trailing
        repeat: false
        onTriggered: bar.sync(true)
    }

    function chapterAt(t) {
        let title = ""
        for (let i = 0; i < chapters.length; i++) {
            if (chapters[i].start <= t + 1e-6) title = chapters[i].title || ("Chapter " + (i + 1))
        }
        return title
    }

    RowLayout {
        anchors.fill: parent
        spacing: Kirigami.Units.smallSpacing

        QQC2.ToolButton {
            id: playButton
            objectName: "nowPlayingPlay"
            readonly property bool offersPause: bar.live && !bar.session.paused && !bar.session.eof
            icon.name: offersPause ? "media-playback-pause" : "media-playback-start"
            text: bar.live ? (bar.session.eof ? "Play from the start" : bar.session.paused ? "Resume" : "Pause") : "Play"
            display: QQC2.AbstractButton.IconOnly
            enabled: bar.live || (!bar.session.running && backend.playlist.count > 0)
            // Play with no player resumes at the remembered spot (`play --start`).
            onClicked: {
                if (!bar.live) backend.playCurrent()
                else if (typeof beamOverlay !== "undefined" && beamOverlay) beamOverlay.playPause()
                else bar.session.playPause()
            }
            QQC2.ToolTip.text: text
            QQC2.ToolTip.visible: hovered
        }
        QQC2.ToolButton {
            icon.name: "media-playback-stop"
            text: "Stop"
            display: QQC2.AbstractButton.IconOnly
            enabled: bar.session.running
            // Like Esc: a tuned look is saved first (saver.py).
            onClicked: typeof extras !== "undefined" && extras ? extras.stopPlayback() : bar.session.quit()
            QQC2.ToolTip.text: text
            QQC2.ToolTip.visible: hovered
        }

        // (The still of where the video is up to is in the 16:9 video box
        // above the bar, VideoBox.qml.)
        Item {
            id: still
            readonly property bool hasExtras: typeof extras !== "undefined" && extras !== null
            readonly property string shownPath: bar.session.running ? bar.session.path
                : (backend.playlist.current >= 0 ? backend.playlist.currentPath : "")
        }

        ColumnLayout {
            spacing: 0
            Layout.preferredWidth: Kirigami.Units.gridUnit * 16
            Layout.fillWidth: !bar.live
            QQC2.Label {
                Layout.fillWidth: true
                elide: Text.ElideRight
                font.bold: true
                text: bar.session.running ? root.fileName(bar.session.path)
                    : (backend.playlist.count > 0 && backend.playlist.current >= 0
                       ? "Up next: " + root.fileName(backend.playlist.currentPath) : "Nothing playing")
            }
            QQC2.Label {
                objectName: "nowPlayingStatus"
                // Why the beam is off, when the user didn't turn it off (autobeam.py).
                readonly property string beamOff: still.hasExtras ? extras.autobeam.offText : ""
                Layout.fillWidth: true
                elide: Text.ElideRight
                opacity: 0.7
                font: Kirigami.Theme.smallFont
                text: bar.session.running
                      ? (bar.live ? (beamOff || bar.shownMessage || (bar.session.beam ? "Beam on" : "Beam off")) : "Starting player…")
                      : (bar.session.lastError || "")
                visible: text !== ""
            }
            QQC2.Label {
                objectName: "rememberedSpot"
                readonly property real spot: {
                    if (!still.hasExtras || bar.live || still.shownPath === "") return 0
                    extras.continueItems           // re-read after a save
                    return extras.rememberedPosition(still.shownPath)
                }
                visible: !bar.live && spot > 0
                Layout.fillWidth: true
                elide: Text.ElideRight
                opacity: 0.7
                font: Kirigami.Theme.smallFont
                text: "Remembered spot " + root.formatTime(spot)
            }
        }

        QQC2.Label {
            visible: bar.live
            text: root.formatTime(seek.pressed ? seek.value : bar.shownPosition)
            font.features: { "tnum": 1 }
        }
        QQC2.Slider {
            id: seek
            objectName: "librarySeek"
            visible: bar.live
            Layout.fillWidth: true
            from: 0
            to: Math.max(1, bar.session.duration)
            value: pressed ? value : bar.shownPosition
            onPressedChanged: if (!pressed) bar.session.seekTo(value)

            readonly property real hoverValue: seekHover.hovered && availableWidth > 0
                ? Math.max(0, Math.min(1, (seekHover.point.position.x - leftPadding) / availableWidth)) * (to - from)
                : -1
            HoverHandler { id: seekHover }

            // Chapter ticks over the groove.
            Repeater {
                model: bar.chapters
                Rectangle {
                    required property var modelData
                    visible: modelData.start > seek.from && modelData.start < seek.to
                    x: seek.leftPadding + Math.round(modelData.start / (seek.to - seek.from) * seek.availableWidth)
                    y: seek.topPadding + seek.availableHeight / 2 - height / 2
                    width: 1
                    height: Kirigami.Units.gridUnit * 0.6
                    color: Kirigami.Theme.textColor
                    opacity: 0.45
                }
            }
            QQC2.ToolTip.visible: hoverValue >= 0 && bar.chapters.length > 0
            QQC2.ToolTip.text: hoverValue >= 0 ? bar.chapterAt(hoverValue) + "  ·  " + root.formatTime(hoverValue) : ""
        }
        QQC2.Label {
            visible: bar.live
            text: root.formatTime(bar.session.duration)
            font.features: { "tnum": 1 }
        }
        QQC2.ToolButton {
            visible: bar.live && bar.chapters.length > 0
            icon.name: "media-skip-backward"
            text: "Previous chapter"
            display: QQC2.AbstractButton.IconOnly
            onClicked: if (typeof beamOverlay !== "undefined") beamOverlay.chapter(-1)
                       else bar.session.chapterStep(-1)
            QQC2.ToolTip.text: text
            QQC2.ToolTip.visible: hovered
        }
        QQC2.ToolButton {
            visible: bar.live && bar.chapters.length > 0
            icon.name: "media-skip-forward"
            text: "Next chapter"
            display: QQC2.AbstractButton.IconOnly
            onClicked: if (typeof beamOverlay !== "undefined") beamOverlay.chapter(1)
                       else bar.session.chapterStep(1)
            QQC2.ToolTip.text: text
            QQC2.ToolTip.visible: hovered
        }
        Kirigami.Icon {
            visible: bar.live && bar.session.muted
            source: "audio-volume-muted"
            Layout.preferredWidth: Kirigami.Units.iconSizes.small
            Layout.preferredHeight: Kirigami.Units.iconSizes.small
        }
    }
}
