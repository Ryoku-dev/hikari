import QtQuick
import QtQuick.Templates as T
import Lithic

// the open page's sections, hung under its line like a file's symbols: the one being read is
// marked as the page scrolls, and choosing one brings it to the top of the page
Item {
    id: root

    required property var hub
    required property var tree
    property bool shown: false
    property bool animate: true
    readonly property var sections: root.shown ? root.hub.outline : []
    readonly property int current: root.shown ? root.hub.outlineIndex : -1
    readonly property real rowHeight: hikari.tone.engraved ? 26 : 32
    readonly property real textStart: hikari.tone.engraved ? 55 : hikari.tone.navText + 12

    width: parent ? parent.width : 0
    height: root.shown && root.sections.length >= 2 ? list.implicitHeight + 4 : 0
    clip: true
    visible: height > 0
    Behavior on height {
        enabled: root.animate
        NumberAnimation { duration: hikari.tone.unfold; easing.type: hikari.tone.ease; easing.bezierCurve: Lithic.curveMove }
    }

    // the thread the sections hang on, from under the page's mark to the last of them; every
    // part is placed by anchors, so a right-to-left language mirrors it
    Rectangle {
        visible: hikari.tone.engraved
        anchors.left: parent.left
        anchors.leftMargin: 36
        y: 0
        width: 1
        height: Math.max(0, list.implicitHeight - root.rowHeight / 2)
        color: hikari.tone.guide
    }

    Column {
        id: list
        width: parent.width

        Repeater {
            model: root.sections
            delegate: T.AbstractButton {
                id: line
                required property var modelData
                required property int index
                readonly property bool here: line.index === root.current
                width: list.width
                height: Math.max(root.rowHeight, title.implicitHeight + 10)
                hoverEnabled: true
                focusPolicy: Qt.TabFocus
                Accessible.role: Accessible.Button
                Accessible.name: line.modelData.name
                onActiveFocusChanged: if (activeFocus) root.tree.reveal(line)
                onClicked: root.hub.chooseSection(line.index)
                Keys.onReturnPressed: line.clicked()
                Keys.onEnterPressed: line.clicked()
                Keys.onUpPressed: root.tree.step(line, -1)
                Keys.onDownPressed: root.tree.step(line, 1)

                background: Item {
                    CutRect {
                        anchors.fill: parent
                        anchors.leftMargin: hikari.tone.engraved ? 46 : hikari.tone.navText - 4
                        anchors.rightMargin: hikari.tone.navEdge
                        part: "nav"
                        pressSource: line
                        fill: line.down ? hikari.tone.press : hikari.tone.hover
                        opacity: line.hovered || line.visualFocus ? 1 : 0
                        Behavior on opacity { NumberAnimation { duration: hikari.tone.quick } }
                        FocusRing {
                            anchors.fill: parent
                            keyboardFocusVisible: line.visualFocus
                            part: "nav"
                        }
                    }
                }

                contentItem: Item {
                    Rectangle {
                        id: node
                        visible: hikari.tone.engraved
                        anchors.left: parent.left
                        anchors.leftMargin: 36 - width / 2 + 0.5
                        anchors.verticalCenter: parent.verticalCenter
                        width: line.here ? 7 : 5
                        height: width
                        radius: width / 2
                        color: line.here ? hikari.tone.accent : hikari.tone.side
                        border.width: line.here ? 0 : 1
                        border.color: line.hovered ? Lithic.fg2 : hikari.tone.guide
                        ChiselNumberBehavior on width { mark: true }
                        Behavior on color { ColorAnimation { duration: hikari.tone.quick } }
                    }
                    Label {
                        id: title
                        wrapMode: Text.Wrap
                        maximumLineCount: 2
                        anchors.left: parent.left
                        anchors.leftMargin: root.textStart + (hikari.tone.engraved && line.hovered && !line.here ? 2 : 0)
                        anchors.right: parent.right
                        anchors.rightMargin: hikari.tone.engraved ? 10 : hikari.tone.navEdge + 12
                        anchors.verticalCenter: parent.verticalCenter
                        text: line.modelData.name
                        typeRole: hikari.tone.engraved ? "caption" : "detail"
                        ink: line.here ? (hikari.tone.engraved ? Lithic.fg : Lithic.goldInk) : line.hovered ? Lithic.fg2 : hikari.tone.engraved ? Lithic.fg3 : Lithic.fg2
                        font.weight: !line.here ? Font.Normal : hikari.tone.engraved ? Font.DemiBold : Font.Medium
                        Behavior on anchors.leftMargin { NumberAnimation { duration: hikari.tone.travel; easing.type: hikari.tone.ease; easing.bezierCurve: Lithic.curveMove } }
                        Behavior on ink { ColorAnimation { duration: hikari.tone.quick } }
                    }
                }
            }
        }
    }
}
