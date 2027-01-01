import QtQuick
import QtTest
import Lithic
import "../ui" as Frame
import "../ui/pages/library" as Lib

// Accounts on a local fake bridge: the session rows, the automatic login
// falling back to the manual code flow, sign-out, the import sources the
// daemon reports (including one the page has never heard of) and the Nexus
// session. The source list comes from daemon.status, the same copy About
// reads, so the two pages cannot disagree.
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
        property bool heroicFound: true
        property bool nexusStored: false
        property string nexusMode: ""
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
            if (method === "daemon.status") {
                response(id, JSON.stringify({version: "0.9.4", commit: "", uptime_seconds: 12,
                    socket: "/run/hikari.sock", stores: [
                        {store: "epic", login: true, refresh: true,
                         logged_in: epicIn, user: epicIn ? "tester" : ""},
                        {store: "gog", login: true, refresh: true,
                         logged_in: gogIn, user: gogIn ? "tester" : ""},
                        {store: "amazon", login: true, refresh: true, logged_in: false},
                        {store: "heroic", found: heroicFound},
                        {store: "steam", found: false},
                        {store: "local", found: true},
                        // A source the page has never heard of: it must still show.
                        {store: "lutris", found: true, refresh: true}
                    ]}), "")
                return
            }
            if (method === "library.refresh") {
                const refreshed = {}
                refreshed[p.store] = 4
                response(id, JSON.stringify({refreshed}), "")
                return
            }
            if (method === "mods.account") {
                response(id, JSON.stringify({stored: nexusStored, mode: nexusMode, premium: false,
                                             user: nexusStored ? "demoplayer" : ""}), "")
                return
            }
            if (method === "mods.nexus") {
                if (p.action === "clear") nexusStored = false
                response(id, JSON.stringify({stored: nexusStored}), "")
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
        Lib.LibraryData.covers = ({})
        Lib.LibraryData.coverPending = ({})
        Lib.LibraryData.coverQueue = []
        Lib.LibraryData.coverQueued = ({})
        Lib.LibraryData.coverFlushScheduled = false
        nativeBridge.calls = []
        nativeBridge.copied = ""
        nativeBridge.opened = ""
        nativeBridge.epicIn = true
        nativeBridge.gogIn = false
        nativeBridge.heroicFound = true
        nativeBridge.nexusStored = false
        nativeBridge.nexusMode = ""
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
        tryVerify(() => findChild(win.contentItem, "store-gog"))
        const slab = findChild(win.contentItem, "store-gog")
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
        tryVerify(() => findChild(win.contentItem, "store-gog"))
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
        tryVerify(() => findChild(win.contentItem, "store-gog"))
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
        tryVerify(() => findChild(win.contentItem, "store-epic"))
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
        tryVerify(() => called("daemon.status").length >= 1)
        const before = called("daemon.status").length
        nativeBridge.daemonEvent("auth.changed", JSON.stringify({store: "epic", logged_in: false}))
        tryVerify(() => called("daemon.status").length > before)
        win.close()
    }

    function test_reconnectReloadsSessions() {
        // Sessions now come from daemon.status; a first read that fails while
        // the daemon is starting must be retried when it goes live.
        nativeBridge.hold["daemon.status"] = true
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => called("daemon.status").length >= 1)
        nativeBridge.finish("daemon.status", "the daemon is still starting")
        nativeBridge.hold = {}
        const before = called("daemon.status").length
        nativeBridge.daemonEvent("daemon.state", JSON.stringify({state: "live"}))
        tryVerify(() => called("daemon.status").length > before)
        tryVerify(() => findText(win.contentItem, "tester"))
        win.close()
    }

    function test_slowLoginWaitsWithoutBlocking() {
        nativeBridge.hold["auth.login.auto"] = true
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findChild(win.contentItem, "store-gog"))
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

    // Regression: Heroic showed in About's store list but not in Accounts,
    // which hardcoded the three sign-in stores. Every import source the
    // daemon reports must show with an honest found state and what it brings.
    function test_importSourcesShowFoundState() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findChild(win.contentItem, "import-heroic"))
        const heroic = findChild(win.contentItem, "import-heroic")
        verify(findText(heroic, "Heroic"))
        verify(findText(heroic, "Imports your Heroic games"))
        verify(findText(heroic, "Found"))
        const steam = findChild(win.contentItem, "import-steam")
        verify(steam)
        verify(findText(steam, "Not found"))
        const local = findChild(win.contentItem, "import-local")
        verify(local)
        verify(findText(local, "Local games"))
        verify(findText(local, "Games you added to Hikari yourself"))
        verify(findText(local, "Found"))
        win.close()
    }

    // A source added to the daemon later (here Lutris) must appear without
    // any per-source code in the page.
    function test_unknownSourceAppearsWithoutCode() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findChild(win.contentItem, "import-lutris"))
        const row = findChild(win.contentItem, "import-lutris")
        verify(findText(row, "Lutris"))
        verify(findText(row, "Imports your Lutris games"))
        verify(findText(row, "Found"))
        win.close()
    }

    function test_importRefreshWhereSupported() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findChild(win.contentItem, "import-lutris"))
        const lutris = findChild(win.contentItem, "import-lutris")
        const heroic = findChild(win.contentItem, "import-heroic")
        // The daemon reports Refresh support per store; heroic has none.
        verify(!findButton(heroic, "Refresh"))
        findButton(lutris, "Refresh").clicked()
        tryVerify(() => called("library.refresh").some(c => JSON.parse(c[1]).store === "lutris"))
        tryVerify(() => findText(win.contentItem, "Lutris refreshed, 4 games"))
        win.close()
    }

    function test_foundStateFollowsDaemon() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findChild(win.contentItem, "import-heroic"))
        verify(findText(findChild(win.contentItem, "import-heroic"), "Found"))
        nativeBridge.heroicFound = false
        nativeBridge.daemonEvent("library.changed", JSON.stringify({store: "heroic"}))
        tryVerify(() => findText(findChild(win.contentItem, "import-heroic"), "Not found"))
        win.close()
    }

    // A status refresh while a code flow is open must not rebuild the row
    // and throw away the pasted code.
    function test_statusRefreshKeepsOpenCodeFlow() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findChild(win.contentItem, "store-gog"))
        const slab = findChild(win.contentItem, "store-gog")
        findButton(slab, "Log in").clicked()
        const field = findChild(slab, "code-gog")
        tryCompare(field, "visible", true)
        field.text = "abc"
        Frame.Hikari.refreshStatus()
        tryVerify(() => called("daemon.status").length >= 2)
        const after = findChild(win.contentItem, "code-gog")
        verify(after)
        verify(after.visible)
        compare(after.text, "abc")
        win.close()
    }

    // About and Accounts read the same daemon.status copy, so every source
    // listed on one is listed on the other.
    function test_aboutAndAccountsAgree() {
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findChild(win.contentItem, "import-heroic"))
        win.navigate("about")
        tryVerify(() => findText(win.contentItem, "heroic"))
        verify(findText(win.contentItem, "lutris"))
        verify(findText(win.contentItem, "local"))
        win.close()
    }

    function test_autoLoginErrorShowsManualButtonAndCancel() {
        nativeBridge.hold["auth.login.auto"] = true
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findChild(win.contentItem, "store-gog"))
        const slab = findChild(win.contentItem, "store-gog")

        // Cancel button works during busy auto-login.
        findButton(slab, "Log in").clicked()
        const cancelAuto = findChild(slab, "cancelAuto-gog")
        verify(cancelAuto && cancelAuto.visible, "Cancel button should show during auto-login")
        cancelAuto.clicked()
        verify(!slab.busy, "Cancel should reset busy state")
        // Late error for canceled attempt must be ignored.
        nativeBridge.finish("auth.login.auto", "no chromium here")
        verify(!slab.flow, "stale canceled error must not open manual flow")

        // Non-browser error shows error message + Manual login button instead of auto-opening.
        findButton(slab, "Log in").clicked()
        nativeBridge.finish("auth.login.auto", "server returned HTTP 500")
        const errText = findChild(slab, "loginError-gog")
        const manualBtn = findChild(slab, "manualLogin-gog")
        tryVerify(() => errText && errText.visible && errText.text === "server returned HTTP 500")
        verify(manualBtn && manualBtn.visible, "Manual login button should be offered on non-browser error")
        verify(!slab.flow, "manual flow must NOT auto-open on non-browser error")

        // Clicking Manual login opens the code flow.
        manualBtn.clicked()
        tryVerify(() => !!slab.flow)
        nativeBridge.hold = {}
        win.close()
    }

    function test_nexusKeyModeSignOutClearsKey() {
        nativeBridge.nexusStored = true
        nativeBridge.nexusMode = "key"
        const win = createTemporaryObject(app, testCase)
        tryVerify(() => findTextWith(win.contentItem, "Signed in as demoplayer"))
        findButton(win.contentItem, "Sign out").clicked()
        tryVerify(() => called("mods.nexus").length === 1)
        compare(JSON.parse(called("mods.nexus")[0][1]).action, "clear")
        tryVerify(() => findText(win.contentItem, "Signed out of Nexus"))
        win.close()
    }
}