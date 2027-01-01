import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// Settings on a local fake bridge: the daemon reading, engines, the update
// check, Wine builds and their confirm, the artwork key and the log report.
TestCase {
    id: testCase
    name: "SettingsPage"
    when: windowShown
    property string initialPage: "settings"
    property string initialLink: ""

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property string copied: ""
        property bool failUpdate: false
        property bool secretSet: false
        property bool failSgdbSecret: false
        property var scanSources: []
        property var hold: ({})
        property var pending: ({})
        property bool hubcapEnabled: false
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (hold[method]) { pending[method] = id; return }
            answer(id, method, params)
        }
        function answer(id, method, params) {
            if (method === "daemon.status") {
                response(id, JSON.stringify({version: "0.9.4", commit: "abc123", uptime_seconds: 3725,
                                             socket: "/run/user/1000/hikari.sock", stores: [],
                                             hubcap_enabled: hubcapEnabled,
                                             engines: {legendary: {available: true, version: "0.7.3"},
                                                       wine: {available: false}}}), "")
                return
            }
            if (method === "wine.versions") {
                response(id, JSON.stringify({versions: [
                    {name: "wine-ge-8-26", bin: "/usr/bin/wine", type: "wine", source: "system"},
                    {name: "GE-Proton9-1", bin: "/tmp/tools/proton/GE-Proton9-1/proton", type: "proton", source: "hikari"}]}), "")
                return
            }
            if (method === "wine.releases") {
                response(id, JSON.stringify({releases: [{tag: "GE-Proton9-2", variant: "GE-Proton", size: 419430400}]}), "")
                return
            }
            if (method === "logs.tail") {
                response(id, JSON.stringify({path: "/tmp/hikari/hikarid.log", lines: ["level=INFO msg=demo"]}), "")
                return
            }
            if (method === "logs.report") { response(id, JSON.stringify({text: "hikari report"}), ""); return }
            if (method === "settings.secretStatus") {
                response(id, JSON.stringify({secrets: [{name: "steamgriddb", set: secretSet,
                                                        backend: secretSet ? "keyring" : ""}], encryption: true}), "")
                return
            }
            if (method === "settings.setSecret") {
                const p = JSON.parse(params || "{}")
                if (failSgdbSecret && p.name === "steamgriddb") { response(id, "", "sgdb rejected"); return }
                secretSet = true
                response(id, "{}", "")
                return
            }
            if (method === "settings.deleteSecret") { secretSet = false; response(id, "{}", ""); return }
            if (method === "scan.sources") {
                response(id, JSON.stringify({sources: scanSources, hubcap: hubcapEnabled}), "")
                return
            }
            if (method === "scan.set") {
                const p = JSON.parse(params)
                if (p.source === "hubcap") {
                    hubcapEnabled = !!p.enabled
                } else {
                    scanSources = scanSources.map(s => s.id === p.source
                        ? Object.assign({}, s, {enabled: p.enabled}) : s)
                }
                response(id, JSON.stringify({source: p.source, enabled: p.enabled}), "")
                return
            }
            if (method === "app.update.check") {
                if (failUpdate) response(id, "", "network is down")
                else response(id, JSON.stringify({available: true, version: "0.9.5"}), "")
                return
            }
            response(id, "{}", "")
        }
        function finish(method, problem) {
            const id = pending[method]
            delete pending[method]
            if (id === undefined) return
            if (problem) response(id, "", problem)
            else answer(id, method, "{}")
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
        nativeBridge.failUpdate = false
        nativeBridge.secretSet = false
        nativeBridge.failSgdbSecret = false
        nativeBridge.scanSources = [
            {id: "steam", name: "Steam", found: true, enabled: true},
            {id: "heroic", name: "Heroic", found: true, enabled: true},
            {id: "legendary", name: "legendary", found: false, enabled: true},
            {id: "twintail", name: "TwinTail", found: true, enabled: true},
            {id: "lutris", name: "Lutris", found: true, enabled: true},
            {id: "bottles", name: "Bottles", found: false, enabled: true}
        ]
        nativeBridge.hubcapEnabled = false
        nativeBridge.hold = {}
        nativeBridge.pending = {}
    }
    function each(item, visit) {
        visit(item)
        for (const child of item.children || []) each(child, visit)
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
            if (!found && item.text === text && typeof item.clicked === "function" && shown(item)) found = item
        })
        return found
    }
    function called(method) {
        return nativeBridge.calls.filter(c => c[0] === method)
    }

    function test_daemonReadingAndEngines() {
        const win = createTemporaryObject(app, testCase)
        tryCompare(Frame.Hikari, "version", "0.9.4")
        verify(findText(win.contentItem, "hikari 0.9.4"))
        verify(findText(win.contentItem, "1h 2m"))
        verify(findText(win.contentItem, "Epic Games store, library and installs"))
        verify(findText(win.contentItem, "Ready"))
        verify(findText(win.contentItem, "Missing"))
        verify(findText(win.contentItem, "Not installed"))
        compare(win.outline.length, 7)
        win.close()
    }

    // The game sources row lists the launchers found and flips a source through
    // scan.set; the switch then reflects the persisted state.
    function test_gameSourcesToggle() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "TwinTail"))
        verify(findText(win.contentItem, "Found on this machine"))
        verify(findText(win.contentItem, "Not found"))

        const findToggle = () => {
            let t = null
            each(win.contentItem, item => {
                if (!t && item.objectName === "sourceToggle_lutris") t = item
            })
            return t
        }
        let toggle = findToggle()
        verify(toggle)
        compare(toggle.checked, true)
        toggle.click()

        tryVerify(() => called("scan.set").length === 1)
        const sent = JSON.parse(called("scan.set")[0][1])
        compare(sent.source, "lutris")
        compare(sent.enabled, false)
        // The panel reloads; the recreated switch reads the new state.
        tryVerify(() => { const t = findToggle(); return t && t.checked === false })
        win.close()
    }

    // HubcapDB is hidden by default and toggled under Game sources > Advanced.
    function test_hubcapAdvancedToggle() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "TwinTail"))
        compare(Frame.Hikari.hubcapEnabled, false)
        const adv = findChild(win.contentItem, "sourcesAdvanced")
        verify(adv)
        compare(adv.open, false)
        adv.open = true
        verify(findText(adv, "Enable the big ones"))
        verify(findText(adv, "Enables EXTRA 3rd party sources"))
        const toggle = findChild(adv, "sourceToggle_hubcap")
        verify(toggle)
        verify(toggle.width > 0)
        compare(toggle.checked, false)
        toggle.click()
        tryVerify(() => called("scan.set").length === 1)
        const sent = JSON.parse(called("scan.set")[0][1])
        compare(sent.source, "hubcap")
        compare(sent.enabled, true)
        tryCompare(Frame.Hikari, "hubcapEnabled", true)
        win.close()
    }

    function test_updateCheckAndApply() {
        const win = createTemporaryObject(app, testCase)
        findButton(win.contentItem, "Check updates").clicked()
        tryVerify(() => findText(win.contentItem, "Update available: 0.9.5"))
        const apply = findButton(win.contentItem, "Apply update")
        verify(apply, "no Apply update plaque after a positive check")
        apply.clicked()
        tryVerify(() => called("app.update.apply").length === 1)
        tryVerify(() => findText(win.contentItem, "Applying update"))
        win.close()
    }

    function test_updateCheckFailed() {
        nativeBridge.failUpdate = true
        const win = createTemporaryObject(app, testCase)
        findButton(win.contentItem, "Check updates").clicked()
        tryVerify(() => findTextWith(win.contentItem, "Update check failed: network is down"))
        const apply = findButton(win.contentItem, "Apply update")
        verify(!apply || !apply.visible)
        win.close()
    }

    function test_updateResultSurvivesNavigation() {
        const win = createTemporaryObject(app, testCase)
        // the frame's check on live already found 0.9.5
        tryVerify(() => Frame.Hikari.updateInfo && Frame.Hikari.updateInfo.available)
        win.navigate("library")
        win.navigate("settings")
        tryCompare(findChild(win.contentItem, "stage"), "status", Loader.Ready)
        const apply = findButton(win.contentItem, "Apply update")
        verify(apply, "the Apply update action was lost on navigation")
        verify(findText(win.contentItem, "Version 0.9.5 is ready"))
        win.close()
    }

    function test_wineProgressAndDone() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "GE-Proton9-1"))
        const before = called("wine.versions").length
        nativeBridge.daemonEvent("wine.progress", JSON.stringify({phase: "downloading", percent: 42, tag: "GE-Proton9-2"}))
        tryVerify(() => findText(win.contentItem, "downloading · 42% · GE-Proton9-2"))
        // Daemon emits `name` without `tag` on live wine.progress events.
        nativeBridge.daemonEvent("wine.progress", JSON.stringify({phase: "extracting", percent: 80, name: "GE-Proton9-3"}))
        tryVerify(() => findText(win.contentItem, "extracting · 80% · GE-Proton9-3"))
        nativeBridge.daemonEvent("wine.progress", JSON.stringify({done: true, name: "GE-Proton9-2"}))
        tryVerify(() => findText(win.contentItem, "Installed GE-Proton9-2"))
        tryVerify(() => called("wine.versions").length > before)
        win.close()
    }

    function test_wineRemoveConfirm() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "GE-Proton9-1"))
        findButton(win.contentItem, "Remove").clicked()
        const dialog = findChild(win.contentItem, "confirmation")
        tryCompare(dialog, "visible", true)
        verify(findText(dialog.contentItem, "Remove Wine build?"))
        findButton(dialog.contentItem, "Confirm").clicked()
        tryVerify(() => called("wine.remove").length === 1)
        compare(JSON.parse(called("wine.remove")[0][1]).name, "GE-Proton9-1")
        tryVerify(() => findText(win.contentItem, "Removed GE-Proton9-1"))
        win.close()
    }

    function test_releasesFoldAndInstall() {
        const win = createTemporaryObject(app, testCase)
        findButton(win.contentItem, "Download Proton builds").clicked()
        tryVerify(() => findText(win.contentItem, "GE-Proton9-2"))
        verify(findTextWith(win.contentItem, "400 MiB"))
        findButton(win.contentItem, "Install").clicked()
        tryVerify(() => called("wine.download").length === 1)
        compare(JSON.parse(called("wine.download")[0][1]).tag, "GE-Proton9-2")
        tryVerify(() => findText(win.contentItem, "Starting download"))
        win.close()
    }

    function test_secretStoreAndForget() {
        const win = createTemporaryObject(app, testCase)
        const field = findChild(win.contentItem, "sgdbKey")
        verify(field)
        tryVerify(() => findText(win.contentItem, "No key"))
        field.text = "  abc123  "
        findButton(win.contentItem, "Store key").clicked()
        tryVerify(() => called("settings.setSecret").length === 1)
        compare(JSON.parse(called("settings.setSecret")[0][1]).value, "abc123")
        tryVerify(() => findText(win.contentItem, "Key stored in system keyring"))
        tryVerify(() => findText(win.contentItem, "Key set"))
        compare(field.text, "")
        findButton(win.contentItem, "Forget").clicked()
        const dialog = findChild(win.contentItem, "confirmation")
        tryCompare(dialog, "visible", true)
        findButton(dialog.contentItem, "Confirm").clicked()
        tryVerify(() => called("settings.deleteSecret").length === 1)
        tryVerify(() => findText(win.contentItem, "Key removed from keyring"))
        tryVerify(() => findText(win.contentItem, "No key"))
        win.close()
    }

    function test_diagnosticsReportAndRefresh() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "level=INFO msg=demo"))
        findButton(win.contentItem, "Copy report").clicked()
        tryCompare(nativeBridge, "copied", "hikari report")
        tryVerify(() => findText(win.contentItem, "Report copied to clipboard"))
        const before = called("logs.tail").length
        findButton(win.contentItem, "Refresh").clicked()
        tryVerify(() => called("logs.tail").length > before)
        win.close()
    }

    function test_loadingHoldsEmptyThenLoads() {
        nativeBridge.hold["wine.versions"] = true
        nativeBridge.hold["settings.secretStatus"] = true
        nativeBridge.hold["logs.tail"] = true
        const win = createTemporaryObject(app, testCase)
        verify(findText(win.contentItem, "No compatibility builds detected."))
        verify(findText(win.contentItem, "No log lines yet."))
        nativeBridge.finish("wine.versions")
        tryVerify(() => findText(win.contentItem, "GE-Proton9-1"))
        nativeBridge.finish("settings.secretStatus")
        tryVerify(() => findText(win.contentItem, "No key"))
        nativeBridge.finish("logs.tail")
        tryVerify(() => findText(win.contentItem, "level=INFO msg=demo"))
        win.close()
    }

    function test_secretErrorsIsolatedPerField() {
        nativeBridge.hubcapEnabled = true
        nativeBridge.failSgdbSecret = true
        const win = createTemporaryObject(app, testCase)
        const sgdb = findChild(win.contentItem, "sgdbKey")
        const hubcap = findChild(win.contentItem, "hubcapKey")
        tryVerify(() => sgdb && hubcap && hubcap.visible)
        sgdb.text = "bad-sgdb-key"
        findButton(win.contentItem, "Store key").clicked()
        tryCompare(sgdb, "errorText", "sgdb rejected")
        compare(hubcap.errorText, "", "SteamGridDB error leaked into HubcapDB field")
        win.close()
    }
}
