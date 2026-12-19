import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."
import "Format.js" as Format

// The web WinePanel: installed compatibility builds, Proton releases to
// download, and the wine.progress job line. Removal asks first.
Panel {
    id: wine

    property var versions: []
    property var releases: []
    property string status: ""
    property var percent: null
    property bool bad: false
    property bool busy: false

    signal enginesChanged()

    title: "Installed builds"

    function load() {
        Hikari.call("wine.versions", {}, result => {
            versions = result.versions ?? []
        }, () => { versions = [] })
    }
    Component.onCompleted: load()

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name !== "wine.progress") return
            wine.bad = !!data.error
            if (data.done) {
                wine.busy = false
                wine.percent = null
                const text = data.error ? data.error : ("Installed " + (data.name ?? data.tag ?? "")).trim()
                wine.status = text
                hikari.notify(text)
                wine.load()
                wine.enginesChanged()
                return
            }
            if (data.error) {
                wine.busy = false
                wine.percent = null
                wine.status = data.error
                return
            }
            wine.percent = typeof data.percent === "number" ? data.percent : null
            wine.status = [data.phase, typeof data.percent === "number" ? Math.round(data.percent) + "%" : "", data.tag]
                .filter(Boolean).join(" · ")
        }
    }

    function loadReleases() {
        bad = false
        status = "Loading releases..."
        Hikari.call("wine.releases", {}, result => {
            releases = (result.releases ?? []).slice(0, 8)
            status = ""
        }, error => {
            bad = true
            status = error
        })
    }

    function download(release) {
        if (busy) return
        busy = true
        bad = false
        status = "Starting download"
        Hikari.call("wine.download", {tag: release.tag}, () => {}, error => {
            busy = false
            bad = true
            status = error
        })
    }

    function remove(version) {
        if (busy) return
        hikari.confirm("Remove Wine build?",
            "Remove " + version.name + " from Hikari? Games configured to use it will fall back to system Wine.",
            () => {
                busy = true
                bad = false
                Hikari.call("wine.remove", {name: version.name}, () => {
                    busy = false
                    hikari.notify("Removed " + version.name)
                    status = ""
                    wine.load()
                    wine.enginesChanged()
                }, error => {
                    busy = false
                    bad = true
                    status = error
                })
            })
    }

    BodyText {
        text: "Compatibility layers Hikari can launch Windows titles with."
        muted: true
    }

    BodyText {
        visible: wine.versions.length === 0
        text: "No compatibility builds detected."
        muted: true
    }
    ColumnLayout {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        Repeater {
            model: wine.versions
            Tablet {
                required property var modelData
                Layout.fillWidth: true
                compact: true
                title: modelData.name
                facts: modelData.bin
                claim: (modelData.type === "proton" ? "Proton" : "Wine") + " · " + (modelData.source || "system")
                tone: modelData.source === "hikari" ? "alive" : "idle"
                actionText: modelData.source === "hikari" ? "Remove" : ""
                actionKind: "dangerLine"
                enabled: !wine.busy
                onActionTriggered: wine.remove(modelData)
            }
        }
    }

    BladeProgress {
        Layout.fillWidth: true
        visible: wine.busy && wine.percent !== null
        value: (wine.percent ?? 0) / 100
        active: true
    }
    Label {
        Layout.fillWidth: true
        visible: wine.status !== ""
        text: wine.status
        typeRole: "caption"
        ink: wine.bad ? Lithic.jasper : Lithic.fg2
        wrapMode: Text.Wrap
    }

    Disclosure {
        Layout.fillWidth: true
        text: wine.releases.length ? "Download Proton builds (" + wine.releases.length + " available)" : "Download Proton builds"
        objectName: "wineReleasesDisclosure"
        onToggled: open => {
            if (open && wine.releases.length === 0) wine.loadReleases()
        }
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Repeater {
                model: wine.releases
                Tablet {
                    required property var modelData
                    Layout.fillWidth: true
                    compact: true
                    title: modelData.tag
                    facts: [modelData.variant, Format.formatBytes(modelData.size)].filter(Boolean).join(" · ")
                    actionText: "Install"
                    actionKind: "line"
                    actionGlyph: "download"
                    actionBusy: wine.busy
                    onActionTriggered: wine.download(modelData)
                }
            }
        }
    }
}