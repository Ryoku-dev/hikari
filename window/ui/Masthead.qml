import QtQuick
import QtQuick.Layouts
import Lithic
import "Pages.js" as Pages

// The pane's running head: the sheet's section number, the folder and page,
// the clock, and the ruler that shows where the page is read to.
Item {
    id: root
    readonly property bool engraved: hikari.tone.engraved
    // About and the title page carry their own heading in the body (the hero
    // slab names the game), so the frame draws no second title above them.
    readonly property bool hero: hikari.routeKey === "about" || hikari.routeKey === "game"
    readonly property var folder: Pages.folders[hikari.folderIndex]
    readonly property string category: folder ? Lithic.tr(folder.name) : "Hikari"
    // The title page names itself in the running head as the web sheet did:
    // "STORE · Title", from detailTitle once the game loads, never the raw id.
    readonly property string place: hikari.routeKey === "game"
        ? Hikari.storeName(hikari.subpage.split("/")[0]).toUpperCase() + " · " + (hikari.detailTitle || Lithic.tr(hikari.spec.name))
        : root.category + "  /  " + Lithic.tr(hikari.spec.name)
    readonly property real progress: hikari.readProgress
    readonly property alias askButton: askBtn
    readonly property int endRoom: rightActions.implicitWidth + 14
    implicitHeight: engraved ? 40 : 46

    IconButton {
        id: menu
        x: 8
        anchors.verticalCenter: parent.verticalCenter
        glyph: "menu"
        accessibleName: Lithic.tr("Open navigation")
        visible: !hikari.wide
        onClicked: hikari.focusSearch()
    }
    RowLayout {
        id: lead
        x: hikari.wide ? 24 : 52
        width: root.width - x - root.endRoom
        y: root.engraved ? 2 : 0
        height: root.height - (root.engraved ? 12 : 0)
        spacing: 10
        Label {
            visible: root.engraved
            text: "§ " + hikari.spec.index
            typeRole: "monoSm"
            ink: hikari.tone.accent
            font.letterSpacing: 0.8
        }
        Label {
            objectName: "mastheadPlace"
            text: root.place
            typeRole: root.engraved ? "monoSm" : "detail"
            inkRole: "fg2"
            stamp: true
        }
        Label {
            visible: root.engraved && hikari.showGloss && lead.width > 520
            text: (root.folder ? root.folder.gloss + "・" : "") + hikari.spec.gloss
            typeRole: "caption"
            font.pixelSize: 11
            font.letterSpacing: 1
            inkRole: "fg3"
        }
        Item { Layout.fillWidth: true }
        Label {
            visible: Hikari.daemonState !== "live"
            text: Lithic.tr("Daemon offline")
            typeRole: root.engraved ? "monoSm" : "detail"
            ink: Lithic.amber
            stamp: true
        }
        Rectangle {
            visible: root.engraved && lead.width > 650
            implicitWidth: 3
            implicitHeight: 3
            color: Lithic.fg3
        }
        Label {
            id: clock
            visible: root.engraved
            text: Qt.formatTime(new Date(), "hh:mm")
            typeRole: "monoSm"
            font.letterSpacing: 1.2
            inkRole: "fg2"
            Timer {
                objectName: "clockTimer"
                // the sheet's clock is ambient life: it ticks only while the
                // window is focused and motion is allowed, as the Hub's does
                running: clock.visible && hikari.active && !Lithic.reduceMotion
                repeat: true
                interval: 1000
                onTriggered: clock.text = Qt.formatTime(new Date(), "hh:mm")
                onRunningChanged: if (running) clock.text = Qt.formatTime(new Date(), "hh:mm")
            }
        }
    }
    Row {
        id: rightActions
        anchors.right: parent.right
        anchors.rightMargin: 6
        anchors.verticalCenter: parent.verticalCenter
        spacing: 2
        Plaque {
            id: askBtn
            objectName: "askButton"
            kind: hikari.ryoniOpen ? "tonal" : "quiet"
            small: true
            glyph: "chat_bubble"
            text: Lithic.tr("Ryoni")
            accessibleName: Lithic.tr("Toggle Ryoni sidebar")
            onClicked: hikari.toggleRyoni()
        }
        IconButton { glyph: "refresh"; accessibleName: Lithic.tr("Refresh this page"); onClicked: hikari.refresh() }
        IconButton { glyph: "close"; accessibleName: Lithic.tr("Close Hikari"); onClicked: hikari.close() }
    }
    // the ruler: a tick every 8 px, every fifth one tall, drawn once per size or ink
    Canvas {
        id: ruler
        visible: root.engraved
        anchors.leftMargin: lead.x
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.rightMargin: root.endRoom
        anchors.bottom: parent.bottom
        anchors.bottomMargin: 2
        height: 7
        property color ink: Lithic.vein
        onInkChanged: requestPaint()
        onWidthChanged: requestPaint()
        onPaint: {
            const c = getContext("2d");
            c.reset();
            c.fillStyle = ruler.ink;
            for (let i = 0; i * 8 <= width; i++) {
                const tall = i % 5 === 0;
                c.fillRect(i * 8, tall ? 0 : 3, 1, tall ? 7 : 4);
            }
            c.fillRect(0, 6, width, 1);
        }
    }

    // where the page is read to
    Rectangle {
        visible: root.engraved && root.progress >= 0
        anchors.bottom: ruler.bottom
        x: ruler.x + Math.max(0, Math.min(1, root.progress)) * Math.max(0, ruler.width - width)
        width: 24
        height: 3
        color: hikari.tone.accent
        Behavior on x {
            NumberAnimation { duration: hikari.tone.quick; easing.type: Easing.OutCubic }
        }
    }
}