import QtQuick
import QtQuick.Layouts
import QtQuick.Dialogs
import Lithic
import ".."
import "mods"

// The mods page: the backend's games, one game's profiles and Nexus browse,
// and the nxm:// link the desktop handed the window. The daemon owns every
// write; this page only calls RPCs and follows the mods events.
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
    property bool loading: false
    property bool loaded: false
    property bool captureLogin: false

    // a var so a test can watch the links that leave the window
    property var openExternal: url => Hikari.openUrl(url)

    readonly property var game: games.find(g => g.id === selectedId) ?? null
    readonly property bool busy: !!job
    readonly property int readyCount: games.filter(g => g.configured).length
    // capture only: reach the browse, files dialog and key dialog states
    readonly property string captureState: hikari.capturing ? Lithic.environment("HIKARI_CAPTURE_STATE") : ""

    sectionItems: [{name: Lithic.tr("Games"), item: gamesHead}].concat(game ? [{name: game.name, item: gameHead}] : [])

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
        const settle = () => {
            if (--left > 0) return
            loading = false
            loaded = true
            if (!broken) error = ""
        }
        Hikari.call("mods.status", {}, result => { status = result; settle() },
            message => { broken = true; fail(message); settle() })
        Hikari.call("mods.games", {}, result => {
            games = result.games ?? []
            if (!selectedId && games.length > 0) {
                const first = games.find(g => g.configured) ?? games[0]
                selectedId = first.id
            }
            settle()
        }, message => { broken = true; fail(message); settle() })
        Hikari.call("mods.account", {}, result => {
            account = result
            if ((captureState === "browse" || captureState === "files") && result && !result.stored && !captureLogin) {
                captureLogin = true
                Hikari.call("mods.login", {})
            }
            settle()
        }, message => { broken = true; fail(message); settle() })
        // Covers for the game list; a failed read just leaves the glyphs.
        Hikari.call("library.list", {}, result => { library = result.games ?? []; settle() },
            () => settle())
    }
    // The query carries a short lived download key, so the url is never rebuilt from parts.
    function parseNxm(raw) {
        if (!raw.startsWith("nxm://")) return null
        const path = raw.slice("nxm://".length).split("?")[0]
        const parts = path.split("/").filter(part => part.length > 0)
        if (parts.length < 5 || parts[1] !== "mods" || parts[3] !== "files") return null
        const domain = parts[0]
        const modId = Number(parts[2])
        const fileId = Number(parts[4] ?? 0)
        if (domain === "" || !isFinite(modId) || modId <= 0) return null
        return {domain: domain, modId: modId, fileId: isFinite(fileId) ? fileId : 0, url: raw}
    }

    // The job starts before the page shows, so the reader lands on what they asked for.
    function handleLink(raw) {
        const link = parseNxm(raw)
        if (!link) return
        Hikari.call("mods.games", {}, result => {
            const match = (result.games ?? []).find(g => g.nexus_domain === link.domain)
            if (!match) {
                hikari.notify(Lithic.tr("No game in the backend matches %1").arg(link.domain))
                return
            }
            hikari.navigate("mods/" + encodeURIComponent(match.id))
            Hikari.call("mods.install", {game: match.id, url: link.url})
            refreshMods()
        }, message => {
            // Keep the link for the next live transition instead of losing it.
            hikari.pendingLink = raw
            fail(message)
        })
    }

    // A cold daemon can outlast the call retries, so the link is consumed
    // only once the daemon is live, here or on the live event below.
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
            else say(Lithic.tr("%1: Folder saved").arg(g.name))
            refreshMods()
        }, message => fail(message))
    }

    function installFile(file) {
        if (!game) return
        filesDialog.close()
        const target = {game: game.id, profile: profileOf(game)}
        const domain = game.nexus_domain ?? ""
        if (account && !account.premium) {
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

    function pollDownload() {
        if (!waiting) return
        pollTimer.ticks += 1
        const w = waiting
        Hikari.call("mods.downloads", {game: w.gameId, profile: "", mod_id: w.modId, file_id: w.fileId}, result => {
            if (!waiting) return
            if (result.found) {
                waiting = null
                Hikari.call("mods.install", {game: w.gameId, profile: w.profile, archive: result.found},
                    null, message => fail(message))
            } else if (pollTimer.ticks >= 300) {
                waiting = null
                fail(Lithic.tr("Nothing arrived from the browser in 15 minutes; retry from the open Nexus tab if needed."))
            }
        }, message => { waiting = null; fail(message) })
    }

    Timer {
        id: pollTimer
        objectName: "pollTimer"
        interval: 3000
        repeat: true
        running: !!page.waiting
        property int ticks: 0
        onRunningChanged: ticks = 0
        onTriggered: page.pollDownload()
    }

    // capture only: the browse results and the modlist sit below the fold
    Timer {
        interval: 600
        running: (page.captureState === "browse" || page.captureState === "profile") && page.loaded
        onTriggered: page.contentY = Math.max(0, page.contentHeight - page.height)
    }

    Connections {
        target: hikari
        function onSubpageChanged() {
            page.selectedId = decodeURIComponent(hikari.subpage)
            // Back on the plain mods route, keep the first game open as the
            // web list does, instead of dropping to the empty pane.
            if (!page.selectedId && page.games.length > 0) {
                const first = page.games.find(g => g.configured) ?? page.games[0]
                page.selectedId = first.id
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
                    if (!hikari.capturing) page.openExternal(data.url)
                }
            } else if (name === "mods.done") {
                page.job = null
                page.authUrl = ""
                page.logLine = ""
                if (data && data.ok) { page.revision += 1; page.refreshMods() }
                else if (data && data.error) page.error = Hikari.say(data.error)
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
        stateLine: page.status
            ? (page.status.available ? Lithic.tr("%1 ready").arg(page.readyCount) : Lithic.tr("Backend offline"))
            : ""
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
                onClicked: Hikari.call("mods.setup", {})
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

    // A job can run with no game selected (the one-time backend setup), so
    // its progress and Cancel stay reachable here too; the game view owns
    // the panel once a game is open.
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

    SectionTitle { id: gamesHead; text: Lithic.tr("Games"); index: 1; total: page.game ? 2 : 1 }

    Waiting { objectName: "modsLoading"; active: page.loading; text: Lithic.tr("Reading mods"); Layout.fillWidth: true }

    GameList {
        visible: !page.loading
        games: page.games
        library: page.library
        status: page.status
        selectedId: page.selectedId
        onOpenGame: g => hikari.navigate("mods/" + encodeURIComponent(g.id))
        onSetFolder: g => page.setFolder(g)
    }

    Empty {
        visible: !page.loading && !page.game
        Layout.fillWidth: true
        glyph: "extension"
        title: Lithic.tr("Pick a game to manage mods")
        body: Lithic.tr("Select a configured game above to deploy profiles or browse Nexus.")
    }

    SectionTitle {
        id: gameHead
        visible: !!page.game
        text: page.game ? page.game.name : ""
        index: 2
        total: 2
    }

    GameView {
        objectName: "gameView"
        visible: !!page.game && !page.loading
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
        onProfileSelected: profile => {
            page.profiles = Object.assign({}, page.profiles, {[page.game.id]: profile})
        }
        onSignedOut: {
            page.account = {stored: false, premium: false}
            page.refreshMods()
        }
    }

    FolderDialog {
        id: folderPick
        objectName: "folderPick"
        property var target: null
        title: Lithic.tr("Choose the game folder")
        onAccepted: page.configureFolder(target, Hikari.localPath(selectedFolder))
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