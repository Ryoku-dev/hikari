import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."
import "../game/Format.js" as Format

// Hydra-style download options for a Store game that comes from external
// catalogs. Every source offering the game contributes its releases here, so
// the reader picks a repack by size, source and upload date instead of
// switching between catalogs.
ColumnLayout {
    id: panel
    objectName: "sourceOptionsPanel"

    Layout.fillWidth: true
    Layout.minimumWidth: 0

    property var game: null
    property var options: []
    property string query: ""
    property var pickedSources: []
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
            if (!q) return true
            const hay = ((o.title || o.name || "") + " " + (o.source || "")).toLowerCase()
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

    function startDownload(o) {
        const key = keyFor(o)
        const current = downloads[key]
        if (current && current.state === "running") return
        const params = {id: o.source_game_id, option: o.option ?? 0}
        if (o.source_url) params.url = o.source_url
        Hikari.call("sources.download", params, () => {
            const next = Object.assign({}, downloads)
            if (!next[key]) {
                next[key] = {
                    id: o.source_game_id, game_id: o.source_game_id,
                    title: (panel.game && panel.game.title) || o.title || o.name || "",
                    option_title: o.title || o.name || "",
                    source: o.source || "", source_url: o.source_url || "",
                    option: o.option ?? 0,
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
            error = (value.title || id) + ": " + (Hikari.say(value.message) || Lithic.tr("download failed"))
            hikari.notify(error)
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
        return Lithic.tr("Downloading") + pct + bytes + (pr.message ? " · " + Hikari.say(pr.message) : "")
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
                placeholderText: Lithic.tr("Repack title or source")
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
            visible: panel.sources.length > 0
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
                            }
                        }
                        Plaque {
                            objectName: "sourceOptionDownload-" + optionRow.modelData._index
                            kind: "gold"
                            glyph: "download"
                            text: Lithic.tr("Download")
                            enabled: !optionRow.active
                            onClicked: panel.startDownload(optionRow.modelData)
                        }
                    }
                    ColumnLayout {
                        visible: !!optionRow.progress
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s1
                        BladeProgress {
                            Layout.fillWidth: true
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
