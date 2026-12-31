import QtQuick
import QtQuick.Layouts
import Lithic

// Reused Oni Helper PlanRows layout adapted to Hikari's Lithic library:
// renders short `label ... old -> new` diffs on a clean single RowLayout and
// automatically stacks longer diffs onto two crisp lines with natural wrapping
// so labels and values can never overlap or suffer mid-word truncation.
Column {
    id: root

    property var rows: []
    property int more: 0
    property bool quiet: false

    spacing: 2

    Repeater {
        model: root.rows
        delegate: Item {
            id: row
            required property var modelData
            required property int index

            readonly property string labelText: String(modelData.label || "")
            readonly property string from: String(modelData.from || "")
            readonly property string to: String(modelData.to || "")
            readonly property int totalChars: labelText.length + from.length + to.length
            readonly property bool singleLine: row.width >= 250 && totalChars <= 30

            width: root.width
            implicitHeight: (row.singleLine ? inlineRow.implicitHeight : stackedCol.implicitHeight) + 10
            height: implicitHeight

            Rectangle {
                visible: row.index > 0
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.top: parent.top
                height: 1
                color: Lithic.alpha(Lithic.fg, 0.1)
            }

            // Short diff: guaranteed non-overlapping single-line RowLayout
            RowLayout {
                id: inlineRow
                visible: row.singleLine
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                spacing: 10

                Label {
                    Layout.fillWidth: true
                    text: row.labelText
                    typeRole: "detail"
                    inkRole: root.quiet ? "fg2" : "fg"
                    elide: Text.ElideRight
                    maximumLineCount: 1
                }

                Row {
                    Layout.alignment: Qt.AlignRight | Qt.AlignVCenter
                    Layout.maximumWidth: Math.max(80, Math.round(inlineRow.width * 0.55))
                    spacing: 5

                    Label {
                        visible: row.from !== ""
                        text: row.from
                        typeRole: "monoSm"
                        inkRole: "fg3"
                    }
                    Glyph {
                        visible: row.from !== "" && row.to !== ""
                        anchors.verticalCenter: parent.verticalCenter
                        name: "arrow_forward"
                        size: 13
                        ink: Lithic.fg3
                    }
                    Label {
                        visible: row.to !== ""
                        text: row.to
                        typeRole: "monoSm"
                        font.weight: Font.DemiBold
                        inkRole: "fg"
                    }
                }
            }

            // Longer diff: crisp 2-line layout with natural wrapping (never overlaps or chops words)
            Column {
                id: stackedCol
                visible: !row.singleLine
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.verticalCenter: parent.verticalCenter
                spacing: 2

                Label {
                    visible: row.labelText !== ""
                    width: parent.width
                    text: row.labelText
                    typeRole: "detail"
                    inkRole: root.quiet ? "fg2" : "fg"
                    elide: Text.ElideRight
                    maximumLineCount: 1
                }

                Flow {
                    width: parent.width
                    spacing: 5

                    Label {
                        id: fromLbl
                        visible: row.from !== ""
                        width: Math.min(implicitWidth, stackedCol.width)
                        text: row.from
                        typeRole: "monoSm"
                        inkRole: "fg3"
                        wrapMode: Text.Wrap
                    }
                    Glyph {
                        visible: row.from !== "" && row.to !== ""
                        height: Math.max(13, Math.min(fromLbl.implicitHeight, toLbl.implicitHeight))
                        name: "arrow_forward"
                        size: 13
                        ink: Lithic.fg3
                    }
                    Label {
                        id: toLbl
                        visible: row.to !== ""
                        width: Math.min(implicitWidth, stackedCol.width)
                        text: row.to
                        typeRole: "monoSm"
                        font.weight: Font.DemiBold
                        inkRole: "fg"
                        wrapMode: Text.Wrap
                    }
                }
            }
        }
    }

    Label {
        visible: root.more > 0
        width: root.width
        text: Lithic.tr("and %1 more").arg(root.more)
        typeRole: "monoSm"
        inkRole: "fg3"
    }
}
