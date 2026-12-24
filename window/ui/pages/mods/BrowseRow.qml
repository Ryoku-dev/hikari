import QtQuick
import QtQuick.Templates as T
import Lithic

// One Nexus catalogue result on the house row plane. The Tablet reserves a
// mark slot even without a mark, and a browse result only carries a picture
// sometimes, so the row is composed here: the leading slot exists only when
// the daemon gave a picture that loads. The row and its Files plaque open
// the mod's file list.
T.AbstractButton {
    id: row

    property var mod: null
    property string facts: ""
    property string summary: ""
    property bool first: true
    property bool last: true

    signal files()

    readonly property real artSize: height - LithicTokens.space.s2 * 2
    readonly property bool pictured: picture.status === Image.Ready

    text: mod?.name || ""
    // the summary clamps to two lines under the facts; a row without one
    // keeps the standard tablet height
    implicitHeight: Math.max(Lithic.style.size.tabletHeight,
                             copy.implicitHeight + LithicTokens.space.s2 * 2)
    hoverEnabled: true
    focusPolicy: Qt.StrongFocus
    Accessible.name: text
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
        Item {
            id: mark
            objectName: "browsePicture"
            visible: row.pictured
            x: Lithic.style.size.tabletInsetLeft
            anchors.verticalCenter: parent.verticalCenter
            width: row.artSize
            height: row.artSize

            CutRect {
                anchors.fill: parent
                part: "tile"
                fill: Lithic.stone3
                strokeColor: Lithic.vein
                strokeWidth: Lithic.style.size.hairline
            }
            Image {
                id: picture
                anchors.fill: parent
                // s1 clears the tile cut, so the picture stays rectangular
                anchors.margins: LithicTokens.space.s1
                source: row.mod?.picture_url || ""
                fillMode: Image.PreserveAspectCrop
                asynchronous: true
                cache: true
            }
        }
        Column {
            id: copy
            objectName: "browseCopy"
            x: row.pictured
                ? mark.x + mark.width + Lithic.style.size.tabletMarkGap
                : Lithic.style.size.tabletInsetLeft
            anchors.verticalCenter: parent.verticalCenter
            width: Math.max(0, trailing.x - x - LithicTokens.space.s3)
            Label {
                width: parent.width
                text: row.text
                typeRole: "row"
                maximumLineCount: 1
            }
            Label {
                width: parent.width
                text: row.facts
                typeRole: "caption"
                inkRole: "fg2"
                maximumLineCount: 1
            }
            Label {
                objectName: "browseSummary"
                width: parent.width
                visible: row.summary !== ""
                text: row.summary
                typeRole: "detail"
                inkRole: "fg3"
                maximumLineCount: 2
                wrapMode: Text.Wrap
                elide: Text.ElideRight
            }
        }
        Item {
            id: trailing
            anchors.right: parent.right
            anchors.rightMargin: Lithic.style.size.tabletInsetRight
            anchors.verticalCenter: parent.verticalCenter
            width: Math.max(Lithic.style.size.tabletTrailingMin,
                            Math.max(claim.implicitWidth, action.implicitWidth))
            height: parent.height

            Label {
                id: claim
                visible: !action.visible && !!text
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                text: row.mod?.adult ? Lithic.tr("Adult") : ""
                typeRole: "label"
                ink: row.mod?.adult ? Lithic.stone("failed") : Lithic.fg2
            }
            Plaque {
                id: action
                visible: row.hovered || row.visualFocus
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                small: true
                kind: "line"
                text: Lithic.tr("Files")
                onClicked: row.files()
            }
        }
    }
}
