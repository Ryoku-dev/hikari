import QtQuick
import QtQuick.Layouts
import Lithic
import ".."

// Store sessions and the Nexus key, ported from the web Accounts page.
// Sign-in tries the automatic browser
// flow first and falls back to the manual code flow; both run through the
// daemon, so a login that takes minutes never blocks another call.
PageView {
    id: page

    property var auth: ({})
    property var nexus: null
    readonly property var stores: ["epic", "gog", "amazon"]
    readonly property var storeNames: ({epic: "Epic Games", gog: "GOG", amazon: "Amazon Games"})
    readonly property int linkedCount: stores.filter(s => auth[s]?.logged_in).length
    // Only the capture harness sets this, to open the manual code flow.
    readonly property string captureState: Lithic.environment("LITHIC_CAPTURE_PATH")
        ? Lithic.environment("HIKARI_CAPTURE_STATE") : ""

    function refresh() { loadAuth(); loadNexus() }
    function loadAuth() {
        Hikari.call("auth.status", {}, result => {
            auth = result.stores || {}
            if (captureState === "login" && !auth.epic?.logged_in)
                storeRows.itemAt(0).startManual(false)
        }, () => {})
    }
    function loadNexus() {
        Hikari.call("mods.account", {}, result => nexus = result, () => nexus = null)
    }
    Component.onCompleted: { loadAuth(); loadNexus() }

    // The fake bridge in tests records this; the real bridge has no openUrl,
    // so the desktop browser opens it instead.
    function openBrowser(url) {
        if (Hikari.bridge && Hikari.bridge.openUrl) Hikari.bridge.openUrl(url)
        else Hikari.openUrl(url)
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name === "auth.changed") loadAuth()
            // A reconnect re-reads the sessions, as the web link does: the
            // first read may have failed while the daemon was still starting.
            else if (name === "daemon.state" && data.state === "live") { loadAuth(); loadNexus() }
        }
    }

    PageHeader {
        lead: "Store sessions and modding keys."
        facts: [{label: "Connected", value: page.linkedCount + " / " + page.stores.length}]
    }

    SectionTitle { text: "Store accounts"; index: 1; total: 2 }
    Repeater {
        id: storeRows
        model: page.stores
        Slab {
            id: storeSlab
            required property var modelData
            required property int index
            readonly property string store: modelData
            readonly property var st: page.auth[store] || {logged_in: false}
            property bool busy: false
            property var flow: null
            // A login that completes while the code slab is open (the auto
            // flow finishing late) closes it; a stale flow must not outlive
            // the connected session.
            onStChanged: if (st.logged_in && flow) { flow = null; codeField.text = "" }
            objectName: "store-" + store
            Layout.fillWidth: true
            Layout.minimumWidth: 0
            tone: st.logged_in ? "alive" : flow ? "attention" : ""

            function login() {
                if (busy) return
                busy = true
                // The daemon waits up to five minutes for the person in the
                // browser; give this call seven, like the web client did.
                Hikari.call("auth.login.auto", {store}, () => {
                    busy = false
                    page.loadAuth()
                    hikari.notify("Signed in to " + page.storeNames[store])
                }, () => {
                    // Automatic Chromium login unavailable; fall back to the code flow.
                    busy = false
                    startManual(true)
                }, 7 * 60 * 1000)
            }
            function startManual(openBrowser) {
                busy = true
                Hikari.call("auth.login", {store}, started => {
                    busy = false
                    if (started.state !== "pending") return
                    flow = {url: started.url, hint: started.hint}
                    if (openBrowser && started.url) page.openBrowser(started.url)
                    hikari.notify("Finish in your browser, then paste the code")
                }, error => {
                    busy = false
                    hikari.notify(page.storeNames[store] + ": " + error)
                })
            }
            function finish() {
                const code = codeField.text.trim()
                if (!code) {
                    hikari.notify("Paste the authorization code first")
                    return
                }
                busy = true
                Hikari.call("auth.login", {store, code}, () => {
                    busy = false
                    flow = null
                    codeField.text = ""
                    page.loadAuth()
                    hikari.notify("Signed in to " + page.storeNames[store])
                }, error => {
                    busy = false
                    hikari.notify(page.storeNames[store] + ": " + error)
                })
            }
            function signOut() {
                busy = true
                Hikari.call("auth.logout", {store}, () => {
                    busy = false
                    page.loadAuth()
                    hikari.notify("Signed out of " + page.storeNames[store])
                }, error => {
                    busy = false
                    hikari.notify(page.storeNames[store] + ": " + error)
                })
            }

            ColumnLayout {
                width: parent.width
                spacing: LithicTokens.space.s3
                SettingRow {
                    Layout.fillWidth: true
                    first: true
                    title: page.storeNames[storeSlab.store]
                    detail: storeSlab.st.logged_in
                        ? (storeSlab.st.user || storeSlab.st.user_id || "Session active")
                        : storeSlab.busy && !storeSlab.flow ? "Waiting for login window" : "Not signed in"
                    Claim {
                        anchors.verticalCenter: parent.verticalCenter
                        tone: storeSlab.st.logged_in ? "alive" : "idle"
                        text: storeSlab.st.logged_in ? "Connected" : "Signed out"
                    }
                    Action {
                        visible: storeSlab.st.logged_in
                        text: "Log out"
                        kind: "line"
                        busy: storeSlab.busy
                        onClicked: storeSlab.signOut()
                    }
                    Action {
                        visible: !storeSlab.st.logged_in && !storeSlab.flow
                        text: "Log in"
                        primary: true
                        busy: storeSlab.busy
                        onClicked: storeSlab.login()
                    }
                }
                Waiting {
                    objectName: "waiting-" + storeSlab.store
                    active: storeSlab.busy && !storeSlab.flow
                    text: "Waiting for login window"
                }
                ColumnLayout {
                    visible: !!storeSlab.flow
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s3
                    BodyText {
                        muted: true
                        text: ["Complete authentication in your browser, then paste the returned code.",
                               storeSlab.flow?.hint].filter(Boolean).join(" · ")
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        Field {
                            id: codeField
                            objectName: "code-" + storeSlab.store
                            Layout.fillWidth: true
                            label: "Authorization code"
                            placeholderText: "Paste code"
                            mono: true
                        }
                        Action {
                            text: "Complete"
                            primary: true
                            busy: storeSlab.busy
                            onClicked: storeSlab.finish()
                        }
                        Action {
                            visible: !!storeSlab.flow?.url
                            text: "Open browser"
                            kind: "line"
                            glyph: "open_in_new"
                            onClicked: page.openBrowser(storeSlab.flow.url)
                        }
                        Action {
                            text: "Cancel"
                            kind: "quiet"
                            onClicked: { storeSlab.flow = null; codeField.text = "" }
                        }
                    }
                }
            }
        }
    }

    SectionTitle { text: "Nexus Mods"; index: 2; total: 2 }
    Slab {
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        tone: page.nexus?.stored ? "alive" : ""
        SettingRow {
            Layout.fillWidth: true
            first: true
            title: "Nexus session"
            detail: page.nexus?.stored
                ? [page.nexus.user ? "Signed in as " + page.nexus.user : "Stored locally",
                   page.nexus.premium ? "Premium" : "Free tier"].join(" · ")
                : "Manage Nexus sign-in or personal API keys from the Mods workspace."
            Claim {
                anchors.verticalCenter: parent.verticalCenter
                tone: page.nexus?.stored ? "alive" : "idle"
                text: page.nexus?.stored ? "Connected" : "Not linked"
            }
            Action {
                visible: !!page.nexus?.stored
                text: "Sign out"
                kind: "line"
                onClicked: {
                    Hikari.call("mods.logout", {}, () => {
                        page.nexus = {stored: false, premium: false}
                        hikari.notify("Signed out of Nexus")
                    }, error => hikari.notify("Sign out failed: " + error))
                }
            }
            Action {
                text: "Open Mods"
                onClicked: hikari.navigate("mods")
            }
        }
    }

    BodyText {
        muted: true
        text: "Automatic login uses a private Chromium window and captures only the authorization code from the final redirect URL. Without Chromium, Hikari opens your default browser."
    }
}
