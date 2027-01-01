// Flat overlay button: a mask-tinted Breeze icon and/or a short label.
// Hover is a static tint change, no animation.
import QtQuick
import QtQuick.Templates as T
import org.kde.kirigami as Kirigami

T.AbstractButton {
    id: btn
    property Style st: Style {}
    property string iconName: ""
    property bool active: false            // e.g. muted, tune mode
    property bool monoLabel: false
    property color tint: active ? st.accent : (hovered ? st.text : st.textDim)

    focusPolicy: Qt.NoFocus
    hoverEnabled: true
    implicitHeight: Math.round(st.unit * 1.8)
    implicitWidth: Math.max(implicitHeight, row.implicitWidth + st.gapL * 2)

    background: Rectangle {
        radius: btn.st.radius
        color: btn.pressed ? btn.st.selected : (btn.hovered ? btn.st.hover : "transparent")
    }
    contentItem: Item {
        Row {
            id: row
            anchors.centerIn: parent
            spacing: btn.st.gap
            Kirigami.Icon {
                visible: btn.iconName !== ""
                source: btn.iconName
                isMask: true
                color: btn.tint
                width: Kirigami.Units.iconSizes.smallMedium
                height: width
                anchors.verticalCenter: parent.verticalCenter
            }
            OvText {
                visible: btn.text !== ""
                text: btn.text
                color: btn.tint
                mono: btn.monoLabel
                small: true
                anchors.verticalCenter: parent.verticalCenter
            }
        }
    }
}
