import QtQuick
import QtQuick.Layouts
import QtQuick.Templates as T
import Lithic
import "../.."
import "../library"

// ryofiles Folio-inspired games rail: slim instant search bar at top, flat
// hairline-separated rows with subtle StateWash hover/selection, no nested
// cards, and clean collapsible unconfigured section (zero header overlaps).
// Typing searches across all supported games immediately, surfacing titles in
// the user's Hikari library first.
ColumnLayout {
    id: list

    property var games: []
    property var library: []
    property var status: null
    property string selectedId: ""
    property bool showUnconfigured: false
    property string query: ""

    readonly property alias searchField: filterField

    signal openGame(var game)
    signal setFolder(var game)

    function findCover(g) {
        if (!g) return null
        const byId = list.library.find(l => l.id === g.id)
        if (byId) return byId
        const appId = String(g.steam_app_id || "")
        if (appId) {
            const bySteam = list.library.find(l => String(l.id) === appId || String(l.steam_app_id || "") === appId)
            if (bySteam) return bySteam
        }
        return null
    }

    function inLibrary(g) {
        if (!g) return false
        if (findCover(g)) return true
        const title = String(g.name || "").toLowerCase()
        if (!title) return false
        return list.library.some(l => String(l.title || "").toLowerCase() === title && l.installed)
    }

    function matchesQuery(g) {
        const q = list.query.trim().toLowerCase()
        if (!q) return true
        return String(g.name || "").toLowerCase().includes(q)
            || String(g.id || "").toLowerCase().includes(q)
            || String(g.nexus_domain || "").toLowerCase().includes(q)
    }

    readonly property bool searching: list.query.trim().length > 0
    readonly property var deployed: games.filter(g => g.configured && g.deploy_active && matchesQuery(g))
    readonly property var ready: games.filter(g => g.configured && !g.deploy_active && matchesQuery(g))
    readonly property var restAll: games.filter(g => !g.configured && matchesQuery(g))
        .slice()
        .sort((a, b) => {
            const ao = inLibrary(a) ? 0 : 1
            const bo = inLibrary(b) ? 0 : 1
            if (ao !== bo) return ao - bo
            return String(a.name || "").localeCompare(String(b.name || ""))
        })
    readonly property bool expandRest: showUnconfigured || searching
    readonly property int matchCount: deployed.length + ready.length + restAll.length

    Layout.fillWidth: true
    Layout.minimumWidth: 0
    spacing: LithicTokens.space.s2

    // Slim Folio search bar (modeled on ryofiles/FindBar.qml)
    CutRect {
        Layout.fillWidth: true
        Layout.preferredHeight: 34
        Layout.alignment: Qt.AlignTop
        part: "search"
        fill: Lithic.mix(hikari.tone.pane, Lithic.fg, filterField.activeFocus ? (Lithic.dark ? 0.14 : 0.08) : (Lithic.dark ? 0.08 : 0.05))
        strokeColor: filterField.activeFocus ? hikari.tone.guideLit : "transparent"
        strokeWidth: filterField.activeFocus ? 1 : 0

        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: 10
            anchors.rightMargin: 6
            spacing: 8

            Glyph {
                name: "search"
                size: 16
                ink: filterField.activeFocus ? hikari.tone.accent : Lithic.fg3
            }

            T.TextField {
                id: filterField
                objectName: "modGamesSearch"
                Layout.fillWidth: true
                Layout.fillHeight: true
                verticalAlignment: TextInput.AlignVCenter
                color: Lithic.fg
                selectionColor: Lithic.sel
                selectedTextColor: Lithic.onSel
                font.family: Lithic.font.sans
                font.pixelSize: 13
                selectByMouse: true
                clip: true
                background: null
                Accessible.name: Lithic.tr("Filter games")
                onTextChanged: list.query = text
                Keys.onEscapePressed: {
                    if (text.length > 0) clear()
                    else hikari.focusPage()
                }
                Label {
                    anchors.verticalCenter: parent.verticalCenter
                    width: parent.width
                    visible: filterField.text === "" && filterField.preeditText === ""
                    text: Lithic.tr("Filter games...")
                    typeRole: "detail"
                    inkRole: "fg3"
                    elide: Text.ElideRight
                }
            }

            Label {
                visible: !list.searching && !filterField.activeFocus
                text: "/"
                typeRole: "monoSm"
                inkRole: "fg3"
            }

            T.AbstractButton {
                visible: list.searching
                width: 24
                height: 24
                hoverEnabled: true
                focusPolicy: Qt.NoFocus
                Accessible.name: Lithic.tr("Clear search")
                onClicked: filterField.clear()
                HoverHandler { cursorShape: Qt.PointingHandCursor }
                background: CutRect {
                    part: "iconButton"
                    fill: parent.hovered ? hikari.tone.hover : "transparent"
                }
                contentItem: Glyph {
                    anchors.centerIn: parent
                    name: "close"
                    size: 15
                    ink: parent.hovered ? Lithic.fg : Lithic.fg3
                }
            }
        }
    }

    Rectangle {
        Layout.fillWidth: true
        height: 1
        color: hikari.tone.guide
    }

    // Flat ryofiles-style row with StateWash hover/selection & subtle trailing dot
    component FolioGameRow: T.AbstractButton {
        id: row
        required property var modelData
        property bool configured: true
        readonly property var cover: list.findCover(modelData)
        readonly property bool owned: list.inLibrary(modelData)
        readonly property bool isSelected: modelData.id === list.selectedId
        readonly property bool isDeployed: !!modelData.deploy_active

        Layout.fillWidth: true
        implicitHeight: 46
        text: modelData.name
        hoverEnabled: true
        focusPolicy: Qt.TabFocus
        Accessible.role: Accessible.Button
        Accessible.name: modelData.name
        onClicked: list.openGame(modelData)

        HoverHandler { cursorShape: Qt.PointingHandCursor }

        scale: row.down && !Lithic.reduceMotion ? 0.985 : 1
        Behavior on scale {
            NumberAnimation {
                duration: Lithic.duration(row.down ? 70 : 180)
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Lithic.curveMove
            }
        }

        background: CutRect {
            part: "row"
            fill: row.isSelected
                ? Lithic.mix(hikari.tone.pane, hikari.tone.accent, Lithic.dark ? 0.16 : 0.14)
                : row.hovered ? hikari.tone.hover : "transparent"
            ChiselColorBehavior on fill { duration: hikari.tone.quick }
            FocusRing {
                anchors.fill: parent
                anchors.margins: -outset
                keyboardFocusVisible: row.visualFocus
                part: "row"
            }
        }

        contentItem: RowLayout {
            anchors.fill: parent
            anchors.leftMargin: 8
            anchors.rightMargin: 8
            spacing: 10

            // Cover thumb when library has art, otherwise a crisp glyph square
            Item {
                Layout.preferredWidth: 28
                Layout.preferredHeight: 28
                GameArt {
                    anchors.fill: parent
                    visible: !!row.cover
                    game: row.cover
                    variant: "thumb"
                    objectName: row.cover ? "modGameArt" : ""
                }
                CutRect {
                    anchors.fill: parent
                    visible: !row.cover
                    part: "rowInner"
                    fill: Lithic.mix(hikari.tone.pane, Lithic.fg, 0.06)
                    Glyph {
                        anchors.centerIn: parent
                        name: row.configured ? "extension" : "folder_open"
                        size: 15
                        ink: row.isDeployed ? Lithic.jade : row.isSelected ? Lithic.fg : Lithic.fg3
                    }
                }
            }

            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: 1
                Label {
                    Layout.fillWidth: true
                    text: row.modelData.name
                    typeRole: "detail"
                    font.pixelSize: 13
                    font.weight: row.isSelected ? Font.DemiBold : Font.Medium
                    ink: row.isSelected ? Lithic.fg : row.configured ? Lithic.fg : Lithic.fg2
                    maximumLineCount: 1
                    elide: Text.ElideRight
                }
                Label {
                    Layout.fillWidth: true
                    text: row.configured
                        ? [row.modelData.deployed_profile || (row.modelData.profiles && row.modelData.profiles[0]) || "",
                           row.modelData.nexus_domain || Lithic.tr("No Nexus domain")].filter(Boolean).join(" · ")
                        : [row.owned ? Lithic.tr("In library") : LibraryData.storeLabel(row.modelData.store),
                           row.modelData.nexus_domain || ""].filter(Boolean).join(" · ")
                    typeRole: "monoSm"
                    ink: row.owned && !row.configured ? Lithic.goldInk : Lithic.fg3
                    maximumLineCount: 1
                    elide: Text.ElideRight
                }
            }

            // Quiet status dot for deployed games
            Rectangle {
                visible: row.configured && row.isDeployed
                Layout.preferredWidth: 6
                Layout.preferredHeight: 6
                radius: 3
                color: Lithic.jade
            }

            // Compact inline action for unconfigured games (never overflows!)
            Plaque {
                visible: !row.configured
                small: true
                kind: "quiet"
                text: Lithic.tr("Set folder")
                onClicked: list.setFolder(row.modelData)
            }
        }
    }

    // Section header modeled on ryofiles' quiet ruled headings (zero overlap)
    component RailHeading: RowLayout {
        property string title: ""
        property int count: 0
        property bool collapsible: false
        property bool expanded: false
        signal toggled()

        Layout.fillWidth: true
        Layout.topMargin: LithicTokens.space.s1
        spacing: LithicTokens.space.s2

        Label {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            text: title
            typeRole: "monoSm"
            inkRole: "fg3"
            stamp: true
            elide: Text.ElideRight
            maximumLineCount: 1
        }
        Label {
            text: String(count)
            typeRole: "monoSm"
            inkRole: "fg3"
            numeric: true
        }
        Plaque {
            visible: collapsible
            small: true
            kind: "quiet"
            text: expanded ? Lithic.tr("Hide") : Lithic.tr("Show")
            onClicked: toggled()
        }
    }

    Empty {
        visible: list.games.length === 0
        Layout.fillWidth: true
        glyph: "extension"
        title: status && status.available ? Lithic.tr("No moddable titles detected") : Lithic.tr("Modding backend unavailable")
        body: status && status.available
            ? Lithic.tr("Installed supported titles appear here automatically.")
            : Hikari.say(status && status.reason)
    }

    Label {
        visible: list.games.length > 0 && list.matchCount === 0
        Layout.fillWidth: true
        Layout.topMargin: LithicTokens.space.s3
        horizontalAlignment: Text.AlignHCenter
        text: Lithic.tr("No games match “%1”").arg(list.query.trim())
        typeRole: "detail"
        inkRole: "fg3"
        wrapMode: Text.Wrap
    }

    ColumnLayout {
        visible: list.deployed.length > 0
        Layout.fillWidth: true
        spacing: 2
        RailHeading { title: Lithic.tr("Deployed"); count: list.deployed.length }
        Repeater { model: list.deployed; delegate: FolioGameRow { configured: true } }
    }

    ColumnLayout {
        visible: list.ready.length > 0
        Layout.fillWidth: true
        spacing: 2
        RailHeading { title: Lithic.tr("Ready to mod"); count: list.ready.length }
        Repeater { model: list.ready; delegate: FolioGameRow { configured: true } }
    }

    ColumnLayout {
        visible: list.restAll.length > 0
        Layout.fillWidth: true
        spacing: 2
        RailHeading {
            title: Lithic.tr("Needs folder")
            count: list.restAll.length
            collapsible: !list.searching
            expanded: list.expandRest
            onToggled: list.showUnconfigured = !list.showUnconfigured
        }
        Rectangle {
            visible: list.expandRest
            Layout.fillWidth: true
            height: 1
            color: hikari.tone.guide
        }
        // Virtualized ListView keeps 66+ games smooth & bounded, unfolding like Sidebar
        ListView {
            id: restView
            readonly property real targetHeight: list.expandRest ? Math.min(contentHeight, 440) : 0
            visible: height > 0
            Layout.fillWidth: true
            Layout.preferredHeight: targetHeight
            Behavior on Layout.preferredHeight {
                NumberAnimation {
                    duration: hikari.tone.unfold
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: hikari.tone.engraved ? Lithic.curveMove : Lithic.curve
                }
            }
            clip: true
            boundsBehavior: Flickable.StopAtBounds
            model: list.expandRest ? list.restAll : []
            spacing: 2
            delegate: FolioGameRow {
                width: restView.width
                configured: false
            }
            ScrollRail {
                parent: restView
                anchors.right: parent.right
                anchors.top: parent.top
                anchors.bottom: parent.bottom
                flickable: restView
            }
        }
    }

    // Absorb extra rail height at the foot so search + groups pack cleanly at the top
    Item {
        Layout.fillHeight: true
        Layout.minimumHeight: 0
    }
}
