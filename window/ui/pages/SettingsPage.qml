import QtQuick
import QtQuick.Layouts
import Lithic
import ".."
import "settings"

// Daemon, appearance, Wine builds, engines, the artwork key and the log:
// Compact Daemon Status Ribbon at top + 28/72 Drafting-Manual two-column
// sections so real controls appear immediately without 950px-wide empty rows.
PageView {
    id: page

    readonly property var updateInfo: Hikari.updateInfo
    property bool checkingUpdate: false
    property bool applyingUpdate: false
    readonly property string captureState: Lithic.environment("LITHIC_CAPTURE_PATH")
        ? Lithic.environment("HIKARI_CAPTURE_STATE") : ""
    readonly property bool wideGrid: width >= 760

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
        if (captureState === "wine") Qt.callLater(() => jumpTo(3))
        if (captureState === "logs") Qt.callLater(() => jumpTo(6))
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

        Action {
            text: Lithic.tr("Check updates")
            kind: "tonal"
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

    // 01 / 07 Compact Daemon Status Ribbon (replaces the 300px 5-row vertical stack)
    SpecimenCard {
        id: daemonTitle
        accentTone: page.updateInfo?.available ? "attention" : (Hikari.daemonState === "live" ? "alive" : "attention")
        accentEdge: "left"
        inset: LithicTokens.space.s3

        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2

            GridLayout {
                Layout.fillWidth: true
                columns: page.wideGrid ? 4 : 2
                columnSpacing: LithicTokens.space.s4
                rowSpacing: LithicTokens.space.s2

                SpecCell {
                    Layout.fillWidth: true
                    label: Lithic.tr("Version")
                    value: "hikari " + (Hikari.status?.version || Hikari.version || "dev")
                    mono: true
                }
                SpecCell {
                    Layout.fillWidth: true
                    label: Lithic.tr("Commit")
                    value: Hikari.status?.commit || Lithic.tr("Not set")
                    mono: true
                }
                SpecCell {
                    Layout.fillWidth: true
                    label: Lithic.tr("Uptime")
                    value: page.uptime(Hikari.status?.uptime_seconds)
                    mono: true
                }
                SpecCell {
                    Layout.fillWidth: true
                    label: Lithic.tr("Updates")
                    value: page.updateInfo
                        ? (page.updateInfo.available ? Lithic.tr("Version %1 is ready").arg(page.updateInfo.version || "") : Lithic.tr("Hikari is up to date"))
                        : Lithic.tr("Not checked")
                    tone: page.updateInfo?.available ? "attention" : ""
                }
            }

            Rectangle { Layout.fillWidth: true; height: 1; color: hikari.tone.guide }

            RowLayout {
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2
                Label {
                    text: Lithic.tr("Socket")
                    typeRole: "monoSm"
                    inkRole: "fg3"
                    stamp: true
                }
                Label {
                    Layout.fillWidth: true
                    text: Hikari.status?.socket || Lithic.tr("Not set")
                    typeRole: "monoSm"
                    inkRole: "fg2"
                    elide: Text.ElideMiddle
                    maximumLineCount: 1
                }
                IconButton {
                    small: true
                    accessibleName: Lithic.tr("Copy the socket path")
                    glyph: "content_copy"
                    enabled: !!Hikari.status?.socket
                    onClicked: { Hikari.copy(Hikari.status.socket); hikari.notify(Lithic.tr("Socket path copied")) }
                }
            }
        }
    }

    // 02 / 07 Drafting-Manual 28/72 Split Sections
    ManualSection {
        id: sourcesTitle
        index: 2
        total: 7
        title: Lithic.tr("Game sources")
        detail: Lithic.tr("Games already installed in these launchers show up in the library. Turn a source off to hide its games.")
        SourcesPanel { id: sourcesPanel }
    }

    ManualSection {
        id: appearanceTitle
        index: 3
        total: 7
        title: Lithic.tr("Appearance")
        detail: Lithic.tr("Style, colour source, mode, contrast and motion follow Ryoku desktop settings automatically.")
        Slab {
            Layout.fillWidth: true
            inset: LithicTokens.space.s3
            GridLayout {
                width: parent.width
                columns: page.wideGrid ? 4 : 2
                columnSpacing: LithicTokens.space.s4
                rowSpacing: LithicTokens.space.s3

                SpecCell { Layout.fillWidth: true; label: Lithic.tr("Style"); value: page.cap(Lithic.design); lit: true }
                SpecCell { Layout.fillWidth: true; label: Lithic.tr("Colours"); value: page.cap(Lithic.source) }
                SpecCell { Layout.fillWidth: true; label: Lithic.tr("Mode"); value: Lithic.dark ? Lithic.tr("Dark") : Lithic.tr("Light") }
                SpecCell { Layout.fillWidth: true; label: Lithic.tr("Contrast"); value: page.cap(Lithic.contrast) }
                SpecCell { Layout.fillWidth: true; label: Lithic.tr("Tint"); value: page.cap(Lithic.tint) }
                SpecCell { Layout.fillWidth: true; label: Lithic.tr("Japanese gloss"); value: hikari.showGloss ? Lithic.tr("Shown") : Lithic.tr("Hidden") }
                SpecCell { Layout.fillWidth: true; label: Lithic.tr("Motion"); value: Lithic.reduceMotion ? Lithic.tr("Reduced") : Lithic.tr("Standard") }
            }
        }
    }

    ManualSection {
        id: wineTitle
        index: 4
        total: 7
        title: Lithic.tr("Wine & Proton")
        detail: Lithic.tr("Installed compatibility layers and downloadable Proton builds managed by the daemon.")
        WinePanel { id: winePanel }
    }

    ManualSection {
        id: enginesTitle
        index: 5
        total: 7
        title: Lithic.tr("Engines")
        detail: Lithic.tr("Store backends and launch wrappers discovered on this machine.")

        GridLayout {
            Layout.fillWidth: true
            columns: page.wideGrid ? 2 : 1
            columnSpacing: LithicTokens.space.s3
            rowSpacing: LithicTokens.space.s3

            Repeater {
                model: page.engineOrder
                SpecimenCard {
                    id: engineCard
                    required property var modelData
                    required property int index
                    readonly property var engine: Hikari.status?.engines?.[modelData]
                    readonly property bool ready: !!engine?.available
                    accentTone: ready ? "alive" : "failed"
                    accentEdge: "left"
                    inset: LithicTokens.space.s3
                    ColumnLayout {
                        width: parent.width
                        spacing: LithicTokens.space.s1
                        RowLayout {
                            Layout.fillWidth: true
                            spacing: LithicTokens.space.s2
                            Label {
                                Layout.fillWidth: true
                                text: engineCard.modelData
                                typeRole: "title"
                            }
                            Claim {
                                tone: engineCard.ready ? "alive" : "failed"
                                text: engineCard.ready ? Lithic.tr("Ready") : Lithic.tr("Missing")
                            }
                        }
                        Label {
                            Layout.fillWidth: true
                            text: page.enginePurpose[engineCard.modelData]
                            typeRole: "caption"
                            inkRole: "fg2"
                            wrapMode: Text.Wrap
                        }
                        Label {
                            Layout.fillWidth: true
                            text: page.engineDetail(engineCard.engine)
                            typeRole: "monoSm"
                            numeric: true
                            ink: engineCard.ready ? Lithic.fg3 : Lithic.jasper
                            elide: Text.ElideMiddle
                            maximumLineCount: 1
                        }
                    }
                }
            }
        }
    }

    ManualSection {
        id: artworkTitle
        index: 6
        total: 7
        title: Lithic.tr("Artwork")
        detail: Lithic.tr("Write-only API keys stored in the system keyring and never read back to this window.")
        SecretPanel { id: secretPanel }
    }

    ManualSection {
        id: diagTitle
        index: 7
        total: 7
        title: Lithic.tr("Diagnostics")
        detail: Lithic.tr("Live daemon log tail and credential-free bug report generator.")
        DiagnosticsPanel { id: diagPanel }
    }
}
