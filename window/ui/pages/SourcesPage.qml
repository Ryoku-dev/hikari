import QtQuick
import QtQuick.Layouts
import Lithic
import ".."

// Hydra-style external download sources: JSON catalogs the reader adds by URL,
// searched across every source, with downloads that the daemon fetches,
// extracts and adds to the local library. The page never talks to a hoster
// itself; it only calls the sources.* RPCs and follows sources.progress.
PageView {
    id: page

    property var sources: []
    property bool loading: false
    property bool loaded: false
    property bool adding: false
    property string error: ""
    property string query: ""
    property var hits: []
    property bool searching: false
    property bool searched: false
    // Latest progress per game id: {id, title, source, state, phase, percent,
    // bytes_done, bytes_total, message}.
    property var downloads: ({})
    // A source being refreshed or removed, keyed by url.
    property var busy: ({})

    readonly property var downloadKeys: Object.keys(downloads)
    readonly property int totalGames: sources.reduce((sum, s) => sum + (s.game_count || 0), 0)
    readonly property string captureState: hikari.capturing ? Lithic.environment("HIKARI_CAPTURE_STATE") : ""

    function refresh() { load() }

    function load() {
        if (!loaded) loading = true
        Hikari.call("sources.list", {}, result => {
            sources = result.sources || []
            loading = false
            loaded = true
            error = ""
        }, message => {
            loading = false
            error = message
        })
    }

    function addSource() {
        if (adding) return
        const url = urlField.text.trim()
        if (url === "") {
            error = "Enter a catalog URL first."
            return
        }
        adding = true
        Hikari.call("sources.add", {url: url, name: nameField.text.trim()}, result => {
            adding = false
            urlField.text = ""
            nameField.text = ""
            error = ""
            if (result.fetched === false) {
                hikari.notify("Added source, but its catalog failed: " + (result.error || "unknown error"))
            } else {
                hikari.notify("Added " + ((result.source && result.source.name) || url)
                    + ": " + (result.games || 0) + " games")
            }
            load()
        }, message => {
            adding = false
            error = message
            hikari.notify("Could not add source: " + message)
        })
    }

    function refreshSource(url) {
        if (busy[url]) return
        busy = Object.assign({}, busy, {[url]: true})
        Hikari.call("sources.refresh", {url: url}, result => {
            busy = Object.assign({}, busy, {[url]: false})
            const row = (result.refreshed || [])[0]
            if (row && row.ok === false) hikari.notify("Refresh failed: " + (row.error || "unknown error"))
            else hikari.notify("Source refreshed" + (row && typeof row.games === "number" ? ", " + row.games + " games" : ""))
            load()
        }, message => {
            busy = Object.assign({}, busy, {[url]: false})
            error = message
            hikari.notify("Refresh failed: " + message)
        })
    }

    function removeSource(url) {
        if (busy[url]) return
        busy = Object.assign({}, busy, {[url]: true})
        Hikari.call("sources.remove", {url: url}, () => {
            busy = Object.assign({}, busy, {[url]: false})
            hikari.notify("Source removed")
            load()
        }, message => {
            busy = Object.assign({}, busy, {[url]: false})
            error = message
            hikari.notify("Could not remove source: " + message)
        })
    }

    function search() {
        if (searching) return
        const q = queryField.text.trim()
        query = q
        searching = true
        Hikari.call("sources.search", {query: q}, result => {
            hits = result.games || []
            searching = false
            searched = true
            error = ""
        }, message => {
            searching = false
            error = message
        })
    }

    function downloadKey(sourceUrl, id) { return (sourceUrl || "") + "|" + id }

    function startDownload(id, title, option, sourceUrl) {
        const key = downloadKey(sourceUrl, id)
        const current = downloads[key]
        if (current && current.state === "running") return
        const params = {id: id, option: option}
        if (sourceUrl) params.url = sourceUrl
        Hikari.call("sources.download", params, result => {
            const next = Object.assign({}, downloads)
            if (!next[key]) {
                next[key] = {id: id, game_id: id, title: title, source_url: sourceUrl || "",
                             option: option, state: "running", phase: "download", percent: 0}
            }
            downloads = next
            error = ""
        }, message => {
            error = message
            hikari.notify("Download failed to start: " + message)
        })
    }

    function dismiss(key) {
        const next = Object.assign({}, downloads)
        delete next[key]
        downloads = next
    }

    function applyProgress(value) {
        if (!value) return
        const id = value.game_id || value.id
        if (!id) return
        let key = downloadKey(value.source_url || "", id)
        if (!downloads[key]) {
            const found = Object.keys(downloads).find(k => k === id || k.endsWith("|" + id))
            if (found) key = found
        }
        const next = Object.assign({}, downloads)
        next[key] = Object.assign({}, downloads[key] || {}, value, {id: id, game_id: id})
        downloads = next
        if (value.state === "done") {
            Hikari.notice((value.title || id) + " downloaded into your library")
        } else if (value.state === "error") {
            error = (value.title || id) + ": " + (value.message || "download failed")
        } else if (value.state === "canceled") {
            Hikari.notice((value.title || id) + " download canceled")
        }
    }

    function fmtBytes(n) {
        if (!(n > 0)) return "0 B"
        const units = ["B", "KiB", "MiB", "GiB", "TiB"]
        let i = 0
        let v = n
        while (v >= 1024 && i < units.length - 1) { v /= 1024; i++ }
        return (i === 0 ? v.toFixed(0) : v.toFixed(1)) + " " + units[i]
    }

    function progressText(pr) {
        if (!pr) return ""
        const title = pr.title || pr.id || ""
        if (pr.state === "done") return title + " · downloaded"
        if (pr.state === "canceled") return title + " · canceled"
        if (pr.state === "error") return title + " · " + (pr.message || "download failed")
        if (pr.phase === "extract") return title + " · extracting" + (pr.message ? " " + pr.message : "")
        const pct = typeof pr.percent === "number" ? " · " + pr.percent.toFixed(1) + "%" : ""
        const bytes = pr.bytes_total > 0 ? " · " + fmtBytes(pr.bytes_done) + " / " + fmtBytes(pr.bytes_total) : ""
        return title + " · downloading" + pct + bytes + (pr.message ? " · " + pr.message : "")
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name === "sources.progress") page.applyProgress(data)
            else if (name === "sources.changed") page.load()
            else if (name === "daemon.state" && data.state === "live") page.load()
        }
    }

    Component.onCompleted: {
        if (Hikari.daemonState === "live") load()
    }

    PageHeader {
        lead: "External download catalogs, searched and downloaded into your library."
        facts: [
            {label: "Sources", value: page.sources.length},
            {label: "Games", value: page.totalGames}
        ]
    }

    Waiting { objectName: "sourcesLoading"; active: page.loading; text: "Reading sources"; Layout.fillWidth: true }

    Slab {
        visible: !!page.error
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        tone: "failed"
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: "Sources error"; typeRole: "row" }
            BodyText { objectName: "sourcesError"; text: page.error }
            RowLayout {
                spacing: LithicTokens.space.s2
                Action { text: "Dismiss"; kind: "quiet"; onClicked: page.error = "" }
                Action { text: "Retry"; kind: "line"; onClicked: page.load() }
            }
        }
    }

    SectionTitle { text: "Catalogs"; index: 1; total: 3 }

    Slab {
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s3
            Field {
                id: urlField
                objectName: "sourceUrl"
                Layout.fillWidth: true
                label: "Catalog URL"
                placeholderText: "https://example.test/catalog.json"
                onAccepted: page.addSource()
            }
            Field {
                id: nameField
                objectName: "sourceName"
                Layout.fillWidth: true
                label: "Name (optional)"
                placeholderText: "My catalog"
                onAccepted: page.addSource()
            }
            RowLayout {
                Layout.fillWidth: true
                spacing: LithicTokens.space.s3
                BodyText {
                    muted: true
                    text: "A JSON catalog of games, each offering magnet or http(s) download options. Hikari fetches, extracts and adds the game to your library."
                }
                Action {
                    objectName: "sourceAdd"
                    text: "Add source"
                    primary: true
                    busy: page.adding
                    onClicked: page.addSource()
                }
            }
        }
    }

    Panel {
        visible: page.sources.length > 0
        spacingInside: 0
        Repeater {
            model: page.sources
            SettingRow {
                id: sourceRow
                required property var modelData
                required property int index
                readonly property string url: modelData.url
                readonly property bool working: !!page.busy[url]
                readonly property int count: modelData.game_count || 0
                objectName: "source-" + index
                Layout.fillWidth: true
                first: index === 0
                title: modelData.name || url
                detail: url + " · " + count + (count === 1 ? " game" : " games")
                Action {
                    text: "Refresh"
                    kind: "line"
                    glyph: "refresh"
                    busy: sourceRow.working
                    onClicked: page.refreshSource(sourceRow.url)
                }
                Action {
                    text: "Remove"
                    kind: "quiet"
                    enabled: !sourceRow.working
                    onClicked: page.removeSource(sourceRow.url)
                }
            }
        }
    }

    Empty {
        visible: !page.loading && page.sources.length === 0
        Layout.fillWidth: true
        glyph: "cloud_download"
        title: "No download sources yet"
        body: "Add a JSON catalog URL above to search its games and download them here."
    }

    SectionTitle { text: "Search"; index: 2; total: 3 }

    RowLayout {
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        spacing: LithicTokens.space.s2
        Field {
            id: queryField
            objectName: "sourcesQuery"
            Layout.fillWidth: true
            label: "Game title"
            placeholderText: "Search every source"
            onAccepted: page.search()
        }
        Plaque {
            objectName: "sourcesSearch"
            Layout.alignment: Qt.AlignBottom
            glyph: "search"
            text: "Search"
            busy: page.searching
            onClicked: page.search()
        }
    }

    BodyText {
        visible: page.searched && !page.searching && page.hits.length === 0
        muted: true
        text: "No games matched “" + page.query + "”."
    }

    Repeater {
        model: page.hits
        Slab {
            id: hit
            required property var modelData
            required property int index
            readonly property var game: modelData.game || ({})
            readonly property string sourceUrl: modelData.source_url || ""
            readonly property string key: page.downloadKey(sourceUrl, game.id || "")
            readonly property var progress: page.downloads[key] || null
            readonly property bool active: !!progress && progress.state === "running"
            objectName: "hit-" + index
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            tone: progress && progress.state === "error" ? "failed"
                : progress && progress.state === "done" ? "alive" : ""
            ColumnLayout {
                width: parent.width
                spacing: LithicTokens.space.s2
                RowLayout {
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    spacing: LithicTokens.space.s2
                    Label {
                        Layout.fillWidth: true
                        text: hit.game.title || hit.game.id
                        typeRole: "title"
                        wrapMode: Text.Wrap
                    }
                    Claim { text: hit.modelData.source; tone: "idle" }
                }
                BodyText {
                    visible: !!hit.game.description
                    text: hit.game.description || ""
                    muted: true
                }
                Flow {
                    Layout.fillWidth: true
                    visible: (hit.game.download_options || []).length > 0
                    spacing: LithicTokens.space.s2
                    Repeater {
                        model: hit.game.download_options || []
                        Plaque {
                            required property var modelData
                            required property int index
                            readonly property string label: (modelData.title || modelData.name || ("Option " + (index + 1)))
                                + (modelData.size ? " · " + modelData.size : "")
                            objectName: "option-" + hit.index + "-" + index
                            small: true
                            kind: "line"
                            glyph: "download"
                            text: label
                            enabled: !hit.active
                            onClicked: page.startDownload(hit.game.id, hit.game.title, index, hit.sourceUrl)
                        }
                    }
                }
                RowLayout {
                    visible: !!hit.progress
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    Label {
                        Layout.fillWidth: true
                        text: page.progressText(hit.progress)
                        typeRole: "detail"
                        inkRole: "fg2"
                        wrapMode: Text.Wrap
                    }
                    Action {
                        visible: !!hit.progress && !hit.active
                        text: "Dismiss"
                        kind: "quiet"
                        onClicked: page.dismiss(hit.key)
                    }
                }
            }
        }
    }

    SectionTitle {
        visible: page.downloadKeys.length > 0
        text: "Downloads"
        index: 3
        total: 3
    }

    Panel {
        visible: page.downloadKeys.length > 0
        spacingInside: 0
        Repeater {
            model: page.downloadKeys
            SettingRow {
                id: dlRow
                required property string modelData
                required property int index
                readonly property var progress: page.downloads[modelData] || ({})
                readonly property bool active: progress.state === "running"
                objectName: "download-" + modelData
                Layout.fillWidth: true
                first: index === 0
                title: progress.title || modelData
                detail: page.progressText(progress)
                Action {
                    visible: !dlRow.active
                    text: "Dismiss"
                    kind: "quiet"
                    onClicked: page.dismiss(dlRow.modelData)
                }
            }
        }
    }
}
