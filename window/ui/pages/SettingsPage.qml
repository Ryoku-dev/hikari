import QtQuick
import QtQuick.Layouts
import Lithic
import ".."
import "settings"

// Daemon, appearance, Wine builds, engines, the artwork key and the log,
// ported from the web Settings page. Every write goes through
// the daemon's own RPCs; appearance only reads what Lithic follows already.
PageView {
    id: page

    // the shared result, so it survives navigation and the frame's own check
    readonly property var updateInfo: Hikari.updateInfo
    property bool checkingUpdate: false
    property bool applyingUpdate: false
    // Only the capture harness sets this, to reach a state a click would reach.
    readonly property string captureState: Lithic.environment("LITHIC_CAPTURE_PATH")
        ? Lithic.environment("HIKARI_CAPTURE_STATE") : ""

    readonly property var engineOrder: ["legendary", "gogdl", "nile", "comet", "umu", "wine"]
    readonly property var enginePurpose: ({
        legendary: Lithic.tr("Epic Games store, library and installs"),
        gogdl: Lithic.tr("GOG store, library and installs"),
        nile: Lithic.tr("Amazon Games store, library and installs"),
        comet: Lithic.tr("GOG achievements and cloud saves in game"),
        umu: Lithic.tr("Runs Windows games through Proton"),
        wine: Lithic.tr("Runs Windows games through Wine")
    })

    function refresh() {
        Hikari.refreshStatus()
        winePanel.load()
        secretPanel.load()
        diagPanel.load()
        sourcesPanel.load()
    }
    Component.onCompleted: {
        Hikari.refreshStatus()
        if (captureState === "updates") checkUpdate()
        // The capture harness scrolls to a section a grab at the top would miss.
        if (captureState === "wine") Qt.callLater(() => jumpTo(2))
        if (captureState === "logs") Qt.callLater(() => jumpTo(5))
    }

    function uptime(seconds) {
        if (!seconds || seconds <= 0) return Lithic.tr("%1s").arg(0)
        if (seconds < 60) return Lithic.tr("%1s").arg(Math.floor(seconds))
        if (seconds < 3600) return Lithic.tr("%1m").arg(Math.floor(seconds / 60))
        return Lithic.tr("%1h %2m").arg(Math.floor(seconds / 3600)).arg(Math.floor((seconds % 3600) / 60))
    }
    function cap(word) { return word ? word.charAt(0).toUpperCase() + word.slice(1) : "" }
    function engineDetail(engine) {
        if (!engine || !engine.available) return Lithic.tr("Not installed")
        const version = (engine.version || "").trim()
        if (version && !version.toLowerCase().startsWith("usage:")) return version
        if (engine.path) return engine.path
        return Lithic.tr("Installed")
    }
    function checkUpdate() {
        checkingUpdate = true
        Hikari.call("app.update.check", {}, result => {
            checkingUpdate = false
            Hikari.updateInfo = result
            hikari.notify(result.available
                ? Lithic.tr("Update available: %1").arg(result.version || "")
                : Lithic.tr("Hikari is up to date"))
        }, error => {
            checkingUpdate = false
            hikari.notify(Lithic.tr("Update check failed: %1").arg(error))
        })
    }
    function applyUpdate() {
        applyingUpdate = true
        Hikari.call("app.update.apply", {}, () => {
            applyingUpdate = false
            hikari.notify(Lithic.tr("Applying update"))
        }, error => {
            applyingUpdate = false
            hikari.notify(Lithic.tr("Update failed: %1").arg(error))
        })
    }

    sectionItems: [
        {name: Lithic.tr("Daemon"), item: daemonTitle},
        {name: Lithic.tr("Game sources"), item: sourcesTitle},
        {name: Lithic.tr("Appearance"), item: appearanceTitle},
        {name: Lithic.tr("Wine & Proton"), item: wineTitle},
        {name: Lithic.tr("Engines"), item: enginesTitle},
        {name: Lithic.tr("Artwork"), item: artworkTitle},
        {name: Lithic.tr("Diagnostics"), item: diagTitle}
    ]

    PageHeader {
        lead: Lithic.tr("Daemon, runners, artwork and logs.")
    }

    SectionTitle { id: daemonTitle; text: Lithic.tr("Daemon"); index: 1; total: 7 }
    Panel {
        spacingInside: 0
        SettingRow {
            Layout.fillWidth: true
            first: true
            title: Lithic.tr("Version")
            Label { numeric: true; text: "hikari " + (Hikari.status?.version || Hikari.version || "dev") }
        }
        SettingRow {
            Layout.fillWidth: true
            title: Lithic.tr("Commit")
            Label { numeric: true; text: Hikari.status?.commit || Lithic.tr("Not set") }
        }
        SettingRow {
            Layout.fillWidth: true
            title: Lithic.tr("Uptime")
            Label { numeric: true; text: page.uptime(Hikari.status?.uptime_seconds) }
        }
        SettingRow {
            Layout.fillWidth: true
            title: Lithic.tr("Socket")
            detail: Hikari.status?.socket || Lithic.tr("Not set")
            IconButton {
                accessibleName: Lithic.tr("Copy the socket path")
                glyph: "content_copy"
                enabled: !!Hikari.status?.socket
                onClicked: { Hikari.copy(Hikari.status.socket); hikari.notify(Lithic.tr("Socket path copied")) }
            }
        }
        SettingRow {
            Layout.fillWidth: true
            title: Lithic.tr("Updates")
            detail: page.updateInfo
                ? (page.updateInfo.available ? Lithic.tr("Version %1 is ready").arg(page.updateInfo.version || "") : Lithic.tr("Hikari is up to date"))
                : Lithic.tr("Check whether a newer Hikari is available")
            Action {
                text: Lithic.tr("Check updates")
                kind: "line"
                glyph: "refresh"
                busy: page.checkingUpdate
                onClicked: page.checkUpdate()
            }
            Action {
                visible: !!page.updateInfo?.available
                text: Lithic.tr("Apply update")
                primary: true
                busy: page.applyingUpdate
                onClicked: page.applyUpdate()
            }
        }
    }

    SectionTitle { id: sourcesTitle; text: Lithic.tr("Game sources"); index: 2; total: 7 }
    SourcesPanel { id: sourcesPanel }

    SectionTitle { id: appearanceTitle; text: Lithic.tr("Appearance"); index: 3; total: 7 }
    Panel {
        Facts {
            Layout.fillWidth: true
            facts: [
                {label: Lithic.tr("Style"), value: page.cap(Lithic.design), literal: true},
                {label: Lithic.tr("Colours"), value: page.cap(Lithic.source), literal: true},
                {label: Lithic.tr("Mode"), value: Lithic.dark ? Lithic.tr("Dark") : Lithic.tr("Light"), literal: true},
                {label: Lithic.tr("Contrast"), value: page.cap(Lithic.contrast), literal: true},
                {label: Lithic.tr("Tint"), value: page.cap(Lithic.tint), literal: true},
                {label: Lithic.tr("Japanese gloss"), value: hikari.showGloss ? Lithic.tr("Shown") : Lithic.tr("Hidden")},
                {label: Lithic.tr("Motion"), value: Lithic.reduceMotion ? Lithic.tr("Reduced") : Lithic.tr("Standard")}
            ]
        }
        BodyText {
            muted: true
            text: Lithic.tr("Style, colour source, mode, contrast and motion follow Ryoku desktop settings automatically.")
        }
    }

    SectionTitle { id: wineTitle; text: Lithic.tr("Wine & Proton"); index: 4; total: 7 }
    WinePanel { id: winePanel }

    SectionTitle { id: enginesTitle; text: Lithic.tr("Engines"); index: 5; total: 7 }
    Panel {
        spacingInside: 0
        Repeater {
            model: page.engineOrder
            SettingRow {
                id: engineRow
                required property var modelData
                required property int index
                readonly property var engine: Hikari.status?.engines?.[modelData]
                readonly property bool ready: !!engine?.available
                Layout.fillWidth: true
                first: index === 0
                title: modelData
                detail: page.enginePurpose[modelData]
                Label {
                    anchors.verticalCenter: parent.verticalCenter
                    text: page.engineDetail(engineRow.engine)
                    typeRole: "detail"
                    numeric: true
                    ink: engineRow.ready ? Lithic.fg3 : Lithic.jasper
                }
                Claim {
                    anchors.verticalCenter: parent.verticalCenter
                    tone: engineRow.ready ? "alive" : "failed"
                    text: engineRow.ready ? Lithic.tr("Ready") : Lithic.tr("Missing")
                }
            }
        }
    }

    SectionTitle { id: artworkTitle; text: Lithic.tr("Artwork"); index: 6; total: 7 }
    SecretPanel { id: secretPanel }

    SectionTitle { id: diagTitle; text: Lithic.tr("Diagnostics"); index: 7; total: 7 }
    DiagnosticsPanel { id: diagPanel }
}
