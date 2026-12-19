import QtQuick
import Lithic

// A game's cover or square thumb. The daemon hands over a local cache path
// (artwork_local); a native Image reads the file directly, so the web's art
// proxy is not needed. Until the picture is ready, or without one, a hatched
// plate carries the store mark and the title.
Item {
    id: art

    property var game: null
    property bool thumb: false

    readonly property string pictureSource: {
        const g = game
        if (!g) return ""
        const raw = g.artwork_local?.cover || g.artwork_local?.square
            || g.artwork?.cover || g.artwork?.square || ""
        if (!raw) return ""
        if (raw.startsWith("http://") || raw.startsWith("https://")
            || raw.startsWith("data:") || raw.startsWith("file:")) return raw
        return "file://" + raw
    }

    width: thumb ? 56 : 164
    height: thumb ? width : width * 4 / 3

    Image {
        id: picture
        anchors.fill: parent
        visible: status === Image.Ready
        source: art.pictureSource
        sourceSize.width: Math.round(art.width)
        fillMode: Image.PreserveAspectCrop
        asynchronous: true
        Accessible.ignored: true
    }

    CutRect {
        anchors.fill: parent
        visible: picture.status !== Image.Ready
        part: "tile"
        fill: Lithic.stone3
        strokeColor: Lithic.vein
        strokeWidth: LithicTokens.size.hairline

        Hatch { anchors.fill: parent }

        // a thumb shows only the store mark; a cover names the game
        StoreMark {
            anchors.centerIn: parent
            visible: art.thumb
            store: art.game?.store || ""
            size: 16
            ink: Lithic.fg2
        }
        Column {
            anchors.fill: parent
            anchors.margins: LithicTokens.space.s3
            visible: !art.thumb
            spacing: LithicTokens.space.s2
            Row {
                spacing: LithicTokens.space.s2
                StoreMark {
                    anchors.verticalCenter: parent.verticalCenter
                    store: art.game?.store || ""
                    size: 15
                    ink: Lithic.fg2
                }
                Label {
                    anchors.verticalCenter: parent.verticalCenter
                    text: art.game?.store || ""
                    typeRole: "monoSm"
                    stamp: true
                    inkRole: "fg2"
                }
            }
            Label {
                width: parent.width
                text: art.game?.title || ""
                typeRole: "title"
                wrapMode: Text.Wrap
                maximumLineCount: 3
            }
        }
    }
}
