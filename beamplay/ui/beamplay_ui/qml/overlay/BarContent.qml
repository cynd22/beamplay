// The floating fullscreen bar's content (no layer-shell here, so
// tests can load it in a plain Window). Uses the `backend` and `beamOverlay`
// context properties and only BarStyle's palette (no Style.qml, no Kirigami).
//
//   row 1  timing line (left, never elides)          title slot (right, <= 50 %, scrolls)
//   row 2  elapsed ───────────┃──────────────── total   |◀  ❚❚  ▶|
//   row 3  a <lang> <name> <i/n>   s …   shd …   db df   vol 100
//
// Row 3's "db" / "df" are the source fixes that are on (deband, deflicker;
// "db!" a deband that failed), as text, not colour: the Source menu sets them.
//
// Row 2 ends in the transport buttons (BarButton): previous (Shift+N's
// action: back to the start after 3 s, else the previous item), play or
// pause (the icon is what a click does), next (N). While the player reports
// the beam off, the timing line's "miss N" is a "turn beam on" control instead
// (a click asks for the beam on, through B's command and gate).
//
// Title slot priority: the tip of the bar control under the pointer > beam
// off (alarm, for as long as it lasts; "beam off" itself stays whole; the
// reason scrolls) > chapter under the pointer on the seek strip > a transient
// event (beamOverlay.titleEvent, ~2 s) > the EOF hint > the title.
import QtQuick
import QtQuick.Layouts

