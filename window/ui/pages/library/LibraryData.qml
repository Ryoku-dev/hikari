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
    property bool reloadQueued: false
    property bool _reloadCooldown: false
    property var _loadCallbacks: []
    property var _reloadCallbacks: []
    // Lazy source cover paths by source game id ("" records no cover found).
    // Tiles ask for their visible games through ensureCover; the daemon
    // batches the lookups and answers through sources.cover events.
    property var covers: ({})
    property var coverPending: ({})
    property var coverQueue: []
    property var coverQueued: ({})
    property bool coverFlushScheduled: false
    // Demand-driven local thumbnail cache for store artwork (epic/gog/amazon),
    // keyed by "store/id" -> local path.
    property var resolvedCovers: ({})
    property var coverBatchPending: ({})
    property var coverBatchQueue: []
    property var coverBatchQueued: ({})
    property var coverFallback: ({})
    property bool coverBatchFlushScheduled: false
    property bool artworkCoversUnsupported: false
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
    function resolvedCoverFor(game) {
        if (!game || !game.store || !game.id) return ""
        return resolvedCovers[key(game.store, game.id)] || ""
    }
    function isCoverFallback(game) {
        if (!game || !game.store || !game.id) return false
        return !!coverFallback[key(game.store, game.id)]
    }
    function hubcapCoverFor(game) {
        if (!game || game.store !== "hubcap" || !game.id) return ""
        return hubcapCovers[String(game.id)] || ""
    }

    function precomputeGames(list) {
        const arr = list || []
        for (let i = 0; i < arr.length; i++) {
            const g = arr[i]
            if (!g || typeof g !== "object") continue
            const t = String(g.title || "").toLowerCase()
            const d = String(g.developer || "").toLowerCase()
            const s = String(g.store || "").toLowerCase()
            const lp = String(g.last_played || "")
            Object.defineProperty(g, "_titleLower", { value: t, configurable: true, writable: true })
            Object.defineProperty(g, "_devLower", { value: d, configurable: true, writable: true })
            Object.defineProperty(g, "_storeLower", { value: s, configurable: true, writable: true })
            Object.defineProperty(g, "_searchKey", { value: d ? (t + "\n" + d) : t, configurable: true, writable: true })
            Object.defineProperty(g, "_lastPlayed", { value: lp, configurable: true, writable: true })
        }
        return arr
    }

    function installFor(game) {
        if (!game || !game.store || !game.id) return null
        const direct = installs[key(game.store, game.id)]
        if (direct) return direct
        if (game.store === "sources") {
            for (const k in installs) {
                const entry = installs[k]
                if (entry && entry.store === "sources"
                    && (entry.raw_id === game.id || (entry.catalog_id && entry.catalog_id === game.id)))
                    return entry
            }
        }
        return null
    }
    function runningFor(game) { return running[key(game.store, game.id)] || null }

    // The mineral a tile or row wears, the web toneForGame order.
    function toneFor(game, install, run) {
        if (run) return "alive"
        if (install && install.state === "failed") return "failed"
        if (install && install.state === "warning") return "attention"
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
        else if (install && install.state === "warning") text = Lithic.tr("Warning")
        else if (install && install.phase === "extract" && typeof install.percent !== "number") text = Lithic.tr("Extracting")
        else if (install) text = typeof install.percent === "number" ? Math.round(install.percent) + "%" : Lithic.tr("Installing")
        else if (game.update_available) text = Lithic.tr("Update")
        return text
    }

    function _flushCallbacks(list, err) {
        for (let i = 0; i < list.length; i++) {
            const fn = list[i]
            if (typeof fn === "function") fn(err)
        }
    }

    function load(done) {
        // capture-only states for the screenshot harness, never in normal use
        if (Lithic.environment("LITHIC_CAPTURE_PATH") !== "") {
            const st = Lithic.environment("HIKARI_CAPTURE_STATE")
            if (st === "empty") { games = []; loaded = true; loading = false; error = ""; if (done) done(""); return }
            if (st === "error") { loaded = false; loading = false; error = Lithic.tr("The daemon is not answering."); if (done) done(error); return }
        }
        if (loading) {
            reloadQueued = true
            if (typeof done === "function") _reloadCallbacks = _reloadCallbacks.concat([done])
            return
        }
        if (typeof done === "function") _loadCallbacks = _loadCallbacks.concat([done])
        loading = true
        Hikari.call("library.list", {}, result => {
            games = precomputeGames(result.games || [])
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
            const cbs = _loadCallbacks
            _loadCallbacks = []
            _flushCallbacks(cbs, "")
            if (reloadQueued) {
                const rcbs = _reloadCallbacks
                _reloadCallbacks = []
                reloadQueued = false
                load(rcbs.length ? err => _flushCallbacks(rcbs, err) : undefined)
            }
        }, message => {
            loading = false
            refreshing = false
            error = message
            const cbs = _loadCallbacks
            _loadCallbacks = []
            _flushCallbacks(cbs, message)
            if (reloadQueued) {
                const rcbs = _reloadCallbacks
                _reloadCallbacks = []
                reloadQueued = false
                load(rcbs.length ? err => _flushCallbacks(rcbs, err) : undefined)
            }
        })
        loadRunning()
    }

    function scheduleLibraryReload() {
        if (loading || _reloadCooldown) {
            reloadQueued = true
            if (!libraryReloadTimer.running) libraryReloadTimer.restart()
            return
        }
        _reloadCooldown = true
        libraryReloadTimer.restart()
        load()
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
        if (value.state === "done" || value.state === "canceled") delete next[k]
        else next[k] = Object.assign({}, value, value.state === "error" ? {state: "failed"} : {})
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
    // bytes_done, bytes_total, speed?, eta?, message?, warning?, browser_url?}.
    // Map its job id to source_url + "/" + id so Activity's Cancel calls
    // game.install.cancel with the exact key registered in d.jobs.
    function applySourceProgress(value) {
        if (!value) return
        const rawId = String(value.game_id || value.id || "")
        if (!rawId) return
        const jobId = value.source_url ? (value.source_url + "/" + rawId) : rawId
        const k = key("sources", jobId)
        const next = Object.assign({}, installs)
        if (value.state === "canceled" || (value.state === "done" && !value.warning)) {
            delete next[k]
        } else {
            const cur = installs[k] || {}
            const isExtract = value.phase === "extract"
            const hasExtractProgress = (typeof value.percent === "number" && value.percent > 0)
                || (typeof value.bytes_done === "number" && value.bytes_done > 0)
            const done = _fmtBytes(value.bytes_done)
            const total = _fmtBytes(value.bytes_total)
            const computedBytes = done && total ? (done + " / " + total) : (done || "")
            const bytes = (isExtract && !hasExtractProgress) ? (cur.bytes || "") : computedBytes
            const percent = value.state === "done" ? 100
                : (isExtract && !hasExtractProgress) ? null
                : (typeof value.percent === "number" ? value.percent : null)
            const mappedState = value.state === "error" ? "failed"
                : (value.state === "done" && value.warning) ? "warning"
                : (value.phase || "downloading")
            const mapped = Object.assign({}, cur, {
                store: "sources",
                id: jobId,
                raw_id: rawId,
                catalog_id: String(value.catalog_id || cur.catalog_id || ""),
                source_url: value.source_url || cur.source_url || "",
                source: value.source || cur.source || "",
                option: value.option !== undefined ? value.option : cur.option,
                option_title: value.option_title || cur.option_title || "",
                host: value.host || cur.host || "",
                mirror_uri: value.mirror_uri || cur.mirror_uri || "",
                title: value.title || value.option_title || cur.title || rawId,
                phase: value.phase || (value.state === "done" ? "done" : (cur.phase || "")),
                state: mappedState,
                percent: percent,
                bytes: bytes,
                eta: typeof value.eta === "number" && value.eta >= 0 ? _fmtEta(value.eta) : "",
                down_speed: typeof value.speed === "number" && value.speed > 0 ? value.speed / (1024 * 1024) : -1,
                message: value.message || "",
                warning: value.warning || "",
                browser_url: value.browser_url || ""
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

    // Demand-driven batched thumbnail fetching for store artwork (epic/gog/amazon).
    // Collects visible tile keys over ~30ms and sends batches of up to 32.
    function requestCover(game, variant) {
        if (!game || !game.store || !game.id) return
        const st = String(game.store).toLowerCase()
        if (st === "sources" || st === "hubcap" || st === "local") return
        if (artworkCoversUnsupported || Hikari.daemonState !== "live") return
        const local = game.artwork_local || {}
        const remote = game.artwork || {}
        const isBanner = variant === "banner"
        if (isBanner ? (local.cover || local.square) : (local.square || local.cover)) return
        const url = isBanner ? (remote.cover || remote.square || "") : (remote.square || remote.cover || "")
        if (!url) return
        const k = key(game.store, game.id)
        if (resolvedCovers[k] !== undefined || coverBatchPending[k] || coverBatchQueued[k] || coverFallback[k]) return
        coverBatchQueued = Object.assign({}, coverBatchQueued, {[k]: true})
        coverBatchQueue = coverBatchQueue.concat([{
            store: game.store, id: game.id, title: game.title || "", url: url, variant: variant || "cover"
        }])
        if (!coverBatchFlushScheduled) {
            coverBatchFlushScheduled = true
            coverBatchTimer.restart()
        }
    }

    function flushCoverBatch() {
        coverBatchFlushScheduled = false
        if (coverBatchQueue.length === 0) return
        const batch = coverBatchQueue.slice(0, 32)
        const rest = coverBatchQueue.slice(32)
        const queued = Object.assign({}, coverBatchQueued)
        const pending = Object.assign({}, coverBatchPending)
        const batchKeys = []
        for (let i = 0; i < batch.length; i++) {
            const k = key(batch[i].store, batch[i].id)
            batchKeys.push(k)
            delete queued[k]
            pending[k] = true
        }
        coverBatchQueue = rest
        coverBatchQueued = queued
        coverBatchPending = pending
        if (rest.length > 0 && !coverBatchFlushScheduled) {
            coverBatchFlushScheduled = true
            coverBatchTimer.restart()
        }
        Hikari.call("artwork.covers", {games: batch}, result => {
            const still = Object.assign({}, coverBatchPending)
            const fb = Object.assign({}, coverFallback)
            let fbChanged = false
            const got = result && result.covers && typeof result.covers === "object" ? result.covers : null
            if (got) {
                const next = Object.assign({}, resolvedCovers)
                let nextChanged = false
                const pendingSet = {}
                const pendArr = result.pending || []
                for (let i = 0; i < pendArr.length; i++) pendingSet[pendArr[i]] = true
                for (const k of Object.keys(got)) {
                    const p = got[k] || ""
                    if (p) { next[k] = p; nextChanged = true }
                    else { fb[k] = true; fbChanged = true }
                    delete still[k]
                }
                for (let i = 0; i < batchKeys.length; i++) {
                    const k = batchKeys[i]
                    if (!Object.prototype.hasOwnProperty.call(got, k) && !pendingSet[k]) {
                        fb[k] = true
                        fbChanged = true
                        delete still[k]
                    }
                }
                if (nextChanged) resolvedCovers = next
            } else {
                // Older/mock daemon returned no covers map: fall back to remote URLs cleanly.
                for (let i = 0; i < batchKeys.length; i++) {
                    const k = batchKeys[i]
                    fb[k] = true
                    fbChanged = true
                    delete still[k]
                }
            }
            if (fbChanged) coverFallback = fb
            coverBatchPending = still
        }, message => {
            const low = String(message || "").toLowerCase()
            if (low.indexOf("unknown method") >= 0 || low.indexOf("not found") >= 0
                || low.indexOf("unsupported") >= 0 || low.indexOf("not implemented") >= 0) {
                artworkCoversUnsupported = true
            }
            const still = Object.assign({}, coverBatchPending)
            const fb = Object.assign({}, coverFallback)
            for (let i = 0; i < batchKeys.length; i++) {
                const k = batchKeys[i]
                fb[k] = true
                delete still[k]
            }
            coverFallback = fb
            coverBatchPending = still
        })
    }

    function applyArtworkUpdated(value) {
        if (!value) return
        const next = Object.assign({}, resolvedCovers)
        const still = Object.assign({}, coverBatchPending)
        const fb = Object.assign({}, coverFallback)
        let changed = false
        let stillChanged = false
        let fbChanged = false
        if (value.covers && typeof value.covers === "object") {
            for (const k of Object.keys(value.covers)) {
                const p = value.covers[k] || ""
                if (p) { next[k] = p; changed = true }
                if (still[k]) { delete still[k]; stillChanged = true }
                if (fb[k] && p) { delete fb[k]; fbChanged = true }
            }
        } else if (value.store && value.id && value.path !== undefined) {
            const k = key(value.store, value.id)
            if (value.path) { next[k] = value.path; changed = true }
            if (still[k]) { delete still[k]; stillChanged = true }
            if (fb[k] && value.path) { delete fb[k]; fbChanged = true }
        }
        if (changed) resolvedCovers = next
        if (stillChanged) coverBatchPending = still
        if (fbChanged) coverFallback = fb
    }

    property Timer coverFlushTimer: Timer {
        interval: 25
        onTriggered: data.flushCovers()
    }

    property Timer coverBatchTimer: Timer {
        interval: 30
        onTriggered: data.flushCoverBatch()
    }

    property Timer libraryReloadTimer: Timer {
        interval: 150
        onTriggered: {
            data._reloadCooldown = false
            if (data.reloadQueued && !data.loading) {
                data.reloadQueued = false
                data.load()
            }
        }
    }

    property Connections links: Connections {
        target: Hikari
        function onEvent(name, value) {
            if (name === "library.changed") data.scheduleLibraryReload()
            else if (name === "artwork.updated") data.applyArtworkUpdated(value)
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