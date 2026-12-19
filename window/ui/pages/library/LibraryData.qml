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

    function key(store, id) { return store + "/" + id }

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
        let text = game.installed ? (game.install_size || "Installed") : "Available"
        if (run) text = "Running"
        else if (install && install.state === "failed") text = "Failed"
        else if (install) text = typeof install.percent === "number" ? Math.round(install.percent) + "%" : "Installing"
        else if (game.update_available) text = "Update"
        return text
    }

    function load() {
        // capture-only states for the screenshot harness, never in normal use
        if (Lithic.environment("LITHIC_CAPTURE_PATH") !== "") {
            const st = Lithic.environment("HIKARI_CAPTURE_STATE")
            if (st === "empty") { games = []; loaded = true; loading = false; error = ""; return }
            if (st === "error") { loaded = false; loading = false; error = "The daemon is not answering."; return }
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
            Hikari.notice("Refresh failed. " + message)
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

    property Connections links: Connections {
        target: Hikari
        function onEvent(name, value) {
            if (name === "library.changed") data.load()
            else if (name === "install.progress") data.applyProgress(value)
            else if (name === "game.state") data.applyState(value)
            else if (name === "daemon.state" && value.state === "live") data.load()
        }
    }
}