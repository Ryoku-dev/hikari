import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// The frame's routes, sidebar, drawer and bridge plumbing, on a local fake
// bridge. No test contacts the daemon or changes a real setting.
TestCase {
    id: testCase
    name: "FrameNavigation"
    when: windowShown
    property string initialPage: "now"
    property string initialLink: ""

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property string copied: ""
        property int slowId: -1
        property bool updateAvailable: false
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params) {
            calls = calls.concat([[method, params]])
            if (method === "daemon.status") {
                response(id, JSON.stringify({version: "0.9.4", commit: "", uptime_seconds: 12,
                                             socket: "/run/hikari.sock", stores: []}), "")
                return
            }
            if (method === "test.boom") { response(id, "", "boom happened"); return }
            if (method === "test.slow") { slowId = id; return }
            if (method === "app.update.check") {
                response(id, JSON.stringify({available: updateAvailable, version: "0.9.5"}), "")
                return
            }
            response(id, "{}", "")
        }
        function finishSlow() { response(slowId, "{}", "") }
        function copy(text) { copied = text }
        function localPath(url) { return String(url).replace("file://", "") }
    }
    Component { id: app; Frame.Main { width: 1100; height: 720 } }
    Component { id: eventSpy; SignalSpy { target: Frame.Hikari; signalName: "event" } }
    Component { id: noticeSpy; SignalSpy { target: Frame.Hikari; signalName: "notice" } }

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
        nativeBridge.slowId = -1
        nativeBridge.updateAvailable = false
        Lithic.reduceMotion = false
        Lithic.undo = null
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
        each(root, item => { if (!found && item.text === text && typeof item.clicked === "function") found = item })
        return found
    }

    function test_routes() {
        const win = createTemporaryObject(app, testCase)
        verify(win)
        compare(win.routeKey, "now")
        const stage = findChild(win.contentItem, "stage")
        verify(stage)
        // the initial page must load even though it is the default route
        tryCompare(stage, "status", Loader.Ready)
        verify(String(stage.source).endsWith("NowPage.qml"))
        for (const key of ["library", "store", "mods", "downloads", "accounts", "settings", "about"]) {
            win.navigate(key)
            compare(win.routeKey, key)
            verify(String(stage.source).endsWith(key === "downloads" ? "DownloadsPage.qml"
                : key.charAt(0).toUpperCase() + key.slice(1) + "Page.qml"))
        }
        win.navigate("game/epic/Test%20Game")
        compare(win.routeKey, "game")
        compare(win.subpage, "epic/Test%20Game")
        compare(win.pageIndex, 1)
        verify(String(stage.source).endsWith("GamePage.qml"))
        win.navigate("add-game")
        compare(win.routeKey, "add-game")
        compare(win.pageIndex, 1)
        win.navigate("mods/somegame")
        compare(win.routeKey, "mods")
        compare(win.subpage, "somegame")
        // a game route without an id, and unknown keys, change nothing
        win.navigate("game/epic")
        compare(win.routeKey, "mods")
        win.navigate("bogus")
        compare(win.routeKey, "mods")
        win.close()
    }

    function test_sidebarSearchOpensPage() {
        const win = createTemporaryObject(app, testCase)
        const sidebar = findChild(win.contentItem, "sidebar")
        verify(sidebar)
        verify(sidebar.visible)
        sidebar.search.text = "nexus"
        sidebar.search.accepted()
        compare(win.routeKey, "mods")
        compare(sidebar.search.text, "")
        win.navigate("library")
        compare(win.pageIndex, 1)
        win.close()
    }

    function test_narrowDrawer() {
        const win = createTemporaryObject(app, testCase)
        const sidebar = findChild(win.contentItem, "sidebar")
        win.width = 680
        tryCompare(sidebar, "visible", false)
        win.focusSearch()
        tryCompare(sidebar, "visible", true)
        verify(win.drawerOpen)
        win.focusPage()
        verify(!win.drawerOpen)
        win.close()
    }

    function test_daemonStateAndEvents() {
        const win = createTemporaryObject(app, testCase)
        const spy = createTemporaryObject(eventSpy, testCase)
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "live"}))
        tryCompare(Frame.Hikari, "daemonState", "live")
        tryCompare(Frame.Hikari, "version", "0.9.4")
        nativeBridge.daemonEvent("library.changed", JSON.stringify({store: "epic"}))
        tryCompare(spy, "count", 2)
        compare(spy.signalArguments[1][0], "library.changed")
        compare(spy.signalArguments[1][1].store, "epic")
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "offline", error: "gone"}))
        tryCompare(Frame.Hikari, "daemonState", "offline")
        compare(Frame.Hikari.daemonError, "gone")
        win.close()
    }

    function test_callErrorNotifies() {
        const win = createTemporaryObject(app, testCase)
        const spy = createTemporaryObject(noticeSpy, testCase)
        Frame.Hikari.call("test.boom", {})
        tryCompare(spy, "count", 1)
        compare(spy.signalArguments[0][0], "boom happened")
        win.close()
    }

    function test_notifyCarriesAnOptionalAction() {
        const win = createTemporaryObject(app, testCase)
        let undone = false
        win.notify("Setting saved.", "Undo", () => { undone = true })
        const action = findChild(win.contentItem, "noticeAction")
        verify(action, "no notice action plaque")
        tryCompare(action, "visible", true)
        compare(action.text, "Undo")
        action.clicked()
        verify(undone, "the notice action did not run")
        // a plain notice carries no action
        win.notify("Just so you know.")
        const plain = findChild(win.contentItem, "noticeAction")
        verify(plain)
        tryCompare(plain, "visible", false)
        win.close()
    }

    function test_newerNoticeKeepsTheOlderUndo() {
        const win = createTemporaryObject(app, testCase)
        let undone = false
        win.notify("Setting saved.", "Undo", () => { undone = true })
        win.notify("Daemon error.")
        verify(findText(win.contentItem, "Setting saved."), "the newer notice replaced the older one")
        verify(findText(win.contentItem, "Daemon error."))
        const action = findChild(win.contentItem, "noticeAction")
        verify(action, "the newer notice dropped the older one's Undo")
        tryCompare(action, "visible", true)
        action.clicked()
        verify(undone, "the notice action did not run")
        verify(!findText(win.contentItem, "Setting saved."))
        verify(findText(win.contentItem, "Daemon error."))
        win.close()
    }

    function test_stickyNoticeOutlivesTheTimer() {
        const win = createTemporaryObject(app, testCase)
        win.notify("Hikari 0.9.5 is available", "Settings", () => {}, {tone: "attention", sticky: true})
        win.notify("Plain note.")
        verify(findText(win.contentItem, "Plain note."))
        // QML Timer uses CoarseTimer (up to 5% jitter on 5500ms -> ~5775ms plus
        // frame overhead under software rendering); wait cleanly for dismissal.
        tryVerify(() => !findText(win.contentItem, "Plain note."), 7500, "the timed notice stayed")
        wait(200)
        verify(findText(win.contentItem, "Hikari 0.9.5 is available"), "the sticky notice expired")
        win.close()
    }

    function test_noticeStackCapsAtThree() {
        const win = createTemporaryObject(app, testCase)
        win.notify("One.")
        win.notify("Two.")
        win.notify("Three.")
        win.notify("Four.")
        verify(!findText(win.contentItem, "One."), "the oldest notice was not dropped")
        verify(findText(win.contentItem, "Two."))
        verify(findText(win.contentItem, "Four."))
        win.close()
    }

    function test_ctrlZUndoesTheLatestNotice() {
        const win = createTemporaryObject(app, testCase)
        let undone = 0
        win.notify("First.", "Undo", () => { undone = 1 })
        win.notify("Second.", "Undo", () => { undone = 2 })
        keyClick(Qt.Key_Z, Qt.ControlModifier)
        compare(undone, 2, "Ctrl+Z did not undo the latest notice")
        verify(!findText(win.contentItem, "Second."))
        verify(findText(win.contentItem, "First."))
        keyClick(Qt.Key_Z, Qt.ControlModifier)
        compare(undone, 1)
        verify(typeof Lithic.undo === "function", "the dialog's Undo shortcut has no host handler")
        win.close()
    }

    function test_searchHotkeysPreferThePageFilter() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("library")
        tryCompare(findChild(win.contentItem, "stage"), "status", Loader.Ready)
        const filter = findChild(win.contentItem, "librarySearch")
        verify(filter, "no library filter field")
        wait(100)
        keyClick(Qt.Key_K, Qt.ControlModifier)
        tryVerify(() => filter.activeFocus, 5000, "Ctrl+K did not focus the page filter")
        win.navigate("about")
        wait(100)
        keyClick(Qt.Key_Slash)
        const sidebar = findChild(win.contentItem, "sidebar")
        tryVerify(() => sidebar.search.activeFocus, 5000, "'/' did not fall back to the page search")
        win.close()
    }

    function test_slashTypesIntoAFocusedField() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("add-game")
        tryCompare(findChild(win.contentItem, "stage"), "status", Loader.Ready)
        const field = findChild(win.contentItem, "addTitle")
        verify(field)
        field.forceActiveFocus()
        wait(100)
        keyClick("/")
        compare(field.text, "/", "the slash shortcut stole a keystroke from the field")
        win.close()
    }

    function test_escapeLeavesDetailRoutes() {
        const win = createTemporaryObject(app, testCase)
        win.navigate("game/epic/Test%20Game")
        tryCompare(findChild(win.contentItem, "stage"), "status", Loader.Ready)
        wait(100)
        keyClick(Qt.Key_Escape)
        compare(win.routeKey, "library", "Escape did not leave the title page")
        win.navigate("add-game/store")
        tryCompare(findChild(win.contentItem, "stage"), "status", Loader.Ready)
        wait(100)
        keyClick(Qt.Key_Escape)
        compare(win.routeKey, "store", "Escape did not return to the add game origin")
        // not while typing in a field
        win.navigate("add-game")
        tryCompare(findChild(win.contentItem, "stage"), "status", Loader.Ready)
        const field = findChild(win.contentItem, "addTitle")
        field.forceActiveFocus()
        wait(100)
        keyClick(Qt.Key_Escape)
        compare(win.routeKey, "add-game", "Escape left the page mid-edit")
        win.close()
    }

    function test_liveChecksForAnUpdate() {
        nativeBridge.updateAvailable = true
        const win = createTemporaryObject(app, testCase)
        // the transition to live checks once and keeps the result shared
        tryVerify(() => Frame.Hikari.updateInfo && Frame.Hikari.updateInfo.available)
        tryVerify(() => findText(win.contentItem, "Hikari 0.9.5 is available"))
        let placard = null
        each(win.contentItem, item => {
            if (!placard && String(item.objectName).indexOf("placard") === 0
                && item.text === "Hikari 0.9.5 is available") placard = item
        })
        verify(placard, "no update placard")
        const action = findButton(placard, "Settings")
        verify(action, "no Settings action on the update placard")
        action.clicked()
        compare(win.routeKey, "settings")
        win.close()
    }

    function test_sidebarActivityBadges() {
        const win = createTemporaryObject(app, testCase)
        const sidebar = findChild(win.contentItem, "sidebar")
        let activityRow = null, modsRow = null, settingsRow = null
        each(sidebar, item => {
            if (item.text === "Activity" && item.depth === 1) activityRow = item
            if (item.text === "Mods" && item.depth === 1) modsRow = item
            if (item.text === "Settings" && item.depth === 0) settingsRow = item
        })
        verify(activityRow && modsRow && settingsRow, "missing sidebar rows")
        compare(activityRow.activity, "")
        compare(modsRow.activity, "")
        compare(settingsRow.activity, "")
        // an install lights Activity even while another page is open
        nativeBridge.daemonEvent("install.progress", JSON.stringify({store: "epic", id: "g1", state: "downloading", percent: 10}))
        tryCompare(activityRow, "activity", "becoming")
        let notch = null
        each(activityRow, item => { if (!notch && item.corner === "topRight" && item.visible) notch = item })
        verify(notch, "no visible notch on the Activity row")
        nativeBridge.daemonEvent("install.progress", JSON.stringify({store: "epic", id: "g1", state: "done", percent: 100}))
        tryCompare(activityRow, "activity", "")
        // a mods job lights Mods while the page is closed
        nativeBridge.daemonEvent("mods.progress", JSON.stringify({job: "install", phase: "downloading"}))
        tryCompare(modsRow, "activity", "becoming")
        nativeBridge.daemonEvent("mods.done", JSON.stringify({job: "install", ok: true}))
        tryCompare(modsRow, "activity", "")
        // an available update lights Settings
        nativeBridge.updateAvailable = true
        win.checkForUpdate()
        tryCompare(settingsRow, "activity", "attention")
        win.close()
    }

    function test_replyToClosedPageIsDropped() {
        const win = createTemporaryObject(app, testCase)
        let delivered = false
        Frame.Hikari.call("test.slow", {}, () => delivered = true)
        win.navigate("library")
        nativeBridge.finishSlow()
        verify(!delivered, "a reply reached a page that had closed")
        win.close()
    }

    function test_copyAndLocalPath() {
        const win = createTemporaryObject(app, testCase)
        Frame.Hikari.copy("hikari status")
        compare(nativeBridge.copied, "hikari status")
        compare(Frame.Hikari.localPath("file:///tmp/game"), "/tmp/game")
        win.close()
    }

    function test_searchNoMatchQuotesQuery() {
        const win = createTemporaryObject(app, testCase)
        const sidebar = findChild(win.contentItem, "sidebar")
        sidebar.search.text = "zzznothing"
        tryVerify(() => findText(win.contentItem, "No pages match “zzznothing”"))
        win.close()
    }

    function test_clockStopsWithReducedMotion() {
        const win = createTemporaryObject(app, testCase)
        const timer = findChild(win, "clockTimer")
        verify(timer, "no clock timer in the masthead")
        Lithic.reduceMotion = true
        tryCompare(timer, "running", false)
        Lithic.reduceMotion = false
        win.close()
    }
}