import QtQuick
import QtQuick.Layouts
import Lithic
import ".."
import "library"

// Live installs and open sessions: Telemetry Instrument Bay & Transfer Ledger.
// A 4-cell ruled telemetry strip anchors the top, above an asymmetric 64/36
// workspace separating the active transfer/session deck from the engine
// readiness and navigation rail.
PageView {
    id: page

    property string error: ""
    property var installKeys: ({})
    property var playingKeys: ({})
    readonly property bool active: installs.count + playing.count > 0
    readonly property bool split: width >= 760
    readonly property int installedGames: LibraryData.games.filter(g => g.installed).length
    readonly property var engineStats: {
        const entries = Object.values(Hikari.status?.engines || {})
        return {ready: entries.filter(e => e.available).length, total: entries.length}
    }

    ListModel { id: installs }
    ListModel { id: playing }

    function refresh() { LibraryData.load(); Hikari.refreshStatus() }
    Component.onCompleted: { LibraryData.load(); Hikari.refreshStatus(); syncInstalls(); syncRunning() }

    function title(store, id, fallback) {
        const entry = LibraryData.installs[LibraryData.key(store, id)]
        const g = LibraryData.games.find(x => x.store === store && (
            x.id === id
            || (store === "sources" && entry && (x.id === entry.raw_id || (entry.catalog_id && x.id === entry.catalog_id)))
        ))
        return g ? g.title : (fallback || id)
    }
    function retitle() {
        for (let i = 0; i < installs.count; ++i) {
            const row = installs.get(i)
            const p = LibraryData.installs[row.key]
            installs.setProperty(i, "title", title(row.store, row.gameId, p && p.title))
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
                key: k, store: p.store, gameId: p.id, title: title(p.store, p.id, p.title),
                jobState: p.state || "",
                phase: p.phase || "",
                percent: typeof p.percent === "number" ? p.percent : -1,
                bytes: p.bytes || "", eta: p.eta || "",
                speed: typeof p.down_speed === "number" ? p.down_speed : -1,
                message: p.message || "",
                warning: p.warning || "",
                browserUrl: p.browser_url || ""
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

        Action {
            text: Lithic.tr("Refresh")
            kind: "quiet"
            glyph: "refresh"
            onClicked: page.refresh()
        }
    }

    // 4-Cell Ruled Telemetry Strip
    Slab {
        Layout.fillWidth: true
        inset: LithicTokens.space.s3
        GridLayout {
            width: parent.width
            columns: page.split ? 4 : 2
            columnSpacing: LithicTokens.space.s4
            rowSpacing: LithicTokens.space.s3

            SpecCell {
                Layout.fillWidth: true
                label: Lithic.tr("Transfers")
                value: String(installs.count)
                tone: installs.count > 0 ? "becoming" : ""
                large: true
            }
            SpecCell {
                Layout.fillWidth: true
                label: Lithic.tr("Running")
                value: String(playing.count)
                tone: playing.count > 0 ? "alive" : ""
                large: true
            }
            SpecCell {
                Layout.fillWidth: true
                label: Lithic.tr("Library")
                value: LibraryData.games.length > 0
                    ? page.installedGames + " / " + LibraryData.games.length
                    : "-"
                large: true
            }
            SpecCell {
                Layout.fillWidth: true
                label: Lithic.tr("Daemon")
                value: Hikari.daemonState === "live" ? Lithic.tr("Live") : Lithic.tr("Offline")
                tone: Hikari.daemonState === "live" ? "alive" : "attention"
                large: true
            }
        }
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

    // Asymmetric 64/36 Telemetry Workspace
    GridLayout {
        Layout.fillWidth: true
        columns: page.split ? 2 : 1
        columnSpacing: LithicTokens.space.s4
        rowSpacing: LithicTokens.space.s4

        // Left 64%: Active queue, live sessions, or framed blueprint idle bay
        ColumnLayout {
            Layout.fillWidth: true
            Layout.preferredWidth: 64
            Layout.alignment: Qt.AlignTop
            spacing: Lithic.style.size.slabTitleGap

            SpecimenCard {
                visible: !page.active
                accentEdge: "top"
                accentTone: "idle"
                inset: LithicTokens.space.s5
                ColumnLayout {
                    width: parent.width
                    spacing: LithicTokens.space.s3
                    Empty {
                        Layout.fillWidth: true
                        glyph: "download"
                        title: Lithic.tr("Nothing running or downloading")
                        body: Lithic.tr("Started installs and open game sessions appear here with speed and exit controls.")
                        actions: [{text: Lithic.tr("Open Library"), kind: "line"}]
                        onActionTriggered: hikari.navigate("library")
                    }
                }
            }

            RowLayout {
                visible: playing.count > 0
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2
                Rectangle {
                    Layout.preferredWidth: 7
                    Layout.preferredHeight: 7
                    radius: 3.5
                    color: Lithic.jade
                    SequentialAnimation on opacity {
                        running: playing.count > 0 && !Lithic.reduceMotion && !hikari.capturing
                        loops: Animation.Infinite
                        NumberAnimation { to: 0.35; duration: 900; easing.type: Easing.InOutSine }
                        NumberAnimation { to: 1.0; duration: 900; easing.type: Easing.InOutSine }
                    }
                }
                SectionTitle {
                    text: Lithic.tr("Playing now")
                    index: 1
                    total: 2
                    Layout.fillWidth: true
                }
            }
            SpecimenCard {
                visible: playing.count > 0
                accentTone: "alive"
                accentEdge: "left"
                inset: LithicTokens.space.s2
                ColumnLayout {
                    width: parent.width
                    spacing: 0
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
                            detail: [LibraryData.storeLabel(store), runState === "launching" ? Lithic.tr("Starting") : Lithic.tr("Running"),
                                     pid ? Lithic.tr("PID %1").arg(pid) : ""].filter(Boolean).join(" · ")
                            onActivated: hikari.navigate("game/" + store + "/" + encodeURIComponent(gameId))
                            Action {
                                text: Lithic.tr("Stop")
                                kind: "tonal"
                                glyph: "stop"
                                onClicked: Hikari.call("game.stop", {store: runRow.store, id: runRow.gameId},
                                    () => {}, err => page.error = err)
                            }
                        }
                    }
                }
            }

            RowLayout {
                visible: installs.count > 0
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2
                Rectangle {
                    Layout.preferredWidth: 7
                    Layout.preferredHeight: 7
                    radius: 3.5
                    color: Lithic.lapis
                    SequentialAnimation on opacity {
                        running: installs.count > 0 && !Lithic.reduceMotion && !hikari.capturing
                        loops: Animation.Infinite
                        NumberAnimation { to: 0.35; duration: 750; easing.type: Easing.InOutSine }
                        NumberAnimation { to: 1.0; duration: 750; easing.type: Easing.InOutSine }
                    }
                }
                SectionTitle {
                    text: Lithic.tr("Installs and updates")
                    index: 2
                    total: 2
                    Layout.fillWidth: true
                }
            }
            Repeater {
                model: installs
                SpecimenCard {
                    id: dl
                    required property string key
                    required property string store
                    required property string gameId
                    required property string title
                    required property string jobState
                    required property string phase
                    required property real percent
                    required property string bytes
                    required property string eta
                    required property real speed
                    required property string message
                    required property string warning
                    required property string browserUrl
                    readonly property bool finished: ["error", "canceled", "failed", "cancelled", "done", "warning"].indexOf(jobState) >= 0
                    readonly property bool isExtract: phase === "extract"
                    readonly property string meta: [LibraryData.storeLabel(store),
                        isExtract ? Lithic.tr("Extracting") : Hikari.say(jobState),
                        percent >= 0 ? percent.toFixed(1) + "%" : "", bytes,
                        eta ? Lithic.tr("ETA %1").arg(eta) : "",
                        speed >= 0 && !isExtract ? speed.toFixed(1) + " MiB/s" : ""].filter(Boolean).join(" · ")
                    readonly property string noteText: warning ? Hikari.say(warning)
                        : ((jobState === "failed" || jobState === "error") && message ? Hikari.say(message) : "")
                    objectName: "install-" + key
                    tone: jobState === "failed" || jobState === "error" ? "failed"
                        : jobState === "warning" ? "attention"
                        : finished ? "" : "becoming"
                    accentEdge: "left"
                    showNotch: true
                    inset: LithicTokens.space.s3
                    ColumnLayout {
                        width: parent.width
                        spacing: LithicTokens.space.s2
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: LithicTokens.space.s3
                            ColumnLayout {
                                Layout.fillWidth: true
                                Layout.minimumWidth: 0
                                spacing: 2
                                Label {
                                    Layout.fillWidth: true
                                    text: dl.title
                                    typeRole: "title"
                                    wrapMode: Text.Wrap
                                }
                                Label {
                                    Layout.fillWidth: true
                                    text: dl.meta
                                    typeRole: "monoSm"
                                    inkRole: "fg2"
                                    wrapMode: Text.Wrap
                                }
                                Label {
                                    objectName: "installNote-" + dl.key
                                    visible: dl.noteText !== ""
                                    Layout.fillWidth: true
                                    text: dl.noteText
                                    typeRole: "detail"
                                    inkRole: dl.jobState === "warning" ? "fg" : "fg2"
                                    wrapMode: Text.Wrap
                                }
                            }
                            Label {
                                visible: dl.percent >= 0 && !dl.finished
                                text: dl.percent.toFixed(1) + "%"
                                typeRole: "section"
                                ink: Lithic.lapis
                                numeric: true
                            }
                        }
                        BladeProgress {
                            Layout.fillWidth: true
                            visible: !dl.finished
                            active: visible
                            indeterminate: dl.percent < 0 || (dl.isExtract && dl.percent <= 0)
                            value: Math.max(0, dl.percent) / 100
                        }
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: LithicTokens.space.s2
                            Item { Layout.fillWidth: true }
                            Action {
                                objectName: "installOpenBrowser-" + dl.key
                                visible: dl.browserUrl !== ""
                                text: Lithic.tr("Open in browser")
                                kind: "line"
                                glyph: "open_in_new"
                                onClicked: Hikari.openUrl(dl.browserUrl)
                            }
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

        // Right 36%: Instrument Rail (engine readiness + quick destinations)
        ColumnLayout {
            Layout.fillWidth: true
            Layout.preferredWidth: 36
            Layout.alignment: Qt.AlignTop
            spacing: LithicTokens.space.s3

            Slab {
                Layout.fillWidth: true
                inset: LithicTokens.space.s3
                ColumnLayout {
                    width: parent.width
                    spacing: LithicTokens.space.s3
                    RowLayout {
                        Layout.fillWidth: true
                        Label { text: Lithic.tr("Engines"); typeRole: "title"; Layout.fillWidth: true }
                        Claim {
                            visible: page.engineStats.total > 0
                            tone: page.engineStats.ready === page.engineStats.total ? "alive" : "attention"
                            text: Lithic.tr("%1 / %2 ready").arg(page.engineStats.ready).arg(page.engineStats.total)
                        }
                    }
                    BladeMeter {
                        Layout.fillWidth: true
                        visible: page.engineStats.total > 0
                        value: page.engineStats.total > 0 ? page.engineStats.ready / page.engineStats.total : 0
                        bladeInk: page.engineStats.ready === page.engineStats.total ? Lithic.jade : Lithic.amber
                    }
                    BodyText {
                        muted: true
                        text: Lithic.tr("Download engines, Proton runners and diagnostics live in Settings.")
                    }
                    Flow {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        Action { text: Lithic.tr("Store"); kind: "tonal"; glyph: "storefront"; onClicked: hikari.navigate("store") }
                        Action { text: Lithic.tr("Sources"); kind: "tonal"; glyph: "cloud_download"; onClicked: hikari.navigate("sources") }
                        Action { text: Lithic.tr("Settings"); kind: "tonal"; glyph: "settings"; onClicked: hikari.navigate("settings") }
                    }
                }
            }
        }
    }
}
