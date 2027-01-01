// Settings → Source: the default source fixes (deband, deflicker) for every
// folder, and the numbers behind the Custom strength (source_fixes.py,
// stored in library.db). A folder's own choice from the Source menu while
// playing wins over the default; "Use default for this folder" goes back.
// They apply at once, also in a running player (`source`).
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

ColumnLayout {
    id: page
    readonly property var src: extras.source
    readonly property var defs: src.defaultSettings
    property int labelWidth: Kirigami.Units.gridUnit * 10
    spacing: Kirigami.Units.largeSpacing
    Layout.fillWidth: true

    function strengthIndex(id) {
        for (let i = 0; i < src.strengths.length; i++)
            if (src.strengths[i].id === id) return i
        return 1
    }

    component Row: RowLayout {
        property alias label: lbl.text
        default property alias content: inner.data
        spacing: Kirigami.Units.largeSpacing
        Layout.fillWidth: true
        QQC2.Label {
            id: lbl
            horizontalAlignment: Text.AlignRight
            Layout.preferredWidth: page.labelWidth
        }
        RowLayout {
            id: inner
            Layout.fillWidth: true
        }
    }
    component Note: QQC2.Label {
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        wrapMode: Text.Wrap
        opacity: 0.7
    }

    QQC2.Label {
        text: "Default for all folders"
        font.bold: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        Accessible.role: Accessible.Heading
    }
    Repeater {
        model: [{ kind: "deband", label: "Deband" }, { kind: "deflicker", label: "Deflicker" }]
        delegate: Row {
            id: fixRow
            required property var modelData
            label: modelData.label + ":"
            // Three states, not a checkbox: "Not set" leaves the fix to the
            // shader, "Off" turns it off over a shader that turns it on.
            QQC2.ComboBox {
                objectName: "sourceDefault_" + fixRow.modelData.kind
                readonly property var states: ["unset", "off", "on"]
                model: ["Not set (the shader decides)", "Off", "On"]
                currentIndex: Math.max(0, states.indexOf(page.defs[fixRow.modelData.kind + "_state"]))
                onActivated: (i) => page.src.setDefaultState(fixRow.modelData.kind, states[i])
                Layout.preferredWidth: Kirigami.Units.gridUnit * 13
                Accessible.name: fixRow.modelData.label + " by default"
            }
            QQC2.ComboBox {
                objectName: "sourceStrength_" + fixRow.modelData.kind
                enabled: page.defs[fixRow.modelData.kind + "_state"] !== "off"
                model: page.src.strengths
                textRole: "label"
                currentIndex: page.strengthIndex(page.defs[fixRow.modelData.kind + "_strength"])
                onActivated: (i) => page.src.setDefault(fixRow.modelData.kind + "_strength", page.src.strengths[i].id)
                Layout.preferredWidth: Kirigami.Units.gridUnit * 8
                Accessible.name: fixRow.modelData.label + " strength"
            }
            Item { Layout.fillWidth: true }
        }
    }
    Row {
        label: ""
        QQC2.Button {
            objectName: "sourceClearDefault"
            text: "No default"
            icon.name: "edit-clear"
            enabled: page.defs.set.length > 0
            onClicked: page.src.clearDefault()
            QQC2.ToolTip.text: "Folders without their own choice play with what the shader says (all base shaders: both off)"
            QQC2.ToolTip.visible: hovered
            QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
        }
        Item { Layout.fillWidth: true }
    }
    Note {
        text: "Deband smooths banding and blocking in flat dark areas (mpv's deband); deflicker evens out film-scan exposure flicker. They fix the file, not the tube, so they sit on top of the shader. The Source menu (right-click while playing) turns them on or off for the playing file's folder, and that wins over this default; picking a strength there also turns the fix on."
    }
    Row {
        label: "This folder:"
        visible: page.src.folderName !== ""
        QQC2.Label {
            objectName: "sourceFolder"
            text: page.src.folderName + (page.src.folderOwn ? " (its own choice)" : " (the default)")
            elide: Text.ElideMiddle
            Layout.fillWidth: true
        }
        QQC2.Button {
            objectName: "sourceUseDefault"
            text: "Use default for this folder"
            enabled: page.src.folderOwn
            onClicked: page.src.useDefault()
        }
    }

    QQC2.Label {
        text: "Custom strength"
        font.bold: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        Accessible.role: Accessible.Heading
    }
    Repeater {
        objectName: "sourceCustomRows"
        model: page.src.customFields
        delegate: ColumnLayout {
            id: numRow
            required property var modelData
            property string error: ""
            spacing: 0
            Layout.fillWidth: true
            Row {
                label: numRow.modelData.label + ":"
                QQC2.TextField {
                    objectName: "sourceCustom_" + numRow.modelData.key
                    text: page.src.customNumbers[numRow.modelData.key] || ""
                    Layout.preferredWidth: Kirigami.Units.gridUnit * 6
                    Accessible.name: numRow.modelData.label
                    onEditingFinished: numRow.error = page.src.setCustom(numRow.modelData.key, text)
                }
                QQC2.Label {
                    text: numRow.modelData.unit
                    opacity: 0.7
                }
                Item { Layout.fillWidth: true }
            }
            Note {
                visible: numRow.error !== ""
                text: "Not saved: " + numRow.error
                color: Kirigami.Theme.negativeTextColor
                opacity: 1
            }
        }
    }
    Note {
        text: page.src.strengthHelp
    }
}
