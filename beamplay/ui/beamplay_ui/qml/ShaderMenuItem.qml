// One shader in the library window's View ▸ Shaders menu (Main.qml): a row
// from shaders.py's customTopItems / suggestedItems / moreSuggestedItems /
// groupItems {path, title, label?, why, checked, restart}. The why (the
// suggested list's, else the file's `# why:` line) is the tooltip and the
// accessible description.
import QtQuick
import QtQuick.Controls as QQC2
import org.kde.kirigami as Kirigami

QQC2.MenuItem {
    required property var modelData
    property string namePrefix: "shaderItem:"     // All's folder copies: "allShaderItem:"
    objectName: namePrefix + modelData.path
    text: (modelData.label || modelData.title) + (modelData.restart ? "  (restart)" : "")
    checkable: true
    checked: modelData.checked
    Accessible.name: text
    onTriggered: extras.shaders.choose(modelData.path)
    Accessible.description: modelData.why || ""
    QQC2.ToolTip.text: modelData.why || ""
    QQC2.ToolTip.visible: hovered && (modelData.why || "") !== ""
    QQC2.ToolTip.delay: Kirigami.Units.toolTipDelay
}
