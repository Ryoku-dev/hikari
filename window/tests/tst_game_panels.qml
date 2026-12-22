import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// The game page's side panels on a local fake bridge: the Wine builds and
// the daemon log, shared parts the Settings page owns. Each loads in
// the frame's own stage so the frame's confirm dialog and notices are real.
TestCase {
    id: testCase
    name: "GamePanels"
    when: windowShown
    property string initialPage: "about"
    property string initialLink: ""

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
    function loadPanel(win, name, dir) {
        const stage = findChild(win.contentItem, "stage")
        stage.source = "pages/" + (dir || "game") + "/" + name + ".qml"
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
        const panel = loadPanel(win, "WinePanel", "settings")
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
        const panel = loadPanel(win, "WinePanel", "settings")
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
        const panel = loadPanel(win, "DiagnosticsPanel", "settings")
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
        const panel = loadPanel(win, "DiagnosticsPanel", "settings")
        tryVerify(() => panel.error === "log boom")
        verify(findText(panel, "log boom"))
        win.close()
    }
}