import QtQuick
import QtQuick.Layouts
import Lithic
import ".."

// Store sessions, import sources and the Nexus key. The source list is the
// daemon's own (daemon.status, the shared copy About reads), so every source
// the daemon reports shows here: stores with a sign-in as accounts, import
// sources as found or not found on this PC. Sign-in tries the automatic
// browser flow first and falls back to the manual code flow; both run through
// the daemon, so a login that takes minutes never blocks another call.
PageView {
    id: page

    property var nexus: null
    // Names for the sources we know; an unknown source still shows, named
    // from its id, so new import sources need no change here.
    readonly property var sourceNames: ({epic: "Epic Games", gog: "GOG", amazon: "Amazon Games",
                                         heroic: "Heroic", steam: "Steam", local: Lithic.tr("Local games"),
                                         hubcap: "Hubcap+ SteaMoon"})
    readonly property var sources: Hikari.status?.stores || []
    readonly property var sourceById: {
        const m = {}
        for (const s of sources) m[s.store] = s
        return m
    }
    // The row models only change when the source set changes, so a status
    // refresh never rebuilds a row mid-login and drops its code flow.
    property var accountIds: []
    property var importIds: []
    readonly property int linkedCount: accountIds.filter(s => sourceById[s]?.logged_in).length
    // Only the capture harness sets this, to open the manual code flow.
    readonly property string captureState: Lithic.environment("LITHIC_CAPTURE_PATH")
        ? Lithic.environment("HIKARI_CAPTURE_STATE") : ""
    property bool captureOpened: false

    onSourcesChanged: {
        const a = sources.filter(s => s.login).map(s => s.store)
        const i = sources.filter(s => !s.login).map(s => s.store)
        if (a.join(",") !== accountIds.join(",")) accountIds = a
        if (i.join(",") !== importIds.join(",")) importIds = i
        if (!captureOpened && captureState === "login" && accountIds.length
                && !sourceById[accountIds[0]]?.logged_in) {
            captureOpened = true
            Qt.callLater(() => storeRows.itemAt(0).startManual(false))
        }
    }

    function sourceName(store) {
        return sourceNames[store] || store.charAt(0).toUpperCase() + store.slice(1)
    }
    function importNote(store) {
        return store === "local" ? Lithic.tr("Games you added to Hikari yourself")
            : store === "hubcap" ? Lithic.tr("Games you installed from hubcapDB into slsteam-moon")
            : Lithic.tr("Imports your %1 games").arg(sourceName(store))
    }
    function refresh() { Hikari.refreshStatus(); loadNexus() }
    function loadNexus() {
        Hikari.call("mods.account", {}, result => nexus = result, () => nexus = null)
    }
    Component.onCompleted: { Hikari.refreshStatus(); loadNexus() }

    // The fake bridge in tests records this; the real bridge has no openUrl,
    // so the desktop browser opens it instead.
    function openBrowser(url) {
        if (Hikari.bridge && Hikari.bridge.openUrl) Hikari.bridge.openUrl(url)
        else Hikari.openUrl(url)
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name === "auth.changed" || name === "library.changed") Hikari.refreshStatus()
            // A reconnect re-reads the sessions, as the web link does: the
            // first read may have failed while the daemon was still starting.
            else if (name === "daemon.state" && data.state === "live") { Hikari.refreshStatus(); loadNexus() }
        }
    }

    PageHeader {
        lead: Lithic.tr("Store sessions, import sources and modding keys.")
        facts: [{label: Lithic.tr("Connected"), value: page.linkedCount + " / " + page.accountIds.length}]
    }

    SectionTitle { text: Lithic.tr("Store accounts"); index: 1; total: 3 }
    Repeater {
        id: storeRows
        model: page.accountIds
        Slab {
            id: storeSlab
            required property var modelData
            required property int index
            readonly property string store: modelData
            readonly property var st: page.sourceById[store] || {logged_in: false}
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
                    Hikari.refreshStatus()
                    hikari.notify(Lithic.tr("Signed in to %1").arg(page.sourceName(store)))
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
                    hikari.notify(Lithic.tr("Finish in your browser, then paste the code"))
                }, error => {
                    busy = false
                    hikari.notify(page.sourceName(store) + ": " + error)
                })
            }
            function finish() {
                const code = codeField.text.trim()
                if (!code) {
                    hikari.notify(Lithic.tr("Paste the authorization code first"))
                    return
                }
                busy = true
                Hikari.call("auth.login", {store, code}, () => {
                    busy = false
                    flow = null
                    codeField.text = ""
                    Hikari.refreshStatus()
                    hikari.notify(Lithic.tr("Signed in to %1").arg(page.sourceName(store)))
                }, error => {
                    busy = false
                    hikari.notify(page.sourceName(store) + ": " + error)
                })
            }
            function signOut() {
                busy = true
                Hikari.call("auth.logout", {store}, () => {
                    busy = false
                    Hikari.refreshStatus()
                    hikari.notify(Lithic.tr("Signed out of %1").arg(page.sourceName(store)))
                }, error => {
                    busy = false
                    hikari.notify(page.sourceName(store) + ": " + error)
                })
            }

            ColumnLayout {
                width: parent.width
                spacing: LithicTokens.space.s3
                SettingRow {
                    Layout.fillWidth: true
                    first: true
                    title: page.sourceName(storeSlab.store)
                    detail: storeSlab.st.logged_in
                        ? (storeSlab.st.user || Lithic.tr("Session active"))
                        : storeSlab.busy && !storeSlab.flow ? Lithic.tr("Waiting for login window") : Lithic.tr("Not signed in")
                    Claim {
                        anchors.verticalCenter: parent.verticalCenter
                        tone: storeSlab.st.logged_in ? "alive" : "idle"
                        text: storeSlab.st.logged_in ? Lithic.tr("Connected") : Lithic.tr("Signed out")
                    }
                    Action {
                        visible: storeSlab.st.logged_in
                        text: Lithic.tr("Log out")
                        kind: "line"
                        busy: storeSlab.busy
                        onClicked: storeSlab.signOut()
                    }
                    Action {
                        visible: !storeSlab.st.logged_in && !storeSlab.flow
                        text: Lithic.tr("Log in")
                        primary: true
                        busy: storeSlab.busy
                        onClicked: storeSlab.login()
                    }
                }
                Waiting {
                    objectName: "waiting-" + storeSlab.store
                    active: storeSlab.busy && !storeSlab.flow
                    text: Lithic.tr("Waiting for login window")
                }
                ColumnLayout {
                    visible: !!storeSlab.flow
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s3
                    BodyText {
                        muted: true
                        text: [Lithic.tr("Complete authentication in your browser, then paste the returned code."),
                               Hikari.say(storeSlab.flow?.hint)].filter(Boolean).join(" · ")
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        Field {
                            id: codeField
                            objectName: "code-" + storeSlab.store
                            Layout.fillWidth: true
                            label: Lithic.tr("Authorization code")
                            placeholderText: Lithic.tr("Paste code")
                            mono: true
                        }
                        Action {
                            text: Lithic.tr("Complete")
                            primary: true
                            busy: storeSlab.busy
                            onClicked: storeSlab.finish()
                        }
                        Action {
                            visible: !!storeSlab.flow?.url
                            text: Lithic.tr("Open browser")
                            kind: "line"
                            glyph: "open_in_new"
                            onClicked: page.openBrowser(storeSlab.flow.url)
                        }
                        Action {
                            text: Lithic.tr("Cancel")
                            kind: "quiet"
                            onClicked: { storeSlab.flow = null; codeField.text = "" }
                        }
                    }
                }
            }
        }
    }
    BodyText {
        visible: !page.accountIds.length
        muted: true
        text: Hikari.daemonState === "live" ? Lithic.tr("No store sign-ins are reporting.")
            : Lithic.tr("Store sign-ins appear once the daemon answers.")
    }

    SectionTitle { text: Lithic.tr("Import sources"); index: 2; total: 3 }
    Panel {
        spacingInside: 0
        Repeater {
            model: page.importIds
            SettingRow {
                id: importRow
                required property var modelData
                required property int index
                readonly property string store: modelData
                readonly property var src: page.sourceById[store] || ({})
                property bool busy: false
                objectName: "import-" + store
                Layout.fillWidth: true
                first: index === 0
                title: page.sourceName(store)
                detail: page.importNote(store)
                Claim {
                    // A source that cannot say whether it is on this PC
                    // gets no state claim rather than a guess.
                    visible: importRow.src.found !== undefined
                    anchors.verticalCenter: parent.verticalCenter
                    tone: importRow.src.found ? "alive" : "idle"
                    text: importRow.src.found ? Lithic.tr("Found") : Lithic.tr("Not found")
                }
                Action {
                    visible: !!importRow.src.refresh
                    text: Lithic.tr("Refresh")
                    kind: "quiet"
                    glyph: "refresh"
                    busy: importRow.busy
                    onClicked: {
                        importRow.busy = true
                        Hikari.call("library.refresh", {store: importRow.store}, result => {
                            importRow.busy = false
                            Hikari.refreshStatus()
                            const n = result.refreshed?.[importRow.store]
                            const name = page.sourceName(importRow.store)
                            hikari.notify(n === undefined ? Lithic.tr("%1 refreshed").arg(name)
                                : n === 1 ? Lithic.tr("%1 refreshed, 1 game").arg(name)
                                : Lithic.tr("%1 refreshed, %2 games").arg(name).arg(n))
                        }, error => {
                            importRow.busy = false
                            hikari.notify(page.sourceName(importRow.store) + ": " + error)
                        })
                    }
                }
            }
        }
        BodyText {
            visible: !page.importIds.length
            muted: true
            text: Lithic.tr("Import sources appear once the daemon answers.")
        }
    }

    SectionTitle { text: "Nexus Mods"; index: 3; total: 3 }
    Slab {
        Layout.fillWidth: true
        Layout.minimumWidth: 0
        tone: page.nexus?.stored ? "alive" : ""
        SettingRow {
            Layout.fillWidth: true
            first: true
            title: Lithic.tr("Nexus session")
            detail: page.nexus?.stored
                ? [page.nexus.user ? Lithic.tr("Signed in as %1").arg(page.nexus.user) : Lithic.tr("Stored locally"),
                   page.nexus.premium ? Lithic.tr("Premium") : Lithic.tr("Free tier")].join(" · ")
                : Lithic.tr("Manage Nexus sign-in or personal API keys from the Mods workspace.")
            Claim {
                anchors.verticalCenter: parent.verticalCenter
                tone: page.nexus?.stored ? "alive" : "idle"
                text: page.nexus?.stored ? Lithic.tr("Connected") : Lithic.tr("Not linked")
            }
            Action {
                visible: !!page.nexus?.stored
                text: Lithic.tr("Sign out")
                kind: "line"
                onClicked: {
                    Hikari.call("mods.logout", {}, () => {
                        page.nexus = {stored: false, premium: false}
                        hikari.notify(Lithic.tr("Signed out of Nexus"))
                    }, error => hikari.notify(Lithic.tr("Sign out failed: %1").arg(error)))
                }
            }
            Action {
                text: Lithic.tr("Open Mods")
                onClicked: hikari.navigate("mods")
            }
        }
    }

    BodyText {
        muted: true
        text: Lithic.tr("Automatic login uses a private Chromium window and captures only the authorization code from the final redirect URL. Without Chromium, Hikari opens your default browser.")
    }
}