import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// The shared parts other pages reuse: InstallPanel (destination, add-ons,
// start install) and EngineGrid (engine readiness). Hosted in a bare window
// with a stub notify, on a local fake bridge.
TestCase {
    id: testCase
    name: "LibraryComponents"
    when: windowShown

    QtObject {
        id: nativeBridge
        property var calls: []
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            response(id, JSON.stringify({ job: "j1", state: "queued" }), "")
        }
        function copy(text) {}
        function localPath(url) { return String(url).replace("file://", "") }
        function countOf(method) { return calls.filter(c => c[0] === method).length }
        function paramsOf(method) { return JSON.parse(calls.filter(c => c[0] === method)[0][1]) }
    }
    Component {
        id: host
        Window {
            id: hikari
            width: 900
            height: 760
            property var notices: []
            function notify(text) { notices = notices.concat([text]) }
            Column {
                anchors.fill: parent
                anchors.margins: 16
                spacing: 16
                Lib.InstallPanel {
                    id: panel
                    width: parent.width
                    game: ({ store: "epic", id: "e1", title: "Alpha Game", platform: "Windows", install_path: "$HOME/Games/Hikari" })
                    info: ({ download_size: 5368709120, disk_size: 12884901888,
                             dlcs: [ { id: "d1", title: "Soundtrack" }, { id: "d2", title: "Art book" } ] })
                }
                Lib.EngineGrid {
                    width: parent.width
                    engines: ({ legendary: { available: true, version: "0.2.1" },
                                gogdl: { available: false },
                                umu: { available: true, path: "/usr/bin/umu" } })
                }
            }
        }
    }

    function init() {
        Frame.Hikari.bridge = nativeBridge
        Frame.Hikari.pending.clear()
        Frame.Hikari.serial = 0
        Frame.Hikari.generation = 0
        Frame.Hikari.updateInfo = null
        Frame.Hikari.modsJob = null
        nativeBridge.calls = []
    }
    function each(item, visit) {
        visit(item)
        for (const child of (item.children || [])) each(child, visit)
    }
    function findButton(root, text) {
        let found = null
        each(root, item => { if (!found && item.text === text && typeof item.clicked === "function") found = item })
        return found
    }
    function findText(root, text) {
        let found = null
        each(root, item => { if (!found && item.text === text) found = item })
        return found
    }

    function test_formatBytes() {
        const win = createTemporaryObject(host, testCase)
        const panel = findChild(win.contentItem, "installPanel")
        verify(panel)
        compare(panel.formatBytes(0), "")
        compare(panel.formatBytes(5242880), "5 MiB")
        compare(panel.formatBytes(5368709120), "5.0 GiB")
        win.close()
    }

    function test_defaultPathExpandsHome() {
        const win = createTemporaryObject(host, testCase)
        const panel = findChild(win.contentItem, "installPanel")
        compare(panel.path, "~/Games/Hikari")
        win.close()
    }

    function test_startInstallSendsDlcs() {
        const win = createTemporaryObject(host, testCase)
        const panel = findChild(win.contentItem, "installPanel")
        panel.toggleDlc("d1")
        compare(panel.picked, ["d1"])
        panel.toggleDlc("d1")
        compare(panel.picked, [])
        panel.toggleDlc("d2")
        const start = findButton(win.contentItem, "Start install")
        verify(start)
        start.clicked()
        tryVerify(() => nativeBridge.countOf("game.install") > 0)
        const params = nativeBridge.paramsOf("game.install")
        compare(params.store, "epic")
        compare(params.id, "e1")
        compare(params.platform, "Windows")
        compare(params.dlcs, ["d2"])
        compare(params.path, "~/Games/Hikari")
        win.close()
    }

    function test_engineReadiness() {
        const win = createTemporaryObject(host, testCase)
        const grid = findChild(win.contentItem, "engineGrid")
        verify(grid)
        compare(grid.detail({ available: true, version: "0.2.1" }).text, "0.2.1")
        compare(grid.detail({ available: false }).text, "Not installed")
        compare(grid.detail({ available: true, path: "/usr/bin/umu" }).text, "/usr/bin/umu")
        // a usage banner is not a version
        compare(grid.detail({ available: true, version: "usage: gogdl", path: "/bin/gogdl" }).text, "/bin/gogdl")
        verify(findText(win.contentItem, "Ready"))
        verify(findText(win.contentItem, "Missing"))
        win.close()
    }

    function test_percentlessProgressSweeps() {
        const win = createTemporaryObject(host, testCase)
        const panel = findChild(win.contentItem, "installPanel")
        panel.progress = { state: "downloading", percent: null }
        let bar = null
        each(panel, item => { if (!bar && item.indeterminate !== undefined) bar = item })
        verify(bar, "no progress blade in the install panel")
        verify(bar.indeterminate)
        verify(bar.active, "the panel sweep never runs without active")
        win.close()
    }
}