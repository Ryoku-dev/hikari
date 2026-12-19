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
        if (seconds === undefined || seconds === null) return "Not set"
        const h = Math.floor(seconds / 3600), m = Math.floor((seconds % 3600) / 60)
        return h > 0 ? h + " h " + m + " min" : m > 0 ? m + " min" : seconds + " s"
    }

    PageHeader {
        title: "Hikari " + (Hikari.version || "dev")
        lead: "A Linux storefront launcher for Epic, GOG, Amazon, Steam and local titles."
        stateLine: Hikari.daemonState === "live" ? "The daemon is answering."
            : "The daemon is not answering. Hikari keeps trying in the background."
        facts: [
            {label: "Author", value: "dodo986"},
            {label: "License", value: "GPL-3.0-or-later"},
            {label: "Interface", value: "Qt Quick"},
            {label: "Design", value: Lithic.style.name + " (Ryoku beta)"}
        ]
    }

    SectionTitle { text: "Daemon"; index: 1; total: 3 }
    Panel {
        spacingInside: 0
        SettingRow {
            Layout.fillWidth: true
            first: true
            title: "Status"
            detail: Hikari.daemonState === "live" ? "Answering on the local socket" : (Hikari.daemonError || "Starting or waiting for hikarid")
            Label {
                objectName: "aboutState"
                text: Hikari.daemonState === "live" ? "Live" : "Offline"
                ink: Hikari.daemonState === "live" ? Lithic.jade : Lithic.amber
                numeric: true
            }
        }
        SettingRow {
            Layout.fillWidth: true
            title: "Daemon version"
            detail: "The hikarid this window is talking to"
            Label {
                objectName: "aboutVersion"
                numeric: true
                text: Hikari.status?.version || "Not set"
            }
        }
        SettingRow {
            Layout.fillWidth: true
            title: "Uptime"
            detail: "Since the daemon started"
            Label { numeric: true; text: about.uptime(Hikari.status?.uptime_seconds) }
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
            Action {
                text: "Refresh"
                kind: "quiet"
                glyph: "refresh"
                onClicked: about.refresh()
            }
        }
    }

    SectionTitle { text: "Stores"; index: 2; total: 3 }
    Panel {
        spacingInside: 0
        Repeater {
            model: Hikari.status?.stores || []
            SettingRow {
                required property var modelData
                required property int index
                Layout.fillWidth: true
                first: index === 0
                title: modelData.store
                detail: modelData.logged_in ? (modelData.user ? "Signed in as " + modelData.user : "Signed in") : "Not signed in"
                Action {
                    text: "Accounts"
                    kind: "quiet"
                    glyph: "person"
                    onClicked: hikari.navigate("accounts")
                }
            }
        }
        BodyText {
            visible: !(Hikari.status?.stores || []).length
            text: Hikari.daemonState === "live" ? "No store engines are reporting." : "Store sign-ins appear once the daemon answers."
            muted: true
        }
    }

    SectionTitle { text: "Links and references"; index: 3; total: 3 }
    Panel {
        spacingInside: 0
        SettingRow {
            Layout.fillWidth: true
            first: true
            title: "GitHub"
            detail: "github.com/dodo986"
            Action {
                text: "Open"
                kind: "quiet"
                glyph: "open_in_new"
                onClicked: Hikari.openUrl("https://github.com/dodo986")
            }
        }
        SettingRow {
            Layout.fillWidth: true
            title: "Lithic"
            detail: "The Ryoku design language this window wears"
            Action {
                text: "Open"
                kind: "quiet"
                glyph: "open_in_new"
                onClicked: Hikari.openUrl("https://github.com/Ryoku-dev/ryoku")
            }
        }
        SettingRow {
            Layout.fillWidth: true
            title: "hikari status"
            detail: "The same reading from a terminal"
            IconButton {
                accessibleName: "Copy hikari status"
                glyph: "content_copy"
                onClicked: { Hikari.copy("hikari status"); hikari.notify("Command copied") }
            }
        }
    }
    Panel {
        BodyText { text: "Lithic: geometric chamfered surfaces, mineral colour semantics and printed engineering sheet layout." }
        BodyText { text: "Heroic Games Launcher: store behaviour, launch pipeline and settings semantics." }
        BodyText { text: "OptiScaler: upscaling and frame generation integration, implemented clean-room." }
    }
}