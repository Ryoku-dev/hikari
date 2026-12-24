import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// HubcapDB page over a fake bridge: runtime bootstrap, API key, installed
// titles. Catalogue lives in Store and is covered by tst_store.qml.
TestCase {
    id: testCase
    name: "HubcapPage"
    when: windowShown
    property string initialPage: "hubcap"
    property string initialLink: ""

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property bool configured: false
        property bool slsInstalled: false
        property var installedGames: []
        property string failMethod: ""
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()

        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            const p = JSON.parse(params)
            if (failMethod === method) { response(id, "", "the daemon said no"); return }
            switch (method) {
            case "hubcap.status":
                response(id, JSON.stringify({configured: configured, installed: installedGames.length,
                    steam_root: "/tmp/Steam", sls_dir: "/tmp/SLSsteam",
                    slsteam: {installed: slsInstalled, version: slsInstalled ? "3.45" : "",
                              steam_found: true, update_available: false},
                    secret: {name: "hubcapdb", set: configured, backend: "keyring"}}), "")
                return
            case "slsteam.install":
                slsInstalled = true
                response(id, JSON.stringify({state: "running", job: "slsteam/install"}), "")
                nativeBridge.daemonEvent("slsteam.progress", JSON.stringify({state: "done", message: "slsteam-moon 3.45 installed"}))
                return
            case "settings.setSecret":
                configured = true
                response(id, JSON.stringify({secret: {name: p.name, set: true, backend: "keyring"}}), "")
                return
            case "settings.deleteSecret":
                configured = false
                response(id, JSON.stringify({secret: {name: p.name, set: false}}), "")
                return
            case "library.list":
                response(id, JSON.stringify({games: installedGames}), "")
                return
            case "hubcap.sync":
                response(id, JSON.stringify({state: "running", job: "hubcap/sync"}), "")
                return
            case "hubcap.uninstall":
                installedGames = installedGames.filter(g => g.id !== p.app_id)
                response(id, JSON.stringify({removed: true}), "")
                return
            default:
                response(id, "{}", "")
            }
        }
        function copy(text) { }
        function localPath(url) { return String(url).replace("file://", "") }
    }
    Component { id: app; Frame.Main { width: 1100; height: 760 } }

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
        Lib.LibraryData.coverFlushTimer.stop()
        Lib.LibraryData.hubcapCovers = ({})
        nativeBridge.calls = []
        nativeBridge.configured = false
        nativeBridge.slsInstalled = false
        nativeBridge.installedGames = []
        nativeBridge.failMethod = ""
    }

    function findText(root, text) {
        let found = null
        each(root, item => { if (!found && item.text === text) found = item })
        return found
    }
    function findButton(root, text) {
        let found = null
        each(root, item => { if (!found && item.text === text && typeof item.clicked === "function") found = item })
        return found
    }
    function each(item, visit) {
        visit(item)
        for (const child of item.children || []) each(child, visit)
    }
    function findObject(root, name) {
        let found = null
        each(root, item => { if (!found && item.objectName === name) found = item })
        if (!found && root.contentItem) each(root.contentItem, item => { if (!found && item.objectName === name) found = item })
        return found
    }
    function called(method) {
        return nativeBridge.calls.filter(c => c[0] === method).map(c => JSON.parse(c[1]))
    }

    function test_keySetupAndNoCatalogue() {
        nativeBridge.installedGames = [
            {store: "hubcap", id: "1091500", title: "Cyberpunk 2077", installed: true, runner: "steam"}
        ]
        const win = createTemporaryObject(app, testCase)
        compare(win.routeKey, "hubcap")
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "live"}))
        tryVerify(() => findObject(win, "hubcapKey") !== null)
        // catalogue search/rows moved to Store and shouldn't be here
        verify(findObject(win, "hubcapQuery") === null, "query field should be gone")
        verify(findObject(win, "hubcapSearch") === null, "search button should be gone")
        verify(findObject(win, "hubcapInstall-0") === null, "catalogue rows should be gone")
        compare(called("hubcap.search").length, 0)

        const keyField = findObject(win, "hubcapKey")
        keyField.text = "smm_testkey"
        findObject(win, "hubcapStoreKey").clicked()
        tryVerify(() => called("settings.setSecret").length === 1)
        compare(called("settings.setSecret")[0].name, "hubcapdb")
        // saving the key reloads status + installed, never search
        tryVerify(() => called("hubcap.status").length >= 2)
        tryVerify(() => findText(win.contentItem, "Cyberpunk 2077") !== null)
        compare(called("hubcap.search").length, 0)
    }

    function test_runtimeBootstrap() {
        const win = createTemporaryObject(app, testCase)
        compare(win.routeKey, "hubcap")
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "live"}))
        tryVerify(() => findObject(win, "slsInstall") !== null)
        verify(findObject(win, "slsInstall").enabled)
        findObject(win, "slsInstall").clicked()
        const dialog = findChild(win.contentItem, "confirmation")
        tryCompare(dialog, "visible", true)
        let confirmBtn = null
        each(dialog.contentItem, item => {
            if (!confirmBtn && item.text === "Confirm" && typeof item.clicked === "function") confirmBtn = item
        })
        verify(confirmBtn !== null, "no confirm button")
        confirmBtn.clicked()
        tryVerify(() => called("slsteam.install").length === 1)
        tryVerify(() => nativeBridge.slsInstalled)
        tryVerify(() => findText(win.contentItem, "3.45") !== null)
    }

    function test_syncAndUninstallInstalled() {
        nativeBridge.configured = true
        nativeBridge.installedGames = [
            {store: "hubcap", id: "1091500", title: "Cyberpunk 2077", installed: true, runner: "steam"}
        ]
        const win = createTemporaryObject(app, testCase)
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "live"}))
        tryVerify(() => findText(win.contentItem, "Cyberpunk 2077") !== null)

        const listBefore = called("library.list").filter(p => p.store === "hubcap").length
        findObject(win, "hubcapSync").clicked()
        tryVerify(() => called("hubcap.sync").length === 1)
        nativeBridge.daemonEvent("hubcap.synced", JSON.stringify({checked: 1, updated: 1}))
        tryVerify(() => called("library.list").filter(p => p.store === "hubcap").length > listBefore)

        const remove = findButton(win.contentItem, "Remove")
        verify(remove, "no Remove action for an installed title")
        remove.clicked()
        const dialog = findChild(win.contentItem, "confirmation")
        tryCompare(dialog, "visible", true)
        let confirmBtn = null
        each(dialog.contentItem, item => {
            if (!confirmBtn && item.text === "Confirm" && typeof item.clicked === "function") confirmBtn = item
        })
        verify(confirmBtn !== null, "no confirm button")
        confirmBtn.clicked()
        tryVerify(() => called("hubcap.uninstall").length === 1)
        compare(called("hubcap.uninstall")[0].app_id, "1091500")
        tryVerify(() => findButton(win.contentItem, "Remove") === null)
    }

    function test_storeKeyFailureShowsError() {
        nativeBridge.failMethod = "settings.setSecret"
        const win = createTemporaryObject(app, testCase)
        compare(win.routeKey, "hubcap")
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "live"}))
        tryVerify(() => findObject(win, "hubcapKey") !== null)
        findObject(win, "hubcapKey").text = "smm_testkey"
        findObject(win, "hubcapStoreKey").clicked()
        tryVerify(() => findObject(win, "hubcapKey").errorText === "the daemon said no")
    }
}
