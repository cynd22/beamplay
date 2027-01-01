// One line of bar text: Monaspace Argon (BarStyle.family), lowercase by
// font.capitalization (the strings themselves are untouched), tabular figures,
// never wraps.
import QtQuick

Text {
    property BarStyle st: BarStyle {}
    property int size: st.sizeTracks
    font.family: st.family
    font.pixelSize: size
    font.weight: size >= st.sizeTitle ? st.weightLarge : st.weightSmall
    font.capitalization: Font.AllLowercase
    font.features: { "tnum": 1, "calt": 0 }
    textFormat: Text.PlainText
    wrapMode: Text.NoWrap
    maximumLineCount: 1
    verticalAlignment: Text.AlignVCenter
    color: st.primary
}
