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
        legendary: "Epic Games store, library and installs",
        gogdl: "GOG store, library and installs",
        nile: "Amazon Games store, library and installs",
        comet: "GOG achievements and cloud saves in game",
        umu: "Runs Windows games through Proton",
        wine: "Runs Windows games through Wine"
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
        if (!seconds || seconds <= 0) return "0s"
        if (seconds < 60) return Math.floor(seconds) + "s"
        if (seconds < 3600) return Math.floor(seconds / 60) + "m"
        return Math.floor(seconds / 3600) + "h " + Math.floor((seconds % 3600) / 60) + "m"
    }
    function cap(word) { return word ? word.charAt(0).toUpperCase() + word.slice(1) : "" }
    function engineDetail(engine) {
        if (!engine || !engine.available) return "Not installed"
        const version = (engine.version || "").trim()
        if (version && !version.toLowerCase().startsWith("usage:")) return version
        if (engine.path) return engine.path
        return "Installed"
    }
    function checkUpdate() {
        checkingUpdate = true
        Hikari.call("app.update.check", {}, result => {
            checkingUpdate = false
            Hikari.updateInfo = result
            hikari.notify(result.available
                ? "Update available: " + (result.version || "")
                : "Hikari is up to date")
        }, error => {
            checkingUpdate = false
            hikari.notify("Update check failed: " + error)
        })
    }
    function applyUpdate() {
        applyingUpdate = true
        Hikari.call("app.update.apply", {}, () => {
            applyingUpdate = false
            hikari.notify("Applying update")
        }, error => {
            applyingUpdate = false
            hikari.notify("Update failed: " + error)
        })
    }

    sectionItems: [
        {name: "Daemon", item: daemonTitle},
        {name: "Game sources", item: sourcesTitle},
        {name: "Appearance", item: appearanceTitle},
        {name: "Wine & Proton", item: wineTitle},
        {name: "Engines", item: enginesTitle},
        {name: "Artwork", item: artworkTitle},
        {name: "Diagnostics", item: diagTitle}
    ]

    PageHeader {
        lead: "Daemon, runners, artwork and logs."
    }

    SectionTitle { id: daemonTitle; text: "Daemon"; index: 1; total: 7 }
    Panel {
        spacingInside: 0
        SettingRow {
            Layout.fillWidth: true
            first: true
            title: "Version"
            Label { numeric: true; text: "hikari " + (Hikari.status?.version || Hikari.version || "dev") }
        }
        SettingRow {
            Layout.fillWidth: true
            title: "Commit"
            Label { numeric: true; text: Hikari.status?.commit || "Not set" }
        }
        SettingRow {
            Layout.fillWidth: true
            title: "Uptime"
            Label { numeric: true; text: page.uptime(Hikari.status?.uptime_seconds) }
        }
        SettingRow {
            Layout.fillWidth: true
            title: "Socket"
            detail: Hikari.status?.socket || "Not set"
            IconButton {
                accessibleName: "Copy the socket path"
                glyph: "content_copy"
                enabled: !!Hikari.status?.socket
                onClicked: { Hikari.copy(Hikari.status.socket); hikari.notify("Socket path copied") }
            }
        }
        SettingRow {
            Layout.fillWidth: true
            title: "Updates"
            detail: page.updateInfo
                ? (page.updateInfo.available ? "Version " + (page.updateInfo.version || "") + " is ready" : "Hikari is up to date")
                : "Check whether a newer Hikari is available"
            Action {
                text: "Check updates"
                kind: "line"
                glyph: "refresh"
                busy: page.checkingUpdate
                onClicked: page.checkUpdate()
            }
            Action {
                visible: !!page.updateInfo?.available
                text: "Apply update"
                primary: true
                busy: page.applyingUpdate
                onClicked: page.applyUpdate()
            }
        }
    }

    SectionTitle { id: sourcesTitle; text: "Game sources"; index: 2; total: 7 }
    SourcesPanel { id: sourcesPanel }

    SectionTitle { id: appearanceTitle; text: "Appearance"; index: 3; total: 7 }
    Panel {
        Facts {
            Layout.fillWidth: true
            facts: [
                {label: "Style", value: page.cap(Lithic.design), literal: true},
                {label: "Colours", value: page.cap(Lithic.source), literal: true},
                {label: "Mode", value: Lithic.dark ? "Dark" : "Light", literal: true},
                {label: "Contrast", value: page.cap(Lithic.contrast), literal: true},
                {label: "Tint", value: page.cap(Lithic.tint), literal: true},
                {label: "Japanese gloss", value: hikari.showGloss ? "Shown" : "Hidden"},
                {label: "Motion", value: Lithic.reduceMotion ? "Reduced" : "Standard"}
            ]
        }
        BodyText {
            muted: true
            text: "Style, colour source, mode, contrast and motion follow Ryoku desktop settings automatically."
        }
    }

    SectionTitle { id: wineTitle; text: "Wine & Proton"; index: 4; total: 7 }
    WinePanel { id: winePanel }

    SectionTitle { id: enginesTitle; text: "Engines"; index: 5; total: 7 }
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
                    text: engineRow.ready ? "Ready" : "Missing"
                }
            }
        }
    }

    SectionTitle { id: artworkTitle; text: "Artwork"; index: 6; total: 7 }
    SecretPanel { id: secretPanel }

    SectionTitle { id: diagTitle; text: "Diagnostics"; index: 7; total: 7 }
    DiagnosticsPanel { id: diagPanel }
}
