import QtQuick
import QtQuick.Layouts
import "../.."
import Lithic

// A game's cover, banner or thumb. A cached cover is a file on disk and loads
// straight from it; a remote URL loads as it is. The image is asynchronous and
// sized to the box, so a grid of hundreds only decodes what it shows. Until a
// picture is ready (or when it fails) the frame shows the store and title on a
// hatch, the web GameArt fallback. The cut frame is the library's; the image is
// bounded by a rectangular clip set inside the cut, never rounded by hand.
Item {
    id: art

    property var game: null
    property string variant: "cover" // cover | banner | thumb

    readonly property real ratio: variant === "banner" ? 16 / 9 : variant === "thumb" ? 1 : 3 / 4
    readonly property string raw: {
        const g = game || {}
        const local = g.artwork_local || {}
        const remote = g.artwork || {}
        const lazy = g.store === "sources" ? LibraryData.coverFor(g)
            : g.store === "hubcap" ? LibraryData.hubcapCoverFor(g) : ""
        return lazy || local.cover || local.square || remote.cover || remote.square || ""
    }
    readonly property url source: {
        if (!raw) return ""
        if (/^(https?:|data:)/.test(raw)) return raw
        return "file://" + raw
    }
    readonly property bool thumb: variant === "thumb"

    implicitWidth: 200
    implicitHeight: Math.round(width / ratio)

    CutRect {
        anchors.fill: parent
        part: "tile"
        fill: Lithic.stone3
        strokeColor: Lithic.vein
        strokeWidth: Lithic.style.size.hairline
    }
    Item {
        anchors.fill: parent
        // s1 clears the tile cut in every style, so the clip stays rectangular
        anchors.margins: LithicTokens.space.s1
        clip: true

        Item {
            anchors.fill: parent
            visible: picture.status !== Image.Ready

            Hatch { anchors.fill: parent; visible: Lithic.style.look.engraved }

            StoreMark {
                anchors.centerIn: parent
                visible: art.thumb
                store: (art.game || {}).store || ""
                size: 16
                ink: Lithic.fg3
            }
            ColumnLayout {
                anchors.fill: parent
                anchors.margins: LithicTokens.space.s2
                visible: !art.thumb
                spacing: LithicTokens.space.s2
                Row {
                    spacing: 5
                    StoreMark { store: (art.game || {}).store || ""; size: 15; ink: Lithic.fg2 }
                    Label {
                        text: LibraryData.storeLabel((art.game || {}).store || "")
                        typeRole: "monoSm"
                        inkRole: "fg2"
                        stamp: true
                        anchors.verticalCenter: parent.verticalCenter
                    }
                }
                Item { Layout.fillHeight: true }
                Label {
                    Layout.fillWidth: true
                    text: (art.game || {}).title || ""
                    typeRole: "title"
                    inkRole: "fg2"
                    wrapMode: Text.Wrap
                    maximumLineCount: 3
                    elide: Text.ElideRight
                }
            }
        }
        Image {
            id: picture
            anchors.fill: parent
            source: art.source
            visible: status === Image.Ready
            fillMode: Image.PreserveAspectCrop
            asynchronous: true
            cache: true
            sourceSize.width: Math.min(1024, Math.ceil(art.width * Screen.devicePixelRatio))
            sourceSize.height: Math.min(1024, Math.ceil(art.height * Screen.devicePixelRatio))
        }
    }
}