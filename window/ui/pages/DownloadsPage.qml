import QtQuick
import QtQuick.Layouts
import Lithic
import ".."

// Live installs and open sessions, ported from
// frontend/web/src/pages/Downloads.tsx. Progress arrives on install.progress
// and game.state; rows live in ListModels and are updated in place, so a fast
// event stream repaints one row instead of rebuilding the list.
PageView {
    id: page

    property var byKey: ({})
    property string error: ""
    property var installKeys: ({})
    property var playingKeys: ({})
    readonly property bool active: installs.count + playing.count > 0

    ListModel { id: installs }
    ListModel { id: playing }

    function refresh() { loadGames(); loadRunning() }
    Component.onCompleted: { loadGames(); loadRunning() }

    function loadGames() {
        Hikari.call("library.list", {}, result => {
            const map = {}
            for (const g of result.games || []) map[g.store + "/" + g.id] = g
            byKey = map
            retitle()
        }, () => {})
    }
    function loadRunning() {
        Hikari.call("game.running", {}, result => {
            for (const g of result.games || []) applyPlaying(g)
        }, () => {})
    }
    function title(store, id) { return byKey[store + "/" + id]?.title || id }
    function retitle() {
        for (let i = 0; i < installs.count; ++i) {
            const row = installs.get(i)
            installs.setProperty(i, "title", title(row.store, row.gameId))
        }
        for (let i = 0; i < playing.count; ++i) {
            const row = playing.get(i)
            playing.setProperty(i, "gameTitle", title(row.store, row.gameId))
        }
    }
    function removeRow(model, keys, key) {
        const at = keys[key]
        if (at === undefined) return
        model.remove(at)
        delete keys[key]
        for (const k in keys) if (keys[k] > at) keys[k]--
    }
    function upsert(model, keys, row) {
        const at = keys[row.key]
        if (at === undefined) {
            keys[row.key] = model.count
            model.append(row)
            return
        }
        for (const field in row) model.setProperty(at, field, row[field])
    }
    function applyProgress(p) {
        const key = p.store + "/" + p.id
        if (p.state === "done") { removeRow(installs, installKeys, key); return }
        upsert(installs, installKeys, {
            key, store: p.store, gameId: p.id, title: title(p.store, p.id),
            jobState: p.state || "",
            percent: typeof p.percent === "number" ? p.percent : -1,
            bytes: p.bytes || "", eta: p.eta || "",
            speed: typeof p.down_speed === "number" ? p.down_speed : -1
        })
    }
    function applyPlaying(ev) {
        const key = ev.store + "/" + ev.id
        if (ev.state === "stopped" || ev.state === "stopping") {
            removeRow(playing, playingKeys, key)
            return
        }
        upsert(playing, playingKeys, {
            key, store: ev.store, gameId: ev.id, gameTitle: title(ev.store, ev.id),
            runState: ev.state || "", pid: ev.pid || 0
        })
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name === "install.progress") page.applyProgress(data)
            if (name === "game.state") page.applyPlaying(data)
            if (name === "library.changed") page.loadGames()
        }
    }

    PageHeader {
        lead: "Live installs and open sessions."
        stateLine: installs.count + " transfers · " + playing.count + " running"
    }

    Slab {
        visible: !!page.error
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        tone: "failed"
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: "Action failed"; typeRole: "row" }
            BodyText { text: page.error }
        }
    }

    Empty {
        visible: !page.active
        Layout.fillWidth: true
        glyph: "download"
        title: "Nothing running or downloading"
        body: "Started installs and open game sessions appear here with speed and exit controls."
        actions: [{text: "Open Library", kind: "line"}]
        onActionTriggered: hikari.navigate("library")
    }

    SectionTitle {
        visible: playing.count > 0
        text: "Playing now"
        index: 1
        total: 2
    }
    Panel {
        visible: playing.count > 0
        rows: true
        spacingInside: 0
        Repeater {
            model: playing
            SettingRow {
                id: runRow
                required property string key
                required property string store
                required property string gameId
                required property string gameTitle
                required property string runState
                required property int pid
                required property int index
                objectName: "run-" + key
                Layout.fillWidth: true
                first: index === 0
                activatable: true
                title: runRow.gameTitle
                detail: [store.toUpperCase(), runState === "launching" ? "Starting" : "Running",
                         pid ? "PID " + pid : ""].filter(Boolean).join(" · ")
                onActivated: hikari.navigate("game/" + store + "/" + encodeURIComponent(gameId))
                Action {
                    text: "Stop"
                    kind: "line"
                    glyph: "stop"
                    onClicked: Hikari.call("game.stop", {store: runRow.store, id: runRow.gameId},
                        () => {}, err => page.error = err)
                }
            }
        }
    }

    SectionTitle {
        visible: installs.count > 0
        text: "Installs and updates"
        index: 2
        total: 2
    }
    Repeater {
        model: installs
        Slab {
            id: dl
            required property string key
            required property string store
            required property string gameId
            required property string title
            required property string jobState
            required property real percent
            required property string bytes
            required property string eta
            required property real speed
            readonly property bool finished: ["error", "canceled", "failed", "cancelled"].indexOf(jobState) >= 0
            readonly property string meta: [store.toUpperCase(), jobState,
                percent >= 0 ? percent.toFixed(1) + "%" : "", bytes,
                eta ? "ETA " + eta : "",
                speed >= 0 ? speed.toFixed(1) + " MiB/s" : ""].filter(Boolean).join(" · ")
            objectName: "install-" + key
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            tone: jobState === "failed" || jobState === "error" ? "failed" : finished ? "" : "becoming"
            ColumnLayout {
                width: parent.width
                spacing: LithicTokens.space.s2
                Label {
                    Layout.fillWidth: true
                    text: dl.title
                    typeRole: "row"
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    text: dl.meta
                    typeRole: "detail"
                    inkRole: "fg2"
                    wrapMode: Text.Wrap
                }
                BladeProgress {
                    Layout.fillWidth: true
                    visible: !dl.finished
                    active: visible
                    indeterminate: dl.percent < 0
                    value: Math.max(0, dl.percent) / 100
                }
                RowLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    Item { Layout.fillWidth: true }
                    Action {
                        visible: dl.finished
                        text: "Dismiss"
                        kind: "quiet"
                        onClicked: page.removeRow(installs, page.installKeys, dl.key)
                    }
                    Action {
                        visible: !dl.finished
                        text: "Cancel"
                        danger: true
                        onClicked: Hikari.call("game.install.cancel", {store: dl.store, id: dl.gameId},
                            () => {}, err => page.error = err)
                    }
                }
            }
        }
    }
}
