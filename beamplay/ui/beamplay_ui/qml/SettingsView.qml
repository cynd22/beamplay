// Settings. The player binary is the shell's own (library.db); Playback/Audio/Subtitles/Display/Window/Advanced read and write the
// user keys of config.toml through `beamplay config get/set` (PROTOCOL.md
// sections 3-4, config_client.py), never a shader and never the file itself.
// Picture is read-only: the active shader, "Save as my config" (copies its
// look keys into config.toml), the default shader and the custom shaders.
// Source (SourcePage.qml) is the shell's: the default deband / deflicker
// and the Custom strength's numbers, in library.db.
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

QQC2.ScrollView {
    id: settings
    contentWidth: availableWidth
    QQC2.ScrollBar.horizontal.policy: QQC2.ScrollBar.AlwaysOff

    readonly property var cfg: extras.config
    readonly property int labelWidth: Kirigami.Units.gridUnit * 10

    Component.onCompleted: if (!cfg.loaded && !cfg.loading) cfg.reload()

    component Section: ColumnLayout {
        property alias title: heading.text
        default property alias content: body.data
        Layout.fillWidth: true
        spacing: Kirigami.Units.smallSpacing
        Kirigami.Heading {
            id: heading
            level: 3
            Layout.topMargin: Kirigami.Units.largeSpacing
        }
        Kirigami.Separator { Layout.fillWidth: true }
        ColumnLayout {
            id: body
            Layout.fillWidth: true
            spacing: Kirigami.Units.largeSpacing
        }
    }
    component Note: QQC2.Label {
        Layout.fillWidth: true
        Layout.leftMargin: settings.labelWidth + Kirigami.Units.largeSpacing
        wrapMode: Text.Wrap
        opacity: 0.7
    }
    component ConfigFields: ColumnLayout {
        id: cf
        required property string section
        Layout.fillWidth: true
        spacing: Kirigami.Units.largeSpacing
        Repeater {
            model: { settings.cfg.revision; return settings.cfg.fields(cf.section) }
            delegate: ConfigField {
                required property var modelData
                spec: modelData
                labelWidth: settings.labelWidth
            }
        }
    }
    component LabeledRow: RowLayout {
        property alias label: lbl.text
        default property alias content: inner.data
        spacing: Kirigami.Units.largeSpacing
        Layout.fillWidth: true
        QQC2.Label {
            id: lbl
            horizontalAlignment: Text.AlignRight
            Layout.preferredWidth: settings.labelWidth
            Layout.alignment: Qt.AlignTop
        }
        RowLayout {
            id: inner
            Layout.fillWidth: true
        }
    }

    ColumnLayout {
        width: settings.availableWidth - Kirigami.Units.gridUnit * 2
        x: Kirigami.Units.gridUnit
        spacing: Kirigami.Units.largeSpacing

        Section {
            title: "Player"
            LabeledRow {
                label: "beamplay binary:"
                QQC2.TextField {
                    id: binField
                    Layout.preferredWidth: Kirigami.Units.gridUnit * 24
                    text: backend.binarySetting
                    placeholderText: "default: beamplay next to ui/, else PATH"
                    onEditingFinished: if (text !== backend.binarySetting) backend.setBinarySetting(text)
                }
                Item { Layout.fillWidth: true }
            }
            LabeledRow {
                label: "Using:"
                QQC2.Label {
                    text: backend.binary
                    opacity: 0.7
                    elide: Text.ElideMiddle
                    Layout.fillWidth: true
                }
            }
            LabeledRow {
                label: "Config file:"
                QQC2.Label {
                    text: settings.cfg.path ? settings.cfg.path + (settings.cfg.exists ? "" : " (not created yet)") : (settings.cfg.loading ? "Loading…" : "—")
                    elide: Text.ElideMiddle
                    Layout.fillWidth: true
                }
                QQC2.BusyIndicator {
                    running: settings.cfg.loading && !backend.session.running
                    visible: running
                    Layout.preferredHeight: Kirigami.Units.iconSizes.smallMedium
                    Layout.preferredWidth: Layout.preferredHeight
                }
                QQC2.ToolButton {
                    icon.name: "view-refresh"
                    text: "Reload"
                    display: QQC2.AbstractButton.IconOnly
                    onClicked: settings.cfg.reload()
                    QQC2.ToolTip.text: "Read the config again"
                    QQC2.ToolTip.visible: hovered
                }
            }
            LabeledRow {
                label: "End of a file:"
                QQC2.CheckBox {
                    objectName: "autoplayNext"
                    text: "Play next episode automatically (uses seamless load)"
                    checked: backend.autoplayNext
                    onToggled: backend.setAutoplayNext(checked)
                }
                Item { Layout.fillWidth: true }
            }
            Note {
                text: "Only when the player can switch files in place. If it can't (an older player, or a different frame rate), playback stops at the end instead of restarting the player: the window would flash."
            }
            Kirigami.InlineMessage {
                Layout.fillWidth: true
                type: Kirigami.MessageType.Error
                visible: settings.cfg.error !== ""
                text: settings.cfg.error
            }
            Note {
                visible: settings.cfg.loaded
                text: "These pages edit only your config.toml, checked and saved by the player (beamplay config set, which keeps the file's comments). They apply from the next file you start. The look (beam, grille, brightness…) belongs to the shader: tune it in the player's tune mode (T) and save it as a custom shader, or edit it with Edit shader… on the Picture page."
            }
        }

        Section {
            title: "Playback"
            LabeledRow {
                label: "Beam:"
                QQC2.CheckBox {
                    objectName: "autoBeam"
                    text: "Beam on automatically"
                    checked: extras.autobeam.enabled
                    onToggled: extras.autobeam.setEnabled(checked)
                }
                Item { Layout.fillWidth: true }
            }
            Note {
                text: "The player always starts with the beam off. With this on, the shell turns it on once the display timing allows, once per start, at about 50 flashes a second or faster. Slower rates wait for B. Turning it off with B keeps it off until you turn it on again."
            }
            LabeledRow {
                label: "Display:"
                QQC2.CheckBox {
                    objectName: "directDisplay"
                    text: "Play in direct display mode (no desktop in the way)"
                    checked: backend.directDisplay
                    onToggled: backend.setDirectDisplay(checked)
                }
                Item { Layout.fillWidth: true }
            }
            Note {
                objectName: "directDisplayNote"
                property string ready: ""
                onVisibleChanged: if (visible) ready = backend.directReady()
                Component.onCompleted: ready = backend.directReady()
                text: "Recommended with the beam on. Skips the desktop: beamplay takes the monitor and hands each refresh straight to the display. The beam needs a new picture every refresh, and this leaves more time to deliver it. Nothing else can show on that monitor while it plays; Esc comes back.
"
                    + (ready === "service" ? "Ready: the console service starts by itself."
                    : ready === "host" ? "Ready: a console helper is waiting."
                    : "Not set up yet, so films play in a window. Run sudo beamplay/scripts/install-console-service.sh once from the repository. It lets programs running as you open that console without a password: read docs/console-service.md first.")
            }
            LabeledRow {
                label: "Notifications:"
                QQC2.CheckBox {
                    objectName: "holdNotifications"
                    text: "Hold desktop notifications while playing"
                    checked: extras.notifications.enabled
                    onToggled: extras.notifications.setEnabled(checked)
                }
                Item { Layout.fillWidth: true }
            }
            Note {
                text: "On by default. On KDE Plasma, holds notifications until the player exits, including while paused. Turn it off to receive notifications during playback."
            }
            ConfigFields { section: "playback"; visible: settings.cfg.loaded }
        }

        Section {
            title: "Picture"
            LabeledRow {
                label: "Active shader:"
                QQC2.Label {
                    objectName: "activeShader"
                    text: extras.shaders.activeLabel
                    font.bold: true
                    elide: Text.ElideRight
                    Layout.fillWidth: true
                }
            }
            LabeledRow {
                label: ""
                QQC2.Button {
                    objectName: "saveAsMyConfig"
                    text: "Save as my config"
                    icon.name: "document-save-as"
                    enabled: extras.shaders.activePath !== "" && !settings.cfg.loading
                    onClicked: settings.cfg.saveAsMyConfig(extras.shaders.activePath, extras.shaders.activeLabel)
                    QQC2.ToolTip.text: "Copy this shader's look keys into config.toml (output, audio and display stay yours). Then “My config” plays with that look."
                    QQC2.ToolTip.visible: hovered
                    QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
                }
                QQC2.Button {
                    objectName: "editShader"
                    text: "Edit shader…"
                    icon.name: "document-edit"
                    onClicked: root.editShader(extras.shaders.activePath)
                    QQC2.ToolTip.text: "Open the shader editor on this shader (a base shader opens read-only, with Duplicate as custom…)"
                    QQC2.ToolTip.visible: hovered
                    QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
                }
                Item { Layout.fillWidth: true }
            }
            LabeledRow {
                label: "Default shader:"
                QQC2.ComboBox {
                    id: presetBox
                    objectName: "shaderBox"
                    model: settings.cfg.presetNames
                    currentIndex: settings.cfg.presetIndex
                    onActivated: (i) => settings.cfg.setPresetIndex(i)
                    Layout.preferredWidth: Kirigami.Units.gridUnit * 18
                }
                Item { Layout.fillWidth: true }
            }
            Note {
                objectName: "shaderWhy"
                visible: text !== ""
                text: settings.cfg.presetWhy
            }
            Note {
                text: "For folders you haven't picked a shader for (✎ = yours, ★ = suggested). A shader is applied over your config.toml (play --look): it never changes output, audio or display keys, and the base shaders are never edited. “My config” plays config.toml's own look. The Shaders menus (View, and the right-click menu while playing) switch it live and remember it per folder."
            }
            Repeater {
                model: extras.shaders.customItems
                delegate: LabeledRow {
                    required property var modelData
                    required property int index
                    label: index === 0 ? "Custom shaders:" : ""
                    QQC2.Label {
                        text: modelData.label
                        elide: Text.ElideRight
                        Layout.fillWidth: true
                        Layout.maximumWidth: Kirigami.Units.gridUnit * 18
                    }
                    QQC2.ToolButton {
                        objectName: "editCustom:" + modelData.path
                        icon.name: "document-edit"
                        text: "Edit…"
                        onClicked: root.editShader(modelData.path)
                        Accessible.name: "Edit " + modelData.title
                    }
                    QQC2.ToolButton {
                        icon.name: "edit-rename"
                        text: "Rename…"
                        onClicked: root.renameShader(modelData.path, modelData.title)
                    }
                    QQC2.ToolButton {
                        icon.name: "edit-delete"
                        text: "Delete…"
                        onClicked: root.deleteShader(modelData.path, modelData.title)
                    }
                    Item { Layout.fillWidth: true }
                }
            }
            Note {
                visible: extras.shaders.customItems.length === 0
                text: "No custom shaders yet. Tune the picture while playing (T), then Save as shader…; quitting with unsaved tuning asks for a name."
            }
        }

        Section {
            title: "Source"
            SourcePage { objectName: "sourcePage"; labelWidth: settings.labelWidth }
        }

        Section {
            title: "Audio"
            visible: settings.cfg.loaded
            ConfigFields { section: "audio" }
            AudioOffsetsPage { labelWidth: settings.labelWidth }
        }

        Section {
            title: "Subtitles"
            ConfigFields { section: "subtitles"; visible: settings.cfg.loaded }
            Note {
                visible: { settings.cfg.revision; return settings.cfg.fields("subtitles").length === 0 }
                text: "The player has no subtitle settings yet: it uses the same-name .ass/.ssa sidecar, else the default embedded track."
            }
        }

        Section {
            title: "Remembered per folder"
            Note {
                text: "Changing the audio or subtitle track, the audio offset, the shader or the source fixes (deband, deflicker) while playing is remembered for the file's folder and used for the other files there. The offset is kept as a correction on top of the device's offset (Audio above)."
            }
            Repeater {
                model: extras.rememberedFolders
                delegate: LabeledRow {
                    required property var modelData
                    required property int index
                    label: index === 0 ? "Folders:" : ""
                    ColumnLayout {
                        spacing: 0
                        Layout.fillWidth: true
                        QQC2.Label {
                            text: modelData.name
                            elide: Text.ElideMiddle
                            Layout.fillWidth: true
                        }
                        QQC2.Label {
                            text: modelData.summary
                            opacity: 0.7
                            font: Kirigami.Theme.smallFont
                            Layout.fillWidth: true
                            elide: Text.ElideRight
                        }
                    }
                    QQC2.Button {
                        text: "Forget"
                        icon.name: "edit-clear-history"
                        onClicked: extras.forgetFolder(modelData.folder)
                        QQC2.ToolTip.text: modelData.folder
                        QQC2.ToolTip.visible: hovered
                    }
                }
            }
            Note {
                visible: extras.rememberedFolders.length === 0
                text: "Nothing remembered yet."
            }
        }

        Section {
            title: "Display"
            visible: settings.cfg.loaded
            OutputPage { labelWidth: settings.labelWidth }
            ConfigFields { section: "display" }
        }

        Section {
            title: "Window (plain beamplay play only)"
            visible: settings.cfg.loaded
            ConfigFields { section: "window" }
        }

        Section {
            title: "Hotkeys"
            StepsPage { labelWidth: settings.labelWidth }
            HotkeysPage { labelWidth: settings.labelWidth }
        }

        Section {
            title: "Advanced"
            visible: settings.cfg.loaded
            QQC2.Button {
                id: advToggle
                objectName: "advancedToggle"
                checkable: true
                text: checked ? "Hide advanced keys" : "Show advanced keys (" + settings.cfg.advancedKeys.length + ")"
                icon.name: checked ? "arrow-up" : "arrow-down"
                Layout.leftMargin: settings.labelWidth + Kirigami.Units.largeSpacing
            }
            Loader {
                // AdvancedConfig imports nothing Main.qml doesn't, so a plain
                // Loader is fine (see the async-load rule in README.md).
                active: advToggle.checked
                visible: active
                asynchronous: true
                Layout.fillWidth: true
                sourceComponent: AdvancedConfig { labelWidth: settings.labelWidth }
            }
        }

        Item { Layout.preferredHeight: Kirigami.Units.gridUnit }
    }
}
