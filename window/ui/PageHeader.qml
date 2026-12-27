import QtQuick
import QtQuick.Layouts
import Lithic

// The heading every page opens with: its title, a lead that says what the
// page governs, an optional state line, a ruled strip of figures, and an
// optional right-aligned actions slot so top controls sit inline on the
// header band instead of pushing page content down another row.
Item {
    id: head
    property string title: ""
    property string lead: ""
    property string stateLine: ""
    property var facts: []
    default property alias actions: actionRow.data
    readonly property bool engraved: hikari.tone.engraved
    readonly property bool hasActions: actionRow.children.length > 0
    Layout.fillWidth: true
    Layout.minimumWidth: 0
    Layout.topMargin: LithicTokens.space.s1
    implicitHeight: rootCol.implicitHeight

    ColumnLayout {
        id: rootCol
        width: head.width
        spacing: LithicTokens.space.s2

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s3

            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: 3

                Label {
                    Layout.fillWidth: true
                    visible: !!text
                    text: head.title
                    typeRole: "sentence"
                    font.pixelSize: head.engraved ? 32 : token.pixelSize
                    lineHeight: head.engraved ? 40 : token.lineHeight
                    wrapMode: Text.Wrap
                    elide: Text.ElideNone
                }
                Label {
                    Layout.fillWidth: true
                    visible: !!text
                    text: head.lead
                    inkRole: "fg2"
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    visible: !!text
                    text: head.stateLine
                    typeRole: "detail"
                    inkRole: "fg"
                    wrapMode: Text.Wrap
                }
            }

            RowLayout {
                id: actionRow
                visible: head.hasActions
                Layout.alignment: Qt.AlignTop | Qt.AlignRight
                spacing: LithicTokens.space.s2
            }
        }

        // Ruled mono specimen strip for header facts
        Item {
            visible: head.facts && head.facts.length > 0
            Layout.fillWidth: true
            Layout.topMargin: 2
            implicitHeight: factsFlow.implicitHeight + (head.engraved ? 10 : 4)

            Rectangle {
                visible: head.engraved
                anchors.left: parent.left
                anchors.right: parent.right
                anchors.top: parent.top
                height: 1
                color: hikari.tone.guide
            }

            Flow {
                id: factsFlow
                anchors.left: parent.left
                anchors.right: parent.right
                y: head.engraved ? 8 : 2
                spacing: LithicTokens.space.s3
                Repeater {
                    model: head.facts
                    delegate: Row {
                        required property var modelData
                        required property int index
                        spacing: 6
                        Rectangle {
                            visible: head.engraved && index > 0
                            width: 1
                            height: 11
                            anchors.verticalCenter: parent.verticalCenter
                            color: hikari.tone.guideLit
                        }
                        Label {
                            text: modelData.label
                            typeRole: head.engraved ? "monoSm" : "detail"
                            inkRole: "fg3"
                            stamp: true
                            anchors.verticalCenter: parent.verticalCenter
                        }
                        Label {
                            text: String(modelData.value ?? "")
                            typeRole: head.engraved ? "monoSm" : "detail"
                            ink: modelData.lit ? hikari.tone.accent : Lithic.fg
                            numeric: true
                            anchors.verticalCenter: parent.verticalCenter
                        }
                    }
                }
            }
        }
    }
}
