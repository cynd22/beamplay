// Keeps the keyboard focus on a page whose Repeater rows are rebuilt from a
// Python list (HotkeysPage, AudioOffsetsPage). A rebuild destroys the
// focused control and the focus falls back to the Settings root, so a
// keyboard user would have to tab from the top again. Controls that should
// keep it carry `property string focusKey` (unique on the page, the same for
// the same control after a rebuild). The keeper remembers the key of the
// control that has the focus; after a rebuild (restore(), called on the
// controller's change signal) it gives the focus back to the control with
// that key, but only if the focus fell (it is on an ancestor of the page or
// nowhere), never taking it from somewhere the user moved it. moveTo(key)
// sends it to a given control after an action that removes the focused one
// (the × of a key: on to the next key).
import QtQuick

Item {
    id: keeper
    required property Item page
    property string key: ""
    width: 0
    height: 0
    visible: false

    function keyOf(item) {
        for (let p = item; p; p = p.parent)
            if (p.focusKey !== undefined && p.focusKey !== "")
                return p.focusKey
        return ""
    }
    function insidePage(item) {
        for (let p = item; p; p = p.parent)
            if (p === keeper.page)
                return true
        return false
    }
    // The focus is on an ancestor of the page (where it falls when the
    // focused control is destroyed) or nowhere.
    function fell() {
        const w = keeper.page.Window.window
        const f = w ? w.activeFocusItem : null
        if (!f)
            return true
        for (let p = keeper.page.parent; p; p = p.parent)
            if (p === f)
                return true
        return false
    }
    function find(item, k) {
        if (!item)
            return null
        if (item.focusKey === k && item.visible && item.enabled)
            return item
        const kids = item.children
        for (let i = 0; i < kids.length; i++) {
            const hit = keeper.find(kids[i], k)
            if (hit)
                return hit
        }
        return null
    }
    function focusKeyed(k, fallback) {
        const hit = keeper.find(keeper.page, k) || (fallback ? keeper.find(keeper.page, fallback) : null)
        if (hit) {
            hit.forceActiveFocus(Qt.TabFocusReason)
            return true
        }
        return false
    }
    // After a rebuild: back to the remembered control if the focus fell.
    function restore() {
        if (keeper.key === "")
            return
        const k = keeper.key
        Qt.callLater(function () {
            if (keeper.fell())
                keeper.focusKeyed(k)
        })
    }
    // After an action on this page: to the control with key k (else fallback).
    function moveTo(k, fallback) {
        keeper.key = k
        Qt.callLater(function () {
            if (keeper.fell() || keeper.insidePage(keeper.page.Window.window ? keeper.page.Window.window.activeFocusItem : null))
                keeper.focusKeyed(k, fallback || "")
        })
    }

    Connections {
        target: keeper.page.Window.window
        ignoreUnknownSignals: true
        function onActiveFocusItemChanged() {
            const f = target.activeFocusItem
            const k = keeper.insidePage(f) ? keeper.keyOf(f) : ""
            if (k !== "")
                keeper.key = k
            else if (!keeper.fell())
                keeper.key = ""      // the user moved it elsewhere: leave it there
        }
    }
}
