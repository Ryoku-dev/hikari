import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// The reference page, on a local fake bridge: the daemon reading, the store
// rows, refresh and the native copy extra.
TestCase {
    id: testCase
    name: "AboutPage"
    when: windowShown
    property string initialPage: "about"
    property string initialLink: ""

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property string copied: ""
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (method === "daemon.status") {
                response(id, JSON.stringify({version: "0.9.4", commit: "abc123", uptime_seconds: 3725,
                                             socket: "/run/user/1000/hikari.sock",
                                             stores: [{store: "epic", available: true, logged_in: true, user: "tester"}]}), "")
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
    function findNamed(root, name) {
        let found = null
        each(root, item => { if (!found && item.accessibleName === name) found = item })
        return found
    }
    function statusCalls() {
        return nativeBridge.calls.filter(c => c[0] === "daemon.status").length
    }

    function test_showsDaemonReading() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        compare(win.routeKey, "about")
        const version = findChild(win.contentItem, "aboutVersion")
        verify(version)
        tryCompare(version, "text", "0.9.4")
        const state = findChild(win.contentItem, "aboutState")
        tryCompare(state, "text", "Live")
        verify(findText(win.contentItem, "Hikari 0.9.4"))
        verify(findText(win.contentItem, "1 h 2 min"))
        verify(findText(win.contentItem, "epic"))
        verify(findText(win.contentItem, "Signed in as tester"))
        win.close()
    }

    function test_refreshReadsAgain() {
        const win = createTemporaryObject(app, testCase)
        tryCompare(Frame.Hikari, "version", "0.9.4")
        const before = statusCalls()
        const refresh = findButton(win.contentItem, "Refresh")
        verify(refresh, "no Refresh action on About")
        refresh.clicked()
        tryVerify(() => statusCalls() > before)
        win.close()
    }

    function test_copySocketPath() {
        const win = createTemporaryObject(app, testCase)
        tryCompare(Frame.Hikari, "version", "0.9.4")
        const copy = findNamed(win.contentItem, "Copy the socket path")
        verify(copy, "no copy button for the socket path")
        copy.clicked()
        compare(nativeBridge.copied, "/run/user/1000/hikari.sock")
        win.close()
    }

    function test_designNamesActiveStyle() {
        const win = createTemporaryObject(app, testCase)
        verify(findText(win.contentItem, Lithic.style.name + " (Ryoku beta)"),
               "the Design fact must name the style in use, not always Lithic")
        win.close()
    }
}