// The floating fullscreen bar's own palette and metrics. Every
// colour is explicit: no Kirigami.Theme / Breeze, and nothing shared with
// Style.qml (the tune panel and menus keep their green), so a change on
// either side never leaks into the other. Tune the bar here.
import QtQuick

QtObject {
    // ---- placement ----
    readonly property real widthShare: 0.5        // of the output's width (as before)
    readonly property real panelOpacity: 0.86     // the panel fill's alpha (as before)
    readonly property int floatMargin: 32         // logical px above the bottom edge
    readonly property int radius: 10

    // ---- colours ----
    readonly property color panel: Qt.rgba(0x0D / 255, 0x0B / 255, 0x08 / 255, panelOpacity)
    readonly property color border: Qt.rgba(1, 1, 1, 0.08)
    readonly property color primary: "#F2E6D2"
    readonly property color secondary: "#B8AC9A"
    readonly property color dim: "#74695A"
    readonly property color faint: "#4D463C"
    readonly property color line: "#2B261F"       // seek line, chapter-mark base
    readonly property color alarm: "#FF5A3C"
    readonly property real playedOpacity: 0.55

    // ---- type: Monaspace Argon, else the system monospace (never proportional) ----
    readonly property string family: Qt.fontFamilies().indexOf("Monaspace Argon") >= 0
        ? "Monaspace Argon" : "monospace"
    // Logical px (DP-1 runs at 1.45: x1.45 on the panel). Timing smallest,
    // tracks a step up, title and times largest.
    readonly property int sizeTiming: 13
    readonly property int sizeTracks: 15
    readonly property int sizeTitle: 18
    // Medium for the small rows (thin dim strokes on a dark panel lose
    // contrast on the QD-OLED); Regular for the large primary text.
    readonly property int weightSmall: Font.Medium
    readonly property int weightLarge: Font.Normal

    // ---- spacing ----
    readonly property int padX: 22
    readonly property int padY: 12
    readonly property int rowGap: 4
    readonly property int slotGap: 28
    readonly property int labelGap: 8              // label / lang / name / index inside a slot
    readonly property int titleGap: 32             // timing line to title slot, at least

    // ---- seek strip ----
    readonly property int seekHit: 24              // invisible hit strip, centred on the line
    readonly property real playedHeight: 1.5
    readonly property int playheadHeight: 12
    readonly property int chapterHeight: 8

    // ---- buttons (transport on the seek row; the beam control in the timing line) ----
    readonly property int buttonWidth: 30
    readonly property int buttonHeight: 24
    readonly property int buttonRadius: 5
    readonly property int buttonGap: 4
    readonly property int iconSize: 11
    readonly property color plate: Qt.rgba(1, 1, 1, 0.08)          // hovered
    readonly property color platePressed: Qt.rgba(1, 1, 1, 0.16)
    readonly property color plateRim: Qt.rgba(1, 1, 1, 0.22)
    readonly property color chipRim: Qt.rgba(1, 1, 1, 0.16)        // a resting control's outline
    readonly property int chipPadX: 4
    readonly property int chipPadY: 2

    // ---- marquee (long free text scrolls instead of eliding) ----
    readonly property int marqueeSpeed: 30         // logical px per second (one px per step)
    readonly property int marqueePauseMs: 1500     // still at the start and at the end

    // ---- transient highlight / event ----
    readonly property int highlightMs: 2000
}
