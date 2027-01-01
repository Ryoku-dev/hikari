import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// The title page on a local fake bridge: loading, the hero actions, install
// progress, settings writes and rollback, the logs tab and the crash note.
// No test contacts the daemon or changes a real setting.
TestCase {
    id: testCase
    name: "GamePage"
    when: windowShown
    property string initialPage: "now"
    property string initialLink: ""

    property var fixture: ({})
    property var sourceOptions: []
    property bool holdGame: false
    property bool holdSettings: false
    property bool failSettings: false
    property bool failDryRun: false

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property string copied: ""
        property int heldSettingsId: -1
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            const p = JSON.parse(params)
            calls = calls.concat([[method, p]])
            if (method === "daemon.status") {
                response(id, JSON.stringify({version: "0.9.4", stores: []}), "")
                return
            }
            if (method === "library.get") {
                if (!testCase.holdGame) response(id, JSON.stringify(testCase.fixture), "")
                return
            }
            if (method === "game.settings.get") {
                if (testCase.holdSettings) { heldSettingsId = id; return }
                respondSettings(id)
                return
            }
            if (method === "game.settings.set") {
                if (testCase.failSettings) response(id, "", "settings boom")
                else response(id, JSON.stringify(p.settings), "")
                return
            }
            if (method === "game.launch_options") {
                response(id, JSON.stringify({options: [
                    {name: "Play", type: "basic"},
                    {name: "Alternate", type: "altExe", exe: "alt.exe"}
                ]}), "")
                return
            }
            if (method === "game.launch") {
                if (p.dry_run) {
                    if (testCase.failDryRun) response(id, "", "dry run broke")
                    else response(id, JSON.stringify({plan: {argv: ["/bin/game", "-x y"], env: {WINEPREFIX: "/p"}}}), "")
                } else {
                    response(id, JSON.stringify({state: "launching"}), "")
                }
                return
            }
            if (method === "game.install_info") {
                if (fixture.store === "sources") {
                    response(id, JSON.stringify({title: fixture.title, download_options: sourceOptions}), "")
                    return
                }
                response(id, JSON.stringify({title: fixture.title, version: "1.0",
                    download_size: 500000000, disk_size: 1200000000,
                    dlcs: [{id: "dlc1", title: "Soundtrack"}]}), "")
                return
            }
            if (method === "game.log") {
                response(id, JSON.stringify({store: p.store, id: p.id, running: false, exit_code: 0, lines: []}), "")
                return
            }
            if (method === "wine.versions") {
                response(id, JSON.stringify({versions: [
                    {name: "Proton 9", bin: "/p9", type: "proton", source: "hikari"},
                    {name: "System Wine", bin: "/usr/bin/wine", type: "wine", source: "system"}
                ]}), "")
                return
            }
            if (method === "wine.releases") {
                response(id, JSON.stringify({releases: [{tag: "v9.1", variant: "GE", size: 524288000}]}), "")
                return
            }
            if (method === "opti.status") {
                response(id, JSON.stringify({game_id: p.id, installed: false}), "")
                return
            }
            if (method === "opti.detect") {
                response(id, JSON.stringify({gpus: [{name: "Test GPU"}]}), "")
                return
            }
            response(id, "{}", "")
        }
        function respondSettings(id) {
            response(id, JSON.stringify({
                wine_version: {bin: "", name: "", type: "", source: ""},
                wine_prefix: "", target_exe: "", launcher_args: "", saves_path: "",
                show_mangohud: false, use_gamemode: false, enable_fsr: false,
                offline_mode: false, disable_umu: false, auto_install_dxvk: false,
                auto_install_vkd3d: false, auto_install_dxvk_nvapi: false,
                eac_runtime: false, battleye_runtime: false, enable_eos_overlay: false
            }), "")
        }
        function releaseSettings() {
            if (heldSettingsId < 0) return
            const id = heldSettingsId
            heldSettingsId = -1
            respondSettings(id)
        }
        function copy(text) { copied = text }
        function localPath(url) { return String(url).replace("file://", "") }
    }
    Component { id: app; Frame.Main { width: 1100; height: 760 } }

    function init() {
        Frame.Hikari.bridge = nativeBridge
        Frame.Hikari.pending.clear()
        Frame.Hikari.serial = 0
        Frame.Hikari.generation = 0
        Frame.Hikari.daemonState = "live"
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
        Lib.LibraryData.hubcapCovers = ({})
        nativeBridge.calls = []
        nativeBridge.copied = ""
        holdGame = false
        holdSettings = false
        failSettings = false
        failDryRun = false
        nativeBridge.heldSettingsId = -1
        sourceOptions = []
        fixture = {
            store: "epic", id: "Test Game", title: "Test Game", developer: "Demo Studio",
            installed: true, install_path: "/opt/games/test", platform: "Windows",
            version: "1.0", executable: "Game.exe", install_size: "2 GiB",
            runner: "legendary", source: "demo", can_run_offline: true
        }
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
    function findTextWith(root, part) {
        let found = null
        each(root, item => { if (!found && typeof item.text === "string" && item.text.indexOf(part) >= 0) found = item })
        return found
    }
    function shown(item) {
        for (let it = item; it; it = it.parent) if (it.visible === false) return false
        return true
    }
    function findButton(root, text) {
        let found = null
        each(root, item => {
            if (!found && item.text === text && typeof item.clicked === "function") found = item
        })
        return found
    }
    function callsTo(method) {
        return nativeBridge.calls.filter(c => c[0] === method).map(c => c[1])
    }
    function openGame(win, store, id) {
        win.navigate("game/" + (store || "epic") + "/" + encodeURIComponent(id || "Test Game"))
        const stage = findChild(win.contentItem, "stage")
        tryCompare(stage, "status", Loader.Ready)
        return stage.item
    }
    function confirmDialog(win, word) {
        const dialog = findChild(win.contentItem, "confirmation")
        verify(dialog, "no confirmation dialog opened")
        tryCompare(dialog, "visible", true)
        if (word) {
            let input = null
            each(dialog.contentItem, item => { if (!input && item.selectByMouse === true) input = item })
            verify(input, "no typed confirmation field")
            input.text = word
        }
        const go = findButton(win.contentItem, "Confirm")
        verify(go, "no Confirm action")
        go.clicked()
    }

    function test_loadsGameAndSpecs() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => page.game && page.game.title === "Test Game")
        compare(page.stateWord, "Installed")
        const play = findChild(win.contentItem, "heroPrimary")
        verify(play)
        compare(play.text, "Play")
        verify(findText(win.contentItem, "Specifications"))
        verify(findText(win.contentItem, "OptiScaler"))
        verify(findText(win.contentItem, "2 GiB"))
        win.close()
    }

    function test_loadingEmptyAndBack() {
        holdGame = true
        const win = createTemporaryObject(app, testCase)
        openGame(win)
        verify(findText(win.contentItem, "Loading title details"))
        const back = findButton(win.contentItem, "Back to Library")
        verify(back)
        back.clicked()
        compare(win.routeKey, "library")
        win.close()
    }

    function test_playStopAndLaunchOption() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        // pick the alternate entry, then Play carries it
        page.tab = 1
        const picker = findChild(win.contentItem, "optionPicker")
        verify(picker, "no launch option picker")
        picker.activated(1)
        compare(page.pickedOptionName, "Alternate")
        page.tab = 0
        findChild(win.contentItem, "heroPrimary").clicked()
        const launches = callsTo("game.launch").filter(p => !p.dry_run)
        compare(launches.length, 1)
        compare(launches[0].option.name, "Alternate")
        nativeBridge.daemonEvent("game.state", JSON.stringify({store: "epic", id: "Test Game", state: "playing", pid: 7}))
        tryCompare(page, "running", true)
        const stop = findChild(win.contentItem, "heroPrimary")
        compare(stop.text, "Stop")
        stop.clicked()
        compare(callsTo("game.stop").length, 1)
        nativeBridge.daemonEvent("game.state", JSON.stringify({store: "epic", id: "Test Game", state: "stopped"}))
        tryCompare(page, "running", false)
        compare(findChild(win.contentItem, "heroPrimary").text, "Play")
        win.close()
    }

    function test_favoriteToggles() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        findChild(win.contentItem, "heroFavorite").clicked()
        compare(page.game.favorite, true)
        const fav = callsTo("game.favorite")
        compare(fav.length, 1)
        compare(fav[0].favorite, true)
        win.close()
    }

    function test_installProgressAndCancel() {
        fixture.installed = false
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        verify(findChild(win.contentItem, "startInstall"), "no install panel for an uninstalled title")
        verify(findText(win.contentItem, "Optional add-ons"))
        // start the install in the folder the game record carries, as the web does
        findChild(win.contentItem, "startInstall").clicked()
        const installs = callsTo("game.install")
        compare(installs.length, 1)
        compare(installs[0].path, "/opt/games/test")
        compare(installs[0].platform, "Windows")
        nativeBridge.daemonEvent("install.progress", JSON.stringify({store: "epic", id: "Test Game", state: "downloading", percent: 42, bytes: "500MB"}))
        tryVerify(() => page.installProgress && page.installProgress.percent === 42)
        const cancel = findChild(win.contentItem, "heroPrimary")
        compare(cancel.text, "Cancel install")
        cancel.clicked()
        compare(callsTo("game.install.cancel").length, 1)
        fixture.installed = true
        nativeBridge.daemonEvent("install.progress", JSON.stringify({store: "epic", id: "Test Game", state: "done", percent: 100}))
        tryVerify(() => page.game.installed)
        tryCompare(findChild(win.contentItem, "heroPrimary"), "text", "Play")
        win.close()
    }

    function test_installProgressSeededWhenOpenedMidJob() {
        fixture.installed = false
        const win = createTemporaryObject(app, testCase)
        // the job runs while the title page is closed, on Now
        nativeBridge.daemonEvent("install.progress", JSON.stringify({store: "epic", id: "Test Game", state: "downloading", percent: 42, bytes: "500MB"}))
        const page = openGame(win)
        tryVerify(() => page.installProgress && page.installProgress.percent === 42)
        compare(page.stateWord, "Installing")
        compare(findChild(win.contentItem, "heroPrimary").text, "Cancel install")
        fixture.installed = true
        win.close()
    }

    function test_headerNamesTheTitle() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        // The title shows once, in the hero slab; the frame draws no second
        // heading above it, and the running head names the game like the web
        // sheet ("STORE · Title"), never the raw id or the route's "Title".
        const heading = findChild(win.contentItem, "pageHeading")
        tryCompare(heading, "visible", false)
        const place = findChild(win.contentItem, "mastheadPlace")
        tryCompare(place, "text", "EPIC · Test Game")
        verify(findText(win.contentItem, "Test Game"))
        compare(findChild(win.contentItem, "gameHeader").stateLine, "")
        win.close()
    }

    function test_settingsNoticeOffersUndo() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        page.tab = 1
        const hud = findChild(win.contentItem, "switch_show_mangohud")
        verify(hud, "no MangoHud switch")
        hud.checked = true
        hud.toggled()
        tryVerify(() => callsTo("game.settings.set").length === 1)
        const undo = findButton(win.contentItem, "Undo")
        verify(undo, "no Undo on the settings notice")
        undo.clicked()
        tryVerify(() => callsTo("game.settings.set").length === 2)
        compare(callsTo("game.settings.set")[1].settings.show_mangohud, false)
        win.close()
    }

    function test_settingsTabWritesAndRollsBack() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        page.tab = 1
        const hud = findChild(win.contentItem, "switch_show_mangohud")
        verify(hud, "no MangoHud switch")
        hud.checked = true
        hud.toggled()
        tryVerify(() => callsTo("game.settings.set").length === 1)
        const writes = callsTo("game.settings.set")
        compare(writes[0].settings.show_mangohud, true)
        tryVerify(() => page.settings.show_mangohud === true)
        // a failed write puts the field back
        failSettings = true
        hud.checked = false
        hud.toggled()
        tryVerify(() => callsTo("game.settings.set").length === 2)
        tryVerify(() => page.settings.show_mangohud === true)
        win.close()
    }

    function test_settingsTabWaitsForSettings() {
        holdSettings = true
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        page.tab = 1
        const loading = findText(win.contentItem, "Loading per-title settings...")
        verify(loading, "no loading slab while settings are null")
        verify(shown(loading))
        const hud = findChild(win.contentItem, "switch_show_mangohud")
        verify(hud, "no MangoHud switch")
        // a row click while settings are null must not throw or write
        let row = hud
        while (row && typeof row.activated !== "function") row = row.parent
        verify(row, "no switch row")
        row.activated()
        compare(callsTo("game.settings.set").length, 0)
        nativeBridge.releaseSettings()
        tryVerify(() => !!page.settings)
        verify(!shown(loading), "the loading slab must hide once settings arrive")
        hud.checked = true
        hud.toggled()
        tryVerify(() => callsTo("game.settings.set").length === 1)
        win.close()
    }

    function test_settingsDraftsSurviveTabSwitch() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        page.tab = 1
        const exe = findChild(win.contentItem, "exeField")
        verify(exe)
        exe.text = "/draft/exe"
        exe.textEdited()
        verify(findChild(win.contentItem, "applyExe").visible)
        // an unrelated settings reload keeps the unapplied edit
        page.applySettings({launcher_args: "-console"}, "")
        tryVerify(() => page.settings.launcher_args === "-console")
        compare(page.exeDraft, "/draft/exe")
        page.tab = 0
        page.tab = 1
        const again = findChild(win.contentItem, "exeField")
        compare(again.text, "/draft/exe")
        verify(findChild(win.contentItem, "applyExe").visible)
        win.close()
    }

    function test_pathApplyVisibleWhileTyping() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        page.tab = 1
        const prefix = findChild(win.contentItem, "prefixField")
        verify(prefix)
        prefix.forceActiveFocus()
        prefix.text = "/new/prefix"
        prefix.textEdited()
        // Apply shows while the field is still focused, no click-away needed
        verify(prefix.activeFocus)
        verify(findChild(win.contentItem, "applyPrefix").visible)
        findChild(win.contentItem, "applyPrefix").clicked()
        tryVerify(() => callsTo("game.settings.set").some(p => p.settings.wine_prefix === "/new/prefix"))
        win.close()
    }

    function test_winePickerAndProtonDownload() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        page.tab = 1
        const picker = findChild(win.contentItem, "winePicker")
        verify(picker, "no compatibility picker")
        tryVerify(() => picker.options.length === 3)
        picker.activated(1)
        tryVerify(() => callsTo("game.settings.set").length === 1)
        const writes = callsTo("game.settings.set")
        compare(writes.length, 1)
        compare(writes[0].settings.wine_version.bin, "/p9")
        compare(writes[0].settings.wine_version.type, "proton")
        findChild(win.contentItem, "getProton").clicked()
        const downloads = callsTo("wine.download")
        compare(downloads.length, 1)
        compare(downloads[0].tag, "v9.1")
        win.close()
    }

    function test_pathApplyAndSavesSync() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        page.tab = 1
        const exe = findChild(win.contentItem, "exeField")
        verify(exe)
        exe.text = "/new/exe"
        exe.textEdited()
        const apply = findChild(win.contentItem, "applyExe")
        verify(apply.visible)
        apply.clicked()
        tryVerify(() => callsTo("game.settings.set").length >= 1)
        const writes = callsTo("game.settings.set")
        compare(writes[writes.length - 1].settings.target_exe, "/new/exe")
        findChild(win.contentItem, "downloadSaves").clicked()
        const syncs = callsTo("game.saves.sync")
        compare(syncs.length, 1)
        compare(syncs[0].direction, "download")
        findChild(win.contentItem, "uploadSaves").clicked()
        compare(callsTo("game.saves.sync")[1].direction, "upload")
        win.close()
    }

    function test_logsTabDryRunAndCopy() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        page.tab = 2
        tryVerify(() => callsTo("game.launch").some(p => p.dry_run))
        const copy = findChild(win.contentItem, "copyCommand")
        verify(copy, "no copy action for the dry run")
        copy.clicked()
        compare(nativeBridge.copied, "/bin/game '-x y'")
        // the error state reads the daemon's answer
        failDryRun = true
        page.refresh()
        tryVerify(() => findText(win.contentItem, "dry run broke"))
        win.close()
    }

    function test_logsPlanRefreshesOnGameReload() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        page.tab = 2
        tryVerify(() => callsTo("game.launch").some(p => p.dry_run))
        const before = callsTo("game.launch").filter(p => p.dry_run).length
        // an update finishing reloads the game; the open plan must follow
        fixture.version = "2.0"
        nativeBridge.daemonEvent("library.changed", JSON.stringify({store: "epic", updated: ["Test Game"]}))
        tryVerify(() => callsTo("game.launch").filter(p => p.dry_run).length > before)
        win.close()
    }

    function test_crashNoteOpensLogs() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        nativeBridge.daemonEvent("game.state", JSON.stringify({store: "epic", id: "Test Game", state: "crashed", error: "it died"}))
        tryCompare(page, "crashed", true)
        compare(page.stateWord, "Exited unexpectedly")
        const view = findButton(win.contentItem, "View logs")
        verify(view, "no crash note with View logs")
        view.clicked()
        compare(page.tab, 2)
        win.close()
    }

    function test_updateAndRepair() {
        fixture.update_available = true
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        compare(page.stateWord, "Update ready")
        findChild(win.contentItem, "heroUpdate").clicked()
        compare(callsTo("game.update").length, 1)
        findChild(win.contentItem, "heroRepair").clicked()
        compare(callsTo("game.repair").length, 1)
        win.close()
    }

    function test_hubcapTitleHidesRepairAndRemovesManifest() {
        fixture.store = "hubcap"
        fixture.id = "1091500"
        fixture.runner = "steam"
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win, "hubcap", "1091500")
        tryVerify(() => !!page.game)
        const repair = findChild(win.contentItem, "heroRepair")
        verify(repair, "no hero repair action")
        verify(!shown(repair), "hubcap titles have no Verify & repair")
        findChild(win.contentItem, "heroUninstall").clicked()
        confirmDialog(win, "uninstall")
        const removes = callsTo("hubcap.uninstall")
        compare(removes.length, 1)
        compare(removes[0].app_id, "1091500")
        compare(callsTo("game.uninstall").length, 0)
        tryCompare(win, "routeKey", "store")
        win.close()
    }

    function test_uninstallAsksFirst() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        findChild(win.contentItem, "heroUninstall").clicked()
        confirmDialog(win, "uninstall")
        const removes = callsTo("game.uninstall")
        compare(removes.length, 1)
        compare(removes[0].keep_files, false)
        win.close()
    }

    function test_removeLocalTitle() {
        fixture.store = "local"
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win, "local")
        tryVerify(() => !!page.game)
        const remove = findChild(win.contentItem, "heroRemoveLocal")
        verify(remove, "no Remove action for a local title")
        remove.clicked()
        confirmDialog(win, "")
        const removes = callsTo("game.remove_local")
        compare(removes.length, 1)
        compare(removes[0].id, "Test Game")
        tryCompare(win, "routeKey", "library")
        win.close()
    }

    function test_optiInstallFollowsTheJob() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        const enable = findChild(win.contentItem, "optiEnable")
        verify(enable, "no Enable OptiScaler action")
        enable.clicked()
        compare(callsTo("opti.install").length, 1)
        nativeBridge.daemonEvent("opti.progress", JSON.stringify({store: "epic", id: "Test Game", phase: "copying", percent: 50, done: false}))
        verify(findText(win.contentItem, "copying 50%"), "no job phase line")
        const before = callsTo("opti.status").length
        nativeBridge.daemonEvent("opti.progress", JSON.stringify({store: "epic", id: "Test Game", phase: "done", done: true}))
        tryVerify(() => callsTo("opti.status").length > before)
        // another game's events never reach this panel
        nativeBridge.daemonEvent("opti.progress", JSON.stringify({store: "gog", id: "other", phase: "copying", percent: 10, done: false}))
        verify(!findText(win.contentItem, "copying 10%"))
        win.close()
    }

    function test_settingsTabShutWhileNotInstalled() {
        fixture.installed = false
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        // the Tabs part lives under the page; activating Settings must bounce
        let tabsPart = null
        each(page, item => { if (!tabsPart && item.model && item.model.length === 3 && typeof item.activated === "function") tabsPart = item })
        verify(tabsPart, "no game tabs")
        tabsPart.activated(1)
        compare(page.tab, 0)
        win.close()
    }

    // A Store game from external catalogs shows every source's releases
    // together, filterable by source and search, and downloads the picked one
    // through THAT source's URL.
    function test_sourceGameMergedOptionsAndDownload() {
        fixture = {
            store: "sources", id: "shared-quest", title: "Shared Quest",
            platform: "Windows", runner: "none", installed: false,
            source: "sources", can_run_offline: true, favorite: false
        }
        sourceOptions = [
            {source_game_id: "shared-quest", title: "Shared Quest (v2.0) [BetaRip]", size: "6 GB",
             source: "BetaRip", source_url: "https://beta.test/catalog.json",
             upload_date: "2026-02-01T12:00:00Z", option: 0, uris: ["magnet:?xt=beta"]},
            {source_game_id: "shared-quest", title: "Shared Quest Free Download (v1.0)", size: "5 GB",
             source: "AlphaRip", source_url: "https://alpha.test/catalog.json",
             upload_date: "2026-01-01T12:00:00Z", option: 0, uris: ["magnet:?xt=alpha"]}
        ]
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win, "sources", "shared-quest")
        tryVerify(() => !!page.game)
        const panel = findChild(win.contentItem, "sourceOptionsPanel")
        verify(panel, "no source options panel for a sources game")
        tryCompare(panel, "visible", true)
        const installPanel = findChild(win.contentItem, "installPanel")
        verify(!installPanel || !shown(installPanel), "the engine install panel must not show for a source game")
        compare(findChild(win.contentItem, "heroPrimary").text, "Download")

        tryVerify(() => panel.visibleOptions.length === 2)
        verify(findChild(win.contentItem, "sourceOption-0"))
        verify(findChild(win.contentItem, "sourceOption-1"))
        verify(findText(win.contentItem, "Shared Quest (v2.0) [BetaRip]"))
        verify(findText(win.contentItem, "6 GB"))
        verify(findText(win.contentItem, "BetaRip"))
        verify(findText(win.contentItem, "AlphaRip"))
        verify(findText(win.contentItem, "1 Feb 2026"))
        compare(panel.visibleOptions[0].source, "BetaRip")

        // source plaque filters to that source only
        findChild(win.contentItem, "sourceFilter-1").clicked()
        tryVerify(() => panel.visibleOptions.length === 1)
        compare(panel.visibleOptions[0].source, "AlphaRip")
        verify(!findChild(win.contentItem, "sourceOption-0"))
        findChild(win.contentItem, "sourceFilter-1").clicked()
        tryVerify(() => panel.visibleOptions.length === 2)

        // free text searches the repack title and source
        const search = findChild(win.contentItem, "sourceOptionsSearch")
        verify(search)
        search.text = "beta"
        tryVerify(() => panel.visibleOptions.length === 1)
        compare(panel.visibleOptions[0].source, "BetaRip")
        search.text = ""
        tryVerify(() => panel.visibleOptions.length === 2)

        // Default download must NOT lock to params.uri so the daemon handles
        // multi-part uri_groups and mirror fallback.
        findChild(win.contentItem, "sourceOptionDownload-0").clicked()
        tryVerify(() => callsTo("sources.download").length === 1)
        const params = callsTo("sources.download")[0]
        compare(params.id, "shared-quest")
        compare(params.option, 0)
        compare(params.url, "https://beta.test/catalog.json")
        verify(!params.uri, "default download must omit params.uri to allow fallback")

        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "shared-quest", game_id: "shared-quest", title: "Shared Quest",
            source: "BetaRip", source_url: "https://beta.test/catalog.json", option: 0,
            state: "running", phase: "download", percent: 33.3,
            bytes_done: 1048576, bytes_total: 3145728, speed: 2097152, eta: 95
        }))
        tryVerify(() => !!panel.downloads["https://beta.test/catalog.json|shared-quest|0"])
        const progressLabel = findChild(win.contentItem, "sourceOptionProgress-0")
        verify(progressLabel)
        tryVerify(() => progressLabel.text.indexOf("33.3%") >= 0)
        verify(progressLabel.text.indexOf("1.0 MiB / 3.0 MiB") >= 0)
        verify(progressLabel.text.indexOf("2.0 MiB/s") >= 0)
        verify(progressLabel.text.indexOf("ETA 1m 35s") >= 0)
        // Cancel button sends sources.cancel during an active download
        const cancelBtn = findChild(win.contentItem, "sourceOptionCancel-0")
        verify(cancelBtn && shown(cancelBtn))
        cancelBtn.clicked()
        tryVerify(() => callsTo("sources.cancel").length === 1)
        compare(callsTo("sources.cancel")[0].id, "shared-quest")
        compare(callsTo("sources.cancel")[0].url, "https://beta.test/catalog.json")
        // unrelated source progress is ignored
        panel.downloads = Object.assign({}, panel.downloads)
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "other-game", game_id: "other-game", source_url: "https://other.test/catalog.json",
            option: 0, state: "running", percent: 10
        }))
        verify(!panel.downloads["https://other.test/catalog.json|other-game|0"])

        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "shared-quest", game_id: "shared-quest", title: "Shared Quest",
            source_url: "https://beta.test/catalog.json", option: 0,
            state: "running", phase: "extract", message: "pack.7z"
        }))
        tryVerify(() => progressLabel.text.indexOf("Extracting pack.7z") >= 0)

        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "shared-quest", game_id: "shared-quest", title: "Shared Quest",
            source_url: "https://beta.test/catalog.json", option: 0,
            state: "done", percent: 100
        }))
        tryVerify(() => findText(win.contentItem, "Shared Quest downloaded into your library"))
        tryVerify(() => progressLabel.text.indexOf("Installed in your library") >= 0)

        // the error path renders inline on the option row with Open in browser (no duplicate slab)
        findChild(win.contentItem, "sourceOptionDownload-1").clicked()
        tryVerify(() => callsTo("sources.download").length === 2)
        nativeBridge.daemonEvent("sources.progress", JSON.stringify({
            id: "shared-quest", game_id: "shared-quest", title: "Shared Quest",
            source: "AlphaRip", source_url: "https://alpha.test/catalog.json", option: 0,
            state: "error", message: "MegaDB: web page (Error - MegaDB); BuzzHeavier: HTTP 403",
            browser_url: "https://bzzhr.to/demo"
        }))
        tryVerify(() => findTextWith(win.contentItem, "Error - MegaDB"))
        const errProg = findChild(win.contentItem, "sourceOptionProgress-1")
        verify(errProg && errProg.text.indexOf("HTTP 403") >= 0)
        verify(findChild(win.contentItem, "sourceOptionErrorOpen-1"))
        verify(!shown(findChild(win.contentItem, "sourceOptionsError")))

        // catalog changes refresh the game's merged option list
        const before = callsTo("game.install_info").length
        nativeBridge.daemonEvent("library.changed", JSON.stringify({store: "sources"}))
        tryVerify(() => callsTo("game.install_info").length > before)
        win.close()
    }

    // Per-option mirror picker lets the user select a specific mirror inside
    // a source release, switches browser-only mirrors to Open in browser, and
    // filters releases by download method.
    function test_sourceGameMirrorPickerAndBrowserOnly() {
        fixture = {
            store: "sources", id: "needy", title: "NEEDY STREAMER OVERLOAD",
            platform: "Windows", runner: "none", installed: false,
            source: "sources", can_run_offline: true, favorite: false
        }
        sourceOptions = [
            {source_game_id: "needy", title: "NEEDY STREAMER OVERLOAD Free Download (v1.4.0)", size: "2.3 GB",
             source: "SteamRip", source_url: "https://steamrip.test/s.json",
             upload_date: "2025-02-17T10:26:56Z", option: 0,
             uris: ["https://megadb.net/ucxmc5di8816", "https://bzzhr.to/9m3fwwef8vy2"],
             mirrors: [
                 {uri: "https://megadb.net/ucxmc5di8816", host: "megadb", label: "MegaDB", mode: "browser", auto: false},
                 {uri: "https://bzzhr.to/9m3fwwef8vy2", host: "buzzheavier", label: "BuzzHeavier", mode: "browser", auto: false}
             ]},
            {source_game_id: "needy", title: "NEEDY STREAMER OVERLOAD [FitGirl Repack]", size: "684 MB",
             source: "FitGirl", source_url: "https://fitgirl.test/f.json",
             upload_date: "2025-01-22T22:00:18Z", option: 0,
             uris: ["magnet:?xt=urn:btih:fitgirl1"],
             mirrors: [
                 {uri: "magnet:?xt=urn:btih:fitgirl1", host: "magnet", label: "Magnet", mode: "torrent", auto: true}
             ]}
        ]
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win, "sources", "needy")
        tryVerify(() => !!page.game)
        const panel = findChild(win.contentItem, "sourceOptionsPanel")
        tryVerify(() => panel.visibleOptions.length === 2)

        // Browser-only option shows Open in browser by default and lets user pick mirror 1 (BuzzHeavier)
        const openBtn = findChild(win.contentItem, "sourceOptionOpen-0")
        verify(openBtn && shown(openBtn))
        const m1 = findChild(win.contentItem, "sourceOptionMirror-0-1")
        verify(m1)
        m1.clicked()
        tryVerify(() => panel.selectedMirrorIndex(sourceOptions[0]) === 1)
        compare(panel.selectedMirror(sourceOptions[0]).uri, "https://bzzhr.to/9m3fwwef8vy2")

        // Clicking Try direct sends the specifically chosen BuzzHeavier mirror URI
        findChild(win.contentItem, "sourceOptionDownload-0").clicked()
        tryVerify(() => callsTo("sources.download").length === 1)
        const dl = callsTo("sources.download")[0]
        compare(dl.url, "https://steamrip.test/s.json")
        compare(dl.uri, "https://bzzhr.to/9m3fwwef8vy2")

        // Mode filter chip narrows down to torrent-only releases
        const torrentChip = findChild(win.contentItem, "sourceModeFilter-torrent")
        verify(torrentChip)
        torrentChip.clicked()
        tryVerify(() => panel.visibleOptions.length === 1)
        compare(panel.visibleOptions[0].source, "FitGirl")
        findChild(win.contentItem, "sourceModeFilter-all").clicked()
        tryVerify(() => panel.visibleOptions.length === 2)
        win.close()
    }

    function test_uninstalledHubcapUsesHubcapInstallPanel() {
        fixture = {
            store: "hubcap", id: "1091500", title: "Cyberpunk 2077",
            platform: "Windows", runner: "steam", installed: false,
            manifest_size: 4096, header_image: "https://cdn.test/cp.jpg"
        }
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win, "hubcap", "1091500")
        tryVerify(() => !!page.game)
        const enginePanel = findChild(win.contentItem, "installPanel")
        verify(!enginePanel || !shown(enginePanel), "engine InstallPanel must stay hidden for uninstalled hubcap games")
        const hubcapPanel = findChild(win.contentItem, "hubcapInstallPanel")
        verify(hubcapPanel && shown(hubcapPanel), "no Hubcap install panel for uninstalled hubcap game")
        const action = findChild(win.contentItem, "hubcapInstallAction")
        verify(action)
        compare(action.text, "Install")
        action.clicked()
        tryVerify(() => callsTo("hubcap.install").length === 1)
        compare(callsTo("game.install").length, 0)
        compare(callsTo("hubcap.install")[0].app_id, "1091500")
        tryCompare(action, "text", "Cancel")
        action.clicked()
        tryVerify(() => callsTo("game.install.cancel").length === 1)
        compare(callsTo("game.install.cancel")[0].store, "hubcap")
        compare(callsTo("game.install.cancel")[0].id, "1091500")
        win.close()
    }

    function test_missingCustomWineShownAndEmptyPickerRejected() {
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win)
        tryVerify(() => !!page.game)
        page.tab = 1
        const picker = findChild(win.contentItem, "winePicker")
        verify(picker)
        tryVerify(() => picker.options.length === 3)

        // Configure a custom/missing wine binary not in wineList.
        page.settings = Object.assign({}, page.settings, {
            wine_version: {bin: "/opt/custom-wine/bin/wine", name: "Custom-GE", type: "wine"},
            target_exe: "/existing/game.exe",
            wine_prefix: "/existing/pfx",
            saves_path: "/existing/saves"
        })
        tryVerify(() => picker.options.length === 4)
        compare(picker.currentIndex, 3)
        compare(picker.options[3].label, "Custom-GE (missing)")

        // Non-local empty picker URI must NOT overwrite existing saved paths.
        const beforeWrites = callsTo("game.settings.set").length
        function findDeep(obj, name) {
            if (!obj) return null
            if (obj.objectName === name) return obj
            const lists = [obj.data, obj.children, obj.resources]
            for (const list of lists) {
                if (!list) continue
                for (let i = 0; i < list.length; ++i) {
                    const hit = findDeep(list[i], name)
                    if (hit) return hit
                }
            }
            return null
        }
        const exePicker = findDeep(page, "exePicker")
        const prefixPicker = findDeep(page, "prefixPicker")
        const savesPicker = findDeep(page, "savesPicker")
        verify(exePicker && prefixPicker && savesPicker)
        exePicker.selectedFile = ""
        exePicker.accepted()
        prefixPicker.selectedFolder = ""
        prefixPicker.accepted()
        savesPicker.selectedFolder = ""
        savesPicker.accepted()
        compare(callsTo("game.settings.set").length, beforeWrites)
        compare(page.settings.target_exe, "/existing/game.exe")
        compare(page.settings.wine_prefix, "/existing/pfx")
        compare(page.settings.saves_path, "/existing/saves")
        win.close()
    }

    function test_sourceGameGroupedOptionOmitsSingleUriAndReadsSharedProgress() {
        fixture = {
            store: "sources", id: "multi-part", title: "Multi Part Game",
            platform: "Windows", runner: "none", installed: false,
            source: "sources", can_run_offline: true, favorite: false
        }
        sourceOptions = [
            {source_game_id: "multi-part", title: "Multi Part Release", size: "12 GB",
             source: "MultiSrc", source_url: "https://multi.test/cat.json", option: 0,
             uris: ["https://cdn.test/part1.rar", "https://cdn.test/part2.rar"],
             mirrors: [
                 {uri: "https://cdn.test/part1.rar", host: "direct", label: "Part 1", mode: "direct", auto: true, group: 1},
                 {uri: "https://cdn.test/part2.rar", host: "direct", label: "Part 2", mode: "direct", auto: true, group: 1}
             ]}
        ]
        // Seed active progress into LibraryData BEFORE opening the page (simulating navigating back)
        Lib.LibraryData.applySourceProgress({
            id: "multi-part", game_id: "multi-part", title: "Multi Part Game",
            source: "MultiSrc", source_url: "https://multi.test/cat.json", option: 0,
            state: "running", phase: "download", percent: 60, bytes_done: 600, bytes_total: 1000
        })
        const win = createTemporaryObject(app, testCase)
        const page = openGame(win, "sources", "multi-part")
        tryVerify(() => !!page.game)
        const panel = findChild(win.contentItem, "sourceOptionsPanel")
        tryVerify(() => panel.visibleOptions.length === 1)
        const progressLabel = findChild(win.contentItem, "sourceOptionProgress-0")
        tryVerify(() => progressLabel && progressLabel.text.indexOf("60.0%") >= 0)
        verify(shown(findChild(win.contentItem, "sourceOptionCancel-0")), "cancel button must stay visible from shared state")

        // Clear progress, explicitly click grouped mirror, and verify params.uri is NOT sent
        Lib.LibraryData.applySourceProgress({
            id: "multi-part", game_id: "multi-part", source_url: "https://multi.test/cat.json", state: "canceled"
        })
        findChild(win.contentItem, "sourceOptionMirror-0-1").clicked()
        findChild(win.contentItem, "sourceOptionDownload-0").clicked()
        tryVerify(() => callsTo("sources.download").length === 1)
        verify(!callsTo("sources.download")[0].uri, "grouped multi-part mirror must never send single-part params.uri")

        // Hero Download scrolls to SourceOptionsPanel or starts single default option
        nativeBridge.daemonEvent("library.changed", JSON.stringify({store: "local", added: ["local-mp-1"]}))
        tryVerify(() => page.installedLocalId === "local-mp-1")
        win.close()
    }
}