import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// Installed Wine and Proton builds plus the release download fold, ported
// from the web WinePanel. Progress arrives on
// wine.progress; the daemon owns every install and removal.
ColumnLayout {
    id: panel

    property var versions: []
    property var releases: []
    property bool busy: false
    property bool bad: false
    property string status: ""
    property var percent: null
    property bool captureDone: false
    // The game page's Settings tab reloads its Wine picker on this.
    signal enginesChanged()
    // Only the capture harness sets this, to open the remove confirm.
    readonly property string captureState: Lithic.environment("LITHIC_CAPTURE_PATH")
        ? Lithic.environment("HIKARI_CAPTURE_STATE") : ""

    Layout.fillWidth: true
    Layout.minimumWidth: 0
    spacing: LithicTokens.space.s3

    function load() {
        Hikari.call("wine.versions", {}, result => {
            versions = result.versions || []
            if (captureState === "dialog" && !captureDone) {
                captureDone = true
                const build = versions.find(v => v.source === "hikari")
                if (build) remove(build)
            }
        }, () => versions = [])
    }
    Component.onCompleted: load()

    function loadReleases() {
        bad = false
        status = Lithic.tr("Loading releases")
        Hikari.call("wine.releases", {}, result => {
            releases = (result.releases || []).slice(0, 8)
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
        status = Lithic.tr("Starting download")
        Hikari.call("wine.download", {tag: release.tag}, () => {}, error => {
            busy = false
            bad = true
            status = error
        })
    }
    function remove(version) {
        if (busy) return
        hikari.confirm(Lithic.tr("Remove Wine build?"),
            Lithic.tr("Remove %1 from Hikari? Games configured to use it will fall back to system Wine.").arg(version.name),
            () => {
                busy = true
                bad = false
                Hikari.call("wine.remove", {name: version.name}, () => {
                    busy = false
                    hikari.notify(Lithic.tr("Removed %1").arg(version.name))
                    status = ""
                    load()
                    Hikari.refreshStatus()
                    panel.enginesChanged()
                }, error => {
                    busy = false
                    bad = true
                    status = error
                })
            })
    }
    function formatBytes(bytes) {
        if (!bytes || bytes <= 0) return ""
        const gib = bytes / 1024 ** 3
        return gib >= 1 ? gib.toFixed(1) + " GiB" : Math.round(bytes / 1024 ** 2) + " MiB"
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name !== "wine.progress") return
            panel.bad = !!data.error
            if (data.done) {
                panel.busy = false
                panel.percent = null
                const text = data.error ? Hikari.say(data.error) : Lithic.tr("Installed %1").arg(data.name || data.tag || "").trim()
                panel.status = text
                hikari.notify(text)
                panel.load()
                Hikari.refreshStatus()
                panel.enginesChanged()
                return
            }
            if (data.error) {
                panel.busy = false
                panel.percent = null
                panel.status = Hikari.say(data.error)
                return
            }
            panel.percent = typeof data.percent === "number" ? data.percent : null
            const pct = typeof data.percent === "number" ? Math.round(data.percent) + "%" : ""
            panel.status = [Hikari.say(data.phase), pct, data.name || data.tag].filter(Boolean).join(" · ")
        }
    }

    Panel {
        spacingInside: 0
        Repeater {
            model: panel.versions
            SettingRow {
                required property var modelData
                required property int index
                Layout.fillWidth: true
                first: index === 0
                title: modelData.name
                detail: modelData.bin
                Claim {
                    anchors.verticalCenter: parent.verticalCenter
                    tone: modelData.source === "hikari" ? "alive" : "idle"
                    text: (modelData.type === "proton" ? "Proton" : "Wine") + " · " + (modelData.source || Lithic.tr("system"))
                }
                Action {
                    visible: modelData.source === "hikari"
                    text: Lithic.tr("Remove")
                    danger: true
                    enabled: !panel.busy
                    onClicked: panel.remove(modelData)
                }
            }
        }
        BodyText {
            visible: !panel.versions.length
            muted: true
            text: Lithic.tr("No compatibility builds detected.")
        }
    }

    BladeProgress {
        Layout.fillWidth: true
        visible: panel.busy && panel.percent !== null
        active: visible
        value: panel.percent === null ? 0 : panel.percent / 100
    }
    Label {
        Layout.fillWidth: true
        visible: !!panel.status
        text: panel.status
        typeRole: "detail"
        ink: panel.bad ? Lithic.jasper : Lithic.fg2
        wrapMode: Text.Wrap
    }

    Disclosure {
        Layout.fillWidth: true
        text: Lithic.tr("Download Proton builds") + (panel.releases.length ? " · " + Lithic.tr("%1 available").arg(panel.releases.length) : "")
        onToggled: open => { if (open && !panel.releases.length) panel.loadReleases() }
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Repeater {
                model: panel.releases
                SettingRow {
                    required property var modelData
                    required property int index
                    Layout.fillWidth: true
                    first: index === 0
                    title: modelData.tag
                    detail: [modelData.variant, panel.formatBytes(modelData.size)].filter(Boolean).join(" · ")
                    Action {
                        text: Lithic.tr("Install")
                        kind: "line"
                        glyph: "download"
                        busy: panel.busy
                        enabled: !panel.busy
                        onClicked: panel.download(modelData)
                    }
                }
            }
        }
    }
}
