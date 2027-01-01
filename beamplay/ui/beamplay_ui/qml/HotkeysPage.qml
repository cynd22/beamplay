// Settings → Hotkeys: every action with its keys (hotkeys.py). Click a key
// button to rebind (the next key press replaces it), its × to remove just that
// key, "+" to add a key, the reset button for the defaults. A key another action has asks first. Saved
// to keys.toml at once; the fullscreen overlay reloads it live. Esc is fixed
// to Back (keymap.PINNED): its button shows a lock and does nothing.
// "Keys for one shader" at the end binds a key to one shader ("Shader:
// <name>", unbound by default); each bound one gets a row there, whose remove
// button takes its keys away (a shader that is gone says "(not found)").
// Every edit rebuilds the rows; FocusKeeper keeps the keyboard focus on the
// row being edited (after a ×, on the next key of that action, else its +).
import QtQuick
import QtQuick.Controls as QQC2
import QtQuick.Layouts
import org.kde.kirigami as Kirigami

ColumnLayout {
    id: page
    readonly property var hk: extras.hotkeys
    property int labelWidth: Kirigami.Units.gridUnit * 10
    property string capturing: ""          // action waiting for a key
    property bool captureReplace: true
    property string captureFocus: ""
    spacing: Kirigami.Units.smallSpacing
    Layout.fillWidth: true

    function startCapture(action, replace) {
        captureFocus = keeper.keyOf(page.Window.window.activeFocusItem)
        page.capturing = action
        page.captureReplace = replace
        catcher.forceActiveFocus()
    }

    FocusKeeper { id: keeper; page: page }
    Connections {
        target: page.hk
        function onChanged() { keeper.restore() }
        function onShaderListChanged() { keeper.restore() }
    }

    // Takes the next key press while capturing. Modifier-only presses wait for
    // the real key; Esc cancels (Esc itself is fixed to Back).
    Item {
        id: catcher
        objectName: "hotkeyCatcher"
        width: 0; height: 0
        // Capture bound chords too, before window Actions/Shortcuts run.
        // The press handler below still waits for non-modifiers and cancels on Esc.
        Keys.onShortcutOverride: (event) => event.accepted = page.capturing !== ""
        Keys.onPressed: (event) => {
            event.accepted = true
            if (page.capturing === "") return
            const k = event.key
            if (k === Qt.Key_Shift || k === Qt.Key_Control || k === Qt.Key_Alt || k === Qt.Key_Meta
                || k === Qt.Key_AltGr || k === Qt.Key_Super_L || k === Qt.Key_Super_R) return
            if (k === Qt.Key_Escape) {
                page.capturing = ""
                keeper.moveTo(page.captureFocus, "shaderBind")
                return
            }
            const action = page.capturing
            page.capturing = ""
            // Back to the row: its first key once applied, its + while a
            // conflict waits (the Move it / Cancel message above).
            if (page.hk.capture(action, k, event.modifiers, event.text, page.captureReplace))
                keeper.moveTo(action + "/key/0", action + "/add")
            else
                keeper.moveTo(action + "/add", "shaderBind")
        }
        onActiveFocusChanged: if (!activeFocus) page.capturing = ""
    }

    QQC2.Label {
        objectName: "keysHeading"
        text: "Keys"
        font.bold: true
        Layout.topMargin: Kirigami.Units.largeSpacing
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        Accessible.role: Accessible.Heading
    }
    QQC2.Label {
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        wrapMode: Text.Wrap
        opacity: 0.7
        text: "Keys for the fullscreen player (and the keys the library window passes on). Saved to " + page.hk.pathText
              + " at once; each change rewrites that file with the keys in effect, so comments in it are dropped."
    }
    Kirigami.InlineMessage {
        Layout.fillWidth: true
        type: Kirigami.MessageType.Warning
        visible: page.hk.errors.length > 0
        text: page.hk.errors.join("\n")
    }
    Kirigami.InlineMessage {
        objectName: "hotkeyStale"
        Layout.fillWidth: true
        type: Kirigami.MessageType.Information
        visible: page.hk.stale.length > 0
        text: "keys.toml still lists actions that no longer exist: " + page.hk.stale.join(", ") + ". They do nothing. "
              + "Removing them rewrites keys.toml with only the keys in effect, like any change here: comments in it"
              + (page.hk.errors.length > 0 ? " and the entries in the warning above" : "") + " go too."
        actions: [
            Kirigami.Action { text: "Remove them"; icon.name: "edit-clear"; onTriggered: page.hk.cleanUp() }
        ]
    }
    Kirigami.InlineMessage {
        objectName: "hotkeyConflict"
        Layout.fillWidth: true
        type: Kirigami.MessageType.Information
        visible: page.hk.pending !== ""
        text: page.hk.pending
        actions: [
            Kirigami.Action { text: "Move it"; icon.name: "dialog-ok"; onTriggered: page.hk.confirm() },
            Kirigami.Action { text: "Cancel"; icon.name: "dialog-cancel"; onTriggered: page.hk.cancel() }
        ]
    }
    RowLayout {
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        QQC2.Label {
            text: page.capturing !== "" ? "Press a key… (Esc cancels)" : page.hk.message
            opacity: page.capturing !== "" ? 1 : 0.7
            font.bold: page.capturing !== ""
        }
        Item { Layout.fillWidth: true }
        QQC2.Button {
            text: "Reset all"
            icon.name: "edit-reset"
            onClicked: page.hk.resetAll()
        }
    }

    // One action's row: its section title above the first row of a section
    // (rows carry `first`), the label, a button per key, add, reset/remove.
    Component {
        id: rowDelegate
        ColumnLayout {
            id: rowItem
            required property var modelData
            Layout.fillWidth: true
            spacing: 0

            QQC2.Label {
                visible: !!rowItem.modelData.first
                text: rowItem.modelData.section
                font.bold: true
                Layout.topMargin: Kirigami.Units.largeSpacing
                Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
            }
            RowLayout {
                spacing: Kirigami.Units.largeSpacing
                Layout.fillWidth: true
                QQC2.Label {
                    text: rowItem.modelData.label
                    horizontalAlignment: Text.AlignRight
                    elide: Text.ElideRight
                    Layout.preferredWidth: page.labelWidth
                    QQC2.ToolTip.text: text
                    QQC2.ToolTip.visible: truncated && labelHover.hovered
                    HoverHandler { id: labelHover }
                }
                Repeater {
                    model: rowItem.modelData.keys
                    delegate: RowLayout {
                        id: chip
                        required property string modelData
                        required property int index
                        readonly property bool fixed: rowItem.modelData.fixed.indexOf(modelData) >= 0
                        spacing: 0
                        QQC2.Button {
                            readonly property string focusKey: rowItem.modelData.action + "/key/" + chip.index
                            objectName: chip.fixed ? "hotkeyFixed" : "hotkeyKey"
                            text: !chip.fixed && page.capturing === rowItem.modelData.action && page.captureReplace ? "…" : chip.modelData
                            flat: chip.fixed
                            icon.name: chip.fixed ? "object-locked" : ""
                            Kirigami.MnemonicData.enabled: false    // "Left" is a key, not a mnemonic
                            Accessible.name: chip.fixed ? chip.modelData + ", fixed to " + rowItem.modelData.label
                                                        : "Rebind " + chip.modelData + " for " + rowItem.modelData.label
                            onClicked: if (!chip.fixed) page.startCapture(rowItem.modelData.action, true)
                            QQC2.ToolTip.text: chip.fixed ? chip.modelData + " always goes back; it can't be changed"
                                                          : "Click, then press the new key"
                            QQC2.ToolTip.visible: hovered
                        }
                        QQC2.ToolButton {
                            readonly property string focusKey: rowItem.modelData.action + "/unbind/" + chip.index
                            objectName: "hotkeyUnbind"
                            visible: !chip.fixed
                            icon.name: "window-close"
                            text: "Remove " + chip.modelData + " from " + rowItem.modelData.label
                            display: QQC2.AbstractButton.IconOnly
                            Layout.preferredWidth: Kirigami.Units.iconSizes.smallMedium + Kirigami.Units.smallSpacing * 2
                            onClicked: {
                                // The next key's × takes this one's place (same
                                // index), else the previous key's, else the +.
                                const a = rowItem.modelData.action
                                const n = rowItem.modelData.keys.length
                                const next = chip.index + 1 < n ? a + "/unbind/" + chip.index
                                           : chip.index > 0 ? a + "/unbind/" + (chip.index - 1) : a + "/add"
                                keeper.moveTo(next, rowItem.modelData.shader ? "shaderBind" : a + "/add")
                                page.hk.unbind(a, chip.modelData)
                            }
                            QQC2.ToolTip.text: "Remove this key"
                            QQC2.ToolTip.visible: hovered
                        }
                    }
                }
                QQC2.Label {
                    visible: rowItem.modelData.keys.length === 0
                    text: page.capturing === rowItem.modelData.action ? "Press a key…" : "no key"
                    opacity: 0.6
                    font.italic: page.capturing !== rowItem.modelData.action
                }
                QQC2.ToolButton {
                    readonly property string focusKey: rowItem.modelData.action + "/add"
                    objectName: "hotkeyAdd"
                    icon.name: "list-add"
                    text: "Add a key to " + rowItem.modelData.label
                    display: QQC2.AbstractButton.IconOnly
                    Accessible.name: "Add a key to " + rowItem.modelData.label
                    onClicked: page.startCapture(rowItem.modelData.action, false)
                    QQC2.ToolTip.text: text
                    QQC2.ToolTip.visible: hovered
                }
                QQC2.ToolButton {
                    objectName: rowItem.modelData.shader ? "hotkeyRemove:" + rowItem.modelData.action : ""
                    icon.name: rowItem.modelData.shader ? "edit-delete" : "edit-undo"
                    text: rowItem.modelData.shader ? "Remove the keys of " + rowItem.modelData.label
                                                   : "Default: " + (rowItem.modelData.defaults.join(", ") || "none")
                    display: QQC2.AbstractButton.IconOnly
                    enabled: !rowItem.modelData.isDefault
                    Accessible.name: text
                    onClicked: {
                        keeper.moveTo(rowItem.modelData.shader ? "shaderBind" : rowItem.modelData.action + "/add")
                        page.hk.resetAction(rowItem.modelData.action)
                    }
                    QQC2.ToolTip.text: text
                    QQC2.ToolTip.visible: hovered
                }
                Item { Layout.fillWidth: true }
            }
        }
    }

    Repeater {
        model: page.hk.rows
        delegate: rowDelegate
    }

    // Keys for one shader: unbound until bound here. The rows above the
    // picker are the bound ones (a renamed shader keeps its key; a deleted
    // or moved one says "(not found)").
    QQC2.Label {
        text: "Keys for one shader"
        font.bold: true
        Layout.topMargin: Kirigami.Units.largeSpacing
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
    }
    QQC2.Label {
        Layout.fillWidth: true
        Layout.leftMargin: page.labelWidth + Kirigami.Units.largeSpacing
        wrapMode: Text.Wrap
        opacity: 0.7
        text: "Pick a shader, then Bind a key… and press the key. It switches to that shader like 1-9 do (remembered for the folder)."
    }
    Repeater {
        model: page.hk.shaderRows
        delegate: rowDelegate
    }
    RowLayout {
        spacing: Kirigami.Units.largeSpacing
        Layout.fillWidth: true
        Layout.topMargin: Kirigami.Units.smallSpacing
        QQC2.Label {
            text: "Shader:"
            horizontalAlignment: Text.AlignRight
            Layout.preferredWidth: page.labelWidth
        }
        QQC2.ComboBox {
            id: shaderPick
            readonly property string focusKey: "shaderPick"
            objectName: "hotkeyShaderPick"
            model: page.hk.shaderChoices
            Accessible.name: "Shader to give a key"
            Layout.preferredWidth: Kirigami.Units.gridUnit * 16
        }
        QQC2.Button {
            readonly property string focusKey: "shaderBind"
            objectName: "hotkeyShaderBind"
            // Re-read when the list changes (a new or deleted custom shader).
            readonly property string shaderAct: { page.hk.shaderChoices; return page.hk.shaderAction(shaderPick.currentIndex) }
            text: page.capturing !== "" && page.capturing === shaderAct ? "Press a key…" : "Bind a key…"
            Accessible.name: "Bind a key to " + shaderPick.currentText
            icon.name: "list-add"
            enabled: shaderAct !== ""
            onClicked: page.startCapture(shaderAct, false)
            Keys.onReturnPressed: clicked()
            Keys.onEnterPressed: clicked()
            QQC2.ToolTip.text: "Then press the key that should switch to this shader"
            QQC2.ToolTip.visible: hovered
        }
        Item { Layout.fillWidth: true }
    }
}
