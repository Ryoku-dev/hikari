import QtQuick
import QtQuick.Layouts
import Lithic
import ".."
import "library"
import "now"
import "now/now.js" as Now

// What is running and what to resume. Reads the library, the sign-ins and
// the daemon status once, then follows library.changed, install.progress,
// game.state and auth.changed, as the web page's store does. The featured
// title is the running game, else the installing one, else the most recently
// played, else a favourite, else the first installed title.
PageView {
    id: now

    property var games: []
    // the shared copies, so a job that ran while this page was closed shows
    readonly property var installs: LibraryData.installs
    readonly property var running: LibraryData.running
    property var auth: ({})
    property bool loading: true
    property bool loaded: false
    property string loadError: ""
    property bool refreshing: false
    property var launching: ({})

    readonly property bool twoCol: width >= 760
    readonly property int installedCount: games.filter(g => g.installed).length
    readonly property int updatesCount: games.filter(g => g.update_available).length
    readonly property var failedInstalls: Object.values(installs).filter(i => i.state === "failed")
    readonly property var activeInstalls: Object.values(installs).filter(i => i.state !== "failed")
    readonly property int runningCount: Object.keys(running).length
    readonly property int signedInCount: Object.values(auth).filter(s => s.logged_in).length
    readonly property bool needsAttention: updatesCount > 0 || failedInstalls.length > 0 || signedInCount === 0

    readonly property var featured: {
        const runningGame = games.find(g => running[Now.key(g)])
        if (runningGame) return runningGame
        const installingGame = games.find(g => installs[Now.key(g)])
        if (installingGame) return installingGame
        const recent = games.filter(g => g.installed && g.last_played)
            .sort((a, b) => (b.last_played || "").localeCompare(a.last_played || ""))[0]
        if (recent) return recent
        const fav = games.find(g => g.installed && g.favorite)
        if (fav) return fav
        return games.find(g => g.installed) || games[0] || null
    }
    readonly property string featuredKey: featured ? Now.key(featured) : ""
    readonly property var featuredRun: featuredKey ? running[featuredKey] || null : null
    readonly property var featuredInstall: featuredKey ? installs[featuredKey] || null : null
    readonly property string featuredTone: featuredRun ? "alive"
        : featuredInstall?.state === "failed" ? "failed"
        : featuredInstall ? "becoming"
        : featured?.update_available ? "attention"
        : featured?.installed ? "alive" : "idle"
    readonly property string featuredClaim: featuredRun ? Lithic.tr("Running")
        : featuredInstall?.state === "failed" ? Lithic.tr("Install failed")
        : featuredInstall ? Lithic.tr("Installing")
        : featured?.update_available ? Lithic.tr("Update ready")
        : featured?.installed ? Lithic.tr("Ready to launch") : Lithic.tr("In catalogue")

    readonly property var quickShelf: games.filter(g => g.installed)
        .sort((a, b) => {
            if (!!a.favorite !== !!b.favorite) return a.favorite ? -1 : 1
            return (b.last_played || "").localeCompare(a.last_played || "")
        }).slice(0, 5)

    readonly property var storeBreakdown: {
        const counts = {}
        for (const g of games) {
            const s = g.store.toLowerCase()
            counts[s] = (counts[s] || 0) + 1
        }
        const order = ["epic", "gog", "amazon", "steam", "hubcap", "local"]
        for (const k of Object.keys(counts))
            if (!order.includes(k)) order.push(k)
        return order
            .map(k => ({key: k, label: LibraryData.storeLabel(k), value: counts[k] || 0, inkRole: Now.storeInkRole(k)}))
            .filter(e => e.value > 0)
    }
    readonly property real storeMax: Math.max(1, ...storeBreakdown.map(e => e.value))
    readonly property var engineStats: {
        const entries = Object.values(Hikari.status?.engines || {})
        return {ready: entries.filter(e => e.available).length, total: entries.length}
    }

    function refresh() { syncAll() }
    Component.onCompleted: { reloadLibrary(); LibraryData.loadRunning(); reloadAuth(); Hikari.refreshStatus() }

    function reloadLibrary(done) {
        Hikari.call("library.list", {}, result => {
            games = result.games || []
            loading = false
            loaded = true
            loadError = ""
            if (done) done("")
        }, error => {
            loading = false
            loaded = true
            if (!games.length) loadError = error
            if (done) done(error)
        })
    }
    function reloadAuth() {
        Hikari.call("auth.status", {}, result => { auth = result.stores || {} })
    }
    function syncAll() {
        if (refreshing) return
        refreshing = true
        Hikari.call("library.refresh", {}, () => finishSync(null), error => finishSync(error))
    }
    function finishSync(error) {
        LibraryData.loadRunning()
        reloadAuth()
        Hikari.refreshStatus()
        // the busy state and the notice wait for the reload's reply, and a
        // failed reload is reported even with a list in hand, as the web does
        reloadLibrary(reloadError => {
            refreshing = false
            const problem = error || reloadError
            hikari.notify(problem ? Lithic.tr("Refresh failed. %1").arg(Hikari.say(problem)) : Lithic.tr("Library refreshed."))
        })
    }
    function playOrStop(game) {
        const k = Now.key(game)
        launching = Object.assign({}, launching, {[k]: true})
        const clear = () => {
            const next = Object.assign({}, launching)
            delete next[k]
            launching = next
        }
        if (running[k]) {
            Hikari.call("game.stop", {store: game.store, id: game.id},
                () => { clear(); hikari.notify(Lithic.tr("Stop requested for %1.").arg(game.title)) },
                error => { clear(); hikari.notify(Lithic.tr("Could not stop %1. %2").arg(game.title).arg(error)) })
        } else {
            Hikari.call("game.launch", {store: game.store, id: game.id},
                () => { clear(); hikari.notify(Lithic.tr("Launching %1.").arg(game.title)) },
                error => { clear(); hikari.notify(Lithic.tr("Could not launch %1. %2").arg(game.title).arg(error)) })
        }
    }
    function openSheet(game) {
        hikari.navigate("game/" + game.store + "/" + encodeURIComponent(game.id))
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name === "library.changed") now.reloadLibrary()
            else if (name === "auth.changed") now.reloadAuth()
            else if (name === "daemon.state" && data.state === "live") { now.reloadLibrary(); now.reloadAuth() }
        }
    }

    sectionItems: games.length ? [
        {name: Lithic.tr("Quick launch"), item: shelfColumn},
        {name: Lithic.tr("Library breakdown"), item: breakdownColumn}
    ] : []

    PageHeader {
        lead: Lithic.tr("Open, play, leave cleanly.")
        facts: now.games.length ? [{label: Lithic.tr("Installed"), value: now.installedCount + " / " + now.games.length}] : []
    }
    RowLayout {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        Action {
            text: Lithic.tr("Refresh")
            kind: "quiet"
            glyph: "refresh"
            busy: now.refreshing
            onClicked: now.syncAll()
        }
        Action {
            text: Lithic.tr("Add local game")
            kind: "line"
            glyph: "add"
            onClicked: hikari.navigate("add-game")
        }
    }

    Waiting {
        objectName: "libraryWaiting"
        Layout.fillWidth: true
        active: now.loading && !now.games.length
        text: Lithic.tr("Reading the library")
    }
    ColumnLayout {
        visible: !!now.loadError && !now.games.length
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        BodyText {
            text: Lithic.tr("Could not read the library. %1").arg(now.loadError)
            ink: Lithic.jasper
        }
        Action {
            text: Lithic.tr("Retry")
            kind: "quiet"
            glyph: "refresh"
            onClicked: { now.loadError = ""; now.loading = true; now.reloadLibrary() }
        }
    }
    Empty {
        visible: now.loaded && !now.loading && !now.games.length && !now.loadError
        Layout.alignment: Qt.AlignHCenter
        glyph: "sports_esports"
        title: Lithic.tr("Nothing on the desk yet")
        body: Lithic.tr("Link a store in Accounts or add a local executable to start building your library.")
        actions: [{text: Lithic.tr("Open Accounts"), kind: "gold"}, {text: Lithic.tr("Add local game"), kind: "line"}]
        onActionTriggered: index => hikari.navigate(index === 0 ? "accounts" : "add-game")
    }

    GridLayout {
        visible: !!now.featured
        Layout.fillWidth: true
        columns: now.twoCol ? 2 : 1
        columnSpacing: LithicTokens.space.s4
        rowSpacing: LithicTokens.space.s4

        Slab {
            Layout.fillWidth: true
            Layout.preferredWidth: 3
            Layout.alignment: Qt.AlignTop
            tone: now.featuredTone === "idle" ? "" : now.featuredTone
            ColumnLayout {
                width: parent.width
                spacing: LithicTokens.space.s3
                RowLayout {
                    Layout.fillWidth: true
                    Item { Layout.fillWidth: true }
                    Claim { tone: now.featuredTone; text: now.featuredClaim }
                }
                RowLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s4
                    GameArt {
                        Layout.alignment: Qt.AlignTop
                        game: now.featured
                        width: 164
                    }
                    ColumnLayout {
                        Layout.fillWidth: true
                        Layout.minimumWidth: 0
                        spacing: LithicTokens.space.s3
                        Label {
                            text: now.featuredRun ? Lithic.tr("On screen") : Lithic.tr("Up next")
                            typeRole: "monoSm"
                            stamp: true
                            ink: Lithic.goldInk
                        }
                        Label {
                            Layout.fillWidth: true
                            text: now.featured?.title || ""
                            typeRole: "sentence"
                            wrapMode: Text.Wrap
                        }
                        Flow {
                            Layout.fillWidth: true
                            spacing: LithicTokens.space.s2
                            StoreMark { store: now.featured?.store || ""; size: 15; ink: Lithic.fg2 }
                            Label { text: LibraryData.storeLabel(now.featured?.store); typeRole: "monoSm"; stamp: true; inkRole: "fg2" }
                            Label {
                                visible: !!now.featured?.developer
                                text: "· " + (now.featured?.developer || "")
                                typeRole: "body"; inkRole: "fg2"
                            }
                            Label {
                                visible: !!now.featured?.install_size
                                text: "· " + (now.featured?.install_size || "")
                                typeRole: "mono"; inkRole: "fg2"
                            }
                            Label {
                                visible: !!now.featured?.last_played
                                text: Lithic.tr("· Played %1").arg(Now.day(now.featured?.last_played))
                                typeRole: "caption"; inkRole: "fg2"
                            }
                        }
                        BladeProgress {
                            Layout.fillWidth: true
                            visible: !!now.featuredInstall && now.featuredInstall.state !== "failed"
                            value: (now.featuredInstall?.percent || 0) / 100
                            indeterminate: !!now.featuredInstall && now.featuredInstall.percent == null
                            active: visible
                        }
                        RowLayout {
                            spacing: LithicTokens.space.s2
                            Action {
                                objectName: "featuredAction"
                                visible: !!now.featured?.installed
                                primary: true
                                glyph: now.featuredRun ? "stop" : "play_arrow"
                                text: now.featuredRun ? Lithic.tr("Stop") : Lithic.tr("Play")
                                busy: !!now.launching[now.featuredKey]
                                onClicked: now.playOrStop(now.featured)
                            }
                            Action {
                                visible: !now.featured?.installed
                                primary: true
                                glyph: "download"
                                text: Lithic.tr("Install")
                                onClicked: now.openSheet(now.featured)
                            }
                            Action {
                                text: Lithic.tr("Open sheet")
                                kind: "line"
                                onClicked: now.openSheet(now.featured)
                            }
                        }
                    }
                }
            }
        }

        Slab {
            Layout.fillWidth: true
            Layout.preferredWidth: 2
            Layout.alignment: Qt.AlignTop
            tone: now.needsAttention ? "attention" : "alive"
            ColumnLayout {
                width: parent.width
                spacing: LithicTokens.space.s3
                RowLayout {
                    Layout.fillWidth: true
                    Label {
                        text: now.needsAttention ? Lithic.tr("Needs you") : Lithic.tr("System quiet")
                        typeRole: "title"
                    }
                    Item { Layout.fillWidth: true }
                    Claim {
                        tone: now.needsAttention ? "attention" : "alive"
                        text: now.needsAttention ? Lithic.tr("Attention") : Lithic.tr("Clear")
                    }
                }
                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s1
                    HighlightRow {
                        visible: now.updatesCount > 0
                        Layout.fillWidth: true
                        tone: "attention"
                        title: Lithic.tr("Updates waiting")
                        facts: now.updatesCount === 1 ? Lithic.tr("1 game") : Lithic.tr("%1 games").arg(now.updatesCount)
                        onClicked: hikari.navigate("library")
                    }
                    HighlightRow {
                        visible: now.failedInstalls.length > 0
                        Layout.fillWidth: true
                        tone: "failed"
                        title: Lithic.tr("Install stopped with errors")
                        facts: Lithic.tr("%1 in Activity").arg(now.failedInstalls.length)
                        onClicked: hikari.navigate("downloads")
                    }
                    HighlightRow {
                        visible: now.signedInCount === 0
                        Layout.fillWidth: true
                        tone: "attention"
                        title: Lithic.tr("No store accounts linked")
                        facts: Lithic.tr("Link Epic, GOG or Amazon to sync your catalogue")
                        onClicked: hikari.navigate("accounts")
                    }
                    HighlightRow {
                        objectName: "liveRow"
                        Layout.fillWidth: true
                        tone: now.runningCount + now.activeInstalls.length > 0 ? "becoming" : "idle"
                        title: now.runningCount + now.activeInstalls.length > 0
                            ? Lithic.tr("Live sessions and transfers") : Lithic.tr("No active transfers")
                        facts: Lithic.tr("%1 running").arg(now.runningCount) + " · " + Lithic.tr("%1 installing").arg(now.activeInstalls.length)
                        onClicked: hikari.navigate("downloads")
                    }
                }
            }
        }
    }

    GridLayout {
        visible: now.games.length > 0
        Layout.fillWidth: true
        columns: now.twoCol ? 2 : 1
        columnSpacing: LithicTokens.space.s4
        rowSpacing: LithicTokens.space.s4

        ColumnLayout {
            id: shelfColumn
            Layout.fillWidth: true
            Layout.preferredWidth: 6
            Layout.alignment: Qt.AlignTop
            spacing: Lithic.style.size.slabTitleGap
            RowLayout {
                Layout.fillWidth: true
                SectionTitle { text: Lithic.tr("Quick launch"); index: 1; total: 2; Layout.fillWidth: true }
                Action {
                    text: Lithic.tr("All installed")
                    kind: "quiet"
                    glyph: "arrow_forward"
                    onClicked: hikari.navigate("library")
                }
            }
            ColumnLayout {
                visible: now.quickShelf.length > 0
                Layout.fillWidth: true
                // segmented and boxed lists stand their own gap; the rest row apart
                spacing: Lithic.style.look.rows === "segmented" || Lithic.style.look.rows === "boxed"
                    ? Lithic.style.size.settingsRowGap : Lithic.style.size.rowListGap
                Repeater {
                    model: now.quickShelf
                    ShelfRow {
                        required property var modelData
                        required property int index
                        objectName: "shelfRow" + index
                        Layout.fillWidth: true
                        game: modelData
                        running: !!now.running[Now.key(modelData)]
                        busy: !!now.launching[Now.key(modelData)]
                        first: index === 0
                        last: index === now.quickShelf.length - 1
                        onPlayStop: now.playOrStop(modelData)
                    }
                }
            }
            Slab {
                visible: !now.quickShelf.length
                Layout.fillWidth: true
                BodyText {
                    text: Lithic.tr("Browse the catalogue in Store to install your first game.")
                    muted: true
                }
            }
        }

        ColumnLayout {
            id: breakdownColumn
            Layout.fillWidth: true
            Layout.preferredWidth: 5
            Layout.alignment: Qt.AlignTop
            spacing: Lithic.style.size.slabTitleGap
            SectionTitle { text: Lithic.tr("Library breakdown"); index: 2; total: 2 }
            Slab {
                Layout.fillWidth: true
                ColumnLayout {
                    width: parent.width
                    spacing: LithicTokens.space.s3
                    RowLayout {
                        Layout.fillWidth: true
                        Label { text: Lithic.tr("Titles by store"); typeRole: "title" }
                        Item { Layout.fillWidth: true }
                        Claim {
                            visible: now.engineStats.total > 0
                            tone: now.engineStats.ready === now.engineStats.total ? "alive" : "attention"
                            text: Lithic.tr("%1/%2 engines").arg(now.engineStats.ready).arg(now.engineStats.total)
                        }
                    }
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        Repeater {
                            model: now.storeBreakdown
                            RowLayout {
                                required property var modelData
                                Layout.fillWidth: true
                                spacing: LithicTokens.space.s2
                                Label {
                                    text: modelData.label
                                    typeRole: "monoSm"
                                    stamp: true
                                    inkRole: "fg2"
                                    Layout.preferredWidth: 64
                                }
                                Blade {
                                    Layout.fillWidth: true
                                    fraction: modelData.value / now.storeMax
                                    fill: Lithic[modelData.inkRole]
                                }
                                Label { text: String(modelData.value); typeRole: "detail"; numeric: true }
                            }
                        }
                    }
                    BladeMeter {
                        id: storeMeter
                        objectName: "storeMeter"
                        Layout.fillWidth: true
                        value: now.games.length ? now.installedCount / now.games.length : 0
                        bladeInk: Lithic.jade
                        // Qt's software renderer paints a Shape that lies wholly
                        // outside the page clip unclipped (ryomanager issue #8), so
                        // this bar would leak past the page's bottom edge. Hide it
                        // until it scrolls into view; opacity keeps its layout slot so
                        // the rows below it do not move.
                        function syncVisibility() {
                            const p = mapToItem(now.contentItem, 0, 0)
                            opacity = p.y < now.contentY + now.height && p.y + height > now.contentY ? 1 : 0
                        }
                        Component.onCompleted: syncVisibility()
                        Connections {
                            target: now
                            function onContentYChanged() { storeMeter.syncVisibility() }
                            function onHeightChanged() { storeMeter.syncVisibility() }
                            function onContentHeightChanged() { Qt.callLater(storeMeter.syncVisibility) }
                        }
                    }
                    RowLayout {
                        spacing: LithicTokens.space.s3
                        Claim { tone: "alive"; text: Lithic.tr("Installed %1").arg(now.installedCount) }
                        Claim { tone: "idle"; text: Lithic.tr("Not installed %1").arg(Math.max(0, now.games.length - now.installedCount)) }
                    }
                }
            }
        }
    }
}
