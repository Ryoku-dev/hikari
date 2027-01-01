import QtQuick
import QtQuick.Layouts
import QtQuick.Dialogs
import Lithic
import ".."
import "mods"

// The mods workspace modeled closely on ryofiles' Folio layout: a clean left
// games sheet with instant search and quiet hover-washed rows separated by a
// single hairline from the right staging sheet (DrawerHead + ruled mod table).
// Only configured games auto-select on open so unowned titles never trigger
// errors or infinite spinners.
PageView {
    id: page

    property var status: null
    property var games: []
    property var library: []
    property var account: null
    property var job: null
    property string error: ""
    property string logLine: ""
    property string authUrl: ""
    property int revision: 0
    property var profiles: ({})
    property string selectedId: ""
    property var waiting: null
    property bool pollInFlight: false
    property bool loading: false
    property bool loaded: false
    property bool captureLogin: false

    // Expose the game list search so Ctrl+K, Ctrl+F and '/' focus it directly
    readonly property alias pageSearch: gameList.searchField

    // a var so a test can watch the links that leave the window
    property var openExternal: url => Hikari.openUrl(url)

    readonly property var game: games.find(g => g.id === selectedId) ?? null
    readonly property bool busy: !!job
    readonly property int readyCount: games.filter(g => g.configured).length
    readonly property bool splitPane: width >= 820
    // capture only: reach the browse, files dialog and key dialog states
    readonly property string captureState: hikari.capturing ? Lithic.environment("HIKARI_CAPTURE_STATE") : ""

    sectionItems: [{name: Lithic.tr("Games"), item: workspaceGrid}]

    function refresh() { refreshMods() }

    function say(text, action) { hikari.notify(text, action ? Lithic.tr("Undo") : "", action) }
    function fail(message) {
        error = Hikari.say(message)
        hikari.notify(Lithic.tr("Mods error: %1").arg(Hikari.say(message)))
    }

    function profileOf(g) {
        return profiles[g.id] ?? g.deployed_profile ?? (g.profiles[0] ?? "")
    }

    function refreshMods() {
        if (!loaded) loading = true
        let left = 4
        let broken = false
        let notified = false
        const reportOnce = message => {
            broken = true
            error = Hikari.say(message)
            if (!notified) {
                notified = true
                hikari.notify(Lithic.tr("Mods error: %1").arg(Hikari.say(message)))
            }
        }
        const settle = () => {
            if (--left > 0) return
            loading = false
            loaded = true
            if (!broken) error = ""
        }
        Hikari.call("mods.status", {}, result => { status = result; settle() },
            message => { reportOnce(message); settle() })
        Hikari.call("mods.games", {}, result => {
            games = result.games ?? []
            // Only auto-select a game that is actually configured; never pick
            // an unowned title like games[0] ("7 Days to Die") and error on it.
            if (!selectedId && games.length > 0) {
                const first = games.find(g => g.configured)
                if (first) selectedId = first.id
            }
            settle()
        }, message => { reportOnce(message); settle() })
        Hikari.call("mods.account", {}, result => {
            account = result
            if ((captureState === "browse" || captureState === "files") && result && !result.stored && !captureLogin) {
                captureLogin = true
                Hikari.call("mods.login", {}, null, message => fail(message))
            }
            settle()
        }, message => { reportOnce(message); settle() })
        // Covers and ownership matching for the game list; a failed read leaves glyphs.
        Hikari.call("library.list", {}, result => { library = result.games ?? []; settle() },
            () => settle())
    }

    // The query carries a short lived download key, so the url is never rebuilt from parts.
    function parseNxm(raw) {
        if (!raw || !/^nxm:\/\//i.test(raw)) return null
        const path = raw.slice("nxm://".length).split("?")[0]
        const parts = path.split("/").filter(part => part.length > 0)
        if (parts.length < 5 || parts[1].toLowerCase() !== "mods" || parts[3].toLowerCase() !== "files") return null
        const domain = parts[0]
        const modId = Number(parts[2])
        const fileId = Number(parts[4] ?? 0)
        if (domain === "" || !isFinite(modId) || modId <= 0) return null
        return {domain: domain, modId: modId, fileId: isFinite(fileId) ? fileId : 0, url: raw}
    }

    function handleLink(raw) {
        const link = parseNxm(raw)
        if (!link) return
        Hikari.call("mods.games", {}, result => {
            const domain = (link.domain || "").toLowerCase()
            const match = (result.games ?? []).find(g => (g.nexus_domain || "").toLowerCase() === domain)
            if (!match) {
                hikari.notify(Lithic.tr("No game in the backend matches %1").arg(link.domain))
                return
            }
            hikari.navigate("mods/" + encodeURIComponent(match.id))
            if (!match.configured) {
                fail(Lithic.tr("Set the game folder for %1 before installing Nexus links.").arg(match.name))
                return
            }
            const req = {game: match.id, url: link.url}
            const prof = page.profileOf(match)
            if (prof) req.profile = prof
            if (waiting && waiting.gameId === match.id && waiting.modId === link.modId
                    && (!waiting.fileId || !link.fileId || waiting.fileId === link.fileId)) {
                waiting = null
            }
            Hikari.call("mods.install", req, null, message => fail(message))
            refreshMods()
        }, message => {
            hikari.pendingLink = raw
            fail(message)
        })
    }

    function consumeLink() {
        if (!hikari.pendingLink) return
        const link = hikari.pendingLink
        hikari.pendingLink = ""
        handleLink(link)
    }

    function setFolder(g) {
        folderPick.target = g
        folderPick.open()
    }

    function configureFolder(g, path) {
        if (!g || !path) return
        Hikari.call("mods.configure", {game: g.id, path: path}, result => {
            if (result.problems && result.problems.length > 0) fail(result.problems.map(p => Hikari.say(p)).join("; "))
            else {
                say(Lithic.tr("%1: Folder saved").arg(g.name))
                error = ""
            }
            refreshMods()
        }, message => fail(message))
    }

    function setStaging(g) {
        if (!g || !g.configured || !g.path) return
        stagingPick.target = g
        stagingPick.open()
    }

    function configureStaging(g, staging) {
        if (!g || !g.path || !staging) return
        Hikari.call("mods.configure", {game: g.id, path: g.path, staging: staging}, result => {
            if (result.problems && result.problems.length > 0) fail(result.problems.map(p => Hikari.say(p)).join("; "))
            else {
                say(Lithic.tr("%1: Staging folder saved").arg(g.name))
                error = ""
            }
            refreshMods()
        }, message => fail(message))
    }

    function installFile(file) {
        if (!game) return
        if (!account || !account.stored) {
            fail(Lithic.tr("Sign in to Nexus before installing files."))
            Hikari.call("mods.account", {}, result => { account = result }, () => {})
            return
        }
        filesDialog.close()
        const target = {game: game.id, profile: profileOf(game)}
        const domain = game.nexus_domain ?? ""
        if (!account.premium) {
            if (!domain) {
                fail(Lithic.tr("This game has no Nexus domain, so the file page cannot be opened."))
                return
            }
            openExternal("https://www.nexusmods.com/" + domain + "/mods/" + filesDialog.modId
                + "?tab=files&file_id=" + file.file_id)
            waiting = {gameId: game.id, profile: target.profile, modId: filesDialog.modId,
                       fileId: file.file_id, label: file.name}
            return
        }
        Hikari.call("mods.install", Object.assign({}, target, {mod_id: filesDialog.modId, file_id: file.file_id}),
            () => say(Lithic.tr("Downloading %1").arg(file.name)),
            message => fail(message))
    }

    function pollIntervalFor(ticks) {
        if (ticks < 5) return 3000
        if (ticks < 12) return 6000
        if (ticks < 24) return 10000
        return 15000
    }

    function pollDownload() {
        if (!waiting || pollInFlight) return
        pollInFlight = true
        pollTimer.stop()
        pollTimer.ticks += 1
        pollTimer.elapsedMs += pollTimer.interval
        const w = waiting
        Hikari.call("mods.downloads", {game: w.gameId, profile: "", mod_id: w.modId, file_id: w.fileId}, result => {
            pollInFlight = false
            if (!waiting || waiting !== w) return
            pollTimer.errors = 0
            if (result.found) {
                waiting = null
                Hikari.call("mods.install", {game: w.gameId, profile: w.profile, archive: result.found},
                    null, message => fail(message))
            } else if (pollTimer.ticks >= 300 || pollTimer.elapsedMs >= 900000) {
                waiting = null
                fail(Lithic.tr("Nothing arrived from the browser in 15 minutes; retry from the open Nexus tab if needed."))
            } else {
                pollTimer.interval = pollIntervalFor(pollTimer.ticks)
                pollTimer.restart()
            }
        }, message => {
            pollInFlight = false
            if (!waiting || waiting !== w) return
            pollTimer.errors += 1
            if (pollTimer.errors >= 5 || pollTimer.ticks >= 300 || pollTimer.elapsedMs >= 900000) {
                waiting = null
                fail(message)
            } else {
                pollTimer.interval = pollIntervalFor(pollTimer.ticks + pollTimer.errors)
                pollTimer.restart()
            }
        })
    }

    onWaitingChanged: {
        pollTimer.stop()
        pollInFlight = false
        pollTimer.ticks = 0
        pollTimer.elapsedMs = 0
        pollTimer.errors = 0
        pollTimer.interval = pollIntervalFor(0)
        if (waiting) pollTimer.restart()
    }

    Timer {
        id: pollTimer
        objectName: "pollTimer"
        interval: 3000
        repeat: false
        property int ticks: 0
        property int elapsedMs: 0
        property int errors: 0
        onTriggered: page.pollDownload()
    }

    Timer {
        interval: 600
        running: (page.captureState === "browse" || page.captureState === "profile") && page.loaded
        onTriggered: page.contentY = Math.max(0, page.contentHeight - page.height)
    }

    Connections {
        target: hikari
        function onSubpageChanged() {
            page.selectedId = decodeURIComponent(hikari.subpage)
            // Back on the plain mods route, select the first configured game
            // if one exists; never jump to an unconfigured title.
            if (!page.selectedId && page.games.length > 0) {
                const first = page.games.find(g => g.configured)
                if (first) page.selectedId = first.id
            }
        }
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name === "mods.progress") page.job = data
            else if (name === "mods.log") { if (data && data.line) page.logLine = data.line }
            else if (name === "mods.auth_url") {
                if (data && data.url) {
                    page.authUrl = data.url
                }
            } else if (name === "mods.done") {
                page.job = null
                page.authUrl = ""
                page.logLine = ""
                if (data && (data.ok || data.mod)) { page.revision += 1; page.refreshMods() }
                if (data && !data.ok && data.error) page.error = Hikari.say(data.error)
            } else if (name === "daemon.state") {
                if (data.state === "live") {
                    page.consumeLink()
                    page.refreshMods()
                }
            }
        }
    }

    Component.onCompleted: {
        selectedId = decodeURIComponent(hikari.subpage)
        if (Hikari.daemonState === "live") {
            consumeLink()
            refreshMods()
        }
        if (captureState === "key") keyDialog.open()
    }

    PageHeader {
        lead: Lithic.tr("Stage files cleanly before deploy.")
        facts: page.status ? [
            {label: Lithic.tr("Backend"), value: page.status.available ? Lithic.tr("%1 ready").arg(page.readyCount) : Lithic.tr("Backend offline"), lit: page.status.available},
            {label: "Nexus", value: page.account?.stored ? (page.account.user || Lithic.tr("Connected")) : Lithic.tr("Not linked")}
        ] : []

        Action {
            text: Lithic.tr("Refresh")
            kind: "quiet"
            glyph: "refresh"
            onClicked: page.refreshMods()
        }
    }

    Slab {
        visible: !!page.status && !page.status.available
        tone: "attention"
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: Lithic.tr("Modding backend unavailable"); typeRole: "title" }
            BodyText { text: (page.status && page.status.reason) || ""; muted: true }
            BodyText {
                text: Lithic.tr("Hikari installs the Python packages inside its isolated tools directory once.")
                muted: true
            }
            Action {
                text: Lithic.tr("Set up backend")
                primary: true
                enabled: !page.busy
                onClicked: Hikari.call("mods.setup", {}, null, message => page.fail(message))
            }
        }
    }

    Slab {
        visible: !!page.waiting
        tone: "attention"
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: Lithic.tr("Waiting for browser download"); typeRole: "title" }
            BodyText { text: page.waiting ? page.waiting.label : ""; muted: true }
            BodyText {
                text: Lithic.tr("Click Mod Manager download on the open Nexus page; Hikari installs it once downloaded.")
                muted: true
            }
            Action { text: Lithic.tr("Cancel"); kind: "quiet"; onClicked: page.waiting = null }
        }
    }

    JobPanel {
        objectName: "pageJobPanel"
        job: page.game ? null : page.job
        lastLog: page.logLine
        authUrl: page.authUrl
    }

    Slab {
        visible: !!page.error
        tone: "failed"
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: page.game ? Lithic.tr("Action failed") : Lithic.tr("Backend message"); typeRole: "title" }
            BodyText { text: page.error }
            Action { text: Lithic.tr("Dismiss"); kind: "quiet"; onClicked: page.error = "" }
        }
    }

    Waiting { objectName: "modsLoading"; active: page.loading; text: Lithic.tr("Reading mods"); Layout.fillWidth: true }

    // Folio Split Workbench (ryofiles-inspired): borderless left games rail
    // divided by a single 1px hairline from the right staging sheet.
    Item {
        id: workspaceGrid
        visible: !page.loading
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        implicitHeight: page.splitPane
            ? Math.max(gameList.implicitHeight, rightPane.implicitHeight, Math.max(460, page.height - 200))
            : gameList.implicitHeight + LithicTokens.space.s4 + rightPane.implicitHeight

        GameList {
            id: gameList
            x: 0
            y: 0
            width: page.splitPane ? 316 : workspaceGrid.width
            height: page.splitPane ? workspaceGrid.height : implicitHeight
            games: page.games
            library: page.library
            status: page.status
            selectedId: page.selectedId
            onOpenGame: g => hikari.navigate("mods/" + encodeURIComponent(g.id))
            onSetFolder: g => page.setFolder(g)
        }

        // Single hairline divider between the two Folio sheets
        Rectangle {
            visible: page.splitPane
            x: gameList.width + Math.round(LithicTokens.space.s3 / 2)
            y: 0
            width: 1
            height: workspaceGrid.height
            color: hikari.tone.guide
        }

        Rectangle {
            visible: !page.splitPane
            x: 0
            y: gameList.height + Math.round(LithicTokens.space.s2)
            width: workspaceGrid.width
            height: 1
            color: hikari.tone.guide
        }

        ColumnLayout {
            id: rightPane
            x: page.splitPane ? gameList.width + LithicTokens.space.s3 + 1 : 0
            y: page.splitPane ? 0 : gameList.height + LithicTokens.space.s4
            width: page.splitPane ? Math.max(0, workspaceGrid.width - x) : workspaceGrid.width
            spacing: LithicTokens.space.s3

            Empty {
                visible: !page.game
                Layout.fillWidth: true
                Layout.topMargin: page.splitPane ? LithicTokens.space.s6 : LithicTokens.space.s2
                glyph: "extension"
                title: Lithic.tr("Pick a game to manage mods")
                body: page.readyCount > 0
                    ? Lithic.tr("Select a configured game from the list to deploy profiles or browse Nexus.")
                    : Lithic.tr("Search the games list to find an installed title and link its game folder.")
            }

            GameView {
                objectName: "gameView"
                visible: !!page.game
                game: page.game
                profile: page.game ? page.profileOf(page.game) : ""
                account: page.account
                job: page.job
                logLine: page.logLine
                authUrl: page.authUrl
                revision: page.revision
                busy: page.busy
                captureState: page.captureState
                onNote: (text, action) => page.say(text, action)
                onFailed: message => page.fail(message)
                onOpenMod: (modId, name) => filesDialog.openFor(modId, name)
                onApiKeyRequested: keyDialog.open()
                onSetFolderRequested: page.setFolder(page.game)
                onSetStagingRequested: page.setStaging(page.game)
                onProfileSelected: profile => {
                    page.profiles = Object.assign({}, page.profiles, {[page.game.id]: profile})
                }
                onSignedOut: {
                    page.account = {stored: false, premium: false}
                    page.refreshMods()
                }
            }
        }
    }

    FolderDialog {
        id: folderPick
        objectName: "folderPick"
        property var target: null
        title: Lithic.tr("Choose the game folder")
        onAccepted: {
            const path = Hikari.localPath(selectedFolder)
            if (!path) { hikari.notify(Lithic.tr("Only local folders can be selected.")); return }
            page.configureFolder(target, path)
        }
    }

    FolderDialog {
        id: stagingPick
        objectName: "stagingPick"
        property var target: null
        title: Lithic.tr("Choose the mod staging folder")
        onAccepted: {
            const path = Hikari.localPath(selectedFolder)
            if (!path) { hikari.notify(Lithic.tr("Only local folders can be selected.")); return }
            page.configureStaging(target, path)
        }
    }

    ModFilesDialog {
        id: filesDialog
        objectName: "filesDialog"
        game: page.game ? page.game.id : ""
        busy: page.busy
        onInstallRequested: file => page.installFile(file)
    }

    NexusKeyDialog {
        id: keyDialog
        objectName: "keyDialog"
        onStored: page.refreshMods()
        onFailed: message => page.fail(message)
    }
}
