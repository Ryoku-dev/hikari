import QtQuick
import QtQuick.Templates as T
import Lithic

// One line under "Needs you" or "System quiet": a pressable row with its
// state mark and a title that wraps. The library Tablet reserves room for a
// trailing claim these lines do not carry, which clipped their titles in a
// narrow column, so the row is composed here from the same parts.
T.AbstractButton {
    id: row

    property alias title: row.text
    property string facts: ""
    property string tone: "idle"
    property bool first: true
    property bool last: true

    implicitHeight: Math.max(Lithic.style.size.tabletHeightCompact,
                             copy.implicitHeight + LithicTokens.space.s2 * 2)
    hoverEnabled: true
    focusPolicy: Qt.StrongFocus
    Accessible.name: title
    Accessible.description: facts

    background: RowPlane {
        first: row.first
        last: row.last
        hovered: row.hovered
        held: row.down
        focused: row.visualFocus
        pressSource: row
    }

    contentItem: Item {
        Notch {
            anchors.left: parent.left
            anchors.top: parent.top
            visible: Lithic.style.look.engraved
            size: LithicTokens.cut.notch
            fill: row.tone === "idle" ? Lithic.stone1 : Lithic.stone(row.tone)
        }
        Rectangle {
            visible: !Lithic.style.look.engraved && row.tone !== "idle"
            x: 5
            anchors.verticalCenter: parent.verticalCenter
            width: 5
            height: 5
            radius: 2.5
            color: Lithic.stone(row.tone)
        }
        Column {
            id: copy
            anchors.left: parent.left
            anchors.leftMargin: Lithic.style.size.tabletInsetLeft
            anchors.right: parent.right
            anchors.rightMargin: Lithic.style.size.tabletInsetRight
            anchors.verticalCenter: parent.verticalCenter
            spacing: 2
            Label {
                width: parent.width
                text: row.title
                typeRole: "row"
                wrapMode: Text.Wrap
                elide: Text.ElideNone
                maximumLineCount: 2
            }
            Label {
                width: parent.width
                text: row.facts
                typeRole: "caption"
                inkRole: "fg2"
                wrapMode: Text.Wrap
                maximumLineCount: 2
            }
        }
    }
}
