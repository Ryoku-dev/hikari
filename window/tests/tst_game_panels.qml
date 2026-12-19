import QtQuick
import QtTest
import Lithic
import "../ui" as Frame

// The game page's side panels on a local fake bridge: Wine builds, the
// daemon log, the SteamGridDB key and the Nexus key dialog. Each loads in
// the frame's own stage so the frame's confirm dialog and notices are real.
TestCase {
    id: testCase
    name: "GamePanels"
    when: windowShown
    property string initialPage: "about"
    property string initialLink: ""

    property bool secretSet: false
    property bool failTail: false

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property string copied: ""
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
            if (method === "logs.tail") {
                if (testCase.failTail) response(id, "", "log boom")
                else response(id, JSON.stringify({path: "/tmp/hikarid.log", lines: ["one", "two"]}), "")
                return
            }
            if (method === "logs.report") {
                response(id, JSON.stringify({text: "the report"}), "")
                return
            }
            if (method === "settings.secretStatus") {
                response(id, JSON.stringify({secrets: [
                    {name: "steamgriddb", set: testCase.secretSet, encrypted: true, backend: "keyring"}
                ]}), "")
                return
            }
            if (method === "settings.setSecret") {
                testCase.secretSet = true
                response(id, JSON.stringify({secret: {name: p.name, set: true}, encryption: true}), "")
                return
            }
            if (method === "settings.deleteSecret") {
                testCase.secretSet = false
                response(id, JSON.stringify({deleted: true}), "")
                return
            }
            response(id, "{}", "")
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
        nativeBridge.calls = []
        nativeBridge.copied = ""
        secretSet = false
        failTail = false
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
    function callsTo(method) {
        return nativeBridge.calls.filter(c => c[0] === method).map(c => c[1])
    }
    function loadPanel(win, name) {
        const stage = findChild(win.contentItem, "stage")
        stage.source = "pages/game/" + name + ".qml"
        tryCompare(stage, "status", Loader.Ready)
        return stage.item
    }
    function confirmDialog(win) {
        const dialog = findChild(win.contentItem, "confirmation")
        verify(dialog, "no confirmation dialog opened")
        tryCompare(dialog, "visible", true)
        findButton(win.contentItem, "Confirm").clicked()
    }

    function test_wineBuildsListAndRemove() {
        const win = createTemporaryObject(app, testCase)
        const panel = loadPanel(win, "WinePanel")
        verify(findText(panel, "Proton 9"))
        verify(findText(panel, "Proton · hikari"))
        verify(findText(panel, "Wine · system"))
        findButton(panel, "Remove").clicked()
        confirmDialog(win)
        const removes = callsTo("wine.remove")
        compare(removes.length, 1)
        compare(removes[0].name, "Proton 9")
        win.close()
    }

    function test_wineReleasesAndProgress() {
        const win = createTemporaryObject(app, testCase)
        const panel = loadPanel(win, "WinePanel")
        findButton(panel, "Download Proton builds").clicked()
        tryVerify(() => callsTo("wine.releases").length === 1)
        verify(findText(panel, "v9.1"))
        findButton(panel, "Install").clicked()
        const downloads = callsTo("wine.download")
        compare(downloads.length, 1)
        compare(downloads[0].tag, "v9.1")
        compare(panel.status, "Starting download")
        nativeBridge.daemonEvent("wine.progress", JSON.stringify({phase: "downloading", percent: 40, tag: "v9.1"}))
        compare(panel.status, "downloading · 40% · v9.1")
        nativeBridge.daemonEvent("wine.progress", JSON.stringify({phase: "done", done: true, name: "Proton 9"}))
        tryCompare(panel, "busy", false)
        compare(panel.status, "Installed Proton 9")
        win.close()
    }

    function test_daemonLogAndReport() {
        const win = createTemporaryObject(app, testCase)
        const panel = loadPanel(win, "DiagnosticsPanel")
        tryVerify(() => panel.lines.length === 2)
        compare(panel.path, "/tmp/hikarid.log")
        findButton(panel, "Refresh").clicked()
        compare(callsTo("logs.tail").length, 2)
        findButton(panel, "Copy report").clicked()
        compare(nativeBridge.copied, "the report")
        win.close()
    }

    function test_daemonLogError() {
        failTail = true
        const win = createTemporaryObject(app, testCase)
        const panel = loadPanel(win, "DiagnosticsPanel")
        tryVerify(() => panel.error === "log boom")
        verify(findText(panel, "log boom"))
        win.close()
    }

    function test_secretStoreAndForget() {
        const win = createTemporaryObject(app, testCase)
        const panel = loadPanel(win, "SecretPanel")
        tryVerify(() => callsTo("settings.secretStatus").length === 1)
        compare(panel.hasKey, false)
        let field = null
        each(win.contentItem, item => { if (!field && item.secret === true) field = item })
        verify(field, "no secret field")
        field.text = "sgdb-key-123"
        field.textEdited()
        findButton(panel, "Store key").clicked()
        const sets = callsTo("settings.setSecret")
        compare(sets.length, 1)
        compare(sets[0].name, "steamgriddb")
        compare(sets[0].value, "sgdb-key-123")
        tryCompare(panel, "hasKey", true)
        findButton(panel, "Forget").clicked()
        confirmDialog(win)
        compare(callsTo("settings.deleteSecret").length, 1)
        tryCompare(panel, "hasKey", false)
        win.close()
    }

    function test_nexusKeyDialog() {
        const win = createTemporaryObject(app, testCase)
        const dialog = loadPanel(win, "NexusKeyDialog")
        dialog.open()
        tryCompare(dialog, "visible", true)
        let field = null
        each(win.contentItem, item => { if (!field && item.secret === true) field = item })
        verify(field, "no key field")
        const early = findButton(win.contentItem, "Store key")
        verify(early)
        verify(!early.enabled, "a short key must not store")
        field.text = "abcdefghi"
        field.textEdited()
        // the actions rebuild when the key changes, so find the plaque again
        const store = findButton(win.contentItem, "Store key")
        verify(store)
        tryCompare(store, "enabled", true)
        store.clicked()
        const sets = callsTo("mods.nexus")
        compare(sets.length, 1)
        compare(sets[0].action, "set")
        compare(sets[0].key, "abcdefghi")
        tryVerify(() => callsTo("mods.account").length === 1)
        tryCompare(dialog, "visible", false)
        win.close()
    }
}