import QtQuick
import QtQuick.Layouts
import QtQuick.Dialogs
import Lithic
import "../.."

// Active game staging sheet modeled on ryofiles' DrawerHead + hairline-ruled
// workspace: crisp flat header (no heavy hero slab), quiet tool actions, thin
// update strip, and clean tabs. Never calls mods.installed on unconfigured
// games so they never show error banners or infinite spinners.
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
    signal setStagingRequested()
    signal profileSelected(string profile)
    signal signedOut()

    property int tabIndex: 0
    property var installed: null
    property var updates: null
    property bool ready: false
    property int _installedSeq: 0
    property int _updatesSeq: 0
    readonly property string targetKey: (game ? game.id : "") + "/" + profile

    Layout.fillWidth: true
    Layout.minimumWidth: 0
    spacing: LithicTokens.space.s3

    function loadInstalled() {
        const seq = ++_installedSeq
        if (!game || !game.configured) { installed = null; return }
        const key = targetKey
        Hikari.call("mods.installed", {game: game.id, profile: profile},
            result => { if (seq === _installedSeq && key === targetKey) installed = result },
            error => { if (seq === _installedSeq && key === targetKey) { installed = null; view.failed(error) } })
    }

    function loadUpdates() {
        const seq = ++_updatesSeq
        if (!game || !game.configured) { updates = null; return }
        const key = targetKey
        Hikari.call("mods.updates", {game: game.id, profile: profile},
            result => { if (seq === _updatesSeq && key === targetKey) updates = result },
            () => { if (seq === _updatesSeq && key === targetKey) updates = null })
    }

    function load() { loadInstalled(); loadUpdates() }

    Component.onCompleted: {
        load()
        ready = true
        if (captureState === "browse" || captureState === "files") tabIndex = 1
    }
    onRevisionChanged: if (ready) load()
    onTargetKeyChanged: if (ready) {
        installed = null
        updates = null
        load()
        if (!Lithic.reduceMotion && !hikari.capturing && view.game) {
            stagingIn.stop()
            view.opacity = 0.2
            stagingShift.y = 10
            stagingIn.start()
        }
    }
    onTabIndexChanged: {
        if (!ready || Lithic.reduceMotion || hikari.capturing || Lithic.style.id === "adwaita") return
        tabSlide.stop()
        tabContent.opacity = 0
        tabContentShift.x = tabIndex > 0 ? 18 : -18
        tabSlide.start()
    }

    transform: Translate { id: stagingShift; y: 0 }
    ParallelAnimation {
        id: stagingIn
        onStopped: { view.opacity = 1; stagingShift.y = 0 }
        NumberAnimation {
            target: view; property: "opacity"; to: 1
            duration: Lithic.duration(160); easing.type: Easing.OutCubic
        }
        NumberAnimation {
            target: stagingShift; property: "y"; to: 0
            duration: Lithic.duration(200); easing.type: Easing.OutCubic
        }
    }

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

    // ryofiles DrawerHead-inspired staging header: flat, sharp, hairline-ruled
    ColumnLayout {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s3

            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: 2
                RowLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    Label {
                        text: view.game ? view.game.name : ""
                        typeRole: "section"
                        elide: Text.ElideRight
                        maximumLineCount: 1
                    }
                    Claim { visible: !!(view.game && view.game.deploy_active); tone: "alive"; text: Lithic.tr("Deployed") }
                    Claim { visible: !!(view.game && !view.game.configured); tone: "attention"; text: Lithic.tr("Needs folder") }
                    Item { Layout.fillWidth: true }
                }
                RowLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    Label {
                        visible: !!(view.game && view.game.configured)
                        typeRole: "monoSm"
                        ink: Lithic.goldInk
                        stamp: true
                        text: view.profile || Lithic.tr("No profile")
                    }
                    Rectangle {
                        visible: !!(view.game && view.game.configured) && hikari.tone.engraved
                        width: 1
                        height: 10
                        color: hikari.tone.guideLit
                    }
                    Label {
                        Layout.fillWidth: true
                        typeRole: "caption"
                        inkRole: "fg3"
                        elide: Text.ElideMiddle
                        maximumLineCount: 1
                        text: view.game
                            ? [view.game.nexus_domain ? "nexusmods.com/" + view.game.nexus_domain : Lithic.tr("No Nexus domain linked"),
                               view.game.path || Lithic.tr("Folder not set")].filter(Boolean).join(" · ")
                            : ""
                    }
                }
            }

            RowLayout {
                visible: !!(view.account && view.account.stored)
                spacing: LithicTokens.space.s2
                Label {
                    typeRole: "caption"
                    inkRole: "fg2"
                    text: view.account && view.account.user ? Lithic.tr("Nexus: %1").arg(view.account.user) : Lithic.tr("Nexus connected")
                }
                Action {
                    text: Lithic.tr("Sign out")
                    kind: "quiet"
                    onClicked: {
                        const isKey = view.account && view.account.mode === "key"
                        Hikari.call(isKey ? "mods.nexus" : "mods.logout",
                            isKey ? {action: "clear"} : {},
                            () => view.signedOut(),
                            error => view.failed(error))
                    }
                }
            }
        }

        Flow {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2
            Action {
                visible: !!(view.game && view.game.configured)
                text: view.game && view.game.deploy_active ? Lithic.tr("Deploy again") : Lithic.tr("Deploy")
                primary: true
                glyph: "build"
                enabled: !view.busy
                onClicked: view.deploy()
            }
            Action {
                visible: !!(view.game && !view.game.configured)
                text: Lithic.tr("Set folder")
                primary: true
                glyph: "folder_open"
                onClicked: view.setFolderRequested()
            }
            Action {
                visible: !!(view.game && view.game.configured)
                text: Lithic.tr("Install archive")
                kind: "tonal"
                glyph: "archive"
                enabled: !view.busy
                onClicked: archivePick.open()
            }
            Action {
                visible: !!(view.game && view.game.configured)
                text: Lithic.tr("Staging folder")
                kind: "quiet"
                glyph: "folder_open"
                enabled: !view.busy
                onClicked: view.setStagingRequested()
            }
            Action {
                visible: !!(view.game && view.game.deploy_active)
                text: Lithic.tr("Restore")
                kind: "quiet"
                enabled: !view.busy
                onClicked: Hikari.call("mods.restore", {game: view.game.id}, null, error => view.failed(error))
            }
        }

        Rectangle {
            Layout.fillWidth: true
            height: 1
            color: hikari.tone.guide
        }
    }

    JobPanel {
        job: view.job
        lastLog: view.logLine
        authUrl: view.authUrl
    }

    // Compact ruled updates strip (no heavy box or accent bar)
    ColumnLayout {
        visible: !!view.updates && (view.updates.updates ?? []).length > 0
        Layout.fillWidth: true
        spacing: LithicTokens.space.s1
        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2
            Glyph { name: "update"; size: 15; ink: Lithic.amber }
            Label { text: Lithic.tr("Mod updates available"); typeRole: "label"; ink: Lithic.amber; Layout.fillWidth: true }
            Claim { tone: "attention"; text: String((view.updates?.updates ?? []).length) }
        }
        Repeater {
            model: view.updates ? view.updates.updates ?? [] : []
            delegate: RowLayout {
                required property var modelData
                Layout.fillWidth: true
                spacing: LithicTokens.space.s2
                Label {
                    Layout.fillWidth: true
                    text: modelData.mod
                    typeRole: "detail"
                    elide: Text.ElideRight
                }
                Label {
                    text: modelData.installed_version + " -> " + modelData.latest_version
                    typeRole: "monoSm"
                    inkRole: "fg3"
                }
                Action {
                    text: Lithic.tr("Update")
                    kind: "tonal"
                    enabled: !view.busy
                    onClicked: view.update(modelData)
                }
            }
        }
        Rectangle { Layout.fillWidth: true; height: 1; color: hikari.tone.guide }
    }

    Tabs {
        Layout.fillWidth: true
        model: [{label: Lithic.tr("Installed")}, {label: Lithic.tr("Browse Nexus")}]
        currentIndex: view.tabIndex
        accessibleName: Lithic.tr("Mod views")
        onActivated: index => view.tabIndex = index
    }

    ColumnLayout {
        id: tabContent
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        spacing: 0
        transform: Translate { id: tabContentShift; x: 0 }

        ParallelAnimation {
            id: tabSlide
            onStopped: { tabContent.opacity = 1; tabContentShift.x = 0 }
            NumberAnimation {
                target: tabContent; property: "opacity"; to: 1
                duration: Lithic.duration(150); easing.type: Easing.OutCubic
            }
            NumberAnimation {
                target: tabContentShift; property: "x"; to: 0
                duration: Lithic.duration(190); easing.type: Easing.OutCubic
            }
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
            onSetFolderRequested: view.setFolderRequested()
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
}