Item {
    id: bar
    readonly property BarStyle st: BarStyle {}
    readonly property var session: backend.session
    readonly property var ov: beamOverlay
    readonly property real dur: Math.max(0, session.duration)
    readonly property var timing: ov.timing
    // Long names scroll only while the bar is shown and fully faded in.
    readonly property bool marqueeActive: ov.barShown && opacity >= 1
    // The bar control under the pointer says what it does in the title slot.
    property bool beamHovered: false
    readonly property var parts: timingParts()
    readonly property string beamTip: "turn the beam on" + keyHint("beam")
    readonly property string hoverTip: prevBtn.hovered ? prevBtn.tip : playBtn.hovered ? playBtn.tip
        : nextBtn.hovered ? nextBtn.tip : beamHovered ? beamTip : ""

    implicitHeight: col.implicitHeight + st.padY * 2
    implicitWidth: 1280
    opacity: ov.barShown ? 1 : 0
    Behavior on opacity { NumberAnimation { duration: bar.ov.fadeMs; easing.type: Easing.OutQuad } }

    function fmt(t) {
        if (!(t >= 0)) t = 0
        t = Math.floor(t)
        const h = Math.floor(t / 3600), m = Math.floor((t % 3600) / 60), s = t % 60
        const ss = (s < 10 ? "0" : "") + s
        return h > 0 ? h + ":" + (m < 10 ? "0" : "") + m + ":" + ss : m + ":" + ss
    }
    function fileName(p) {
        const s = String(p || "")
        const base = s.substring(s.lastIndexOf("/") + 1)
        const dot = base.lastIndexOf(".")
        return dot > 0 ? base.substring(0, dot) : base
    }
    function keyHint(action) {
        const k = (bar.ov.keyTexts || {})[action] || ""
        return k !== "" ? " · " + k : ""
    }
    // The timing line, in order; each piece {name, sep, text, color, action}
    // (action: a click runs it; only the beam control has one).
    function timingParts() {
        const t = bar.timing || {}
        const out = []
        const add = (name, text, color, action) => out.push({ name: name, text: text, color: color,
                                                              action: action || "", sep: out.length ? " · " : "" })
        if (t.decode) add("decode", t.decode, st.dim)
        if (t.source) add("source", t.source, st.dim)
        if (t.fph) add("fph", "fph " + t.fph, st.dim)
        if (t.crt) add("crt", "crt " + t.crt, st.dim)
        add("tune", "tune", ov.tuneMode ? st.primary : st.dim)
        add("av", "av " + (t.av || "0 ms"), t.avZero === false ? st.primary : st.dim)
        if (ov.beamControl) add("beam", "turn beam on", st.secondary, "beam_on")
        else add("miss", "miss " + ov.misses, ov.misses > 0 ? st.alarm : st.dim)
        if (t.lines) add("lines", t.lines, st.dim)
        return out
    }

    HoverHandler {
        id: barHover
        onHoveredChanged: bar.ov.holdBar(hovered || seek.pressed)
    }
    // A click on the bar while the context menu is open closes the menu (the
    // click itself still reaches the slot). Passive: never takes the grab.
    PointHandler {
        acceptedButtons: Qt.AllButtons
        onActiveChanged: if (active && bar.ov.menuShown) bar.ov.closeMenu()
    }

    Rectangle {
        objectName: "barPanel"
        anchors.fill: parent
        radius: bar.st.radius
        color: bar.st.panel
        border.width: 1
        border.color: bar.st.border
    }

    ColumnLayout {
        id: col
        anchors.fill: parent
        anchors.leftMargin: bar.st.padX
        anchors.rightMargin: bar.st.padX
        anchors.topMargin: bar.st.padY
        anchors.bottomMargin: bar.st.padY
        spacing: bar.st.rowGap

        // ---- row 1: timing line, title slot ----
        Item {
            id: row1
            Layout.fillWidth: true
            // From the font, not the text: a fallback glyph (CJK, emoji) in a
            // title or event must never change the window's size.
            implicitHeight: Math.ceil(titleFm.height)
            FontMetrics { id: titleFm; font.family: bar.st.family; font.pixelSize: bar.st.sizeTitle; font.weight: bar.st.weightLarge }
            FontMetrics { id: timingFm; font.family: bar.st.family; font.pixelSize: bar.st.sizeTiming; font.weight: bar.st.weightSmall }

            Row {
                id: timingRow
                objectName: "timingLine"
                anchors.left: parent.left
                // Baseline-aligned with the larger title text.
                y: Math.round(titleFm.ascent - timingFm.ascent)
                // A count, not the parts: delegates live on while the count is
                // the same (a `changed` doesn't rebuild them, so the beam
                // control keeps its hover and an unreleased press).
                Repeater {
                    model: bar.parts.length
                    Row {
                        id: part
                        required property int index
                        readonly property var modelData: bar.parts[index] || ({ name: "", text: "", color: bar.st.dim,
                                                                                  action: "", sep: "" })
                        objectName: "timing:" + modelData.name
                        property string text: modelData.text
                        property color color: modelData.color
                        readonly property bool clickable: modelData.action !== ""
                        readonly property bool hovered: clickable && chipArea.containsMouse
                        onHoveredChanged: bar.beamHovered = hovered
                        Component.onDestruction: if (hovered) bar.beamHovered = false
                        BarText { st: bar.st; size: bar.st.sizeTiming; text: part.modelData.sep; color: bar.st.dim
                                  visible: text !== "" }
                        Item {
                            width: partText.implicitWidth
                            height: partText.implicitHeight
                            // A control (the beam): a resting outline, a plate
                            // and brighter rim on hover, a stronger plate pressed.
                            Rectangle {
                                id: chip
                                objectName: part.clickable ? "chip" : ""
                                visible: part.clickable
                                anchors.fill: parent
                                anchors.leftMargin: -bar.st.chipPadX
                                anchors.rightMargin: -bar.st.chipPadX
                                anchors.topMargin: -bar.st.chipPadY
                                anchors.bottomMargin: -bar.st.chipPadY
                                radius: bar.st.buttonRadius
                                color: chipArea.pressed ? bar.st.platePressed : part.hovered ? bar.st.plate : "transparent"
                                border.width: 1
                                border.color: part.hovered || chipArea.pressed ? bar.st.plateRim : bar.st.chipRim
                            }
                            BarText { id: partText; st: bar.st; size: bar.st.sizeTiming; text: part.modelData.text
                                      color: part.hovered ? bar.st.primary : part.modelData.color }
                            MouseArea {
                                id: chipArea
                                objectName: part.clickable ? "chipArea" : ""
                                anchors.fill: chip
                                enabled: part.clickable
                                hoverEnabled: true
                                acceptedButtons: Qt.LeftButton
                                onClicked: bar.ov.runAction(part.modelData.action)
                                // Only the control is one for accessibility
                                // (the other parts are plain text).
                                Accessible.ignored: !part.clickable
                                Accessible.role: Accessible.Button
                                Accessible.name: "Beam off: turn the beam on"
                                Accessible.description: bar.beamTip
                                Accessible.onPressAction: bar.ov.runAction(part.modelData.action)
                            }
                        }
                    }
                }
            }

            // The title slot: right-aligned, at most half the panel, and what
            // the timing line leaves (it shrinks first).
            Item {
                id: titleSlot
                objectName: "titleSlot"
                readonly property real room: Math.max(0, row1.width - timingRow.width - bar.st.titleGap)
                readonly property real cap: Math.min(bar.width * 0.5, room)
                readonly property bool beamOff: bar.ov.beamOff && bar.hoverTip === ""
                readonly property string hoverChapter: seek.hoverValue >= 0 && bar.ov.chapters.length > 0
                    ? bar.ov.chapterAt(seek.hoverValue) : ""
                readonly property string eventText: bar.hoverTip !== "" ? bar.hoverTip : hoverChapter !== ""
                    ? hoverChapter + " · " + bar.fmt(seek.hoverValue) : bar.ov.titleEvent
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                height: parent.height
                // Beam off: "beam off ·" stays whole and still, even past the
                // cap; only the reason scrolls. The marquees' implicitWidth is
                // their text's natural width (no loop through this width).
                width: beamOff ? Math.max(beamHead.implicitWidth, Math.min(cap, beamHead.implicitWidth + beamReason.implicitWidth))
                               : Math.min(cap, Math.ceil(titleText.implicitWidth))
                clip: true

                BarMarquee {
                    id: titleText
                    objectName: "barTitle"
                    st: bar.st
                    size: bar.st.sizeTitle
                    visible: !titleSlot.beamOff
                    anchors.fill: parent
                    alignRight: true
                    active: bar.marqueeActive
                    text: titleSlot.eventText !== "" ? titleSlot.eventText
                        : (bar.session.eof ? "End · Enter for the next item" : bar.fileName(bar.session.path))
                    color: bar.hoverTip !== "" ? bar.st.secondary : bar.st.primary
                }
                BarText {
                    id: beamHead
                    objectName: "beamOff"
                    st: bar.st
                    size: bar.st.sizeTitle
                    visible: titleSlot.beamOff
                    anchors.left: parent.left
                    anchors.verticalCenter: parent.verticalCenter
                    text: bar.ov.beamOffReason !== "" ? "beam off · " : "beam off"
                    color: bar.st.alarm
                }
                BarMarquee {
                    id: beamReason
                    objectName: "beamOffReason"
                    st: bar.st
                    size: bar.st.sizeTitle
                    visible: titleSlot.beamOff
                    anchors.left: beamHead.right
                    anchors.top: parent.top
                    anchors.bottom: parent.bottom
                    width: Math.max(0, titleSlot.width - beamHead.implicitWidth)
                    active: bar.marqueeActive
                    text: bar.ov.beamOffReason
                    color: bar.st.alarm
                }
            }
        }

        // ---- row 2: elapsed, seek strip, total ----
        RowLayout {
            Layout.fillWidth: true
            spacing: bar.st.slotGap / 2
            BarText {
                objectName: "elapsed"
                st: bar.st
                size: bar.st.sizeTitle
                text: bar.fmt(seek.pressed ? seek.value : bar.session.position)
                color: bar.st.primary
            }
            BarSeek {
                id: seek
                objectName: "seek"
                st: bar.st
                Layout.fillWidth: true
                from: 0
                to: Math.max(1, bar.dur)
                liveValue: bar.session.position
                ticks: bar.ov.chapters.map(c => c.start)
                onPressedChanged: bar.ov.holdBar(pressed || barHover.hovered)
                onSeekRequested: v => bar.session.seekTo(v)
            }
            BarText {
                objectName: "total"
                st: bar.st
                size: bar.st.sizeTitle
                text: bar.fmt(bar.dur)
                color: bar.st.dim
            }
            Row {
                objectName: "transport"
                Layout.leftMargin: bar.st.slotGap / 2
                Layout.alignment: Qt.AlignVCenter
                spacing: bar.st.buttonGap
                BarButton {
                    id: prevBtn
                    objectName: "buttonPrev"
                    st: bar.st
                    kind: "prev"
                    name: bar.ov.prevRestarts ? "Back to the start" : "Previous item"
                    tip: (bar.ov.prevRestarts ? "back to the start" : "previous item") + bar.keyHint("playlist_prev")
                    onClicked: bar.ov.runAction("playlist_prev")
                }
                BarButton {
                    id: playBtn
                    objectName: "buttonPlay"
                    // At the end of the file, play means from the start
                    // (OverlayController.play_pause).
                    readonly property bool atEnd: bar.session.eof
                    readonly property bool stopped: bar.session.paused || atEnd
                    st: bar.st
                    kind: stopped ? "play" : "pause"
                    name: atEnd ? "Play from the start" : stopped ? "Play" : "Pause"
                    tip: (atEnd ? "play from the start" : stopped ? "play" : "pause") + bar.keyHint("pause")
                    onClicked: bar.ov.runAction("pause")
                }
                BarButton {
                    id: nextBtn
                    objectName: "buttonNext"
                    st: bar.st
                    kind: "next"
                    // Nothing after the last item: shown disabled (as in the menu).
                    enabled: backend.playlist.current + 1 < backend.playlist.count
                    name: "Next item"
                    tip: "next item" + bar.keyHint("playlist_next")
                    onClicked: bar.ov.runAction("playlist_next")
                }
            }
        }

        // ---- row 3: tracks (a 1 : s 1.2 : shd 0.8 : vol its own width) ----
        Item {
            id: row3
            Layout.fillWidth: true
            implicitHeight: Math.ceil(tracksFm.height)
            FontMetrics { id: tracksFm; font.family: bar.st.family; font.pixelSize: bar.st.sizeTracks; font.weight: bar.st.weightSmall }
            readonly property real share: Math.max(0, width - volSlot.width - srcSlot.width - bar.st.slotGap * 4) / 3.0

            BarSlot {
                id: aSlot
                active: bar.marqueeActive
                objectName: "slotAudio"
                st: bar.st
                x: 0
                width: row3.share * 1.0
                height: parent.height
                label: "a"
                lang: bar.ov.audioSlot.lang || ""
                name: bar.ov.audioSlot.name || ""
                index: bar.ov.audioSlot.index || ""
                key: lang + "\n" + name + "\n" + index
                clickable: true
                onClicked: bar.ov.runAction("audio_track_next")
            }
            BarSlot {
                id: sSlot
                active: bar.marqueeActive
                objectName: "slotSub"
                st: bar.st
                x: aSlot.x + aSlot.width + bar.st.slotGap
                width: row3.share * 1.2
                height: parent.height
                label: "s"
                lang: bar.ov.subSlot.lang || ""
                name: bar.ov.subSlot.name || ""
                index: bar.ov.subSlot.index || ""
                key: lang + "\n" + name + "\n" + index
                clickable: true
                onClicked: bar.ov.runAction("sub_track_next")
            }
            BarSlot {
                id: shdSlot
                active: bar.marqueeActive
                objectName: "slotShader"
                st: bar.st
                x: sSlot.x + sSlot.width + bar.st.slotGap
                width: row3.share * 0.8
                height: parent.height
                label: "shd"
                lang: bar.ov.shaderSlot.key || ""
                name: bar.ov.shaderSlot.name || ""
                key: lang + "\n" + name
            }
            BarSlot {
                id: srcSlot
                active: bar.marqueeActive
                objectName: "slotSource"
                st: bar.st
                anchors.right: volSlot.left
                anchors.rightMargin: bar.st.slotGap
                // Fixed width (the widest marks), so turning a fix on shifts nothing.
                width: srcMetrics.width + fixedWidth
                height: parent.height
                label: ""
                name: bar.ov.sourceMarks || ""
                key: name
                TextMetrics {
                    id: srcMetrics
                    font.family: bar.st.family
                    font.pixelSize: bar.st.sizeTracks
                    font.weight: bar.st.weightSmall
                    text: "db! df"
                }
            }
            BarSlot {
                id: volSlot
                active: bar.marqueeActive
                objectName: "slotVolume"
                st: bar.st
                anchors.right: parent.right
                // Its own fixed width (the widest value, "muted"), so 95 -> 100 shifts nothing.
                width: volMetrics.width + fixedWidth
                height: parent.height
                label: "vol"
                name: bar.session.muted ? "muted" : String(Math.round(bar.session.volume * 100))
                key: name
                TextMetrics {
                    id: volMetrics
                    font.family: bar.st.family
                    font.pixelSize: bar.st.sizeTracks
                    font.weight: bar.st.weightSmall
                    text: "muted"
                }
            }
        }
    }
}
