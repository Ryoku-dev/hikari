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
    property var installs: ({})
    property var running: ({})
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
    readonly property string featuredClaim: featuredRun ? "Running"
        : featuredInstall?.state === "failed" ? "Install failed"
        : featuredInstall ? "Installing"
        : featured?.update_available ? "Update ready"
        : featured?.installed ? "Ready to launch" : "In catalogue"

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
        return ["epic", "gog", "amazon", "steam", "local"]
            .map(k => ({key: k, label: k.toUpperCase(), value: counts[k] || 0, inkRole: Now.storeInkRole(k)}))
            .filter(e => e.value > 0)
    }
    readonly property real storeMax: Math.max(1, ...storeBreakdown.map(e => e.value))
    readonly property var engineStats: {
        const entries = Object.values(Hikari.status?.engines || {})
        return {ready: entries.filter(e => e.available).length, total: entries.length}
    }

    function refresh() { syncAll() }
    Component.onCompleted: { reloadLibrary(); reloadRunning(); reloadAuth(); Hikari.refreshStatus() }

    function reloadLibrary() {
        Hikari.call("library.list", {}, result => {
            games = result.games || []
            loading = false
            loaded = true
            loadError = ""
            // a finished job leaves the list, as the web store does on refresh
            const kept = {}
            for (const k in installs) if (installs[k].state !== "done") kept[k] = installs[k]
            installs = kept
        }, error => {
            loading = false
            loaded = true
            if (!games.length) loadError = error
        })
    }
    function reloadAuth() {
        Hikari.call("auth.status", {}, result => { auth = result.stores || {} })
    }
    // Sessions that started before the window opened are running too; the
    // events alone would only show what starts while it is open.
    function reloadRunning() {
        Hikari.call("game.running", {}, result => {
            const map = {}
            for (const g of (result.games || [])) map[Now.key(g)] = g
            running = map
        }, () => {})
    }
    function syncAll() {
        if (refreshing) return
        refreshing = true
        Hikari.call("library.refresh", {}, () => finishSync(null), error => finishSync(error))
    }
    function finishSync(error) {
        reloadLibrary()
        reloadRunning()
        reloadAuth()
        Hikari.refreshStatus()
        refreshing = false
        hikari.notify(error ? "Refresh failed. " + error : "Library refreshed.")
    }
    function applyProgress(progress) {
        const k = Now.key(progress)
        const next = Object.assign({}, installs)
        if (progress.state === "done") delete next[k]
        else next[k] = progress
        installs = next
    }
    function applyGameState(event) {
        const k = Now.key(event)
        const next = Object.assign({}, running)
        if (event.state === "stopped" || event.state === "stopping") delete next[k]
        else next[k] = event
        running = next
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
                () => { clear(); hikari.notify("Stop requested for " + game.title + ".") },
                error => { clear(); hikari.notify("Could not stop " + game.title + ". " + error) })
        } else {
            Hikari.call("game.launch", {store: game.store, id: game.id},
                () => { clear(); hikari.notify("Launching " + game.title + ".") },
                error => { clear(); hikari.notify("Could not launch " + game.title + ". " + error) })
        }
    }
    function openSheet(game) {
        hikari.navigate("game/" + game.store + "/" + encodeURIComponent(game.id))
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name === "library.changed") now.reloadLibrary()
            else if (name === "install.progress" && data) now.applyProgress(data)
            else if (name === "game.state" && data) now.applyGameState(data)
            else if (name === "auth.changed") now.reloadAuth()
            else if (name === "daemon.state" && data.state === "live") { now.reloadLibrary(); now.reloadRunning(); now.reloadAuth() }
        }
    }

    sectionItems: games.length ? [
        {name: "Quick launch", item: shelfColumn},
        {name: "Library breakdown", item: breakdownColumn}
    ] : []

    PageHeader {
        lead: "Open, play, leave cleanly."
        facts: now.games.length ? [{label: "Installed", value: now.installedCount + " / " + now.games.length}] : []
    }
    RowLayout {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        Action {
            text: "Refresh"
            kind: "quiet"
            glyph: "refresh"
            busy: now.refreshing
            onClicked: now.syncAll()
        }
        Action {
            text: "Add local game"
            kind: "line"
            glyph: "add"
            onClicked: hikari.navigate("add-game")
        }
    }

    Waiting {
        objectName: "libraryWaiting"
        Layout.fillWidth: true
        active: now.loading && !now.games.length
        text: "Reading the library"
    }
    ColumnLayout {
        visible: !!now.loadError && !now.games.length
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        BodyText {
            text: "Could not read the library. " + now.loadError
            ink: Lithic.jasper
        }
        Action {
            text: "Retry"
            kind: "quiet"
            glyph: "refresh"
            onClicked: { now.loadError = ""; now.loading = true; now.reloadLibrary() }
        }
    }
    Empty {
        visible: now.loaded && !now.loading && !now.games.length && !now.loadError
        Layout.alignment: Qt.AlignHCenter
        glyph: "sports_esports"
        title: "Nothing on the desk yet"
        body: "Link a store in Accounts or add a local executable to start building your library."
        actions: [{text: "Open Accounts", kind: "gold"}, {text: "Add local game", kind: "line"}]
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
                            text: now.featuredRun ? "On screen" : "Up next"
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
                            Label { text: now.featured?.store || ""; typeRole: "monoSm"; stamp: true; inkRole: "fg2" }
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
                                text: "· Played " + Now.day(now.featured?.last_played)
                                typeRole: "caption"; inkRole: "fg2"
                            }
                        }
                        BladeProgress {
                            Layout.fillWidth: true
                            visible: !!now.featuredInstall && now.featuredInstall.state !== "failed"
                            value: (now.featuredInstall?.percent || 0) / 100
                            active: visible
                        }
                        RowLayout {
                            spacing: LithicTokens.space.s2
                            Action {
                                objectName: "featuredAction"
                                visible: !!now.featured?.installed
                                primary: true
                                glyph: now.featuredRun ? "stop" : "play_arrow"
                                text: now.featuredRun ? "Stop" : "Play"
                                busy: !!now.launching[now.featuredKey]
                                onClicked: now.playOrStop(now.featured)
                            }
                            Action {
                                visible: !now.featured?.installed
                                primary: true
                                glyph: "download"
                                text: "Install"
                                onClicked: now.openSheet(now.featured)
                            }
                            Action {
                                text: "Open sheet"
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
                        text: now.needsAttention ? "Needs you" : "System quiet"
                        typeRole: "title"
                    }
                    Item { Layout.fillWidth: true }
                    Claim {
                        tone: now.needsAttention ? "attention" : "alive"
                        text: now.needsAttention ? "Attention" : "Clear"
                    }
                }
                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s1
                    HighlightRow {
                        visible: now.updatesCount > 0
                        Layout.fillWidth: true
                        tone: "attention"
                        title: "Updates waiting"
                        facts: now.updatesCount + (now.updatesCount === 1 ? " game" : " games")
                        onClicked: hikari.navigate("library")
                    }
                    HighlightRow {
                        visible: now.failedInstalls.length > 0
                        Layout.fillWidth: true
                        tone: "failed"
                        title: "Install stopped with errors"
                        facts: now.failedInstalls.length + " in Activity"
                        onClicked: hikari.navigate("downloads")
                    }
                    HighlightRow {
                        visible: now.signedInCount === 0
                        Layout.fillWidth: true
                        tone: "attention"
                        title: "No store accounts linked"
                        facts: "Link Epic, GOG or Amazon to sync your catalogue"
                        onClicked: hikari.navigate("accounts")
                    }
                    HighlightRow {
                        objectName: "liveRow"
                        Layout.fillWidth: true
                        tone: now.runningCount + now.activeInstalls.length > 0 ? "becoming" : "idle"
                        title: now.runningCount + now.activeInstalls.length > 0
                            ? "Live sessions and transfers" : "No active transfers"
                        facts: now.runningCount + " running · " + now.activeInstalls.length + " installing"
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
                SectionTitle { text: "Quick launch"; index: 1; total: 2; Layout.fillWidth: true }
                Action {
                    text: "All installed"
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
                    text: "Browse the catalogue in Store to install your first game."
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
            SectionTitle { text: "Library breakdown"; index: 2; total: 2 }
            Slab {
                Layout.fillWidth: true
                ColumnLayout {
                    width: parent.width
                    spacing: LithicTokens.space.s3
                    RowLayout {
                        Layout.fillWidth: true
                        Label { text: "Titles by store"; typeRole: "title" }
                        Item { Layout.fillWidth: true }
                        Claim {
                            visible: now.engineStats.total > 0
                            tone: now.engineStats.ready === now.engineStats.total ? "alive" : "attention"
                            text: now.engineStats.ready + "/" + now.engineStats.total + " engines"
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
                        Claim { tone: "alive"; text: "Installed " + now.installedCount }
                        Claim { tone: "idle"; text: "Not installed " + Math.max(0, now.games.length - now.installedCount) }
                    }
                }
            }
        }
    }
}
