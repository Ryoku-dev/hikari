import QtQuick
import QtQuick.Layouts
import Lithic
import ".."
import "game"
import "library"

// The title page, ported from the web GameDetail page. The
// route is game/<store>/<id>; hikari.subpage carries "store/id" with the id
// URI-encoded. Every read and action goes through Hikari.call, on the same
// RPCs the web page uses.
PageView {
    id: page

    readonly property string store: hikari.subpage.split("/")[0] || ""
    readonly property string gameId: {
        const rest = hikari.subpage.split("/").slice(1).join("/")
        try { return decodeURIComponent(rest) } catch (e) { return rest }
    }

    property var game: null
    property var settings: null
    property var options: []
    property var installInfo: null
    property var opti: null
    property var log: null
    property bool crashed: false
    // the shared copy, so a job that ran while this page was closed shows
    readonly property var installProgress: LibraryData.installFor({store: page.store, id: page.gameId})
    property var runState: null
    property var wineList: []
    property string pickedOptionName: ""
    // Unapplied drafts live here, above the tab Loader, so a tab switch
    // keeps them; the tab edits them through draftEdited.
    property string exeDraft: ""
    property string prefixDraft: ""
    property string savesDraft: ""
    property string argsDraft: ""
    property var prevSettings: null
    // The capture harness asks for a tab by name; a person always lands on Overview.
    property int tab: {
        const asked = Lithic.environment("LITHIC_GAME_TAB")
        return asked === "settings" ? 1 : asked === "logs" ? 2 : 0
    }
    property bool busyPlay: false
    property bool busyStop: false
    property bool busyUpdate: false
    property bool busyRepair: false
    property var settingsWrite: Promise.resolve()

    readonly property bool running: !!runState
    readonly property bool installing: !!installProgress && installProgress.state !== "failed"
    readonly property string tone: running ? "alive"
        : (installProgress?.state === "failed" || crashed) ? "failed"
        : installProgress ? "becoming"
        : game?.update_available ? "attention"
        : game?.installed ? "alive" : "idle"
    readonly property string stateWord: running ? "Running"
        : installProgress?.state === "failed" ? "Install failed"
        : installProgress ? "Installing"
        : crashed ? "Exited unexpectedly"
        : game?.update_available ? "Update ready"
        : game?.installed ? "Installed" : "Not installed"

    function refresh() {
        loadAll()
        if (tab === 1) loadWineList()
        if (tab === 2) logsLoader.item?.reload()
    }
    Component.onCompleted: {
        loadAll()
        // the capture harness may ask for the foot of a long tab; wait for
        // the tab's own reads to land before jumping
        if (Lithic.environment("LITHIC_GAME_SCROLL") === "end") scrollEnd.restart()
    }
    Timer {
        id: scrollEnd
        interval: 450
        onTriggered: page.contentY = Math.max(0, page.contentHeight - page.height)
    }
    onTabChanged: if (tab === 1) loadWineList()
    onGameChanged: {
        // The frame heading names the title once it loads, never the raw id.
        hikari.detailTitle = game?.title || ""
        if (!game?.installed && tab > 0) tab = 0
        // A game reload (an update finished) rebuilds the dry-run plan the
        // open logs tab shows, as the web detail effect does.
        if (tab === 2) logsLoader.item?.reload()
    }
    // A reload only replaces a field the reader has not edited: a draft
    // still equal to the last saved value follows the new one.
    onSettingsChanged: {
        const next = settings
        const prev = prevSettings
        prevSettings = next
        if (!next) {
            exeDraft = ""; prefixDraft = ""; savesDraft = ""; argsDraft = ""
            return
        }
        if (!prev || exeDraft === (prev.target_exe ?? "")) exeDraft = next.target_exe ?? ""
        if (!prev || prefixDraft === (prev.wine_prefix ?? "")) prefixDraft = next.wine_prefix ?? ""
        if (!prev || savesDraft === (prev.saves_path ?? "")) savesDraft = next.saves_path ?? ""
        if (!prev || argsDraft === (prev.launcher_args ?? "")) argsDraft = next.launcher_args ?? ""
    }

    function loadAll() {
        reloadGame()
        Hikari.call("game.settings.get", {store: store, id: gameId}, result => { settings = result }, () => {})
        Hikari.call("game.launch_options", {store: store, id: gameId}, result => { options = result.options ?? [] }, () => { options = [] })
        reloadOpti()
        Hikari.call("game.running", {}, result => {
            runState = (result.games ?? []).find(g => g.store === store && g.id === gameId) ?? null
        }, () => {})
    }
    function reloadGame() {
        Hikari.call("library.get", {store: store, id: gameId}, result => {
            game = result
            if (result && result.store === "sources") LibraryData.ensureCover(result)
            // the install panel needs sizes and add-ons before the title is
            // installed, so the estimate loads either way
            loadInstallInfo()
        }, () => {})
    }
    function loadInstallInfo() {
        Hikari.call("game.install_info", {store: store, id: gameId}, result => { installInfo = result }, () => { installInfo = null })
    }
    function reloadOpti() {
        Hikari.call("opti.status", {store: store, id: gameId}, result => { opti = result }, () => { opti = null })
    }
    function reloadLog() {
        Hikari.call("game.log", {store: store, id: gameId}, result => { log = result }, () => {})
    }
    function loadWineList() {
        Hikari.call("wine.versions", {}, result => { wineList = result.versions ?? [] }, () => { wineList = [] })
    }

    // Settings writes run one at a time, optimistically; a failed write puts
    // its own fields back and keeps any later edit. The daemon's answer is
    // the effective settings, so it wins once it arrives.
    function applySettings(change, description) {
        settingsWrite = settingsWrite.then(() => new Promise(resolve => {
            if (!page.settings) { resolve(); return }
            const prev = page.settings
            const next = Object.assign({}, prev, change)
            page.settings = next
            Hikari.call("game.settings.set", {store: page.store, id: page.gameId, settings: next}, result => {
                page.settings = result
                if (description) {
                    // Undo puts back exactly the fields this write changed.
                    const inverse = {}
                    for (const field of Object.keys(change)) inverse[field] = prev[field]
                    hikari.notify(description, "Undo", () => page.applySettings(inverse, ""))
                }
                resolve()
            }, error => {
                const back = Object.assign({}, page.settings)
                for (const field of Object.keys(change)) back[field] = prev[field]
                page.settings = back
                hikari.notify((description || "Save failed") + ": " + error)
                resolve()
            })
        }))
    }

    function play() {
        if (!game) return
        busyPlay = true
        const params = {store: store, id: gameId}
        const option = options.find(opt => opt.name === pickedOptionName)
        if (option) params.option = option
        Hikari.call("game.launch", params, () => {
            busyPlay = false
            hikari.notify("Launching " + game.title)
        }, error => {
            busyPlay = false
            hikari.notify(game.title + ": " + error)
        })
    }
    function stop() {
        if (!game) return
        busyStop = true
        Hikari.call("game.stop", {store: store, id: gameId}, () => {
            busyStop = false
            hikari.notify("Stop requested for " + game.title)
        }, error => {
            busyStop = false
            hikari.notify(game.title + ": " + error)
        })
    }
    function triggerUpdate() {
        if (!game) return
        busyUpdate = true
        Hikari.call("game.update", {store: store, id: gameId}, () => {
            busyUpdate = false
            hikari.notify("Update started for " + game.title)
        }, error => {
            busyUpdate = false
            hikari.notify("Update failed: " + error)
        })
    }
    function triggerRepair() {
        if (!game) return
        busyRepair = true
        Hikari.call("game.repair", {store: store, id: gameId}, () => {
            busyRepair = false
            hikari.notify("Verifying installation of " + game.title)
        }, error => {
            busyRepair = false
            hikari.notify("Verification failed: " + error)
        })
    }
    function cancelInstall() {
        Hikari.call("game.install.cancel", {store: store, id: gameId}, () => {}, error => {
            hikari.notify("Cancel failed: " + error)
        })
    }
    function triggerUninstall() {
        if (!game) return
        hikari.confirm("Uninstall " + game.title + "?",
            "The game files in " + (game.install_path || "the install folder") + " are deleted from disk.",
            () => {
                Hikari.call("game.uninstall", {store: store, id: gameId, keep_files: false}, () => {
                    hikari.notify("Uninstalled " + game.title)
                    reloadGame()
                }, error => {
                    hikari.notify("Could not uninstall: " + error)
                })
            }, "uninstall")
    }
    // The frame's confirm dialog is still closing when its answer runs, and
    // navigate refuses while it is up; try again until the way is clear.
    Timer {
        id: leaveTimer
        property string link: ""
        property int tries: 0
        interval: Math.max(50, Lithic.duration(120))
        repeat: true
        onTriggered: {
            tries++
            hikari.navigate(link)
            if (hikari.routeKey === link || tries > 30) stop()
        }
    }
    function leaveAfterConfirm(link) {
        leaveTimer.link = link
        leaveTimer.tries = 0
        leaveTimer.restart()
    }
    function removeLocal() {
        if (!game) return
        hikari.confirm("Remove local title?",
            "Remove " + game.title + " from your Hikari library? Game files on disk are not deleted.",
            () => {
                Hikari.call("game.remove_local", {id: game.id}, () => {
                    hikari.notify("Removed from library")
                    leaveAfterConfirm("library")
                }, error => {
                    hikari.notify("Could not remove title: " + error)
                })
            })
    }
    function toggleFavorite() {
        if (!game) return
        const prevFav = !!game.favorite
        const nextFav = !prevFav
        game = Object.assign({}, game, {favorite: nextFav})
        Hikari.call("game.favorite", {store: store, id: gameId, favorite: nextFav}, () => {
            hikari.notify(nextFav ? "Added to favorites" : "Removed from favorites")
        }, error => {
            game = Object.assign({}, page.game, {favorite: prevFav})
            hikari.notify(game.title + ": " + error)
        })
    }
    function syncSaves(direction) {
        Hikari.call("game.saves.sync", {store: store, id: gameId, direction: direction}, () => {
            hikari.notify(direction === "download" ? "Saves downloaded" : "Saves uploaded")
        }, error => {
            hikari.notify("Sync failed: " + error)
        })
    }
    function getLatestProton() {
        Hikari.call("wine.releases", {}, result => {
            const tag = result.releases?.[0]?.tag
            if (!tag) {
                hikari.notify("No Proton releases available")
                return
            }
            Hikari.call("wine.download", {tag: tag}, () => {
                hikari.notify("Downloading " + tag)
            }, error => {
                hikari.notify("Download failed: " + error)
            })
        }, error => {
            hikari.notify("Download failed: " + error)
        })
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            const mine = data?.store === page.store && data?.id === page.gameId
            // LibraryData keeps the progress; a finished job re-reads the title
            if (name === "install.progress" && mine && data.state === "done") reloadGame()
            if (name === "game.state" && mine) {
                if (data.state === "stopped" || data.state === "stopping") {
                    runState = null
                } else {
                    runState = data
                    if (data.state === "crashed") {
                        // a crashed process is not running; the crash note takes over
                        runState = null
                        crashed = true
                        reloadLog()
                    } else {
                        crashed = false
                    }
                }
            }
            if (name === "library.changed") {
                const moved = (data.updated ?? []).concat(data.removed ?? [])
                // Source catalogs report the whole "sources" store as changed
                // (no ids), so a source title refreshes its release list.
                if (data.store === "sources" && page.store === "sources") reloadGame()
                else if ((!data.store || data.store === page.store) && moved.includes(page.gameId)) reloadGame()
            }
        }
    }

    PageHeader {
        objectName: "gameHeader"
        lead: "Launch, install and tune this title."
    }

    Empty {
        visible: !page.game
        glyph: "sports_esports"
        title: "Loading title details"
        body: "Waiting for game information from the daemon."
        actions: [{text: "Back to Library", kind: "line"}]
        onActionTriggered: hikari.navigate("library")
    }

    Hero {
        id: hero
        visible: !!page.game
        game: page.game
        tone: page.tone === "idle" ? "" : page.tone
        stateWord: page.stateWord
        progress: page.installProgress
        running: page.running
        crashed: page.crashed
        crashError: page.log?.error || ""
        busy: ({play: page.busyPlay, stop: page.busyStop, update: page.busyUpdate, repair: page.busyRepair})
        onPlay: page.play()
        onStop: page.stop()
        onCancelInstall: page.cancelInstall()
        onUpdate: page.triggerUpdate()
        onRepair: page.triggerRepair()
        onUninstall: page.triggerUninstall()
        onRemoveLocal: page.removeLocal()
        onToggleFavorite: page.toggleFavorite()
        onViewLogs: page.tab = 2
        onPrepareInstall: { page.tab = 0; page.contentY = 0 }
    }

    Tabs {
        id: tabs
        visible: !!page.game
        Layout.fillWidth: true
        model: [{label: "Overview"}, {label: "Settings"}, {label: "Command & Logs"}]
        accessibleName: "Game sections"
        onActivated: index => {
            if (index > 0 && !page.game?.installed) {
                tabs.currentIndex = page.tab
                hikari.notify("Install this title to open its settings and logs.")
                return
            }
            page.tab = index
        }
    }
    Binding { target: tabs; property: "currentIndex"; value: page.tab }

    Loader {
        id: overviewLoader
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        active: !!page.game && page.tab === 0
        visible: active
        source: "game/OverviewTab.qml"
    }
    Binding { target: overviewLoader.item; property: "game"; value: page.game }
    Binding { target: overviewLoader.item; property: "installInfo"; value: page.installInfo }
    Binding { target: overviewLoader.item; property: "progress"; value: page.installProgress }
    Binding { target: overviewLoader.item; property: "opti"; value: page.opti }
    Connections {
        target: overviewLoader.item
        function onInstallFailed(message) { hikari.notify("Install failed: " + message) }
        function onOptiFailed(message) { hikari.notify("OptiScaler error: " + message) }
        function onOptiNeedsRefresh() { page.reloadOpti() }
    }

    Loader {
        id: settingsLoader
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        active: !!page.game && page.tab === 1
        visible: active
        source: "game/SettingsTab.qml"
    }
    Binding { target: settingsLoader.item; property: "game"; value: page.game }
    Binding { target: settingsLoader.item; property: "settings"; value: page.settings }
    Binding { target: settingsLoader.item; property: "options"; value: page.options }
    Binding { target: settingsLoader.item; property: "wineList"; value: page.wineList }
    Binding { target: settingsLoader.item; property: "pickedOptionName"; value: page.pickedOptionName }
    Binding { target: settingsLoader.item; property: "exeDraft"; value: page.exeDraft }
    Binding { target: settingsLoader.item; property: "prefixDraft"; value: page.prefixDraft }
    Binding { target: settingsLoader.item; property: "savesDraft"; value: page.savesDraft }
    Binding { target: settingsLoader.item; property: "argsDraft"; value: page.argsDraft }
    Connections {
        target: settingsLoader.item
        function onPatch(change, description) { page.applySettings(change, description) }
        function onDraftEdited(field, value) { page[field + "Draft"] = value }
        function onOptionPicked(name) { page.pickedOptionName = name }
        function onSyncSaves(direction) { page.syncSaves(direction) }
        function onGetLatestProton() { page.getLatestProton() }
        function onWineChanged() { page.loadWineList() }
    }

    Loader {
        id: logsLoader
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        active: !!page.game && page.tab === 2
        visible: active
        source: "game/LogsTab.qml"
    }
    Binding { target: logsLoader.item; property: "game"; value: page.game }
    Binding { target: logsLoader.item; property: "log"; value: page.log }
    Connections {
        target: logsLoader.item
        function onRefreshLog() { page.reloadLog() }
    }
}