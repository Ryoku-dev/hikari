import QtQuick
import QtQuick.Layouts
import Lithic
import ".."
import "library"

// Live installs and open sessions, ported from the web Activity page.
// Rows mirror LibraryData, the one shared copy every page reads, so a job
// that ran while this page was closed is here when it opens. Rows live in
// ListModels and are updated in place, so a fast event stream repaints one
// row instead of rebuilding the list.
PageView {
    id: page

    property string error: ""
    property var installKeys: ({})
    property var playingKeys: ({})
    readonly property bool active: installs.count + playing.count > 0

    ListModel { id: installs }
    ListModel { id: playing }

    function refresh() { LibraryData.load() }
    Component.onCompleted: { LibraryData.load(); syncInstalls(); syncRunning() }

    function title(store, id) {
        const g = LibraryData.games.find(x => x.store === store && x.id === id)
        return g ? g.title : id
    }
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
    function syncInstalls() {
        for (let i = installs.count - 1; i >= 0; --i) {
            const row = installs.get(i)
            if (!LibraryData.installs[row.key]) removeRow(installs, installKeys, row.key)
        }
        for (const k in LibraryData.installs) {
            const p = LibraryData.installs[k]
            upsert(installs, installKeys, {
                key: k, store: p.store, gameId: p.id, title: title(p.store, p.id),
                jobState: p.state || "",
                percent: typeof p.percent === "number" ? p.percent : -1,
                bytes: p.bytes || "", eta: p.eta || "",
                speed: typeof p.down_speed === "number" ? p.down_speed : -1
            })
        }
    }
    function syncRunning() {
        for (let i = playing.count - 1; i >= 0; --i) {
            const row = playing.get(i)
            if (!LibraryData.running[row.key]) removeRow(playing, playingKeys, row.key)
        }
        for (const k in LibraryData.running) {
            const ev = LibraryData.running[k]
            upsert(playing, playingKeys, {
                key: k, store: ev.store, gameId: ev.id, gameTitle: title(ev.store, ev.id),
                runState: ev.state || "", pid: ev.pid || 0
            })
        }
    }

    Connections {
        target: LibraryData
        function onInstallsChanged() { page.syncInstalls() }
        function onRunningChanged() { page.syncRunning() }
        function onGamesChanged() { page.retitle() }
    }

    PageHeader {
        lead: Lithic.tr("Live installs and open sessions.")
        stateLine: (installs.count === 1 ? Lithic.tr("1 transfer") : Lithic.tr("%1 transfers").arg(installs.count)) + " · " + Lithic.tr("%1 running").arg(playing.count)
    }

    Slab {
        visible: !!page.error
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        tone: "failed"
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: Lithic.tr("Action failed"); typeRole: "row" }
            BodyText { text: page.error }
        }
    }

    Empty {
        visible: !page.active
        Layout.fillWidth: true
        glyph: "download"
        title: Lithic.tr("Nothing running or downloading")
        body: Lithic.tr("Started installs and open game sessions appear here with speed and exit controls.")
        actions: [{text: Lithic.tr("Open Library"), kind: "line"}]
        onActionTriggered: hikari.navigate("library")
    }

    SectionTitle {
        visible: playing.count > 0
        text: Lithic.tr("Playing now")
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
                detail: [Hikari.storeName(store).toUpperCase(), runState === "launching" ? Lithic.tr("Starting") : Lithic.tr("Running"),
                         pid ? Lithic.tr("PID %1").arg(pid) : ""].filter(Boolean).join(" · ")
                onActivated: hikari.navigate("game/" + store + "/" + encodeURIComponent(gameId))
                Action {
                    text: Lithic.tr("Stop")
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
        text: Lithic.tr("Installs and updates")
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
            readonly property string meta: [Hikari.storeName(store).toUpperCase(), Hikari.say(jobState),
                percent >= 0 ? percent.toFixed(1) + "%" : "", bytes,
                eta ? Lithic.tr("ETA %1").arg(eta) : "",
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
                        text: Lithic.tr("Dismiss")
                        kind: "quiet"
                        onClicked: LibraryData.clearInstall(dl.key)
                    }
                    Action {
                        visible: !dl.finished
                        text: Lithic.tr("Cancel")
                        danger: true
                        onClicked: Hikari.call("game.install.cancel", {store: dl.store, id: dl.gameId},
                            () => {}, err => page.error = err)
                    }
                }
            }
        }
    }
}
