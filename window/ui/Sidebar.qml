import QtQuick
import Lithic
import "Pages.js" as Pages
import "pages/library"

// The sidebar tree: folders with the sheet's numbered index, the open page's
// sections under it, and a search over the pages. Settings and About stand
// at the foot, as the web rail's footer does.
Rectangle {
    id: sidebar
    readonly property alias search: searchField
    readonly property string query: searchField.text.trim().toLowerCase()
    readonly property bool engraved: hikari.tone.engraved
    property var opened: [true, true]
    color: hikari.tone.side
    MouseArea { anchors.fill: parent; enabled: hikari.drawerOpen }

    function expand(index, open) {
        opened = opened.map((value, i) => i === index ? open : value)
    }
    function step(from, direction) {
        const to = from.nextItemInFocusChain(direction > 0)
        if (to) to.forceActiveFocus(Qt.TabFocusReason)
    }
    function reveal(item) {
        if (!item || !item.visible || !tree.visible) return
        const y = item.mapToItem(tree.contentItem, 0, 0).y
        if (y < tree.contentY) tree.contentY = y
        else if (y + item.height > tree.contentY + tree.height)
            tree.contentY = y + item.height - tree.height
    }
    function follow() {
        if (hikari.folderIndex >= 0) expand(hikari.folderIndex, true)
        settle.restart()
    }
    Timer {
        id: settle
        interval: hikari.tone.unfold + 1
        onTriggered: sidebar.reveal(tree.selected)
    }
    Item {
        id: head
        x: 12
        y: 8
        width: sidebar.width - 20
        height: sidebar.engraved ? 40 : 48
        Glyph {
            id: brand
            anchors.left: parent.left
            anchors.leftMargin: sidebar.engraved ? 2 : hikari.tone.nav.navInset
            anchors.verticalCenter: parent.verticalCenter
            name: "bolt"
            size: 20
            ink: hikari.tone.accent
            filled: true
        }
        Label {
            anchors.left: brand.right
            anchors.leftMargin: 10
            anchors.right: fold.left
            anchors.verticalCenter: parent.verticalCenter
            text: "Hikari" + (sidebar.engraved && hikari.showGloss ? "  光" : "")
            typeRole: sidebar.engraved ? "group" : "section"
            inkRole: sidebar.engraved ? "fg2" : "fg"
            stamp: true
        }
        IconButton {
            id: fold
            anchors.right: parent.right
            anchors.verticalCenter: parent.verticalCenter
            readonly property bool anyOpen: sidebar.opened.some(Boolean)
            small: true
            glyph: anyOpen ? "unfold_less" : "unfold_more"
            accessibleName: anyOpen ? Lithic.tr("Close every folder") : Lithic.tr("Open every folder")
            enabled: !sidebar.query
            onClicked: sidebar.opened = sidebar.opened.map(() => !anyOpen)
        }
    }

    Search {
        id: searchField
        x: sidebar.engraved ? 10 : 12
        y: head.y + head.height + (sidebar.engraved ? 2 : 4)
        width: sidebar.width - x * 2
        height: sidebar.engraved ? 36 : Math.min(44, implicitHeight)
        placeholderText: Lithic.tr("Search")
        accessibleName: Lithic.tr("Search pages")
        shortcutHint: "Ctrl K"
        selectByMouse: true
        onAccepted: if (results.currentItem) results.currentItem.open()
        Keys.onDownPressed: if (sidebar.query) results.incrementCurrentIndex(); else folders.itemAt(0).header.forceActiveFocus(Qt.TabFocusReason)
        Keys.onUpPressed: results.decrementCurrentIndex()
        Keys.onEscapePressed: { clear(); hikari.focusPage() }
    }

    Flickable {
        id: tree
        anchors.top: searchField.bottom
        anchors.topMargin: 12
        anchors.bottom: foot.top
        anchors.bottomMargin: 8
        x: sidebar.engraved ? 2 : 0
        // rows stop short of the scroll rail's grab area
        width: sidebar.width - (treeRail.visible ? treeRail.implicitWidth + LithicTokens.space.s2 : 8)
        visible: !sidebar.query
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        contentWidth: width
        contentHeight: column.implicitHeight
        property Item selected: null

        Column {
            id: column
            width: tree.width
            // Material's folders are one segmented group, their rows 2 apart
            spacing: hikari.tone.segmented ? 0 : 6
            Repeater {
                id: folders
                model: Pages.folders
                delegate: Column {
                    id: branch
                    required property int index
                    required property var modelData
                    readonly property alias header: headRow
                    readonly property bool expanded: sidebar.opened[index]
                    readonly property bool current: hikari.folderIndex === index
                    width: column.width

                    NavRow {
                        id: headRow
                        width: parent.width
                        folder: true
                        expanded: branch.expanded
                        holdsSelection: branch.current && !expanded
                        numeral: Pages.pad(branch.index + 1)
                        text: Lithic.tr(branch.modelData.name)
                        gloss: branch.modelData.gloss
                        glyph: branch.modelData.glyph
                        groupFirst: branch.index === 0
                        groupLast: branch.index === folders.count - 1 && !branch.expanded
                        trailing: String(branch.modelData.pages.filter(i => Pages.pages[i].key !== "hubcap" || Hikari.hubcapEnabled).length)
                        onClicked: sidebar.expand(branch.index, !expanded)
                        onFolded: open => sidebar.expand(branch.index, open)
                        onStepped: direction => sidebar.step(headRow, direction)
                        onActiveFocusChanged: if (activeFocus) sidebar.reveal(headRow)
                    }

                    Item {
                        width: parent.width
                        height: branch.expanded ? leaves.implicitHeight + 4 : 0
                        visible: height > 0
                        clip: true
                        Behavior on height {
                            NumberAnimation {
                                duration: hikari.tone.unfold
                                // the round designs unfold on their style's curve, which never
                                // passes its end: a height that moves the rows below must not bob
                                easing.type: Easing.BezierSpline
                                easing.bezierCurve: sidebar.engraved ? Lithic.curveMove : Lithic.curve
                            }
                        }
                        Rectangle {
                            visible: sidebar.engraved
                            x: 16
                            width: 1
                            readonly property var last: {
                                for (let i = pages.count - 1; i >= 0; --i) {
                                    const item = pages.itemAt(i)
                                    if (item && item.visible) return item
                                }
                                return null
                            }
                            height: last ? last.y + last.lineHeight / 2 : 0
                            color: branch.current ? hikari.tone.guideLit : hikari.tone.guide
                        }
                        Column {
                            id: leaves
                            width: parent.width
                            Repeater {
                                id: pages
                                model: branch.modelData.pages
                                delegate: Column {
                                    id: leaf
                                    required property int modelData
                                    required property int index
                                    readonly property var entry: Pages.pages[modelData]
                                    readonly property real lineHeight: page.height
                                    visible: entry.key !== "hubcap" || Hikari.hubcapEnabled
                                    width: leaves.width
                                    NavRow {
                                        id: page
                                        width: parent.width
                                        depth: 1
                                        groupLast: branch.index === folders.count - 1 && leaf.index === pages.count - 1
                                        text: Lithic.tr(leaf.entry.name)
                                        gloss: leaf.entry.gloss
                                        glyph: sidebar.engraved ? "" : leaf.entry.glyph
                                        selected: hikari.pageIndex === leaf.modelData
                                        activity: leaf.entry.key === "downloads"
                                            ? (Object.keys(LibraryData.installs).length + Object.keys(LibraryData.running).length > 0 ? "becoming" : "")
                                            : leaf.entry.key === "mods" && Hikari.modsJob ? "becoming"
                                            : leaf.entry.key === "settings" && Hikari.updateInfo?.available ? "attention" : ""
                                        onClicked: hikari.navigate(leaf.entry.key)
                                        onFolded: {
                                            branch.header.forceActiveFocus(Qt.TabFocusReason)
                                            sidebar.expand(branch.index, false)
                                        }
                                        onStepped: direction => sidebar.step(page, direction)
                                        onActiveFocusChanged: if (activeFocus) sidebar.reveal(page)
                                        onSelectedChanged: if (selected) tree.selected = page
                                    }
                                    NavOutline {
                                        hub: hikari
                                        tree: sidebar
                                        shown: page.selected
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
    }
    ScrollRail {
        id: treeRail
        anchors.right: parent.right
        anchors.top: tree.top
        anchors.bottom: tree.bottom
        flickable: tree
        visible: overflowing && tree.visible
    }

    ListView {
        id: results
        anchors.fill: tree
        visible: !!sidebar.query
        clip: true
        boundsBehavior: Flickable.StopAtBounds
        property var matches: sidebar.query
            ? Pages.search(sidebar.query, s => Lithic.tr(s)).filter(p => p.key !== "hubcap" || Hikari.hubcapEnabled)
            : []
        onMatchesChanged: currentIndex = count ? 0 : -1
        model: matches
        delegate: NavRow {
            id: result
            required property var modelData
            required property int index
            width: results.width
            text: Lithic.tr(modelData.name)
            glyph: modelData.glyph
            groupFirst: index === 0
            groupLast: index === results.count - 1
            selected: ListView.isCurrentItem
            onClicked: open()
            onStepped: direction => direction > 0 ? results.incrementCurrentIndex() : results.decrementCurrentIndex()
            function open() { hikari.navigate(modelData.key) }
        }
        Label {
            anchors.centerIn: parent
            visible: !results.count
            text: Lithic.tr("No pages match “%1”").arg(searchField.text.trim())
            inkRole: "fg3"
        }
    }

    Column {
        id: foot
        anchors.bottom: parent.bottom
        anchors.bottomMargin: 12
        x: hikari.tone.segmented ? 0 : 4
        width: sidebar.width - 8 - x
        spacing: hikari.tone.segmented ? 2 : 0
        Rectangle {
            // a segmented row stands apart by its own tone
            visible: !hikari.tone.segmented
            width: parent.width - 16
            x: 8
            height: 1
            color: hikari.tone.guide
        }
        NavRow {
            id: settingsRow
            width: parent.width
            text: Lithic.tr("Settings")
            gloss: "設定"
            glyph: "settings"
            groupFirst: true
            selected: hikari.routeKey === "settings"
            activity: Hikari.updateInfo?.available ? "attention" : ""
            onClicked: hikari.navigate("settings")
            onStepped: direction => sidebar.step(settingsRow, direction)
        }
        // Settings is a foot row, not a folder leaf, so its outline hangs here.
        NavOutline {
            hub: hikari
            tree: sidebar
            shown: settingsRow.selected
        }
        NavRow {
            id: aboutRow
            width: parent.width
            text: Lithic.tr("About")
            gloss: "奥付"
            glyph: "info"
            groupLast: true
            trailing: Hikari.version
            selected: hikari.routeKey === "about"
            onClicked: hikari.navigate("about")
            onStepped: direction => sidebar.step(aboutRow, direction)
        }
    }
}