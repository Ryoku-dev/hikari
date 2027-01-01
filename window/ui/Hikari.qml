pragma Singleton
import QtQuick
import Lithic

// The page-facing bridge, one instance for the whole window. Hikari.call is
// the only door to daemon RPCs: it takes the daemon's method name and a
// params object, and answers through done(result) or failed(message).
// Main.qml injects the native link (window/qt.go) as bridge; tests inject a
// fake. Daemon events arrive on Hikari.event.
QtObject {
    id: api

    property var bridge: null
    property int serial: 0
    // Bumped by the frame on a page switch so replies to a closed page are
    // dropped instead of touching its dead items.
    property int generation: 0
    readonly property var pending: new Map()

    property string daemonState: "offline"
    property string daemonError: ""
    // The last daemon.status result, kept here so every page reads one copy.
    property var status: null
    property string version: ""
    // HubcapDB is off by default; enabled under Settings > Game sources > Advanced.
    readonly property bool hubcapEnabled: !!(status && status.hubcap_enabled)
    // The last app.update.check result, kept here so it survives navigation.
    property var updateInfo: null
    // The mods job in flight, for the sidebar's Mods notch while the page is closed.
    property var modsJob: null

    signal event(string name, var data)
    signal notice(string text)

    // The daemon and the CLI speak English; what the daemon says is translated
    // here, where it is drawn (window/words.go). The tests' bridge has no say.
    function say(text) { return text && bridge && bridge.say ? bridge.say(text) : text || "" }
    // Store ids are names, except these two, which are plain words.
    function storeName(id) {
        return id === "local" ? Lithic.tr("local") : id === "sources" ? Lithic.tr("sources") : id || ""
    }

    // timeoutMs is optional; it raises the reply deadline for calls that
    // wait for a person (a browser login). 0 keeps the client default.
    function call(method, params, done, failed, timeoutMs) {
        if (!bridge) {
            if (failed) failed(Lithic.tr("The native bridge is not ready."))
            return
        }
        const id = ++serial
        // frame-owned reads and Ryoni plan actions outlive the current page
        const frameOwned = method === "daemon.status" || method === "app.update.check"
            || method.startsWith("ask.")
        pending.set(id, {done, failed, owner: frameOwned ? -1 : generation})
        bridge.call(id, method, JSON.stringify(params === undefined ? {} : params), timeoutMs || 0)
    }

    function refreshStatus() {
        call("daemon.status", {}, result => {
            status = result
            version = result.version || ""
            daemonState = "live"
            daemonError = ""
        }, error => {
            daemonState = "offline"
            daemonError = error
        })
    }

    // Native extras, the same surface the web window's host bridge gave.
    function copy(text) { if (bridge) bridge.copy(text) }
    function localPath(url) { return bridge ? bridge.localPath(url) : "" }
    function fileUrl(value) {
        const s = String(value || "")
        if (!s) return ""
        if (/^(https?:|data:|file:)/.test(s)) return s
        return "file://" + s.split("/").map(seg => encodeURIComponent(seg)).join("/")
    }
    function openUrl(url) { Qt.openUrlExternally(url) }

    property Connections link: Connections {
        target: api.bridge
        function onResponse(id, data, problem) {
            const job = api.pending.get(id)
            problem = api.say(problem)
            api.pending.delete(id)
            if (!job) return
            // A page may have closed while its query was in flight.
            if (job.owner >= 0 && job.owner !== api.generation) {
                if (problem) api.notice(problem)
                return
            }
            if (problem) {
                if (job.failed) job.failed(problem)
                else api.notice(problem)
            } else if (job.done) job.done(JSON.parse(data))
        }
        function onDaemonEvent(name, data) {
            const value = JSON.parse(data)
            if (name === "daemon.state") {
                api.daemonState = value.state
                api.daemonError = value.error || ""
                if (value.state === "live") api.refreshStatus()
            }
            if (name === "mods.progress") api.modsJob = value
            else if (name === "mods.done") api.modsJob = null
            api.event(name, value)
        }
        function onAppearanceChanged() { Lithic.reload() }
    }
}