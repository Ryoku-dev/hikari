import QtQuick
import QtQuick.Layouts
import Lithic
import ".."

// The reference page: everything a page agent needs is here. Reads come
// from Hikari.call, the shared daemon.status copy lives on Hikari, native
// extras go through Hikari.copy and Hikari.openUrl, and every surface is a
// Lithic part. No colour or corner is written by hand.
PageView {
    id: about

    function refresh() { Hikari.refreshStatus() }
    Component.onCompleted: Hikari.refreshStatus()

    function uptime(seconds) {
        if (seconds === undefined || seconds === null) return Lithic.tr("Not set")
        const h = Math.floor(seconds / 3600), m = Math.floor((seconds % 3600) / 60)
        return h > 0 ? Lithic.tr("%1 h %2 min").arg(h).arg(m) : m > 0 ? Lithic.tr("%1 min").arg(m) : Lithic.tr("%1 s").arg(seconds)
    }

    PageHeader {
        title: "Hikari " + (Hikari.version || "dev")
        lead: Lithic.tr("A Linux storefront launcher for Epic, GOG, Amazon, Steam and local titles.")
        stateLine: Hikari.daemonState === "live" ? Lithic.tr("The daemon is answering.")
            : Lithic.tr("The daemon is not answering. Hikari keeps trying in the background.")
        facts: [
            {label: Lithic.tr("Author"), value: "dodo986"},
            {label: Lithic.tr("License"), value: "GPL-3.0-or-later"},
            {label: Lithic.tr("Interface"), value: "Qt Quick"},
            {label: Lithic.tr("Design"), value: Lithic.tr("%1 (Ryoku beta)").arg(Lithic.style.name)}
        ]
    }

    SectionTitle { text: Lithic.tr("Daemon"); index: 1; total: 3 }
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
            Action {
                text: Lithic.tr("Refresh")
                kind: "quiet"
                glyph: "refresh"
                onClicked: about.refresh()
            }
        }
    }

    SectionTitle { text: Lithic.tr("Stores"); index: 2; total: 3 }
    Panel {
        spacingInside: 0
        Repeater {
            model: Hikari.status?.stores || []
            SettingRow {
                required property var modelData
                required property int index
                Layout.fillWidth: true
                first: index === 0
                title: Hikari.storeName(modelData.store)
                detail: modelData.logged_in ? (modelData.user ? Lithic.tr("Signed in as %1").arg(modelData.user) : Lithic.tr("Signed in")) : Lithic.tr("Not signed in")
                Action {
                    text: Lithic.tr("Accounts")
                    kind: "quiet"
                    glyph: "person"
                    onClicked: hikari.navigate("accounts")
                }
            }
        }
        BodyText {
            visible: !(Hikari.status?.stores || []).length
            text: Hikari.daemonState === "live" ? Lithic.tr("No store engines are reporting.") : Lithic.tr("Store sign-ins appear once the daemon answers.")
            muted: true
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
    Panel {
        BodyText { text: Lithic.tr("Lithic: geometric chamfered surfaces, mineral colour semantics and printed engineering sheet layout.") }
        BodyText { text: Lithic.tr("Heroic Games Launcher: store behaviour, launch pipeline and settings semantics.") }
        BodyText { text: Lithic.tr("OptiScaler: upscaling and frame generation integration, implemented clean-room.") }
    }
}