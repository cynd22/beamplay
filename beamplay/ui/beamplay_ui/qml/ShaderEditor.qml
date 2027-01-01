// The shader editor (shader_editor.py): a custom shader's or My
// config's look keys, grouped, each written as you go through `beamplay
// config set --config FILE`; base and suggested shaders open read-only with
// "Duplicate as custom…". A dialog, so Esc closes it (a text field being
// edited loses focus first, as in the library window).
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

Kirigami.Dialog {
    id: dlg
    objectName: "shaderEditor"
    readonly property var ed: extras.shaderEditor
    readonly property int labelWidth: Kirigami.Units.gridUnit * 11
    title: "Shader editor"
    padding: Kirigami.Units.largeSpacing
    standardButtons: QQC2.Dialog.Close
    preferredWidth: Math.min(Kirigami.Units.gridUnit * 50, (parent ? parent.width : 1200) - Kirigami.Units.gridUnit * 2)
    preferredHeight: (parent ? parent.height : 900) - Kirigami.Units.gridUnit * 4
    // Centred without Kirigami's slide-in (its y depends on the opacity
    // animation, and a near-window-high popup then loops on y while clamped).
    y: parent ? Math.round((parent.height - height) / 2) : 0
    closePolicy: QQC2.Popup.NoAutoClose

    // Collapsed groups the user opened (kept while the window lives).
    property var expandedIds: []
    function toggleGroup(id) {
        const a = expandedIds.slice()
        const i = a.indexOf(id)
        if (i >= 0) a.splice(i, 1)
        else a.push(id)
        expandedIds = a
    }

    // The ShaderField for key, or null (tests; Repeater delegates aren't
    // reachable through findChild).
    function field(key) {
        for (let i = 0; i < groupRep.count; i++) {
            const g = groupRep.itemAt(i)
            const f = g ? g.field(key) : null
            if (f) return f
        }
        return null
    }

    // Keep the focused control in view: Tab moves through more fields than
    // the dialog shows, and the Flickable doesn't follow focus by itself.
    readonly property Item focusItem: body.Window.activeFocusItem
    onFocusItemChanged: ensureVisible(focusItem)
    function ensureVisible(item) {
        const fl = dlg.contentItem ? dlg.contentItem.contentItem : null
        if (!item || !fl || !(fl instanceof Flickable)) return
        let p = item, shown = item
        while (p && p !== body) {
            if (p.objectName && p.objectName.startsWith("shaderField:")) shown = p   // label, help and error too
            p = p.parent
        }
        if (!p) return                      // not in the editor's body
        const top = shown.mapToItem(fl.contentItem, 0, 0).y
        const bottom = top + shown.height
        const m = Kirigami.Units.gridUnit
        const maxY = Math.max(0, fl.contentHeight - fl.height)
        if (top - m < fl.contentY) fl.contentY = Math.max(0, top - m)
        else if (bottom + m > fl.contentY + fl.height) fl.contentY = Math.min(maxY, bottom + m - fl.height)
    }

    // Open on path ("" = My config).
    function edit(path) {
        dupRow.visible = false
        ed.open(path)
        open()
    }
    onOpened: targetBox.forceActiveFocus()

    // Esc: a text field being edited loses focus first (its value is
    // committed), else the dialog closes. A Shortcut inside the dialog: a
    // modal popup blocks the window's own shortcuts.
    Shortcut {
        sequences: ["Esc"]
        enabled: dlg.opened
        onActivated: {
            const f = body.Window.activeFocusItem
            if (f && (f instanceof TextInput || f instanceof TextEdit) && !f.readOnly) {
                f.focus = false
                return
            }
            dlg.close()
        }
    }

    ColumnLayout {
        id: body
        spacing: Kirigami.Units.largeSpacing

        RowLayout {
            spacing: Kirigami.Units.largeSpacing
            Layout.fillWidth: true
            QQC2.Label {
                text: "Shader:"
                horizontalAlignment: Text.AlignRight
                Layout.preferredWidth: dlg.labelWidth
            }
            QQC2.ComboBox {
                id: targetBox
                objectName: "editorTarget"
                model: dlg.ed.targetLabels
                currentIndex: dlg.ed.targetIndex
                onActivated: (i) => { dupRow.visible = false; dlg.ed.openIndex(i) }
                Layout.preferredWidth: Kirigami.Units.gridUnit * 22
                Accessible.name: "Shader to edit"
            }
            QQC2.Button {
                id: dupButton
                objectName: "duplicateButton"
                text: "Duplicate as custom…"
                icon.name: "edit-copy"
                enabled: dlg.ed.targetFile !== "" && !dlg.ed.loading
                onClicked: {
                    dupName.text = dlg.ed.suggestedCopyName()
                    dupRow.visible = true
                    dupName.forceActiveFocus()
                    dupName.selectAll()
                }
                Accessible.name: "Duplicate this shader as a custom shader"
            }
            QQC2.BusyIndicator {
                running: dlg.ed.loading
                visible: running
                Layout.preferredHeight: Kirigami.Units.iconSizes.smallMedium
                Layout.preferredWidth: Layout.preferredHeight
            }
            Item { Layout.fillWidth: true }
        }
        RowLayout {
            id: dupRow
            objectName: "duplicateRow"
            visible: false
            spacing: Kirigami.Units.largeSpacing
            Layout.fillWidth: true
            QQC2.Label {
                text: "Name of the copy:"
                horizontalAlignment: Text.AlignRight
                Layout.preferredWidth: dlg.labelWidth
            }
            QQC2.TextField {
                id: dupName
                objectName: "duplicateName"
                Layout.preferredWidth: Kirigami.Units.gridUnit * 18
                Accessible.name: "Name of the copy"
                onAccepted: if (text.trim() !== "") dupCreate.clicked()
            }
            QQC2.Button {
                id: dupCreate
                objectName: "duplicateCreate"
                text: "Create"
                icon.name: "document-new"
                enabled: dupName.text.trim() !== ""
                onClicked: if (dlg.ed.duplicate(dupName.text) !== "") dupRow.visible = false
            }
            QQC2.Button {
                text: "Cancel"
                icon.name: "dialog-cancel"
                onClicked: dupRow.visible = false
            }
            Item { Layout.fillWidth: true }
        }
        QQC2.Label {
            objectName: "editorFile"
            text: dlg.ed.targetFile
            elide: Text.ElideMiddle
            opacity: 0.7
            Layout.fillWidth: true
            Layout.leftMargin: dlg.labelWidth + Kirigami.Units.largeSpacing
        }
        QQC2.Label {
            objectName: "editorKindNote"
            wrapMode: Text.Wrap
            Layout.fillWidth: true
            Layout.rightMargin: Kirigami.Units.gridUnit
            Layout.leftMargin: dlg.labelWidth + Kirigami.Units.largeSpacing
            text: dlg.ed.targetKind === "mine"
                  ? "My config: config.toml's look keys, saved as you edit (beamplay config set keeps the file's comments). A key config.toml doesn't set plays at its default. Output, audio and display keys are in Settings. Apply to the player reads your current config, including keys you reset here."
                  : dlg.ed.targetKind === "custom"
                    ? "Your custom shader, saved as you edit. A key it doesn't set comes from My config (config.toml). Apply to the player reads your current config."
                    : dlg.ed.targetKind === "unsaved"
                      ? "The unsaved tuned shader (the look you tuned, kept when the player closed): read-only until it has a name. Name it with Save… in the library window, or duplicate it as a custom shader."
                      : "A base shader: read-only, base shaders are never changed. Duplicate it as a custom shader to edit a copy."
        }
        Kirigami.InlineMessage {
            objectName: "editorError"
            Layout.fillWidth: true
            type: Kirigami.MessageType.Error
            visible: dlg.ed.error !== ""
            text: dlg.ed.error
        }
        // The edited shader is on screen: offer to show the edits now.
        Kirigami.InlineMessage {
            id: applyMsg
            objectName: "applyMessage"
            Layout.fillWidth: true
            readonly property string state: dlg.ed.applyState
            visible: dlg.ed.active && (dlg.ed.dirty || state !== "")
            type: state === "applied" ? Kirigami.MessageType.Positive
                  : state === "error" ? Kirigami.MessageType.Error
                  : (dlg.ed.tuned || state === "restart") ? Kirigami.MessageType.Warning
                  : Kirigami.MessageType.Information
            text: state === "applied" || state === "error" || state === "applying" ? dlg.ed.applyMessage
                  : state === "restart" ? dlg.ed.applyMessage + (dlg.ed.tuned ? " Your unsaved tune changes will be dropped." : "")
                  : "This shader is on screen. Your edits are saved; the player shows them from its next start, or now if you apply them. "
                    + (dlg.ed.tuned ? "Applying drops your unsaved tune changes (T): save them as a shader first if you want them."
                                    : "Applying restarts tuning (T) from this shader.")
            actions: [
                Kirigami.Action {
                    text: "Apply to the player"
                    icon.name: "dialog-ok-apply"
                    visible: applyMsg.state === "" || applyMsg.state === "error"
                    onTriggered: dlg.ed.apply()
                },
                Kirigami.Action {
                    text: "Restart the player"
                    icon.name: "view-refresh"
                    visible: applyMsg.state === "restart"
                    onTriggered: dlg.ed.restartPlayer()
                }
            ]
        }

        Repeater {
            id: groupRep
            model: dlg.ed.groups
            delegate: ColumnLayout {
                id: grp
                required property var modelData
                function field(key) {
                    for (let j = 0; j < fieldRep.count; j++) {
                        const f = fieldRep.itemAt(j)
                        if (f && f.key === key) return f
                    }
                    return null
                }
                objectName: "editorGroup:" + modelData.id
                spacing: Kirigami.Units.smallSpacing
                Layout.fillWidth: true
                readonly property bool expanded: !modelData.collapsed || dlg.expandedIds.indexOf(modelData.id) >= 0

                Kirigami.Heading {
                    level: 3
                    text: grp.modelData.title
                    Layout.topMargin: Kirigami.Units.largeSpacing
                }
                Kirigami.Separator { Layout.fillWidth: true }
                QQC2.Label {
                    visible: grp.modelData.note !== ""
                    text: grp.modelData.note
                    wrapMode: Text.Wrap
                    opacity: 0.7
                    Layout.fillWidth: true
                    Layout.leftMargin: dlg.labelWidth + Kirigami.Units.largeSpacing
                    Layout.rightMargin: Kirigami.Units.gridUnit
                }
                QQC2.Button {
                    objectName: "expand:" + grp.modelData.id
                    visible: grp.modelData.collapsed
                    text: grp.expanded ? "Hide " + grp.modelData.title.toLowerCase()
                                       : "Show " + grp.modelData.title.toLowerCase() + " (" + grp.modelData.fields.length + ")"
                    icon.name: grp.expanded ? "arrow-up" : "arrow-down"
                    checkable: true
                    checked: grp.expanded
                    onToggled: dlg.toggleGroup(grp.modelData.id)
                    Layout.leftMargin: dlg.labelWidth + Kirigami.Units.largeSpacing
                    Accessible.name: text
                }
                Repeater {
                    id: fieldRep
                    model: grp.expanded ? grp.modelData.fields : []
                    delegate: ShaderField {
                        required property var modelData
                        spec: modelData
                        labelWidth: dlg.labelWidth
                    }
                }
            }
        }
        Item { Layout.preferredHeight: Kirigami.Units.gridUnit }
    }
}
