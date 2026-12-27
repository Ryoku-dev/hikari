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
    // hubcapDB header images by app id: seeded from search, patched by hubcap.cover
    property var hubcapCovers: ({})

    function key(store, id) { return store + "/" + id }
    function storeLabel(store) {
        const key = String(store || "").toLowerCase()
        if (!key) return ""
        if (key === "hubcap") return "Hubcap+ SteaMoon"
        return Hikari.storeName(key).toUpperCase()
    }
    function coverKey(id) { return "sources/" + id }
    function coverFor(game) {
        if (!game || game.store !== "sources" || !game.id) return ""
        return covers[coverKey(game.id)] || ""
    }
    function hubcapCoverFor(game) {
        if (!game || game.store !== "hubcap" || !game.id) return ""
        return hubcapCovers[String(game.id)] || ""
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
        let text = game.installed ? (game.install_size || Lithic.tr("Installed"))
            : (game.store === "hubcap" ? Lithic.tr("Install") : Lithic.tr("Available"))
        if (!game.installed && game.store === "sources" && game.metadata) {
            const m = game.metadata
            if (m.browser_only === "true") text = Lithic.tr("Browser")
            else if (m.has_magnet === "true" && m.has_direct === "true") text = Lithic.tr("Torrent · Direct")
            else if (m.has_magnet === "true") text = Lithic.tr("Torrent")
            else if (m.has_direct === "true") text = Lithic.tr("Direct")
        }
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

    // hubcap.progress says running/done/error/canceled; the rest of the window
    // expects downloading/failed, and done/canceled just disappear.
    function applyHubcapProgress(value) {
        if (!value) return
        const id = String(value.app_id || value.game_id || value.id || "")
        if (!id) return
        const k = key("hubcap", id)
        const next = Object.assign({}, installs)
        if (value.state === "done" || value.state === "canceled") {
            delete next[k]
        } else {
            const cur = installs[k] || {}
            const mapped = Object.assign({}, cur, value, {
                store: "hubcap",
                id: id,
                state: value.state === "error" ? "failed" : "downloading"
            })
            if (value.percent === null || value.percent === undefined) mapped.percent = null
            next[k] = mapped
        }
        installs = next
    }

    function _fmtBytes(n) {
        if (!(n > 0)) return ""
        const units = ["B", "KiB", "MiB", "GiB", "TiB"]
        let i = 0, v = n
        while (v >= 1024 && i < units.length - 1) { v /= 1024; i++ }
        return (i === 0 ? v.toFixed(0) : v.toFixed(1)) + " " + units[i]
    }
    function _fmtEta(sec) {
        if (!(sec >= 0)) return ""
        const s = Math.floor(sec)
        if (s < 60) return s + "s"
        const m = Math.floor(s / 60)
        if (m < 60) return m + "m " + (s % 60) + "s"
        return Math.floor(m / 60) + "h " + (m % 60) + "m"
    }

    // sources.progress carries {id, source_url, title, state, phase, percent,
    // bytes_done, bytes_total, speed?, eta?, message?}. Map its job id to
    // source_url + "/" + id so Activity's Cancel calls game.install.cancel
    // with the exact key registered in d.jobs.
    function applySourceProgress(value) {
        if (!value) return
        const rawId = String(value.game_id || value.id || "")
        if (!rawId) return
        const jobId = value.source_url ? (value.source_url + "/" + rawId) : rawId
        const k = key("sources", jobId)
        const next = Object.assign({}, installs)
        if (value.state === "done" || value.state === "canceled") {
            delete next[k]
        } else {
            const cur = installs[k] || {}
            const done = _fmtBytes(value.bytes_done)
            const total = _fmtBytes(value.bytes_total)
            const bytes = done && total ? (done + " / " + total) : (done || "")
            const mapped = Object.assign({}, cur, {
                store: "sources",
                id: jobId,
                title: value.title || value.option_title || rawId,
                state: value.state === "error" ? "failed" : (value.phase || "downloading"),
                percent: typeof value.percent === "number" ? value.percent : null,
                bytes: bytes,
                eta: typeof value.eta === "number" && value.eta >= 0 ? _fmtEta(value.eta) : "",
                down_speed: typeof value.speed === "number" && value.speed > 0 ? value.speed / (1024 * 1024) : -1,
                message: value.message || ""
            })
            next[k] = mapped
        }
        installs = next
    }

    // start a hubcapDB install from a Store entry; daemon emits hubcap.progress
    // then library.changed.
    function installHubcap(game) {
        if (!game || game.store !== "hubcap" || !game.id || game.installed) return
        const id = String(game.id)
        const k = key("hubcap", id)
        const cur = installs[k]
        if (cur && cur.state !== "failed") return
        const title = game.title || ("App " + id)
        const header = (game.artwork && game.artwork.cover) || game.header_image || ""
        const next = Object.assign({}, installs)
        next[k] = {
            store: "hubcap", id: id, title: title, state: "downloading",
            phase: "setup", percent: null, message: "Starting install"
        }
        installs = next
        Hikari.call("hubcap.install", {
            app_id: id, name: title, header_image: header,
            manifest_size: game.manifest_size || 0
        }, () => {}, message => {
            const failed = Object.assign({}, installs)
            failed[k] = Object.assign({}, failed[k] || {store: "hubcap", id: id, title: title},
                {state: "failed", message: message})
            installs = failed
            Hikari.notice("Could not install " + title + ". " + message)
        })
    }

    function cancelHubcap(game) {
        if (!game || game.store !== "hubcap" || !game.id) return
        Hikari.call("game.install.cancel", {store: "hubcap", id: String(game.id)}, () => {}, message => {
            Hikari.notice("Could not cancel " + (game.title || game.id) + ". " + message)
        })
    }

    // seed hubcapCovers from a hubcap.search response
    function seedHubcapCovers(games) {
        const next = Object.assign({}, hubcapCovers)
        let changed = false
        for (const g of (games || [])) {
            const id = String(g.game_id || g.id || "")
            const cover = g.cover || ""
            if (id && cover && next[id] !== cover) {
                next[id] = cover
                changed = true
            }
        }
        if (changed) hubcapCovers = next
    }

    function applyHubcapCover(value) {
        if (!value || !value.id || !value.cover) return
        hubcapCovers = Object.assign({}, hubcapCovers, {[String(value.id)]: value.cover})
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
            else if (name === "hubcap.progress") data.applyHubcapProgress(value)
            else if (name === "sources.progress") data.applySourceProgress(value)
            else if (name === "hubcap.cover") data.applyHubcapCover(value)
            else if (name === "daemon.state" && value.state === "live") data.load()
        }
    }
}