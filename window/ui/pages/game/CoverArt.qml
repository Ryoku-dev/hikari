import QtQuick
import QtQuick.Layouts
import Lithic

// The cover the web GameArt draws: the cached local art first, then the
// store's own URL, and a hatched plate with the store and title when neither
// loads. Art is content; the frame around it stays a cut card.
CutRect {
    id: cover

    property var game: null
    readonly property string raw: game?.artwork_local?.cover || game?.artwork_local?.square
        || game?.artwork?.cover || game?.artwork?.square || ""
    readonly property string src: raw.startsWith("http://") || raw.startsWith("https://") || raw.startsWith("data:")
        ? raw : (raw ? "file://" + raw.replace(/^file:\/\//, "") : "")

    part: "card"
    fill: Lithic.stone1
    strokeColor: Lithic.vein
    strokeWidth: 1
    implicitWidth: 200
    implicitHeight: 267

    Image {
        id: image
        anchors.fill: parent
        anchors.margins: 1
        source: cover.src
        fillMode: Image.PreserveAspectFit
        asynchronous: true
        visible: status === Image.Ready
    }

    Hatch {
        anchors.fill: parent
        anchors.margins: 1
        visible: image.status !== Image.Ready
    }
    ColumnLayout {
        anchors.fill: parent
        anchors.margins: LithicTokens.space.s3
        visible: image.status !== Image.Ready
        spacing: LithicTokens.space.s2
        Item { Layout.fillHeight: true }
        RowLayout {
            spacing: LithicTokens.space.s2
            Glyph { name: "storefront"; size: 16; ink: Lithic.fg3 }
            Label { text: cover.game?.store || ""; typeRole: "monoSm"; inkRole: "fg3"; stamp: true }
        }
        Label {
            Layout.fillWidth: true
            text: cover.game?.title || ""
            typeRole: "title"
            wrapMode: Text.Wrap
            maximumLineCount: 4
        }
        Item { Layout.fillHeight: true }
    }
}