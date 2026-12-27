import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."
import "../game/Format.js" as Format

// Hydra-style download options for a Store game that comes from external
// catalogs, upgraded with per-mirror selection and honest hoster labeling.
// Every source offering the game contributes its releases here, and each
// release exposes selectable mirrors (Magnet, API-resolved Gofile/PixelDrain,
// direct HTTP, or browser-only hosters with one-click Open in browser).
ColumnLayout {
    id: panel
    objectName: "sourceOptionsPanel"

    Layout.fillWidth: true
    Layout.minimumWidth: 0

    property var game: null
    property var options: []
    property string query: ""
    property var pickedSources: []
    property string pickedMode: "all" // all, auto, torrent, direct, browser
    // Selected mirror index per option key.
    property var pickedMirrors: ({})
    // Latest progress per option, keyed by source_url|game_id|option.
    property var downloads: ({})
    property string error: ""

    readonly property var sources: {
        const out = []
        for (const o of (options || [])) {
            const name = o.source || ""
            if (name && !out.includes(name)) out.push(name)
        }
        return out
    }

    function fallbackMirror(raw) {
        const s = String(raw || "").trim()
        const lower = s.toLowerCase()
        if (lower.startsWith("magnet:")) {
            return { uri: s, host: "magnet", label: "Magnet", mode: "torrent", auto: true, group: 0 }
        }
        let host = ""
        const m = s.match(/^https?:\/\/(?:www\.)?([^\/:?#]+)/i)
        if (m) host = m[1].toLowerCase()
        const known = [
            ["pixeldrain.", "pixeldrain", "PixelDrain", "api", true],
            ["gofile.io", "gofile", "Gofile", "api", true],
            ["fileditchfiles.st", "fileditch", "FileDitch", "direct", true],
            ["fileditch.com", "fileditch", "FileDitch", "direct", true],
            ["megadb.net", "megadb", "MegaDB", "browser", false],
            ["bzzhr.to", "buzzheavier", "BuzzHeavier", "browser", false],
            ["buzzheavier.com", "buzzheavier", "BuzzHeavier", "browser", false],
            ["1fichier.com", "1fichier", "1fichier", "browser", false],
            ["datanodes.to", "datanodes", "DataNodes", "browser", false],
            ["vikingfile.com", "vikingfile", "VikingFile", "browser", false],
            ["mediafire.com", "mediafire", "MediaFire", "browser", false],
            ["fuckingfast.co", "fuckingfast", "FuckingFast", "browser", false],
            ["rootz.so", "rootz", "Rootz", "browser", false]
        ]
        for (const rule of known) {
            if (host === rule[0] || host.endsWith("." + rule[0]) || (rule[0].endsWith(".") && host.startsWith(rule[0]))) {
                return { uri: s, host: rule[1], label: rule[2], mode: rule[3], auto: rule[4], group: 0 }
            }
        }
        return { uri: s, host: "direct", label: host || Lithic.tr("Link"), mode: "direct", auto: !!host, group: 0 }
    }

    function toList(x) {
        if (!x || typeof x === "string" || typeof x.length !== "number") return []
        const out = []
        for (let i = 0; i < x.length; i++) out.push(x[i])
        return out
    }

    function mirrorsFor(o) {
        if (!o) return []
        const pre = toList(o.mirrors)
        if (pre.length > 0) return pre
        const out = []
        const seen = {}
        const groups = toList(o.uri_groups)
        for (let gi = 0; gi < groups.length; gi++) {
            const grp = toList(groups[gi])
            for (let j = 0; j < grp.length; j++) {
                const s = String(grp[j] || "").trim()
                if (!s || seen[s]) continue
                seen[s] = true
                const mr = fallbackMirror(s)
                mr.group = gi + 1
                out.push(mr)
            }
        }
        const uris = toList(o.uris)
        for (let i = 0; i < uris.length; i++) {
            const s = String(uris[i] || "").trim()
            if (!s || seen[s]) continue
            seen[s] = true
            out.push(fallbackMirror(s))
        }
        return out
    }

    function bestMirrorIndex(mirrors) {
        if (!mirrors || mirrors.length === 0) return 0
        for (let i = 0; i < mirrors.length; i++) {
            if (mirrors[i].auto !== false) return i
        }
        return 0
    }

    function selectedMirrorIndex(o) {
        const mirrors = mirrorsFor(o)
        if (mirrors.length === 0) return -1
        const key = keyFor(o)
        const picked = pickedMirrors[key]
        if (typeof picked === "number" && picked >= 0 && picked < mirrors.length) return picked
        return bestMirrorIndex(mirrors)
    }

    function selectedMirror(o) {
        const mirrors = mirrorsFor(o)
        const idx = selectedMirrorIndex(o)
        return idx >= 0 ? mirrors[idx] : null
    }

    function pickMirror(o, idx) {
        const next = Object.assign({}, pickedMirrors)
        next[keyFor(o)] = idx
        pickedMirrors = next
    }

    function optionMatchesMode(o, mode) {
        if (!mode || mode === "all") return true
        const mirrors = mirrorsFor(o)
        if (mode === "auto") return mirrors.some(m => m.auto !== false)
        if (mode === "torrent") return mirrors.some(m => m.mode === "torrent")
        if (mode === "direct") return mirrors.some(m => m.mode === "direct" || m.mode === "api")
        if (mode === "browser") return mirrors.length > 0 && mirrors.every(m => m.auto === false)
        return true
    }

    function modeTag(mode, auto) {
        if (mode === "torrent") return Lithic.tr("Torrent")
        if (mode === "api") return Lithic.tr("API")
        if (mode === "browser" || auto === false) return Lithic.tr("Browser")
        return Lithic.tr("Direct")
    }

    readonly property var availableModes: {
        const opts = options || []
        if (opts.length === 0) return []
        const out = [{ value: "all", label: Lithic.tr("All") }]
        if (opts.some(o => optionMatchesMode(o, "torrent"))) out.push({ value: "torrent", label: Lithic.tr("Torrent") })
        if (opts.some(o => optionMatchesMode(o, "direct"))) out.push({ value: "direct", label: Lithic.tr("Direct") })
        if (opts.some(o => optionMatchesMode(o, "browser"))) out.push({ value: "browser", label: Lithic.tr("Browser only") })
        return out.length > 2 ? out : []
    }

    readonly property var visibleOptions: {
        const q = query.trim().toLowerCase()
        const list = (options || []).map((o, i) => Object.assign({_index: i}, o))
        list.sort((a, b) => {
            const ta = Date.parse(a.upload_date || "")
            const tb = Date.parse(b.upload_date || "")
            const cmp = (isNaN(tb) ? 0 : tb) - (isNaN(ta) ? 0 : ta)
            return cmp !== 0 ? cmp : a._index - b._index
        })
        return list.filter(o => {
            if (pickedSources.length > 0 && !pickedSources.includes(o.source || "")) return false
            if (!optionMatchesMode(o, pickedMode)) return false
            if (!q) return true
            const hosts = mirrorsFor(o).map(m => (m.label || "") + " " + (m.mode || "")).join(" ")
            const hay = ((o.title || o.name || "") + " " + (o.source || "") + " " + hosts).toLowerCase()
            return hay.includes(q)
        })
    }

    function keyFor(o) {
        return (o.source_url || "") + "|" + (o.source_game_id || "") + "|" + (o.option ?? 0)
    }

    function toggleSource(name) {
        pickedSources = pickedSources.includes(name)
            ? pickedSources.filter(x => x !== name)
            : pickedSources.concat([name])
    }

    function startDownload(o, mirrorOverride, mirrorIndexOverride) {
        const key = keyFor(o)
        const current = downloads[key]
        if (current && current.state === "running") return
        const params = {id: o.source_game_id, option: o.option ?? 0}
        if (o.source_url) params.url = o.source_url
        const selIdx = typeof mirrorIndexOverride === "number" ? mirrorIndexOverride : selectedMirrorIndex(o)
        const sel = mirrorOverride || (selIdx >= 0 ? mirrorsFor(o)[selIdx] : null)
        if (sel && sel.uri) params.uri = sel.uri
        else if (selIdx >= 0) params.mirror = selIdx
        Hikari.call("sources.download", params, () => {
            const next = Object.assign({}, downloads)
            if (!next[key]) {
                next[key] = {
                    id: o.source_game_id, game_id: o.source_game_id,
                    title: (panel.game && panel.game.title) || o.title || o.name || "",
                    option_title: o.title || o.name || "",
                    source: o.source || "", source_url: o.source_url || "",
                    option: o.option ?? 0,
                    host: sel ? sel.label : "",
                    mirror_uri: sel ? sel.uri : "",
                    state: "running", phase: "download", percent: 0
                }
            }
            downloads = next
            error = ""
        }, message => {
            error = message
            hikari.notify(Lithic.tr("Download failed to start: %1").arg(message))
        })
    }

    function openMirror(uri) {
        if (!uri) return
        Hikari.openUrl(uri)
    }

    function applyProgress(value) {
        if (!value) return
        const id = value.game_id || value.id
        if (!id) return
        let key = (value.source_url || "") + "|" + id + "|" + (value.option ?? 0)
        const known = (options || []).some(o => keyFor(o) === key)
        if (!downloads[key]) {
            const found = Object.keys(downloads).find(k => k === key
                || k.endsWith("|" + id + "|" + (value.option ?? 0)))
            if (found) key = found
            else if (!known) return
        }
        const next = Object.assign({}, downloads)
        next[key] = Object.assign({}, downloads[key] || {}, value, {id: id, game_id: id})
        downloads = next
        if (value.state === "done") {
            Hikari.notice(Lithic.tr("%1 downloaded into your library").arg(value.title || id))
        } else if (value.state === "error") {
            // The option row renders the full error inline with Dismiss and
            // Open in browser; only fire a single toast instead of duplicating
            // a second error slab underneath.
            const msg = (value.title || id) + ": " + (Hikari.say(value.message) || Lithic.tr("download failed"))
            hikari.notify(msg)
        } else if (value.state === "canceled") {
            Hikari.notice(Lithic.tr("%1 download canceled").arg(value.title || id))
        }
    }

    function dismiss(key) {
        const next = Object.assign({}, downloads)
        delete next[key]
        downloads = next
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
        if (pr.state === "done") return Lithic.tr("Downloaded · extracting and adding to your library")
        if (pr.state === "canceled") return Lithic.tr("Canceled")
        if (pr.state === "error") return Hikari.say(pr.message) || Lithic.tr("Download failed")
        if (pr.phase === "extract") return Lithic.tr("Extracting") + (pr.message ? " " + Hikari.say(pr.message) : "")
        const pct = typeof pr.percent === "number" ? " · " + pr.percent.toFixed(1) + "%" : ""
        const bytes = pr.bytes_total > 0 ? " · " + fmtBytes(pr.bytes_done) + " / " + fmtBytes(pr.bytes_total) : ""
        return Lithic.tr("Downloading") + (pr.host ? " (" + pr.host + ")" : "") + pct + bytes + (pr.message ? " · " + Hikari.say(pr.message) : "")
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name === "sources.progress") panel.applyProgress(data)
        }
    }

    Panel {
        title: Lithic.tr("Download options")
        spacingInside: LithicTokens.space.s3

        RowLayout {
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            spacing: LithicTokens.space.s2
            Field {
                id: searchField
                objectName: "sourceOptionsSearch"
                Layout.fillWidth: true
                label: Lithic.tr("Filter releases")
                placeholderText: Lithic.tr("Repack title, source, or mirror")
                onTextChanged: panel.query = text
            }
            Label {
                Layout.alignment: Qt.AlignBottom
                text: Lithic.tr("%1 of %2").arg(panel.visibleOptions.length).arg((panel.options || []).length)
                typeRole: "detail"
                inkRole: "fg2"
                bottomPadding: LithicTokens.space.s2
            }
        }

        Flow {
            Layout.fillWidth: true
            visible: panel.sources.length > 0 || panel.availableModes.length > 0
            spacing: LithicTokens.space.s2
            Repeater {
                model: panel.sources
                Plaque {
                    required property string modelData
                    required property int index
                    objectName: "sourceFilter-" + index
                    small: true
                    kind: panel.pickedSources.includes(modelData) ? "on" : "line"
                    text: modelData
                    onClicked: panel.toggleSource(modelData)
                }
            }
            Repeater {
                model: panel.availableModes
                Plaque {
                    required property var modelData
                    objectName: "sourceModeFilter-" + modelData.value
                    small: true
                    kind: panel.pickedMode === modelData.value ? "on" : "quiet"
                    text: modelData.label
                    onClicked: panel.pickedMode = modelData.value
                }
            }
        }

        BodyText {
            visible: panel.visibleOptions.length === 0
            muted: true
            text: (panel.options || []).length === 0
                ? Lithic.tr("No download options are offered by your sources for this title.")
                : Lithic.tr("No releases match the current filter.")
        }

        Repeater {
            model: panel.visibleOptions
            Slab {
                id: optionRow
                required property var modelData
                required property int index
                readonly property string optionKey: panel.keyFor(modelData)
                readonly property var progress: panel.downloads[optionKey] || null
                readonly property bool active: !!progress && progress.state === "running"
                readonly property string title: modelData.title || modelData.name || ""
                readonly property var mirrors: panel.mirrorsFor(modelData)
                readonly property int selIdx: panel.selectedMirrorIndex(modelData)
                readonly property var selMirror: selIdx >= 0 ? mirrors[selIdx] : null
                readonly property bool selBrowserOnly: !!selMirror && selMirror.auto === false
                objectName: "sourceOption-" + modelData._index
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
                        spacing: LithicTokens.space.s3
                        ColumnLayout {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            spacing: LithicTokens.space.s1
                            Label {
                                Layout.fillWidth: true
                                text: optionRow.title
                                typeRole: "row"
                                wrapMode: Text.Wrap
                            }
                            Flow {
                                Layout.fillWidth: true
                                spacing: LithicTokens.space.s2
                                Claim {
                                    visible: !!(optionRow.modelData.source)
                                    tone: "idle"
                                    text: optionRow.modelData.source || ""
                                }
                                Claim {
                                    visible: !!(optionRow.modelData.size)
                                    tone: "idle"
                                    text: optionRow.modelData.size || ""
                                }
                                Claim {
                                    visible: !!Format.day(optionRow.modelData.upload_date)
                                    tone: "idle"
                                    text: Format.day(optionRow.modelData.upload_date)
                                }
                                Claim {
                                    visible: optionRow.mirrors.length > 1
                                    tone: "idle"
                                    text: Lithic.tr("%1 mirrors").arg(optionRow.mirrors.length)
                                }
                            }
                        }
                        RowLayout {
                            Layout.alignment: Qt.AlignTop
                            spacing: LithicTokens.space.s2
                            Action {
                                visible: optionRow.selBrowserOnly && !optionRow.active
                                objectName: "sourceOptionDownload-" + optionRow.modelData._index
                                kind: "quiet"
                                text: Lithic.tr("Try direct")
                                onClicked: panel.startDownload(optionRow.modelData, optionRow.selMirror, optionRow.selIdx)
                            }
                            Plaque {
                                visible: optionRow.selBrowserOnly
                                objectName: "sourceOptionOpen-" + optionRow.modelData._index
                                kind: "tonal"
                                glyph: "open_in_new"
                                text: Lithic.tr("Open in browser")
                                onClicked: panel.openMirror(optionRow.selMirror ? optionRow.selMirror.uri : "")
                            }
                            Plaque {
                                visible: !optionRow.selBrowserOnly
                                objectName: "sourceOptionDownload-" + optionRow.modelData._index
                                kind: "gold"
                                glyph: "download"
                                text: Lithic.tr("Download")
                                enabled: !optionRow.active && optionRow.mirrors.length > 0
                                onClicked: panel.startDownload(optionRow.modelData, optionRow.selMirror, optionRow.selIdx)
                            }
                        }
                    }

                    // Selectable mirror strip (Hydra-style mirror picker per source)
                    Flow {
                        visible: optionRow.mirrors.length > 0
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        Repeater {
                            model: optionRow.mirrors
                            Plaque {
                                required property var modelData
                                required property int index
                                readonly property bool selected: index === optionRow.selIdx
                                readonly property string grpSuffix: modelData.group > 0
                                    ? " · " + Lithic.tr("G%1").arg(modelData.group) : ""
                                objectName: "sourceOptionMirror-" + optionRow.modelData._index + "-" + index
                                small: true
                                kind: selected ? "on" : "line"
                                text: (modelData.label || Lithic.tr("Mirror %1").arg(index + 1))
                                    + " · " + panel.modeTag(modelData.mode, modelData.auto)
                                    + grpSuffix
                                onClicked: panel.pickMirror(optionRow.modelData, index)
                            }
                        }
                    }

                    ColumnLayout {
                        visible: !!optionRow.progress
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s1
                        BladeProgress {
                            Layout.fillWidth: true
                            visible: !!optionRow.progress && optionRow.progress.state !== "error" && optionRow.progress.state !== "canceled"
                            value: optionRow.progress && typeof optionRow.progress.percent === "number"
                                ? optionRow.progress.percent / 100 : 0
                            indeterminate: optionRow.progress && optionRow.progress.phase === "extract"
                            active: true
                        }
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: LithicTokens.space.s2
                            Label {
                                objectName: "sourceOptionProgress-" + optionRow.modelData._index
                                Layout.fillWidth: true
                                text: panel.progressText(optionRow.progress)
                                typeRole: "detail"
                                inkRole: "fg2"
                                wrapMode: Text.Wrap
                            }
                            Action {
                                visible: !!optionRow.progress && optionRow.progress.state === "error" && !!optionRow.progress.browser_url
                                objectName: "sourceOptionErrorOpen-" + optionRow.modelData._index
                                text: Lithic.tr("Open in browser")
                                kind: "line"
                                glyph: "open_in_new"
                                onClicked: panel.openMirror(optionRow.progress.browser_url)
                            }
                            Action {
                                visible: !!optionRow.progress && !optionRow.active
                                text: Lithic.tr("Dismiss")
                                kind: "quiet"
                                onClicked: panel.dismiss(optionRow.optionKey)
                            }
                        }
                    }
                }
            }
        }
    }

    Slab {
        visible: !!panel.error
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        tone: "failed"
        RowLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            BodyText {
                objectName: "sourceOptionsError"
                Layout.fillWidth: true
                text: panel.error
            }
            Action {
                objectName: "sourceOptionsErrorDismiss"
                text: Lithic.tr("Dismiss")
                kind: "quiet"
                onClicked: panel.error = ""
            }
        }
    }
}
