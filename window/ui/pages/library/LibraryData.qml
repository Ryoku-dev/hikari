pragma Singleton
import QtQuick
import Lithic
import "../.."

// The shared library reading, one copy for the window as the web's daemon
// store is one copy for the SPA: the merged game list, the installs in flight
// and the running sessions. It lives across page switches so an install keeps
// its progress while the reader is on another page, and it follows the same
// events the web link does (library.changed, install.progress, game.state).
QtObject {
    id: data

    property var games: []
    property var installs: ({})
    property var running: ({})
    property bool loading: false
    property bool loaded: false
    property bool refreshing: false
    property string error: ""
    // Lazy source cover paths by source game id ("" records no cover found).
    // Tiles ask for their visible games through ensureCover; the daemon
    // batches the lookups and answers through sources.cover events.
    property var covers: ({})
    property var coverPending: ({})
    property var coverQueue: []
    property var coverQueued: ({})
    property bool coverFlushScheduled: false

    function key(store, id) { return store + "/" + id }
    function coverKey(id) { return "sources/" + id }
    function coverFor(game) {
        if (!game || game.store !== "sources" || !game.id) return ""
        return covers[coverKey(game.id)] || ""
    }

    function installFor(game) { return installs[key(game.store, game.id)] || null }
    function runningFor(game) { return running[key(game.store, game.id)] || null }

    // The mineral a tile or row wears, the web toneForGame order.
    function toneFor(game, install, run) {
        if (run) return "alive"
        if (install && install.state === "failed") return "failed"
        if (install) return "becoming"
        if (game.update_available) return "attention"
        if (game.installed) return "alive"
        return "idle"
    }

    function stateText(game, install, run) {
        let text = game.installed ? (game.install_size || Lithic.tr("Installed")) : Lithic.tr("Available")
        if (run) text = Lithic.tr("Running")
        else if (install && install.state === "failed") text = Lithic.tr("Failed")
        else if (install) text = typeof install.percent === "number" ? Math.round(install.percent) + "%" : Lithic.tr("Installing")
        else if (game.update_available) text = Lithic.tr("Update")
        return text
    }

    function load() {
        // capture-only states for the screenshot harness, never in normal use
        if (Lithic.environment("LITHIC_CAPTURE_PATH") !== "") {
            const st = Lithic.environment("HIKARI_CAPTURE_STATE")
            if (st === "empty") { games = []; loaded = true; loading = false; error = ""; return }
            if (st === "error") { loaded = false; loading = false; error = Lithic.tr("The daemon is not answering."); return }
        }
        loading = true
        Hikari.call("library.list", {}, result => {
            games = result.games || []
            loaded = true
            loading = false
            refreshing = false
            error = ""
            // A finished job leaves the list once the catalogue shows it installed.
            const next = Object.assign({}, installs)
            let changed = false
            for (const g of games) {
                const k = key(g.store, g.id)
                if (next[k] && next[k].state === "done") { delete next[k]; changed = true }
            }
            if (changed) installs = next
        }, message => {
            loading = false
            refreshing = false
            error = message
        })
        loadRunning()
    }

    // Sessions that started before the window opened are running too; the
    // events alone would only show what starts while it is open.
    function loadRunning() {
        Hikari.call("game.running", {}, result => {
            const map = {}
            for (const g of (result.games || [])) map[key(g.store, g.id)] = g
            running = map
        })
    }

    // The Refresh plaque: ask the stores to re-read, then take the new list.
    // A failed refresh still shows the list it could read, with a notice.
    function sync() {
        refreshing = true
        Hikari.call("library.refresh", {}, () => load(), message => {
            Hikari.notice(Lithic.tr("Refresh failed. %1").arg(message))
            load()
        })
    }

    function applyProgress(value) {
        if (!value) return
        const k = key(value.store, value.id)
        const next = Object.assign({}, installs)
        if (value.state === "done") delete next[k]
        else next[k] = value
        installs = next
    }

    // Dismiss on a finished row, the web store's clearProgress.
    function clearInstall(key) {
        const next = Object.assign({}, installs)
        delete next[key]
        installs = next
    }

    function applyState(value) {
        if (!value) return
        const k = key(value.store, value.id)
        const next = Object.assign({}, running)
        if (value.state === "stopped" || value.state === "stopping") delete next[k]
        else next[k] = value
        running = next
    }

    // A tile asks for its source cover only when it is realized. Requests are
    // coalesced into one sources.covers call; already-known results are free.
    function ensureCover(game) {
        if (!game || game.store !== "sources" || !game.id) return
        if (game.artwork_local && game.artwork_local.cover) return
        const k = coverKey(game.id)
        if (covers[k] !== undefined || coverPending[k] || coverQueued[k]) return
        coverQueued = Object.assign({}, coverQueued, {[k]: true})
        coverQueue = coverQueue.concat([game.id])
        if (!coverFlushScheduled) {
            coverFlushScheduled = true
            coverFlushTimer.restart()
        }
    }

    function flushCovers() {
        coverFlushScheduled = false
        const ids = coverQueue
        coverQueue = []
        coverQueued = {}
        if (ids.length === 0) return
        const pending = Object.assign({}, coverPending)
        for (const id of ids) pending[coverKey(id)] = true
        coverPending = pending
        Hikari.call("sources.covers", {ids: ids}, result => {
            const next = Object.assign({}, covers)
            const still = Object.assign({}, coverPending)
            const got = (result && result.covers) || {}
            for (const id of Object.keys(got)) {
                const k = coverKey(id)
                next[k] = got[id] || ""
                delete still[k]
            }
            covers = next
            coverPending = still
        }, () => {
            const still = Object.assign({}, coverPending)
            for (const id of ids) delete still[coverKey(id)]
            coverPending = still
        })
    }

    function applyCover(value) {
        if (!value || !value.id) return
        const k = coverKey(value.id)
        // A transient failure must not become a remembered "no cover"; drop
        // the pending marker so a later realization can ask again.
        if (!value.retry) covers = Object.assign({}, covers, {[k]: value.path || ""})
        if (coverPending[k]) {
            const next = Object.assign({}, coverPending)
            delete next[k]
            coverPending = next
        }
    }

    property Timer coverFlushTimer: Timer {
        interval: 25
        onTriggered: data.flushCovers()
    }

    property Connections links: Connections {
        target: Hikari
        function onEvent(name, value) {
            if (name === "library.changed") data.load()
            else if (name === "install.progress") data.applyProgress(value)
            else if (name === "game.state") data.applyState(value)
            else if (name === "sources.cover") data.applyCover(value)
            else if (name === "daemon.state" && value.state === "live") data.load()
        }
    }
}