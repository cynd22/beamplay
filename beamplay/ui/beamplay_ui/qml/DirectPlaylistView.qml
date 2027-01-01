// The saved list can be played from the library or by logging in on the console.
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

QQC2.Pane {
    id: page
    padding: Kirigami.Units.gridUnit
    readonly property var queue: extras.directList
    readonly property var dataSet: queue.summary
    readonly property var rows: dataSet.rows || []
    readonly property bool editable: !queue.busy && !backend.session.running
    readonly property bool canResume: dataSet.current >= 0 && dataSet.current < rows.length
    readonly property real readingSize: Kirigami.Theme.defaultFont.pointSize + 2
    property double now: Date.now()
    function update() {
        now = Date.now()
        queue.checkHelper()
    }
    Component.onCompleted: { update(); queue.reload() }
    Timer {
        interval: 4000
        running: page.visible && !backend.session.running
        repeat: true
        onTriggered: page.update()
    }

    ColumnLayout {
        anchors.fill: parent
        spacing: Kirigami.Units.largeSpacing

        Kirigami.Heading { text: "Direct playlist"; level: 1 }
        QQC2.Label {
            Layout.fillWidth: true
            wrapMode: Text.Wrap
            font.pointSize: page.readingSize
            text: {
                if (!page.rows.length) return "No videos queued"
                if (!page.canResume) return page.dataSet.finished ? "Playlist finished" : "No available files left"
                const left = page.dataSet.remaining
                const finish = Qt.formatTime(new Date(page.now + left * 1000), Qt.DefaultLocaleShortDate)
                if (page.dataSet.unknown)
                    return "At least " + root.formatTime(left) + " left · Earliest finish " + finish + " · Some lengths unknown"
                return root.formatTime(left) + " left · Ends at " + finish
            }
        }

        Kirigami.InlineMessage {
            objectName: "directHelperHint"
            Layout.fillWidth: true
            visible: !page.queue.helper
            type: Kirigami.MessageType.Information
            text: "No console helper is waiting. Press Ctrl+Alt+F3, log in and run beamplay/scripts/kms-host.sh from the repository.\nFor automatic startup, run sudo beamplay/scripts/install-console-service.sh there. It lets programs running as you open that console without a password: read docs/console-service.md first."
        }
        Kirigami.InlineMessage {
            Layout.fillWidth: true
            visible: page.queue.error !== ""
            type: Kirigami.MessageType.Error
            text: page.queue.error
        }
        Flow {
            Layout.fillWidth: true
            Layout.preferredHeight: childrenRect.height
            spacing: Kirigami.Units.smallSpacing
            QQC2.Button {
                objectName: "directPlay"
                font.pointSize: page.readingSize
                text: page.queue.helper ? (page.dataSet.position > 0 || page.dataSet.current > 0 ? "Resume on console" : "Play on console")
                                        : "Play in a window"
                icon.name: "media-playback-start"
                highlighted: true
                enabled: page.editable && page.canResume
                onClicked: page.queue.play(false, !page.queue.helper)
            }
            QQC2.Button {
                font.pointSize: page.readingSize
                text: "From the top"
                icon.name: "media-skip-backward"
                enabled: page.editable && page.rows.some(row => !row.missing)
                onClicked: page.queue.play(true, !page.queue.helper)
            }
            QQC2.Button {
                font.pointSize: page.readingSize
                text: "Add files…"
                icon.name: "list-add"
                enabled: page.editable
                onClicked: root.openDialog("add_to_playlist")
            }
        }

        QQC2.Label {
            visible: page.queue.busy
            text: "Updating playlist…"
        }
        QQC2.ScrollView {
            Layout.fillHeight: true
            Layout.fillWidth: true
            contentWidth: availableWidth
            ListView {
                id: list
                clip: true
                model: page.rows
                delegate: QQC2.ItemDelegate {
                    id: row
                    required property var modelData
                    required property int index
                    width: ListView.view.width
                    highlighted: index === page.dataSet.current
                    contentItem: RowLayout {
                        spacing: Kirigami.Units.largeSpacing
                        Kirigami.Icon {
                            source: row.highlighted ? "media-playback-start" : row.modelData.watched ? "checkmark" : "video-x-generic"
                            Layout.preferredWidth: Kirigami.Units.iconSizes.smallMedium
                        }
                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 2
                            QQC2.Label {
                                Layout.fillWidth: true
                                elide: Text.ElideMiddle
                                font.pointSize: page.readingSize
                                text: row.modelData.title
                                font.bold: row.highlighted
                            }
                            QQC2.Label {
                                Layout.fillWidth: true
                                elide: Text.ElideRight
                                text: {
                                    let parts = []
                                    if (row.modelData.missing) parts.push("Unavailable")
                                    if (row.modelData.watched) parts.push("Watched")
                                    const spot = row.highlighted ? page.dataSet.position : row.modelData.position
                                    if (row.highlighted || spot > 0) parts.push((row.highlighted ? "Resume at " : "Saved at ") + root.formatTime(spot))
                                    return parts.join(" · ")
                                }
                                visible: text !== ""
                            }
                        }
                        QQC2.Label { font.pointSize: page.readingSize; text: row.modelData.duration > 0 ? root.formatTime(row.modelData.duration) : "Unknown length" }
                        Repeater {
                            model: ["Move up", "Move down", "Remove"]
                            QQC2.ToolButton {
                                required property int index
                                required property string modelData
                                text: modelData
                                icon.name: ["go-up", "go-down", "list-remove"][index]
                                display: QQC2.AbstractButton.IconOnly
                                enabled: page.editable && (index === 2 || (index === 0 ? row.index > 0 : row.index < list.count - 1))
                                onClicked: {
                                    if (index === 2) page.queue.remove(row.index)
                                    else page.queue.move(row.index, row.index + (index === 0 ? -1 : 1))
                                }
                                QQC2.ToolTip.text: text
                                QQC2.ToolTip.visible: hovered
                            }
                        }
                    }
                }
                Kirigami.PlaceholderMessage {
                    anchors.centerIn: parent
                    width: parent.width * 0.85
                    visible: !list.count && !page.queue.busy
                    icon.name: "view-media-playlist"
                    text: "Add a video to get started"
                    explanation: "Choose Add files, or drag files or folders from the browser onto the Direct playlist tab."
                }
            }
        }
    }
    DropArea {
        anchors.fill: parent
        enabled: page.editable
        keys: ["text/uri-list"]
        onDropped: (ev) => { page.queue.add(ev.urls); ev.acceptProposedAction() }
    }
}
