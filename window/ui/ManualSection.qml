import QtQuick
import QtQuick.Layouts
import Lithic

// A 28/72 drafting-manual section for Settings and reference pages: on wide
// viewports the numbered heading and editorial note sit in a crisp left column
// beside the controls, eliminating giant 950px-wide empty rows and duplicated
// inner card titles. On narrow viewports it stacks gracefully.
Item {
    id: sec

    property string title: ""
    property string detail: ""
    property int index: 0
    property int total: 0
    default property alias contents: bodyCol.data

    readonly property bool split: width >= 760
    readonly property bool engraved: hikari.tone.engraved
    readonly property string markText: index && total
        ? String(index).padStart(2, "0") + " / " + String(total).padStart(2, "0") : ""

    Layout.fillWidth: true
    Layout.minimumWidth: 0
    Layout.topMargin: LithicTokens.space.s3
    implicitHeight: rootCol.implicitHeight

    ColumnLayout {
        id: rootCol
        width: sec.width
        spacing: LithicTokens.space.s2

        // Hairline drafting rule above every manual section after the first
        Rectangle {
            visible: sec.index > 1
            Layout.fillWidth: true
            Layout.bottomMargin: LithicTokens.space.s2
            height: 1
            color: hikari.tone.guide
        }

        GridLayout {
            Layout.fillWidth: true
            columns: sec.split ? 2 : 1
            columnSpacing: LithicTokens.space.s5
            rowSpacing: LithicTokens.space.s2

            ColumnLayout {
                Layout.fillWidth: !sec.split
                Layout.fillHeight: sec.split
                Layout.preferredWidth: sec.split ? 220 : -1
                Layout.minimumWidth: sec.split ? 200 : 0
                Layout.maximumWidth: sec.split ? 240 : 10000
                Layout.alignment: Qt.AlignTop | Qt.AlignLeft
                spacing: LithicTokens.space.s1

                RowLayout {
                    visible: sec.markText !== "" && sec.engraved
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    Label {
                        text: sec.markText
                        typeRole: "monoSm"
                        ink: hikari.tone.accent
                        numeric: true
                    }
                    Rectangle {
                        Layout.fillWidth: true
                        height: 1
                        color: hikari.tone.guide
                    }
                }
                Label {
                    Layout.fillWidth: true
                    text: sec.title
                    typeRole: Lithic.style.look.layer ? "group" : "section"
                    inkRole: "fg"
                    wrapMode: Text.Wrap
                }
                Label {
                    visible: sec.detail !== ""
                    Layout.fillWidth: true
                    text: sec.detail
                    typeRole: "detail"
                    inkRole: "fg3"
                    wrapMode: Text.Wrap
                }
                Item {
                    visible: sec.split
                    Layout.fillHeight: true
                }
            }

            ColumnLayout {
                id: bodyCol
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                Layout.alignment: Qt.AlignTop
                spacing: LithicTokens.space.s3
            }
        }
    }
}
