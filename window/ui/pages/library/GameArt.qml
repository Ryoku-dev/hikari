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
    property bool showFallbackText: true
    // Optional fixed decode dimensions so animated containers (like Shelf preview)
    // never re-decode the image on every frame while resizing.
    property int decodeWidth: 0
    property int decodeHeight: 0

    readonly property real ratio: variant === "banner" ? 16 / 9 : variant === "thumb" ? 1 : 3 / 4
    readonly property bool isStoreRemote: {
        const g = game || {}
        const st = String(g.store || "").toLowerCase()
        if (st !== "epic" && st !== "gog" && st !== "amazon") return false
        const local = g.artwork_local || {}
        const remote = g.artwork || {}
        const hasLocal = !!(variant === "banner" ? (local.cover || local.square) : (local.square || local.cover))
        const hasRemote = !!(variant === "banner" ? (remote.cover || remote.square) : (remote.square || remote.cover))
        return !hasLocal && hasRemote
    }
    readonly property string raw: {
        const g = game || {}
        const local = g.artwork_local || {}
        const remote = g.artwork || {}
        const storeLazy = g.store === "sources" ? LibraryData.coverFor(g)
            : g.store === "hubcap" ? LibraryData.hubcapCoverFor(g) : ""
        if (storeLazy) return storeLazy
        const resolved = LibraryData.resolvedCoverFor(g)
        if (resolved) return resolved
        const localPick = variant === "banner" ? (local.cover || local.square) : (local.square || local.cover)
        if (localPick) return localPick
        // Avoid firing dozens of raw multi-MB remote CDN loads at once when the
        // daemon supports batched artwork.covers thumbnail fetching.
        if (isStoreRemote && Hikari.daemonState === "live"
            && !LibraryData.artworkCoversUnsupported && !LibraryData.isCoverFallback(g)) {
            return ""
        }
        return variant === "banner" ? (remote.cover || remote.square || "") : (remote.square || remote.cover || "")
    }
    readonly property url source: Hikari.fileUrl(raw)
    readonly property bool thumb: variant === "thumb"
    readonly property url resolvedSource: picture.status === Image.Ready ? picture.source : ""

    function requestThumb() {
        if (art.isStoreRemote) LibraryData.requestCover(art.game, art.variant)
    }
    Component.onCompleted: requestThumb()
    onGameChanged: requestThumb()
    onVariantChanged: requestThumb()

    Connections {
        target: Hikari
        function onDaemonStateChanged() {
            if (Hikari.daemonState === "live") art.requestThumb()
        }
    }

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
            visible: picture.status !== Image.Ready && picture.implicitWidth <= 0

            Loader {
                anchors.fill: parent
                active: picture.status !== Image.Ready && Lithic.style.look.engraved
                sourceComponent: Hatch {}
            }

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
                visible: !art.thumb && art.showFallbackText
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
            retainWhileLoading: true
            opacity: status === Image.Ready || implicitWidth > 0 ? 1 : 0
            visible: opacity > 0
            fillMode: Image.PreserveAspectCrop
            asynchronous: true
            cache: true
            sourceSize.width: art.decodeWidth > 0
                ? art.decodeWidth
                : (art.variant === "banner" ? 640 : art.variant === "thumb" ? 128 : 360)
            sourceSize.height: art.decodeHeight > 0
                ? art.decodeHeight
                : (art.variant === "banner" ? 360 : art.variant === "thumb" ? 128 : 480)
            ChiselNumberBehavior on opacity { duration: Lithic.style.motion.hoverIn }
        }
    }
}