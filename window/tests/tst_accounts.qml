import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// Accounts on a local fake bridge: the session rows, the automatic login
// falling back to the manual code flow, sign-out and the Nexus session.
TestCase {
    id: testCase
    name: "AccountsPage"
    when: windowShown
    property string initialPage: "accounts"
    property string initialLink: ""

    QtObject {
        id: nativeBridge
        readonly property bool showGloss: true
        property var calls: []
        property string copied: ""
        property string opened: ""
        property bool epicIn: true
        property bool gogIn: false
        property bool nexusStored: false
        property var hold: ({})
        property var pending: ({})
        signal response(int id, string data, string problem)
        signal daemonEvent(string name, string data)
        signal appearanceChanged()
        function call(id, method, params, timeoutMs) {
            calls = calls.concat([[method, params, timeoutMs]])
            if (hold[method]) { pending[method] = id; return }
            answer(id, method, params)
        }
        function answer(id, method, params) {
            const p = JSON.parse(params)
            if (method === "auth.status") {
                response(id, JSON.stringify({stores: {
                    epic: {logged_in: epicIn, user: epicIn ? "tester" : ""},
                    gog: {logged_in: gogIn, user: gogIn ? "tester" : ""},
                    amazon: {logged_in: false}}}), "")
                return
            }
            if (method === "mods.account") {
                response(id, JSON.stringify({stored: nexusStored, premium: false,
                                             user: nexusStored ? "demoplayer" : ""}), "")
                return
            }
            if (method === "auth.login.auto") { response(id, "", "automatic login is not available"); return }
            if (method === "auth.login") {
                if (p.code) {
                    if (p.store === "gog") gogIn = true
                    response(id, JSON.stringify({state: "ok"}), "")
                } else {
                    response(id, JSON.stringify({state: "pending", url: "https://example.invalid/login", hint: "demo hint"}), "")
                }
                return
            }
            if (method === "auth.logout") { if (p.store === "epic") epicIn = false; response(id, "{}", ""); return }
            if (method === "mods.logout") { nexusStored = false; response(id, JSON.stringify({stored: false}), ""); return }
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
        function openUrl(url) { opened = url }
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
        nativeBridge.calls = []
        nativeBridge.copied = ""
        nativeBridge.opened = ""
        nativeBridge.epicIn = true
        nativeBridge.gogIn = false
        nativeBridge.nexusStored = false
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

    function test_sessionsAndNexus() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findText(win.contentItem, "tester"))
        verify(findText(win.contentItem, "1 / 3"))
        verify(findText(win.contentItem, "Connected"))
        verify(findText(win.contentItem, "Signed out"))
        verify(findText(win.contentItem, "Not linked"))
        findButton(win.contentItem, "Open Mods").clicked()
        compare(win.routeKey, "mods")
        win.close()
    }

    function test_loginFallsBackToManualFlow() {
        const win = createTemporaryObject(app, testCase)
        const slab = findChild(win.contentItem, "store-gog")
        verify(slab)
        findButton(slab, "Log in").clicked()
        tryVerify(() => called("auth.login.auto").length === 1)
        const field = findChild(slab, "code-gog")
        verify(field)
        tryCompare(field, "visible", true)
        compare(nativeBridge.opened, "https://example.invalid/login")
        tryVerify(() => findText(win.contentItem, "Finish in your browser, then paste the code"))
        verify(findTextWith(slab, "demo hint"))
        // Completing the flow signs the store in and hides the code entry.
        field.text = "abc"
        findButton(slab, "Complete").clicked()
        tryVerify(() => called("auth.login").some(c => JSON.parse(c[1]).code === "abc"))
        tryVerify(() => findText(win.contentItem, "Signed in to GOG"))
        tryCompare(field, "visible", false)
        tryVerify(() => findText(slab, "Connected"))
        win.close()
    }

    function test_autoLoginWaitsSevenMinutes() {
        const win = createTemporaryObject(app, testCase)
        const slab = findChild(win.contentItem, "store-gog")
        findButton(slab, "Log in").clicked()
        tryVerify(() => called("auth.login.auto").length === 1)
        // The daemon waits five minutes for the person; the call must not
        // die at the 30 s default and open a second login.
        compare(called("auth.login.auto")[0][2], 7 * 60 * 1000)
        win.close()
    }

    function test_lateLoginClearsManualFlow() {
        const win = createTemporaryObject(app, testCase)
        const slab = findChild(win.contentItem, "store-gog")
        findButton(slab, "Log in").clicked()
        const field = findChild(slab, "code-gog")
        tryCompare(field, "visible", true)
        // The login completes daemon-side while the code slab is open.
        nativeBridge.gogIn = true
        nativeBridge.daemonEvent("auth.changed", JSON.stringify({store: "gog", logged_in: true}))
        tryCompare(field, "visible", false)
        tryVerify(() => findText(slab, "Connected"))
        win.close()
    }

    function test_emptyCodeIsRefused() {
        const win = createTemporaryObject(app, testCase)
        const slab = findChild(win.contentItem, "store-gog")
        findButton(slab, "Log in").clicked()
        const field = findChild(slab, "code-gog")
        tryCompare(field, "visible", true)
        findButton(slab, "Complete").clicked()
        tryVerify(() => findText(win.contentItem, "Paste the authorization code first"))
        verify(!called("auth.login").some(c => JSON.parse(c[1]).code))
        win.close()
    }

    function test_cancelFlow() {
        const win = createTemporaryObject(app, testCase)
        const slab = findChild(win.contentItem, "store-gog")
        findButton(slab, "Log in").clicked()
        const field = findChild(slab, "code-gog")
        tryCompare(field, "visible", true)
        findButton(slab, "Cancel").clicked()
        tryCompare(field, "visible", false)
        verify(findButton(slab, "Log in"))
        win.close()
    }

    function test_signOut() {
        const win = createTemporaryObject(app, testCase)
        const slab = findChild(win.contentItem, "store-epic")
        tryVerify(() => findText(slab, "Connected"))
        findButton(slab, "Log out").clicked()
        tryVerify(() => called("auth.logout").length === 1)
        compare(JSON.parse(called("auth.logout")[0][1]).store, "epic")
        tryVerify(() => findText(win.contentItem, "Signed out of Epic Games"))
        tryVerify(() => findText(slab, "Not signed in"))
        verify(findButton(slab, "Log in"))
        win.close()
    }

    function test_nexusSignOut() {
        nativeBridge.nexusStored = true
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findTextWith(win.contentItem, "Signed in as demoplayer"))
        findButton(win.contentItem, "Sign out").clicked()
        tryVerify(() => called("mods.logout").length === 1)
        tryVerify(() => findText(win.contentItem, "Signed out of Nexus"))
        tryVerify(() => findText(win.contentItem, "Not linked"))
        win.close()
    }

    function test_authChangedReloads() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => called("auth.status").length >= 1)
        const before = called("auth.status").length
        nativeBridge.daemonEvent("auth.changed", JSON.stringify({store: "epic", logged_in: false}))
        tryVerify(() => called("auth.status").length > before)
        win.close()
    }

    function test_reconnectReloadsSessions() {
        nativeBridge.hold["auth.status"] = true
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => called("auth.status").length === 1)
        verify(findText(win.contentItem, "Not signed in"))
        nativeBridge.finish("auth.status", "the daemon is still starting")
        nativeBridge.hold = {}
        const before = called("auth.status").length
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "live"}))
        tryVerify(() => called("auth.status").length > before)
        tryVerify(() => findText(win.contentItem, "tester"))
        win.close()
    }

    function test_slowLoginWaitsWithoutBlocking() {
        nativeBridge.hold["auth.login.auto"] = true
        const win = createTemporaryObject(app, testCase)
        const slab = findChild(win.contentItem, "store-gog")
        findButton(slab, "Log in").clicked()
        const waiting = findChild(slab, "waiting-gog")
        verify(waiting)
        verify(waiting.active)
        tryVerify(() => findText(slab, "Waiting for login window"))
        // A minutes-long login must not hold up other calls.
        let answered = false
        Frame.Hikari.call("mods.account", {}, () => answered = true)
        tryVerify(() => answered)
        nativeBridge.finish("auth.login.auto", "no chromium here")
        const field = findChild(slab, "code-gog")
        tryCompare(field, "visible", true)
        verify(!waiting.active)
        win.close()
    }
}
