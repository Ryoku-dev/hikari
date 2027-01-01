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
    property string installedLocalId: ""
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
    property int _prevTab: 0
    property int _tabDir: 1
    property bool busyPlay: false
    property bool busyStop: false
    property bool busyUpdate: false
    property bool busyRepair: false
    property var settingsWrite: Promise.resolve()

    readonly property bool running: !!runState
    readonly property bool installing: !!installProgress && installProgress.state !== "failed" && installProgress.state !== "warning" && installProgress.state !== "done"
    readonly property string tone: running ? "alive"
        : (installProgress?.state === "failed" || crashed) ? "failed"
        : installProgress?.state === "warning" ? "attention"
        : installProgress ? "becoming"
        : game?.update_available ? "attention"
        : game?.installed ? "alive" : "idle"
    readonly property string stateWord: running ? Lithic.tr("Running")
        : installProgress?.state === "failed" ? Lithic.tr("Install failed")
        : installProgress?.state === "warning" ? Lithic.tr("Warning")
        : installProgress?.phase === "extract" ? Lithic.tr("Extracting")
        : installProgress ? Lithic.tr("Installing")
        : crashed ? Lithic.tr("Exited unexpectedly")
        : game?.update_available ? Lithic.tr("Update ready")
        : game?.installed ? Lithic.tr("Installed") : Lithic.tr("Not installed")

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
    onTabChanged: {
        _tabDir = tab >= _prevTab ? 1 : -1
        _prevTab = tab
        if (tab === 1) loadWineList()
        if (!Lithic.reduceMotion && !hikari.capturing && Lithic.style.id !== "adwaita") {
            tabGlide.stop()
            tabBody.opacity = 0
            tabShift.x = 12 * _tabDir
            tabGlide.start()
        }
    }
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
                    hikari.notify(description, Lithic.tr("Undo"), () => page.applySettings(inverse, ""))
                }
                resolve()
            }, error => {
                const back = Object.assign({}, page.settings)
                for (const field of Object.keys(change)) back[field] = prev[field]
                page.settings = back
                hikari.notify((description || Lithic.tr("Save failed")) + ": " + error)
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
            hikari.notify(Lithic.tr("Launching %1").arg(game.title))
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
            hikari.notify(Lithic.tr("Stop requested for %1").arg(game.title))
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
            hikari.notify(Lithic.tr("Update started for %1").arg(game.title))
        }, error => {
            busyUpdate = false
            hikari.notify(Lithic.tr("Update failed: %1").arg(error))
        })
    }
    function triggerRepair() {
        if (!game) return
        busyRepair = true
        Hikari.call("game.repair", {store: store, id: gameId}, () => {
            busyRepair = false
            hikari.notify(Lithic.tr("Verifying installation of %1").arg(game.title))
        }, error => {
            busyRepair = false
            hikari.notify(Lithic.tr("Verification failed: %1").arg(error))
        })
    }
    function cancelInstall() {
        const cancelId = page.store === "sources" && page.installProgress ? page.installProgress.id : page.gameId
        Hikari.call("game.install.cancel", {store: store, id: cancelId}, () => {}, error => {
            hikari.notify(Lithic.tr("Cancel failed: %1").arg(error))
        })
    }
    function triggerUninstall() {
        if (!game) return
        if (store === "hubcap") {
            hikari.confirm(Lithic.tr("Remove %1?").arg(game.title),
                Lithic.tr("Remove its slsteam-moon manifest and Hikari library entry? Downloaded Steam files are left on disk."),
                () => {
                    Hikari.call("hubcap.uninstall", {app_id: gameId}, () => {
                        hikari.notify(Lithic.tr("Removed %1").arg(game.title))
                        leaveAfterConfirm("store")
                    }, error => {
                        hikari.notify(Lithic.tr("Could not remove: %1").arg(error))
                    })
                }, "uninstall")
            return
        }
        hikari.confirm(Lithic.tr("Uninstall %1?").arg(game.title),
            game.install_path ? Lithic.tr("The game files in %1 are deleted from disk.").arg(game.install_path) : Lithic.tr("The game files in the install folder are deleted from disk."),
            () => {
                Hikari.call("game.uninstall", {store: store, id: gameId, keep_files: false}, () => {
                    hikari.notify(Lithic.tr("Uninstalled %1").arg(game.title))
                    reloadGame()
                }, error => {
                    hikari.notify(Lithic.tr("Could not uninstall: %1").arg(error))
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
        hikari.confirm(Lithic.tr("Remove local title?"),
            Lithic.tr("Remove %1 from your Hikari library? Game files on disk are not deleted.").arg(game.title),
            () => {
                Hikari.call("game.remove_local", {id: game.id}, () => {
                    hikari.notify(Lithic.tr("Removed from library"))
                    leaveAfterConfirm("library")
                }, error => {
                    hikari.notify(Lithic.tr("Could not remove title: %1").arg(error))
                })
            })
    }
    function toggleFavorite() {
        if (!game) return
        const prevFav = !!game.favorite
        const nextFav = !prevFav
        game = Object.assign({}, game, {favorite: nextFav})
        Hikari.call("game.favorite", {store: store, id: gameId, favorite: nextFav}, () => {
            hikari.notify(nextFav ? Lithic.tr("Added to favorites") : Lithic.tr("Removed from favorites"))
        }, error => {
            game = Object.assign({}, page.game, {favorite: prevFav})
            hikari.notify(game.title + ": " + error)
        })
    }
    function syncSaves(direction) {
        Hikari.call("game.saves.sync", {store: store, id: gameId, direction: direction}, () => {
            hikari.notify(direction === "download" ? Lithic.tr("Saves downloaded") : Lithic.tr("Saves uploaded"))
        }, error => {
            hikari.notify(Lithic.tr("Sync failed: %1").arg(error))
        })
    }
    function getLatestProton() {
        Hikari.call("wine.releases", {}, result => {
            const tag = result.releases?.[0]?.tag
            if (!tag) {
                hikari.notify(Lithic.tr("No Proton releases available"))
                return
            }
            Hikari.call("wine.download", {tag: tag}, () => {
                hikari.notify(Lithic.tr("Downloading %1").arg(tag))
            }, error => {
                hikari.notify(Lithic.tr("Download failed: %1").arg(error))
            })
        }, error => {
            hikari.notify(Lithic.tr("Download failed: %1").arg(error))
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
            if (name === "sources.progress" && data && data.state === "done" && page.store === "sources") {
                const match = data.game_id === page.gameId || data.id === page.gameId || data.catalog_id === page.gameId
                if (match && data.added_game_id) {
                    page.installedLocalId = String(data.added_game_id)
                    reloadGame()
                }
            }
            if (name === "library.changed") {
                const moved = (data.updated ?? []).concat(data.removed ?? [])
                const added = data.added ?? []
                // Source catalogs report the whole "sources" store as changed
                // (no ids), so a source title refreshes its release list.
                if (data.store === "sources" && page.store === "sources") reloadGame()
                else if (page.store === "sources" && (!data.store || data.store === "local")) {
                    if (added.length > 0 && !page.installedLocalId) page.installedLocalId = String(added[0])
                    reloadGame()
                }
                else if ((!data.store || data.store === page.store) && moved.includes(page.gameId)) reloadGame()
            }
        }
    }

    // Blueprint top navigation & identity strip (replaces the orphaned subtitle line)
    RowLayout {
        objectName: "gameHeader"
        readonly property string stateLine: ""
        Layout.fillWidth: true
        Layout.topMargin: LithicTokens.space.s1
        spacing: LithicTokens.space.s2

        Plaque {
            kind: "quiet"
            small: true
            glyph: "arrow_back"
            text: Lithic.tr("Library")
            onClicked: hikari.navigate("library")
        }
        Rectangle {
            visible: hikari.tone.engraved
            width: 1
            height: 14
            color: hikari.tone.guideLit
        }
        StoreMark {
            visible: !!page.game
            store: page.store
            size: 14
            ink: Lithic.fg2
        }
        Label {
            visible: !!page.game
            text: LibraryData.storeLabel(page.store)
            typeRole: "monoSm"
            inkRole: "fg2"
            stamp: true
        }
        Label {
            visible: !!page.game && !!page.game.platform
            text: "· " + (page.game?.platform || "")
            typeRole: "monoSm"
            inkRole: "fg3"
            stamp: true
        }
        Item { Layout.fillWidth: true }
        Claim {
            visible: !!page.game
            tone: page.tone
            text: page.stateWord
        }
    }

    Empty {
        visible: !page.game
        glyph: "sports_esports"
        title: Lithic.tr("Loading title details")
        body: Lithic.tr("Waiting for game information from the daemon.")
        actions: [{text: Lithic.tr("Back to Library"), kind: "line"}]
        onActionTriggered: hikari.navigate("library")
    }

    Hero {
        id: hero
        visible: !!page.game
        game: page.game
        stateTone: page.tone === "idle" ? "" : page.tone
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
        onPrepareInstall: {
            page.tab = 0
            if (page.store === "sources") {
                if (page.installedLocalId) {
                    hikari.navigate("game/local/" + encodeURIComponent(page.installedLocalId))
                    return
                }
                Qt.callLater(() => {
                    const target = overviewLoader.item && overviewLoader.item.sourceOptionsPanel
                    if (!target) return
                    const pos = target.mapToItem(page.contentItem, 0, 0)
                    const maxY = Math.max(0, page.contentHeight - page.height)
                    const destY = Math.max(0, Math.min(pos.y - LithicTokens.space.s3, maxY))
                    const alreadyVisible = pos.y >= page.contentY - 24 && pos.y <= page.contentY + page.height * 0.65
                    if (alreadyVisible && target.canAutoDownloadDefault()) {
                        target.startDefaultDownload()
                    } else {
                        page.contentY = destY
                    }
                })
            } else {
                page.contentY = 0
            }
        }
    }

    Tabs {
        id: tabs
        visible: !!page.game
        Layout.fillWidth: true
        model: [{label: Lithic.tr("Overview")}, {label: Lithic.tr("Settings")}, {label: Lithic.tr("Command & Logs")}]
        accessibleName: Lithic.tr("Game sections")
        onActivated: index => {
            if (index > 0 && !page.game?.installed) {
                tabs.currentIndex = page.tab
                hikari.notify(Lithic.tr("Install this title to open its settings and logs."))
                return
            }
            page.tab = index
        }
    }
    Binding { target: tabs; property: "currentIndex"; value: page.tab }

    ColumnLayout {
        id: tabBody
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        spacing: 0
        transform: Translate { id: tabShift; x: 0 }

        ParallelAnimation {
            id: tabGlide
            onStopped: { tabBody.opacity = 1; tabShift.x = 0 }
            NumberAnimation {
                target: tabBody; property: "opacity"; to: 1
                duration: Lithic.duration(160); easing.type: Easing.OutCubic
            }
            NumberAnimation {
                target: tabShift; property: "x"; to: 0
                duration: Lithic.duration(200); easing.type: Easing.OutCubic
            }
        }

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
        function onInstallFailed(message) { hikari.notify(Lithic.tr("Install failed: %1").arg(Hikari.say(message))) }
        function onOptiFailed(message) { hikari.notify(Lithic.tr("OptiScaler error: %1").arg(Hikari.say(message))) }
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
}