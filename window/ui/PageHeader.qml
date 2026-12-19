import QtQuick
import QtQuick.Layouts
import Lithic

// The heading every page opens with: its title, a lead that says what the
// page governs, an optional state line and a strip of figures.
Item {
    id: head
    property string title: ""
    property string lead: ""
    property string stateLine: ""
    property var facts: []
    readonly property bool engraved: hikari.tone.engraved
    Layout.fillWidth: true
    Layout.minimumWidth: 0
    Layout.topMargin: LithicTokens.space.s2
    implicitHeight: words.implicitHeight

    Column {
        id: words
        width: head.width
        Label {
            width: parent.width
            visible: !!text
            text: head.title
            typeRole: "sentence"
            font.pixelSize: head.engraved ? 32 : token.pixelSize
            lineHeight: head.engraved ? 40 : token.lineHeight
            wrapMode: Text.Wrap
            elide: Text.ElideNone
        }
        Label {
            width: parent.width
            visible: !!text
            topPadding: 4
            text: head.lead
            inkRole: "fg2"
            wrapMode: Text.Wrap
        }
        Label {
            width: parent.width
            visible: !!text
            topPadding: 6
            text: head.stateLine
            typeRole: "detail"
            inkRole: "fg"
            wrapMode: Text.Wrap
        }
        Flow {
            width: parent.width
            topPadding: 16
            spacing: 16
            Repeater {
                model: head.facts
                delegate: Row {
                    required property var modelData
                    spacing: 6
                    Label {
                        text: modelData.label
                        typeRole: head.engraved ? "monoSm" : "detail"
                        inkRole: "fg3"
                        stamp: true
                    }
                    Label {
                        text: modelData.value
                        typeRole: head.engraved ? "monoSm" : "detail"
                        ink: modelData.lit ? hikari.tone.accent : Lithic.fg
                        numeric: true
                    }
                }
            }
        }
    }
}