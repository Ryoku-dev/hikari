import QtQuick
import QtQuick.Layouts
import Lithic

// The web log pre: a cut field block holding mono lines, scrollable when
// tall. The clip is the scroll boundary, not a rounding.
CutRect {
    id: block

    property string text: ""
    property int maxHeight: 260

    Layout.fillWidth: true
    Layout.minimumWidth: 0
    part: "card"
    fill: Lithic.stone1
    strokeColor: Lithic.vein
    strokeWidth: 1
    implicitHeight: Math.min(maxHeight, lines.implicitHeight + LithicTokens.space.s3 * 2)

    Flickable {
        id: scroll
        anchors.fill: parent
        anchors.margins: LithicTokens.space.s3
        contentWidth: width
        contentHeight: lines.implicitHeight
        clip: true
        interactive: contentHeight > height
        boundsBehavior: Flickable.StopAtBounds
        Label {
            id: lines
            width: parent.width
            text: block.text
            typeRole: "mono"
            inkRole: "fg2"
            wrapMode: Text.WrapAnywhere
        }
    }
    ScrollRail {
        parent: scroll
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.bottom: parent.bottom
        flickable: scroll
    }
}