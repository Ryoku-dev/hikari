import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// The Mods page on a local fake bridge: loading, the game groups, deploy and
// the job events, toggle and uninstall, browse and the files dialog, the API
// key dialog, the folder configure call, and the nxm:// link hand-off.
TestCase {
    id: testCase
    name: "ModsPage"
    when: windowShown
    property string initialPage: "mods"
    property string initialLink: ""
    property var openedUrls: []

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property string copied: ""
        property bool holdMods: false
        property var held: []
        property bool signedIn: false
        property bool premium: false
        property bool backendAvailable: true
        property bool gamesEmpty: false
        property bool onlyUnconfigured: false
        property bool daemonDown: false
        property bool morePages: false
        property string failMethod: ""
        property bool filesEmpty: false
        property string downloadsFound: ""
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()

        readonly property var gamesFixture: [
            {id: "skyrim_se", name: "Skyrim Special Edition", configured: true, path: "/games/Skyrim",
             profiles: ["default", "vanilla-plus"], nexus_domain: "skyrimspecialedition", deploy_active: false},
            {id: "cyberpunk_2077", name: "Cyberpunk 2077", configured: true, path: "/games/Cyberpunk",
             profiles: ["default", "modded"], nexus_domain: "cyberpunk2077", deploy_active: true, deployed_profile: "default"},
            {id: "baldurs_gate_3", name: "Baldur's Gate 3", configured: false, profiles: [],
             nexus_domain: "baldursgate3", store: "steam", deploy_active: false}
        ]
        readonly property var installedFixture: [
            {name: "SkyUI", enabled: true},
            {name: "USSEP", enabled: false}
        ]
        readonly property var browseFixture: [
            {mod_id: 12604, name: "SkyUI", author: "SkyUI Team", version: "5.2", downloads: 41000000,
             endorsements: 480000, updated: "2026-03-11T18:30:00Z", summary: "A better interface.", adult: false}
        ]
        readonly property var filesFixture: [
            {file_id: 1, name: "SkyUI", version: "5.2", category: "MAIN", size: "12.4 MB",
             uploaded: "2026-03-11", primary: true},
            {file_id: 2, name: "SkyUI old", version: "5.1", category: "ARCHIVED", size: "11 MB",
             uploaded: "2025-01-01"}
        ]

        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (daemonDown) { response(id, "", "hikarid is not answering"); return }
            if (method === "daemon.status") {
                response(id, JSON.stringify({version: "0.9.4", stores: []}), "")
                return
            }
            if (method.startsWith("mods.") && holdMods) {
                held = held.concat([[id, method, params]])
                return
            }
            answer(id, method, params)
        }
        function answer(id, method, params) {
            const p = JSON.parse(params)
            if (failMethod === method) { response(id, "", "the backend said no"); return }
            switch (method) {
            case "mods.status":
                response(id, JSON.stringify({available: backendAvailable, python: "demo", source: "demo",
                                             reason: backendAvailable ? "" : "Python is missing"}), "")
                return
            case "mods.games":
                response(id, JSON.stringify({games: gamesEmpty ? []
                    : onlyUnconfigured ? [
                        {id: "7dtd", name: "7 Days to Die", configured: false, profiles: [], nexus_domain: "7daystodie", store: "steam", deploy_active: false},
                        {id: "elden_ring", name: "Elden Ring", configured: false, profiles: [], nexus_domain: "eldenring", store: "steam", deploy_active: false}
                    ]
                    : gamesFixture}), "")
                return
            case "mods.account":
                response(id, JSON.stringify({stored: signedIn, premium: premium, user: signedIn ? "tester" : ""}), "")
                return
            case "library.list":
                response(id, JSON.stringify({games: [{id: "skyrim_se", store: "steam",
                    title: "Skyrim Special Edition", artwork: {cover: "/art/skyrim.png"}}]}), "")
                return
            case "mods.installed":
                response(id, JSON.stringify({game: p.game, profile: p.profile || "default", mods: installedFixture}), "")
                return
            case "mods.updates":
                response(id, JSON.stringify({updates: [{mod: "SkyUI", mod_id: 12604, installed_version: "5.1",
                                                        latest_version: "5.2", file_id: 1, file_name: "skyui.zip", url: ""}]}), "")
                return
            case "mods.browse":
                response(id, JSON.stringify({game: p.game, page: p.page, more: morePages, results: browseFixture}), "")
                return
            case "mods.files":
                response(id, JSON.stringify({mod: browseFixture[0], files: filesEmpty ? [] : filesFixture}), "")
                return
            case "mods.toggle":
                response(id, JSON.stringify({name: p.name, enabled: false}), "")
                return
            case "mods.health":
                response(id, JSON.stringify({findings: [{id: "x", severity: "error", mod: "SKSE",
                                                         detail: "skse64_loader.exe is missing", fixable: true}], broken: 1}), "")
                return
            case "mods.missing":
                response(id, JSON.stringify({missing: [{mod: "TweakXL", mod_id: 4197,
                                                        needs: [{mod_id: 2380, name: "RED4ext"},
                                                                {mod_id: 1, name: "Something", external: true}]}]}), "")
                return
            case "mods.repair":
                response(id, JSON.stringify({job: "", detail: "nothing a redeploy would fix"}), "")
                return
            case "mods.downloads":
                response(id, JSON.stringify({found: downloadsFound}), "")
                return
            case "mods.configure":
                response(id, JSON.stringify(p.path === "/bad"
                    ? {configured: false, problems: ["not a game folder"]}
                    : {configured: true, problems: []}), "")
                return
            case "mods.nexus":
                signedIn = true
                response(id, JSON.stringify({stored: true}), "")
                return
            case "mods.login":
                signedIn = true
                response(id, JSON.stringify({job: "signing in"}), "")
                return
            case "mods.logout":
                signedIn = false
                response(id, JSON.stringify({stored: false}), "")
                return
            default:
                response(id, JSON.stringify({job: method}), "")
            }
        }
        function releaseMods() {
            const list = held
            held = []
            list.forEach(h => answer(h[0], h[1], h[2]))
        }
        function copy(text) { copied = text }
        function localPath(url) { return String(url).replace("file://", "") }
    }

    Component { id: app; Frame.Main { width: 1200; height: 800 } }

    function init() {
        Frame.Hikari.bridge = nativeBridge
        Frame.Hikari.pending.clear()
        Frame.Hikari.serial = 0
        Frame.Hikari.generation = 0
        Frame.Hikari.daemonState = "offline"
        Frame.Hikari.daemonError = ""
        Frame.Hikari.status = null
        Frame.Hikari.version = ""
        Frame.Hikari.updateInfo = null
        Frame.Hikari.modsJob = null
        Lib.LibraryData.games = []
        Lib.LibraryData.installs = {}
        Lib.LibraryData.running = {}
        Lib.LibraryData.loaded = false
        Lib.LibraryData.loading = false
        Lib.LibraryData.refreshing = false
        Lib.LibraryData.error = ""
        Lib.LibraryData.covers = ({})
        Lib.LibraryData.coverPending = ({})
        Lib.LibraryData.coverQueue = []
        Lib.LibraryData.coverQueued = ({})
        Lib.LibraryData.coverFlushScheduled = false
        nativeBridge.calls = []
        nativeBridge.copied = ""
        nativeBridge.holdMods = false
        nativeBridge.held = []
        nativeBridge.signedIn = false
        nativeBridge.premium = false
        nativeBridge.backendAvailable = true
        nativeBridge.gamesEmpty = false
        nativeBridge.onlyUnconfigured = false
        nativeBridge.daemonDown = false
        nativeBridge.morePages = false
        nativeBridge.failMethod = ""
        nativeBridge.filesEmpty = false
        nativeBridge.downloadsFound = ""
        initialLink = ""
        openedUrls = []
    }

    function each(item, visit) {
        visit(item)
        for (const child of item.children) each(child, visit)
    }
    function findText(root, text) {
        let found = null
        each(root, item => { if (!found && item.text === text) found = item })
        return found
    }
    function findButton(root, text) {
        let found = null
        each(root, item => {
            if (!found && item.text === text && typeof item.clicked === "function") found = item
        })
        return found
    }
    function findToggle(root, name) {
        let found = null
        each(root, item => {
            if (!found && item.Accessible && item.Accessible.name === name
                && typeof item.toggled === "function") found = item
        })
        return found
    }
    function findDialog(win, name) {
        return findChild(win, name) || findChild(win.contentItem, name)
    }
    function callCount(method) {
        return nativeBridge.calls.filter(c => c[0] === method).length
    }
    function lastParams(method) {
        const hits = nativeBridge.calls.filter(c => c[0] === method)
        return hits.length ? JSON.parse(hits[hits.length - 1][1]) : null
    }
    function openMods() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "live"}))
        return win
    }
    function waitGames(win) {
        tryVerify(() => findText(win.contentItem, "Skyrim Special Edition"), 5000)
    }
    function modsPage(win) {
        const stage = findChild(win.contentItem, "stage")
        return stage.item
    }

    function test_gameListShowsLibraryCover() {
        const win = openMods()
        waitGames(win)
        const skyrim = findButton(win.contentItem, "Skyrim Special Edition")
        verify(skyrim)
        tryVerify(() => findChild(skyrim, "modGameArt"), 5000)
        compare(findChild(skyrim, "modGameArt").game.id, "skyrim_se")
        const cyberpunk = findButton(win.contentItem, "Cyberpunk 2077")
        verify(!findChild(cyberpunk, "modGameArt"), "a game without library art keeps the glyph")
        win.close()
    }

    function test_loadingThenGameGroups() {
        nativeBridge.holdMods = true
        const win = openMods()
        const loading = findChild(win.contentItem, "modsLoading")
        verify(loading)
        verify(loading.active, "the first read shows no waiting state")
        nativeBridge.holdMods = false
        nativeBridge.releaseMods()
        waitGames(win)
        verify(!loading.active)
        verify(findText(win.contentItem, "Deployed"))
        verify(findText(win.contentItem, "Ready to mod"))
        verify(findText(win.contentItem, "Needs folder"))
        verify(findText(win.contentItem, "Cyberpunk 2077"))
        // the first configured game is selected without a route change
        const view = findChild(win.contentItem, "gameView")
        verify(view)
        compare(view.game.id, "skyrim_se")
        tryVerify(() => findText(win.contentItem, "USSEP"), 5000)
        verify(findButton(win.contentItem, "Deploy"))
        win.close()
    }

    function test_emptyGames() {
        nativeBridge.gamesEmpty = true
        const win = openMods()
        tryVerify(() => findText(win.contentItem, "No moddable titles detected"), 5000)
        verify(findText(win.contentItem, "Installed supported titles appear here automatically."))
        win.close()
    }

    function test_backendOfflineSetup() {
        nativeBridge.backendAvailable = false
        const win = openMods()
        tryVerify(() => findButton(win.contentItem, "Set up backend"), 5000)
        verify(findText(win.contentItem, "Python is missing"))
        verify(findText(win.contentItem, "Backend offline"))
        findButton(win.contentItem, "Set up backend").clicked()
        compare(callCount("mods.setup"), 1)
        win.close()
    }

    function test_errorAndDismiss() {
        nativeBridge.failMethod = "mods.games"
        const win = openMods()
        tryVerify(() => findText(win.contentItem, "the backend said no"), 5000)
        verify(findText(win.contentItem, "Backend message"))
        findButton(win.contentItem, "Dismiss").clicked()
        tryVerify(() => !findText(win.contentItem, "the backend said no"))
        win.close()
    }

    function test_deployJobEventsAndRefresh() {
        const win = openMods()
        waitGames(win)
        tryVerify(() => findButton(win.contentItem, "Deploy"), 5000)
        findButton(win.contentItem, "Deploy").clicked()
        compare(lastParams("mods.deploy").game, "skyrim_se")
        compare(lastParams("mods.deploy").profile, "default")
        nativeBridge.daemonEvent("mods.progress", JSON.stringify({job: "j", game: "skyrim_se",
            phase: "deploying", current: 2, total: 6, message: "staging files"}))
        tryVerify(() => findText(win.contentItem, "deploying 2/6"))
        nativeBridge.daemonEvent("mods.log", JSON.stringify({line: "step done"}))
        tryVerify(() => findText(win.contentItem, "step done"))
        const gamesBefore = callCount("mods.games")
        const installedBefore = callCount("mods.installed")
        nativeBridge.daemonEvent("mods.done", JSON.stringify({job: "j", game: "skyrim_se", ok: true}))
        tryVerify(() => callCount("mods.games") > gamesBefore, 5000)
        tryVerify(() => callCount("mods.installed") > installedBefore, 5000)
        tryVerify(() => !findText(win.contentItem, "deploying 2/6"))
        win.close()
    }

    function test_failedJobShowsError() {
        const win = openMods()
        waitGames(win)
        nativeBridge.daemonEvent("mods.done", JSON.stringify({job: "j", ok: false, error: "deploy broke"}))
        tryVerify(() => findText(win.contentItem, "deploy broke"))
        verify(findText(win.contentItem, "Action failed"))
        win.close()
    }

    function test_jobPanelWithoutGame() {
        nativeBridge.gamesEmpty = true
        const win = openMods()
        tryVerify(() => findText(win.contentItem, "No moddable titles detected"), 5000)
        nativeBridge.daemonEvent("mods.progress", JSON.stringify({job: "j", game: "",
            phase: "setting up", current: 0, total: 0, message: "installing packages"}))
        const panel = findChild(win.contentItem, "pageJobPanel")
        verify(panel, "no job panel while no game is selected")
        tryVerify(() => panel.visible)
        verify(findText(panel, "setting up 0/0"))
        findButton(panel, "Cancel").clicked()
        compare(callCount("mods.cancel"), 1)
        // with a game open the game view owns the panel instead
        nativeBridge.gamesEmpty = false
        nativeBridge.daemonEvent("mods.done", JSON.stringify({job: "j", ok: true}))
        waitGames(win)
        nativeBridge.daemonEvent("mods.progress", JSON.stringify({job: "j2", game: "skyrim_se",
            phase: "deploying", current: 1, total: 2}))
        tryVerify(() => !panel.visible)
        verify(findText(win.contentItem, "deploying 1/2"))
        win.close()
    }

    function test_restoreDeployedGame() {
        const win = openMods()
        waitGames(win)
        const row = findButton(win.contentItem, "Cyberpunk 2077")
        verify(row)
        row.clicked()
        compare(win.subpage, "cyberpunk_2077")
        tryVerify(() => findButton(win.contentItem, "Deploy again"), 5000)
        const restore = findButton(win.contentItem, "Restore")
        verify(restore)
        restore.clicked()
        compare(lastParams("mods.restore").game, "cyberpunk_2077")
        win.close()
    }

    function test_toggleAndUninstall() {
        const win = openMods()
        waitGames(win)
        tryVerify(() => findToggle(win.contentItem, "Toggle SkyUI"), 5000)
        findToggle(win.contentItem, "Toggle SkyUI").click()
        tryVerify(() => callCount("mods.toggle") === 1)
        compare(lastParams("mods.toggle").name, "SkyUI")
        compare(lastParams("mods.toggle").game, "skyrim_se")
        // the toggle notice offers Undo, which toggles back
        const undo = findButton(win.contentItem, "Undo")
        verify(undo, "no Undo on the toggle notice")
        undo.clicked()
        tryVerify(() => callCount("mods.toggle") === 2)
        tryVerify(() => findButton(win.contentItem, "Uninstall"), 5000)
        const uninstall = findButton(win.contentItem, "Uninstall")
        verify(uninstall)
        uninstall.clicked()
        const question = findDialog(win, "confirmation")
        verify(question, "no confirm dialog for uninstall")
        tryVerify(() => question.opened)
        const confirm = findButton(question.contentItem, "Confirm")
        verify(confirm)
        confirm.clicked()
        tryVerify(() => callCount("mods.remove") === 1)
        compare(lastParams("mods.remove").name, "SkyUI")
        win.close()
    }

    function test_failedToggleRestoresSwitch() {
        const win = openMods()
        waitGames(win)
        tryVerify(() => findToggle(win.contentItem, "Toggle SkyUI"), 5000)
        const knob = findToggle(win.contentItem, "Toggle SkyUI")
        compare(knob.checked, true)
        nativeBridge.failMethod = "mods.toggle"
        knob.click()
        tryVerify(() => findText(win.contentItem, "Mods error: the backend said no"), 5000)
        // the row refetches and the switch shows the true state again
        tryVerify(() => {
            const k = findToggle(win.contentItem, "Toggle SkyUI")
            return k && k.checked === true
        }, 5000)
        win.close()
    }

    function test_undoTargetsTheToggledProfile() {
        const win = openMods()
        waitGames(win)
        tryVerify(() => findToggle(win.contentItem, "Toggle SkyUI"), 5000)
        findToggle(win.contentItem, "Toggle SkyUI").click()
        tryVerify(() => callCount("mods.toggle") === 1)
        // switch profile while the toast is up: Undo must still hit the first
        const picker = findChild(win.contentItem, "profilePicker")
        picker.currentIndex = 1
        picker.activated(1)
        tryVerify(() => lastParams("mods.installed").profile === "vanilla-plus", 5000)
        findButton(win.contentItem, "Undo").clicked()
        tryVerify(() => callCount("mods.toggle") === 2)
        compare(lastParams("mods.toggle").profile, "default")
        compare(lastParams("mods.toggle").game, "skyrim_se")
        win.close()
    }

    function test_undoWorksAfterLeavingMods() {
        const win = openMods()
        waitGames(win)
        tryVerify(() => findToggle(win.contentItem, "Toggle SkyUI"), 5000)
        findToggle(win.contentItem, "Toggle SkyUI").click()
        tryVerify(() => callCount("mods.toggle") === 1)
        win.navigate("library")
        // let the stage finish destroying the mods page before Undo runs
        wait(100)
        const undo = findButton(win.contentItem, "Undo")
        verify(undo, "the toggle notice must outlive the page")
        undo.clicked()
        tryVerify(() => callCount("mods.toggle") === 2)
        compare(lastParams("mods.toggle").profile, "default")
        compare(lastParams("mods.toggle").game, "skyrim_se")
        win.close()
    }

    function test_browseSignInSearchSortAndMore() {
        nativeBridge.morePages = true
        const win = openMods()
        waitGames(win)
        const view = findChild(win.contentItem, "gameView")
        view.tabIndex = 1
        const browse = findChild(win.contentItem, "browseTab")
        verify(browse)
        tryVerify(() => findText(browse, "Sign in to Nexus"), 5000)
        findButton(browse, "Sign in").clicked()
        compare(callCount("mods.login"), 1)
        nativeBridge.daemonEvent("mods.done", JSON.stringify({job: "signing in", ok: true}))
        tryVerify(() => callCount("mods.browse") >= 1, 5000)
        compare(lastParams("mods.browse").sort, "downloads")
        tryVerify(() => findText(browse, "SkyUI"), 5000)
        verify(findText(browse, "1 mod"))
        const search = findChild(browse, "nexusSearch")
        search.text = "skyui"
        findButton(browse, "Search").clicked()
        compare(lastParams("mods.browse").query, "skyui")
        const sort = findChild(browse, "nexusSort")
        sort.select(0)
        compare(lastParams("mods.browse").sort, "created")
        const more = findButton(browse, "Load more")
        verify(more, "no Load more while more is set")
        more.clicked()
        compare(lastParams("mods.browse").page, 1)
        win.close()
    }

    function test_browseSurvivesAccountRefresh() {
        nativeBridge.signedIn = true
        nativeBridge.morePages = true
        const win = openMods()
        waitGames(win)
        const view = findChild(win.contentItem, "gameView")
        view.tabIndex = 1
        const browse = findChild(win.contentItem, "browseTab")
        tryVerify(() => callCount("mods.browse") >= 1, 5000)
        const search = findChild(browse, "nexusSearch")
        search.text = "ui"
        findButton(browse, "Search").clicked()
        compare(lastParams("mods.browse").query, "ui")
        findButton(browse, "Load more").clicked()
        compare(lastParams("mods.browse").page, 1)
        tryVerify(() => browse.result && browse.result.results.length === 2, 5000)
        const before = callCount("mods.browse")
        // a finished job refreshes the account object; the results must stand
        nativeBridge.daemonEvent("mods.done", JSON.stringify({job: "j", ok: true}))
        tryVerify(() => callCount("mods.account") >= 2, 5000)
        compare(callCount("mods.browse"), before)
        compare(browse.result.results.length, 2)
        compare(search.text, "ui")
        win.close()
    }

    function test_filesDialogPremiumInstall() {
        nativeBridge.signedIn = true
        nativeBridge.premium = true
        const win = openMods()
        waitGames(win)
        const view = findChild(win.contentItem, "gameView")
        view.tabIndex = 1
        const browse = findChild(win.contentItem, "browseTab")
        tryVerify(() => findButton(browse, "SkyUI"), 5000)
        findButton(browse, "SkyUI").clicked()
        const dialog = findDialog(win, "filesDialog")
        verify(dialog)
        tryVerify(() => dialog.opened)
        tryVerify(() => callCount("mods.files") === 1, 5000)
        compare(lastParams("mods.files").mod_id, 12604)
        compare(lastParams("mods.files").game, "skyrim_se")
        tryVerify(() => findText(dialog.contentItem, "A better interface."), 5000)
        verify(findText(dialog.contentItem, "1 archived build hidden"))
        verify(!findText(dialog.contentItem, "SkyUI old"), "archived file shown before asking")
        findButton(dialog.contentItem, "Show archived").clicked()
        verify(findText(dialog.contentItem, "SkyUI old"))
        findButton(dialog.contentItem, "Install").clicked()
        tryVerify(() => callCount("mods.install") === 1)
        compare(lastParams("mods.install").mod_id, 12604)
        compare(lastParams("mods.install").file_id, 1)
        compare(lastParams("mods.install").profile, "default")
        tryVerify(() => !dialog.opened)
        win.close()
    }

    function test_filesDialogErrorAndEmpty() {
        nativeBridge.signedIn = true
        nativeBridge.premium = true
        nativeBridge.failMethod = "mods.files"
        const win = openMods()
        waitGames(win)
        const view = findChild(win.contentItem, "gameView")
        view.tabIndex = 1
        const browse = findChild(win.contentItem, "browseTab")
        tryVerify(() => findButton(browse, "SkyUI"), 5000)
        findButton(browse, "SkyUI").clicked()
        const dialog = findDialog(win, "filesDialog")
        tryVerify(() => dialog.opened && findText(dialog.contentItem, "the backend said no"), 5000)
        dialog.close()
        // an empty file list says so instead of showing rows
        nativeBridge.failMethod = ""
        nativeBridge.filesEmpty = true
        findButton(browse, "SkyUI").clicked()
        tryVerify(() => dialog.opened && findText(dialog.contentItem, "Nexus lists no files for this mod."), 5000)
        verify(!findButton(dialog.contentItem, "Install"))
        dialog.close()
        win.close()
    }

    function test_freeAccountWaitsForBrowser() {
        nativeBridge.signedIn = true
        nativeBridge.premium = false
        const win = openMods()
        waitGames(win)
        const page = modsPage(win)
        page.openExternal = url => { openedUrls = openedUrls.concat([url]) }
        const view = findChild(win.contentItem, "gameView")
        view.tabIndex = 1
        const browse = findChild(win.contentItem, "browseTab")
        tryVerify(() => findButton(browse, "SkyUI"), 5000)
        findButton(browse, "SkyUI").clicked()
        const dialog = findDialog(win, "filesDialog")
        tryVerify(() => dialog.opened && findText(dialog.contentItem, "Pick a file to download and install into this profile."), 5000)
        findButton(dialog.contentItem, "Install").clicked()
        compare(callCount("mods.install"), 0, "a free account must not download direct")
        compare(openedUrls.length, 1)
        verify(openedUrls[0].startsWith("https://www.nexusmods.com/skyrimspecialedition/mods/12604"))
        verify(page.waiting)
        verify(findText(win.contentItem, "Waiting for browser download"))
        // the poll finds the download and installs the archive
        nativeBridge.downloadsFound = "/downloads/skyui.zip"
        page.pollDownload()
        tryVerify(() => callCount("mods.install") === 1)
        compare(lastParams("mods.install").archive, "/downloads/skyui.zip")
        compare(lastParams("mods.install").profile, "default")
        tryVerify(() => !page.waiting)
        win.close()
    }

    function test_browserWaitTimesOut() {
        nativeBridge.signedIn = true
        const win = openMods()
        waitGames(win)
        const page = modsPage(win)
        page.waiting = {gameId: "skyrim_se", profile: "default", modId: 12604, fileId: 1, label: "SkyUI"}
        const timer = findChild(page, "pollTimer")
        timer.ticks = 299
        page.pollDownload()
        tryVerify(() => findText(win.contentItem,
            "Nothing arrived from the browser in 15 minutes; retry from the open Nexus tab if needed."), 5000)
        verify(!page.waiting)
        win.close()
    }

    function test_nxmLinkInstallsForMatchingGame() {
        initialLink = "nxm://skyrimspecialedition/mods/12604/files/1?key=k&expires=1"
        const win = openMods()
        tryVerify(() => callCount("mods.install") >= 1, 5000)
        const install = nativeBridge.calls.filter(c => c[0] === "mods.install")
            .map(c => JSON.parse(c[1])).find(p => p.url)
        verify(install, "no mods.install carrying the nxm url")
        compare(install.game, "skyrim_se")
        compare(install.url, initialLink)
        compare(win.subpage, "skyrim_se")
        compare(win.pendingLink, "", "the link must be consumed once")
        win.close()
    }

    function test_nxmLinkWaitsForLiveDaemon() {
        initialLink = "nxm://skyrimspecialedition/mods/12604/files/1?key=k&expires=1"
        nativeBridge.daemonDown = true
        const win = createTemporaryObject(app, testCase)
        verify(win)
        // the link waits: nothing is consumed while the daemon is down
        compare(win.pendingLink, initialLink)
        compare(callCount("mods.install"), 0)
        nativeBridge.daemonDown = false
        nativeBridge.failMethod = "mods.games"
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "live"}))
        tryVerify(() => callCount("mods.games") >= 1, 5000)
        compare(win.pendingLink, initialLink, "a failed read keeps the link for the next live")
        nativeBridge.failMethod = ""
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "live"}))
        tryVerify(() => callCount("mods.install") >= 1, 5000)
        compare(win.pendingLink, "")
        compare(win.subpage, "skyrim_se")
        win.close()
    }

    function test_nxmLinkWithoutMatchingGame() {
        initialLink = "nxm://unknowndomain/mods/1/files/2"
        const win = openMods()
        tryVerify(() => findText(win.contentItem, "No game in the backend matches unknowndomain"), 5000)
        compare(callCount("mods.install"), 0)
        win.close()
    }

    function test_apiKeyDialog() {
        const win = openMods()
        waitGames(win)
        const view = findChild(win.contentItem, "gameView")
        view.tabIndex = 1
        const browse = findChild(win.contentItem, "browseTab")
        tryVerify(() => findButton(browse, "Use API key"), 5000)
        findButton(browse, "Use API key").clicked()
        const dialog = findDialog(win, "keyDialog")
        tryVerify(() => dialog.opened)
        const store = findButton(dialog.contentItem, "Store key")
        verify(!store.enabled, "a short key must not store")
        const field = findChild(dialog.contentItem, "keyField")
        field.text = "short"
        verify(!store.enabled)
        field.text = "abcdefghij"
        // the actions row rebuilds when the key becomes valid; take the new plaque
        const ready = findButton(dialog.contentItem, "Store key")
        verify(ready.enabled)
        ready.clicked()
        tryVerify(() => callCount("mods.nexus") === 1)
        compare(lastParams("mods.nexus").action, "set")
        compare(lastParams("mods.nexus").key, "abcdefghij")
        tryVerify(() => !dialog.opened)
        win.close()
    }

    function test_checksAndUpdates() {
        const win = openMods()
        waitGames(win)
        tryVerify(() => findButton(win.contentItem, "Check health"), 5000)
        findButton(win.contentItem, "Check health").clicked()
        tryVerify(() => findText(win.contentItem, "Health issues found"), 5000)
        verify(findText(win.contentItem, "skse64_loader.exe is missing"))
        findButton(win.contentItem, "Requirements").clicked()
        tryVerify(() => findText(win.contentItem, "Missing dependencies"), 5000)
        verify(findText(win.contentItem, "Needs: RED4ext, Something (external)"))
        findButton(win.contentItem, "Repair").clicked()
        tryVerify(() => callCount("mods.repair") === 1)
        findButton(win.contentItem, "Check updates").clicked()
        tryVerify(() => findText(win.contentItem, "Mod updates available"), 5000)
        verify(findText(win.contentItem, "5.1 -> 5.2"))
        findButton(win.contentItem, "Update").clicked()
        compare(lastParams("mods.update").name, "SkyUI")
        win.close()
    }

    function test_profilePickerReloads() {
        const win = openMods()
        waitGames(win)
        const picker = findChild(win.contentItem, "profilePicker")
        verify(picker, "no profile picker for a two profile game")
        tryVerify(() => picker.visible, 5000)
        picker.activated(1)
        tryVerify(() => {
            const p = lastParams("mods.installed")
            return p && p.profile === "vanilla-plus"
        }, 5000)
        win.close()
    }

    function test_profilePickerFollowsGameSwitch() {
        const win = openMods()
        waitGames(win)
        const picker = findChild(win.contentItem, "profilePicker")
        tryVerify(() => picker.visible, 5000)
        // a real selection writes currentIndex inside the picker
        picker.currentIndex = 1
        picker.activated(1)
        tryVerify(() => lastParams("mods.installed").profile === "vanilla-plus", 5000)
        findButton(win.contentItem, "Cyberpunk 2077").clicked()
        // the picker must show game B's real profile, not game A's index
        tryVerify(() => {
            const p = findChild(win.contentItem, "profilePicker")
            return p && p.currentIndex === 0 && p.value === "default"
        }, 5000)
        win.close()
    }

    function test_plainModsRouteReselectsFirstGame() {
        const win = openMods()
        waitGames(win)
        win.navigate("mods/cyberpunk_2077")
        tryCompare(win, "subpage", "cyberpunk_2077")
        // the sidebar's Mods row goes back to the plain route
        win.navigate("mods")
        const page = modsPage(win)
        tryCompare(page, "selectedId", "skyrim_se")
        const view = findChild(win.contentItem, "gameView")
        verify(view.visible, "the empty pane replaced the first game's view")
        win.close()
    }

    function test_setFolderConfigures() {
        const win = openMods()
        waitGames(win)
        const page = modsPage(win)
        verify(findChild(page, "folderPick"), "no folder dialog on the page")
        findButton(win.contentItem, "Show").clicked()
        tryVerify(() => findButton(win.contentItem, "Set folder"), 5000)
        // the native folder dialog cannot be driven offscreen; the accepted
        // handler's call path is what the page owns
        page.configureFolder(page.games[2], "/games/bg3")
        tryVerify(() => callCount("mods.configure") === 1)
        compare(lastParams("mods.configure").game, "baldurs_gate_3")
        compare(lastParams("mods.configure").path, "/games/bg3")
        page.configureFolder(page.games[2], "/bad")
        // a successful refresh clears the error slot, so the problem reads on the notice
        tryVerify(() => findText(win.contentItem, "Mods error: not a game folder"), 5000)
        win.close()
    }

    function test_signOutRefreshes() {
        nativeBridge.signedIn = true
        const win = openMods()
        waitGames(win)
        tryVerify(() => findButton(win.contentItem, "Sign out"), 5000)
        verify(findText(win.contentItem, "Nexus: tester"))
        findButton(win.contentItem, "Sign out").clicked()
        tryVerify(() => callCount("mods.logout") === 1)
        tryVerify(() => {
            const button = findButton(win.contentItem, "Sign out")
            return !button || !button.visible
        }, 5000)
        win.close()
    }

    function test_browseRowShowsSummary() {
        nativeBridge.signedIn = true
        const win = openMods()
        waitGames(win)
        const view = findChild(win.contentItem, "gameView")
        view.tabIndex = 1
        const browse = findChild(win.contentItem, "browseTab")
        tryVerify(() => findChild(browse, "browseRow"), 5000)
        const row = findChild(browse, "browseRow")
        const summary = findChild(row, "browseSummary")
        verify(summary, "no summary label on the browse row")
        compare(summary.text, "A better interface.")
        verify(summary.visible)
        // without a summary the row keeps the standard height
        nativeBridge.browseFixture[0].summary = ""
        browse.search(0, true, "", browse.sorts[browse.sortIndex])
        tryVerify(() => {
            const r = findChild(browse, "browseRow")
            return r && !findChild(r, "browseSummary").visible
                && r.implicitHeight === Lithic.style.size.tabletHeight
        }, 5000)
        nativeBridge.browseFixture[0].summary = "A better interface."
        win.close()
    }

    function test_browseRowPictureOnlyWhenGiven() {
        nativeBridge.signedIn = true
        const win = openMods()
        waitGames(win)
        const view = findChild(win.contentItem, "gameView")
        view.tabIndex = 1
        const browse = findChild(win.contentItem, "browseTab")
        tryVerify(() => findButton(browse, "SkyUI"), 5000)
        // without a picture the row carries no leading slot at all
        let row = findChild(browse, "browseRow")
        verify(row, "no browse row")
        const slot = findChild(row, "browsePicture")
        verify(slot, "no picture slot part")
        verify(!slot.visible, "an empty leading slot is drawn without a picture")
        compare(findChild(row, "browseCopy").x, Lithic.style.size.tabletInsetLeft)
        // a picture the daemon gives is shown, and the copy moves behind it
        nativeBridge.browseFixture[0].picture_url = Qt.resolvedUrl("../../packaging/hikari.png").toString()
        browse.search(0, true, "", browse.sorts[browse.sortIndex])
        tryVerify(() => {
            const r = findChild(browse, "browseRow")
            return r && findChild(r, "browsePicture").visible
        }, 5000)
        row = findChild(browse, "browseRow")
        verify(findChild(row, "browseCopy").x > Lithic.style.size.tabletInsetLeft)
        delete nativeBridge.browseFixture[0].picture_url
        win.close()
    }

    function test_unconfiguredGamesDoNotAutoSelectOrError() {
        nativeBridge.onlyUnconfigured = true
        const win = openMods()
        tryVerify(() => findText(win.contentItem, "Needs folder"), 5000)
        const page = modsPage(win)
        // Must NOT auto-select 7 Days to Die or call mods.installed
        compare(page.selectedId, "")
        compare(callCount("mods.installed"), 0)
        compare(page.error, "")
        verify(findText(win.contentItem, "Pick a game to manage mods"))

        // Searching filters unconfigured games immediately and expands the list
        const search = findChild(win.contentItem, "modGamesSearch")
        verify(search)
        search.text = "elden"
        tryVerify(() => findText(win.contentItem, "Elden Ring"), 5000)
        verify(!findText(win.contentItem, "7 Days to Die"))

        // Opening an unconfigured game shows Set folder prompt, never errors or spins
        findButton(win.contentItem, "Elden Ring").clicked()
        tryVerify(() => findText(win.contentItem, "Game folder not set"), 5000)
        compare(callCount("mods.installed"), 0)
        compare(page.error, "")
        const profileWaiting = findChild(win.contentItem, "profileWaiting")
        verify(!profileWaiting || !profileWaiting.active, "unconfigured game must not spin Reading profile")
        win.close()
    }

    function test_staleModCallbacksAndTabStateDoNotLeakAcrossGames() {
        const win = openMods()
        waitGames(win)
        const view = findChild(win.contentItem, "gameView")
        tryVerify(() => findButton(win.contentItem, "Check health"), 5000)

        // Load health & missing findings for Skyrim SE first.
        findButton(win.contentItem, "Check health").clicked()
        tryVerify(() => findText(win.contentItem, "Health issues found"), 5000)
        findButton(win.contentItem, "Requirements").clicked()
        tryVerify(() => findText(win.contentItem, "Missing dependencies"), 5000)

        // Now hold in-flight requests for Skyrim SE, then switch to Cyberpunk 2077.
        nativeBridge.holdMods = true
        view.loadInstalled()
        view.loadUpdates()
        const staleCalls = nativeBridge.held.slice()
        verify(staleCalls.length >= 2)

        findButton(win.contentItem, "Cyberpunk 2077").clicked()
        tryVerify(() => view.game && view.game.id === "cyberpunk_2077", 5000)
        // Health and missing slabs from Skyrim SE must be hidden immediately.
        const healthLabel = findText(win.contentItem, "Health issues found")
        const missingLabel = findText(win.contentItem, "Missing dependencies")
        const isShown = item => {
            for (let it = item; it; it = it.parent) if (it.visible === false) return false
            return !!item
        }
        verify(!isShown(healthLabel), "Skyrim health leaked into Cyberpunk")
        verify(!isShown(missingLabel), "Skyrim requirements leaked into Cyberpunk")

        // Release Cyberpunk calls first, then the stale Skyrim responses.
        const cpCalls = nativeBridge.held.filter(h => JSON.parse(h[2]).game === "cyberpunk_2077")
        nativeBridge.held = []
        nativeBridge.holdMods = false
        for (const h of cpCalls) nativeBridge.answer(h[0], h[1], h[2])
        tryVerify(() => view.installed && view.installed.game === "cyberpunk_2077", 5000)
        for (const h of staleCalls) nativeBridge.answer(h[0], h[1], h[2])
        wait(50)
        compare(view.installed.game, "cyberpunk_2077", "stale Skyrim mods.installed overwrote Cyberpunk")
        win.close()
    }

    function test_browserPollHasInFlightGuardAndBackoff() {
        nativeBridge.signedIn = true
        const win = openMods()
        waitGames(win)
        const page = modsPage(win)
        const timer = findChild(page, "pollTimer")
        verify(timer)
        page.waiting = {gameId: "skyrim_se", profile: "default", modId: 12604, fileId: 1, label: "SkyUI"}
        compare(timer.interval, 3000)

        // Hold mods.downloads so the first poll stays in flight.
        nativeBridge.holdMods = true
        const before = callCount("mods.downloads")
        page.pollDownload()
        compare(callCount("mods.downloads"), before + 1)
        verify(page.pollInFlight)
        // A second overlapping trigger must NOT stack another mods.downloads RPC.
        page.pollDownload()
        compare(callCount("mods.downloads"), before + 1)

        // Release the held response with nothing found -> clears inFlight and keeps interval.
        nativeBridge.holdMods = false
        nativeBridge.releaseMods()
        tryVerify(() => !page.pollInFlight, 2000)
        compare(timer.interval, 3000)

        // After 5 empty polls, interval backs off to 6000ms.
        timer.ticks = 4
        page.pollDownload()
        tryVerify(() => !page.pollInFlight, 2000)
        compare(timer.interval, 6000)
        page.waiting = null
        win.close()
    }

    function test_nxmLinkMatchesDomainCaseInsensitively() {
        initialLink = "nxm://SkyrimSpecialEdition/mods/12604/files/1?key=k&expires=1"
        const win = openMods()
        tryVerify(() => callCount("mods.install") >= 1, 5000)
        const install = nativeBridge.calls.filter(c => c[0] === "mods.install")
            .map(c => JSON.parse(c[1])).find(p => p.url)
        verify(install, "mixed-case nxm:// link did not match nexus_domain")
        compare(install.game, "skyrim_se")
        compare(install.url, initialLink)
        win.close()
    }

    function test_modsAuthUrlDoesNotAutoOpenDuplicateTab() {
        const win = openMods()
        waitGames(win)
        const page = modsPage(win)
        page.openExternal = url => { openedUrls = openedUrls.concat([url]) }
        nativeBridge.daemonEvent("mods.auth_url", JSON.stringify({job: "j", url: "https://nexusmods.com/sso?id=1"}))
        compare(page.authUrl, "https://nexusmods.com/sso?id=1")
        compare(openedUrls.length, 0, "mods.auth_url must not auto-open a duplicate browser tab")
        win.close()
    }

    function test_nxmLinkUnconfiguredProfileAndClearsWaiting() {
        // 1. Unconfigured game must NOT call mods.install.
        initialLink = "nxm://baldursgate3/mods/99/files/1"
        const win = openMods()
        tryVerify(() => findText(win.contentItem, "Mods error: Set the game folder for Baldur's Gate 3 before installing Nexus links."), 5000)
        compare(callCount("mods.install"), 0)
        compare(win.subpage, "baldurs_gate_3")

        // 2. Configured game passes active profile and clears matching waiting state.
        const page = modsPage(win)
        page.profiles = {skyrim_se: "vanilla-plus"}
        page.waiting = {gameId: "skyrim_se", profile: "vanilla-plus", modId: 12604, fileId: 1, label: "SkyUI"}
        page.handleLink("NXM://skyrimspecialedition/mods/12604/files/1?key=k")
        tryVerify(() => callCount("mods.install") === 1, 5000)
        compare(lastParams("mods.install").profile, "vanilla-plus")
        compare(page.waiting, null)
        win.close()
    }

    function test_browserPollToleratesTransientErrorsAndUnauthInstallBlocked() {
        nativeBridge.signedIn = true
        const win = openMods()
        waitGames(win)
        const page = modsPage(win)
        page.openExternal = url => { openedUrls = openedUrls.concat([url]) }

        // Transient mods.downloads errors tolerated up to 5 consecutive times.
        page.waiting = {gameId: "skyrim_se", profile: "default", modId: 12604, fileId: 1, label: "SkyUI"}
        nativeBridge.failMethod = "mods.downloads"
        for (let i = 0; i < 4; ++i) {
            page.pollDownload()
            verify(!!page.waiting, "transient error " + (i + 1) + " should not cancel waiting")
        }
        page.pollDownload()
        compare(page.waiting, null, "5th consecutive error should cancel waiting")
        nativeBridge.failMethod = ""

        // When account is null, installFile must NOT route straight to mods.install.
        page.account = null
        page.installFile({file_id: 1, name: "SkyUI"})
        compare(callCount("mods.install"), 0)
        win.close()
    }

    function test_uninstallToastSaysUninstalling() {
        const win = openMods()
        waitGames(win)
        tryVerify(() => findButton(win.contentItem, "Uninstall"), 5000)
        findButton(win.contentItem, "Uninstall").clicked()
        const question = findDialog(win, "confirmation")
        tryVerify(() => question.opened)
        findButton(question.contentItem, "Confirm").clicked()
        tryVerify(() => findText(win.contentItem, "Uninstalling SkyUI..."), 5000)
        win.close()
    }

    function test_stagingFolderConfigures() {
        const win = openMods()
        waitGames(win)
        const page = modsPage(win)
        verify(findChild(page, "stagingPick"))
        verify(findButton(win.contentItem, "Staging folder"))
        page.configureStaging(page.games[0], "/games/skyrim-staging")
        tryVerify(() => callCount("mods.configure") === 1)
        compare(lastParams("mods.configure").game, "skyrim_se")
        compare(lastParams("mods.configure").path, "/games/Skyrim")
        compare(lastParams("mods.configure").staging, "/games/skyrim-staging")
        win.close()
    }

    function test_modsDoneRefreshesOnPartialModSuccess() {
        const win = openMods()
        waitGames(win)
        const page = modsPage(win)
        const revBefore = page.revision
        const gamesBefore = callCount("mods.games")
        nativeBridge.daemonEvent("mods.done", JSON.stringify({job: "j", game: "skyrim_se", ok: false, mod: "SkyUI", error: "deploy failed"}))
        tryVerify(() => page.revision === revBefore + 1, 5000)
        tryVerify(() => callCount("mods.games") > gamesBefore, 5000)
        compare(page.error, "deploy failed")
        win.close()
    }

    function test_filesDialogDiscardsStaleResponses() {
        nativeBridge.signedIn = true
        nativeBridge.premium = true
        const win = openMods()
        waitGames(win)
        const dialog = findDialog(win, "filesDialog")
        nativeBridge.holdMods = true
        dialog.openFor(100, "First Mod")
        tryVerify(() => nativeBridge.held.length === 1, 2000)
        const firstHeld = nativeBridge.held.slice()
        dialog.close()
        dialog.openFor(200, "Second Mod")
        tryVerify(() => nativeBridge.held.length === 2, 2000)
        const secondHeld = nativeBridge.held.slice(1)
        nativeBridge.holdMods = false
        nativeBridge.held = []

        // Answer second request first, then stale first request.
        nativeBridge.response(secondHeld[0][0], JSON.stringify({
            mod: {summary: "Second summary"}, files: [{file_id: 2, name: "Second File", category: "MAIN"}]
        }), "")
        nativeBridge.response(firstHeld[0][0], JSON.stringify({
            mod: {summary: "Stale summary"}, files: [{file_id: 1, name: "Stale File", category: "MAIN"}]
        }), "")
        wait(30)
        compare(dialog.summary, "Second summary")
        compare(dialog.files.length, 1)
        compare(dialog.files[0].name, "Second File")
        dialog.close()
        win.close()
    }
}