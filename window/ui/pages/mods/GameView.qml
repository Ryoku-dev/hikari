import QtQuick
import QtQuick.Layouts
import QtQuick.Dialogs
import Lithic
import "../.."

// One game's mod work: the header with deploy and restore, the running job,
// available updates, and the Installed / Browse Nexus tabs.
ColumnLayout {
    id: view

    property var game: null
    property string profile: ""
    property var account: null
    property var job: null
    property string logLine: ""
    property string authUrl: ""
    property int revision: 0
    property bool busy: false
    property string captureState: ""

    signal note(string text, var action)
    signal failed(string message)
    signal openMod(int modId, string name)
    signal apiKeyRequested()
    signal setFolderRequested()
    signal profileSelected(string profile)
    signal signedOut()

    property int tabIndex: 0
    property var installed: null
    property var updates: null
    property bool ready: false
    readonly property string targetKey: (game ? game.id : "") + "/" + profile

    Layout.fillWidth: true
    Layout.minimumWidth: 0
    spacing: LithicTokens.space.s4

    function loadInstalled() {
        if (!game) return
        Hikari.call("mods.installed", {game: game.id, profile: profile},
            result => installed = result,
            error => { installed = null; view.failed(error) })
    }

    function loadUpdates() {
        if (!game) return
        if (!game.configured) { updates = null; return }
        Hikari.call("mods.updates", {game: game.id, profile: profile},
            result => updates = result,
            () => updates = null)
    }

    function load() { loadInstalled(); loadUpdates() }

    Component.onCompleted: {
        load()
        ready = true
        if (captureState === "browse" || captureState === "files") tabIndex = 1
    }
    // A finished job bumps the revision; the lists read before it are stale.
    onRevisionChanged: if (ready) load()
    onTargetKeyChanged: if (ready) { installed = null; updates = null; load() }

    function deploy() {
        Hikari.call("mods.deploy", {game: game.id, profile: profile},
            () => view.note(Lithic.tr("Deploying profile: %1").arg(game.name + " · " + profile), null),
            error => view.failed(error))
    }

    function update(row) {
        Hikari.call("mods.update", {game: game.id, profile: profile, name: row.mod},
            () => view.note(Lithic.tr("Updating %1").arg(row.mod), null),
            error => view.failed(error))
    }

    FileDialog {
        id: archivePick
        title: Lithic.tr("Choose a mod archive")
        onAccepted: {
            const path = Hikari.localPath(selectedFile)
            if (!path || !view.game) return
            Hikari.call("mods.install", {game: view.game.id, profile: view.profile, archive: path},
                () => view.note(Lithic.tr("Installing mod archive"), null),
                error => view.failed(error))
        }
    }

    Slab {
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        tone: view.job ? "becoming"
            : view.game && view.game.deploy_active ? "alive"
            : view.game && view.game.configured ? "" : "attention"
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label {
                text: view.game ? view.game.name : ""
                typeRole: "title"
                Layout.fillWidth: true
            }
            BodyText {
                muted: true
                text: view.game
                    ? [view.game.nexus_domain ? "nexusmods.com/" + view.game.nexus_domain : Lithic.tr("No Nexus domain linked"),
                       view.game.path || Lithic.tr("Folder not set")].filter(Boolean).join(" · ")
                    : ""
            }
            Flow {
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2
                Claim { visible: !!(view.game && view.game.deploy_active); tone: "alive"; text: Lithic.tr("Deployed") }
                Claim { visible: !!(view.game && !view.game.configured); tone: "attention"; text: Lithic.tr("Needs folder") }
                Label { typeRole: "mono"; inkRole: "fg2"; text: view.profile || Lithic.tr("No profile") }
            }
            Flow {
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2
                Action {
                    text: view.game && view.game.deploy_active ? Lithic.tr("Deploy again") : Lithic.tr("Deploy")
                    primary: true
                    glyph: "build"
                    enabled: !view.busy && !!view.game && view.game.configured
                    onClicked: view.deploy()
                }
                Action {
                    text: Lithic.tr("Install archive")
                    kind: "line"
                    enabled: !view.busy && !!view.game && view.game.configured
                    onClicked: archivePick.open()
                }
                Action {
                    visible: !!view.game && !view.game.configured
                    text: Lithic.tr("Set folder")
                    onClicked: view.setFolderRequested()
                }
                Action {
                    visible: !!view.game && view.game.deploy_active
                    text: Lithic.tr("Restore")
                    kind: "quiet"
                    enabled: !view.busy
                    onClicked: Hikari.call("mods.restore", {game: view.game.id}, null, error => view.failed(error))
                }
            }
            RowLayout {
                visible: !!(view.account && view.account.stored)
                Layout.fillWidth: true
                Label {
                    typeRole: "caption"
                    inkRole: "fg2"
                    text: view.account && view.account.user ? Lithic.tr("Nexus: %1").arg(view.account.user) : Lithic.tr("Nexus connected")
                    Layout.fillWidth: true
                }
                Action {
                    text: Lithic.tr("Sign out")
                    kind: "quiet"
                    onClicked: Hikari.call("mods.logout", {}, () => view.signedOut(), error => view.failed(error))
                }
            }
        }
    }

    JobPanel {
        job: view.job
        lastLog: view.logLine
        authUrl: view.authUrl
    }

    Slab {
        visible: !!view.updates && (view.updates.updates ?? []).length > 0
        tone: "attention"
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: Lithic.tr("Mod updates available"); typeRole: "title" }
            Repeater {
                model: view.updates ? view.updates.updates ?? [] : []
                delegate: SettingRow {
                    required property var modelData
                    Layout.fillWidth: true
                    title: modelData.mod
                    detail: modelData.installed_version + " -> " + modelData.latest_version
                    Action {
                        text: Lithic.tr("Update")
                        enabled: !view.busy
                        onClicked: view.update(modelData)
                    }
                }
            }
        }
    }

    Tabs {
        Layout.fillWidth: true
        model: [{label: Lithic.tr("Installed")}, {label: Lithic.tr("Browse Nexus")}]
        currentIndex: view.tabIndex
        accessibleName: Lithic.tr("Mod views")
        onActivated: index => view.tabIndex = index
    }

    InstalledTab {
        visible: view.tabIndex === 0
        game: view.game
        profile: view.profile
        installed: view.installed
        busy: view.busy
        onReloadRequested: view.loadInstalled()
        onUpdatesLoaded: updates => view.updates = updates
        onFailed: message => view.failed(message)
        onNote: (text, action) => view.note(text, action)
        onProfileSelected: profile => view.profileSelected(profile)
    }

    BrowseTab {
        objectName: "browseTab"
        visible: view.tabIndex === 1
        game: view.game
        account: view.account
        autoOpenFirst: view.captureState === "files"
        onOpenMod: mod => view.openMod(mod.mod_id, mod.name)
        onApiKeyRequested: view.apiKeyRequested()
        onFailed: message => view.failed(message)
    }
}