import QtQuick
import QtQuick.Layouts
import Lithic
import ".."

// Single-Plate Printed Colophon (奥付): Masthead Specimen Plate with a 2x2
// colophon specification block above a balanced 2-column lower plate for
// Daemon Telemetry, Storefronts, and References.
PageView {
    id: about

    readonly property bool twoCol: width >= 760
    readonly property var allStores: Hikari.status?.stores || []
    readonly property var storefrontList: {
        const loginOnly = allStores.filter(s => s.login)
        return loginOnly.length > 0 ? loginOnly : allStores
    }
    readonly property var importSourceList: {
        const loginOnly = allStores.filter(s => s.login)
        return loginOnly.length > 0 ? allStores.filter(s => !s.login) : []
    }

    function refresh() { Hikari.refreshStatus() }
    Component.onCompleted: Hikari.refreshStatus()

    function uptime(seconds) {
        if (seconds === undefined || seconds === null) return Lithic.tr("Not set")
        const h = Math.floor(seconds / 3600), m = Math.floor((seconds % 3600) / 60)
        return h > 0 ? Lithic.tr("%1 h %2 min").arg(h).arg(m) : m > 0 ? Lithic.tr("%1 min").arg(m) : Lithic.tr("%1 s").arg(seconds)
    }

    // Masthead Specimen Plate (Colophon Imprint)
    SpecimenCard {
        Layout.topMargin: LithicTokens.space.s2
        accentTone: Hikari.daemonState === "live" ? "alive" : "attention"
        accentEdge: "left"
        showNotch: true
        inset: LithicTokens.space.s4

        GridLayout {
            width: parent.width
            columns: about.twoCol ? 2 : 1
            columnSpacing: LithicTokens.space.s5
            rowSpacing: LithicTokens.space.s4

            // Left 58%: Brand specimen + title + summary
            ColumnLayout {
                Layout.fillWidth: true
                Layout.preferredWidth: 56
                Layout.alignment: Qt.AlignVCenter
                spacing: LithicTokens.space.s2

                RowLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s3
                    CutRect {
                        Layout.preferredWidth: 48
                        Layout.preferredHeight: 48
                        part: "tile"
                        fill: Lithic.style.look.engraved ? Lithic.stone1 : Lithic.paint("field")
                        strokeColor: hikari.tone.accent
                        strokeWidth: 1
                        Glyph {
                            anchors.centerIn: parent
                            name: "bolt"
                            size: 26
                            ink: hikari.tone.accent
                            filled: true
                        }
                    }
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: 2
                        Label {
                            visible: hikari.tone.engraved
                            text: hikari.showGloss ? "COLOPHON · 奥付" : "COLOPHON"
                            typeRole: "monoSm"
                            ink: hikari.tone.accent
                            stamp: true
                        }
                        Label {
                            Layout.fillWidth: true
                            text: "Hikari " + (Hikari.version || "dev")
                            typeRole: "sentence"
                            font.pixelSize: hikari.tone.engraved ? 32 : token.pixelSize
                            lineHeight: hikari.tone.engraved ? 40 : token.lineHeight
                            wrapMode: Text.Wrap
                        }
                    }
                }

                Label {
                    Layout.fillWidth: true
                    text: Lithic.tr("A Linux storefront launcher for Epic, GOG, Amazon, Steam and local titles.")
                    inkRole: "fg2"
                    wrapMode: Text.Wrap
                }
                Label {
                    Layout.fillWidth: true
                    text: Hikari.daemonState === "live" ? Lithic.tr("The daemon is answering.")
                        : Lithic.tr("The daemon is not answering. Hikari keeps trying in the background.")
                    typeRole: "detail"
                    ink: Hikari.daemonState === "live" ? Lithic.jade : Lithic.amber
                    wrapMode: Text.Wrap
                }
            }

            // Right 44%: 2x2 Mono Colophon Spec Block
            CutRect {
                Layout.fillWidth: true
                Layout.preferredWidth: 44
                Layout.alignment: Qt.AlignVCenter
                part: "tile"
                fill: Lithic.style.look.engraved ? Lithic.stone1 : Lithic.paint("field")
                strokeColor: hikari.tone.guide
                strokeWidth: 1
                implicitHeight: colophonGrid.implicitHeight + LithicTokens.space.s3 * 2

                GridLayout {
                    id: colophonGrid
                    anchors.fill: parent
                    anchors.margins: LithicTokens.space.s3
                    columns: 2
                    columnSpacing: LithicTokens.space.s4
                    rowSpacing: LithicTokens.space.s3

                    SpecCell { Layout.fillWidth: true; label: Lithic.tr("Author"); value: "dodo986"; mono: true }
                    SpecCell { Layout.fillWidth: true; label: Lithic.tr("License"); value: "GPL-3.0-or-later"; mono: true }
                    SpecCell { Layout.fillWidth: true; label: Lithic.tr("Interface"); value: "Qt Quick" }
                    SpecCell { Layout.fillWidth: true; label: Lithic.tr("Design"); value: Lithic.tr("%1 (Ryoku beta)").arg(Lithic.style.name); lit: true }
                }
            }
        }
    }

    // Balanced 2-Column Lower Plate: Daemon & Links (left) + Stores & Credits (right)
    GridLayout {
        Layout.fillWidth: true
        columns: about.twoCol ? 2 : 1
        columnSpacing: LithicTokens.space.s4
        rowSpacing: LithicTokens.space.s4

        ColumnLayout {
            Layout.fillWidth: true
            Layout.preferredWidth: 52
            Layout.alignment: Qt.AlignTop
            spacing: Lithic.style.size.slabTitleGap

            RowLayout {
                Layout.fillWidth: true
                SectionTitle { Layout.fillWidth: true; text: Lithic.tr("Daemon"); index: 1; total: 3 }
                Action {
                    text: Lithic.tr("Refresh")
                    kind: "quiet"
                    glyph: "refresh"
                    onClicked: about.refresh()
                }
            }
            Panel {
                spacingInside: 0
                SettingRow {
                    Layout.fillWidth: true
                    first: true
                    title: Lithic.tr("Status")
                    detail: Hikari.daemonState === "live" ? Lithic.tr("Answering on the local socket") : (Hikari.say(Hikari.daemonError) || Lithic.tr("Starting or waiting for hikarid"))
                    Label {
                        objectName: "aboutState"
                        text: Hikari.daemonState === "live" ? Lithic.tr("Live") : Lithic.tr("Offline")
                        ink: Hikari.daemonState === "live" ? Lithic.jade : Lithic.amber
                        numeric: true
                    }
                }
                SettingRow {
                    Layout.fillWidth: true
                    title: Lithic.tr("Daemon version")
                    detail: Lithic.tr("The hikarid this window is talking to")
                    Label {
                        objectName: "aboutVersion"
                        numeric: true
                        text: Hikari.status?.version || Lithic.tr("Not set")
                    }
                }
                SettingRow {
                    Layout.fillWidth: true
                    title: Lithic.tr("Uptime")
                    detail: Lithic.tr("Since the daemon started")
                    Label { numeric: true; text: about.uptime(Hikari.status?.uptime_seconds) }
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
            }

            SectionTitle { text: Lithic.tr("Links and references"); index: 3; total: 3 }
            Panel {
                spacingInside: 0
                SettingRow {
                    Layout.fillWidth: true
                    first: true
                    title: "GitHub"
                    detail: "github.com/dodo986"
                    Action {
                        text: Lithic.tr("Open")
                        kind: "quiet"
                        glyph: "open_in_new"
                        onClicked: Hikari.openUrl("https://github.com/dodo986")
                    }
                }
                SettingRow {
                    Layout.fillWidth: true
                    title: "Lithic"
                    detail: Lithic.tr("The Ryoku design language this window wears")
                    Action {
                        text: Lithic.tr("Open")
                        kind: "quiet"
                        glyph: "open_in_new"
                        onClicked: Hikari.openUrl("https://github.com/Ryoku-dev/ryoku")
                    }
                }
                SettingRow {
                    Layout.fillWidth: true
                    title: "hikari status"
                    detail: Lithic.tr("The same reading from a terminal")
                    IconButton {
                        accessibleName: Lithic.tr("Copy hikari status")
                        glyph: "content_copy"
                        onClicked: { Hikari.copy("hikari status"); hikari.notify(Lithic.tr("Command copied")) }
                    }
                }
            }
        }

        ColumnLayout {
            Layout.fillWidth: true
            Layout.preferredWidth: 48
            Layout.alignment: Qt.AlignTop
            spacing: Lithic.style.size.slabTitleGap

            RowLayout {
                Layout.fillWidth: true
                SectionTitle { Layout.fillWidth: true; text: Lithic.tr("Stores"); index: 2; total: 3 }
                Action {
                    text: Lithic.tr("Accounts")
                    kind: "quiet"
                    glyph: "person"
                    onClicked: hikari.navigate("accounts")
                }
            }
            Panel {
                spacingInside: 0
                Repeater {
                    model: about.storefrontList
                    SettingRow {
                        required property var modelData
                        required property int index
                        Layout.fillWidth: true
                        first: index === 0
                        title: Hikari.storeName(modelData.store)
                        detail: modelData.logged_in ? (modelData.user ? Lithic.tr("Signed in as %1").arg(modelData.user) : Lithic.tr("Signed in")) : Lithic.tr("Not signed in")
                        Claim {
                            anchors.verticalCenter: parent.verticalCenter
                            tone: modelData.logged_in ? "alive" : "idle"
                            text: modelData.logged_in ? Lithic.tr("Connected") : Lithic.tr("Signed out")
                        }
                    }
                }
                BodyText {
                    visible: !about.storefrontList.length
                    text: Hikari.daemonState === "live" ? Lithic.tr("No store engines are reporting.") : Lithic.tr("Store sign-ins appear once the daemon answers.")
                    muted: true
                }
                ColumnLayout {
                    visible: about.importSourceList.length > 0
                    Layout.fillWidth: true
                    Layout.topMargin: LithicTokens.space.s2
                    spacing: LithicTokens.space.s2
                    Rectangle { Layout.fillWidth: true; height: 1; color: hikari.tone.guide }
                    Label {
                        text: Lithic.tr("Local & import sources")
                        typeRole: "monoSm"
                        inkRole: "fg3"
                        stamp: true
                    }
                    Flow {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        Repeater {
                            model: about.importSourceList
                            delegate: CutRect {
                                required property var modelData
                                part: "badge"
                                fill: Lithic.style.look.engraved ? Lithic.stone1 : Lithic.paint("field")
                                strokeColor: modelData.found ? Lithic.jade : hikari.tone.guide
                                strokeWidth: 1
                                implicitWidth: chipRow.implicitWidth + LithicTokens.space.s3
                                implicitHeight: chipRow.implicitHeight + LithicTokens.space.s2
                                Row {
                                    id: chipRow
                                    anchors.centerIn: parent
                                    spacing: 6
                                    Rectangle {
                                        width: 5
                                        height: 5
                                        radius: Lithic.style.look.engraved ? 0 : 2.5
                                        anchors.verticalCenter: parent.verticalCenter
                                        color: modelData.found ? Lithic.jade : Lithic.fg3
                                    }
                                    Label {
                                        text: Hikari.storeName(modelData.store)
                                        typeRole: "monoSm"
                                        inkRole: "fg"
                                        anchors.verticalCenter: parent.verticalCenter
                                    }
                                }
                            }
                        }
                    }
                }
            }

            Slab {
                Layout.fillWidth: true
                inset: LithicTokens.space.s3
                ColumnLayout {
                    width: parent.width
                    spacing: LithicTokens.space.s2
                    Label {
                        text: Lithic.tr("Acknowledgements")
                        typeRole: "monoSm"
                        ink: hikari.tone.accent
                        stamp: true
                    }
                    BodyText { muted: true; text: Lithic.tr("Lithic: geometric chamfered surfaces, mineral colour semantics and printed engineering sheet layout.") }
                    BodyText { muted: true; text: Lithic.tr("Heroic Games Launcher: store behaviour, launch pipeline and settings semantics.") }
                    BodyText { muted: true; text: Lithic.tr("OptiScaler: upscaling and frame generation integration, implemented clean-room.") }
                }
            }
        }
    }
}
