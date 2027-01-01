import QtQuick
import QtQuick.Layouts
import Lithic
import ".."
import "library"

// Store sessions, import sources and the Nexus key: 2x2 Credential Matrix
// for store accounts above a balanced side-by-side split for import sources
// and Nexus modding credentials.
PageView {
    id: page

    property var nexus: null
    readonly property var sourceNames: ({epic: "Epic Games", gog: "GOG", amazon: "Amazon Games",
                                         heroic: "Heroic", steam: "Steam", local: Lithic.tr("Local games"),
                                         hubcap: "Hubcap+ SteaMoon"})
    readonly property var sources: Hikari.status?.stores || []
    readonly property var sourceById: {
        const m = {}
        for (const s of sources) m[s.store] = s
        return m
    }
    property var accountIds: []
    property var importIds: []
    readonly property int linkedCount: accountIds.filter(s => sourceById[s]?.logged_in).length
    readonly property bool twoCol: width >= 760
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
            : store === "scan" ? Lithic.tr("Scans existing launchers on this PC")
            : store === "sources" ? Lithic.tr("External JSON download catalogs")
            : Lithic.tr("Imports your %1 games").arg(sourceName(store))
    }
    function refresh() { Hikari.refreshStatus(); loadNexus() }
    function loadNexus() {
        Hikari.call("mods.account", {}, result => nexus = result, () => nexus = null)
    }
    Component.onCompleted: { Hikari.refreshStatus(); loadNexus() }

    function openBrowser(url) {
        if (Hikari.bridge && Hikari.bridge.openUrl) Hikari.bridge.openUrl(url)
        else Hikari.openUrl(url)
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name === "auth.changed" || name === "library.changed") Hikari.refreshStatus()
            else if (name === "daemon.state" && data.state === "live") { Hikari.refreshStatus(); loadNexus() }
        }
    }

    PageHeader {
        lead: Lithic.tr("Store sessions, import sources and modding keys.")
        facts: [
            {label: Lithic.tr("Connected"), value: page.linkedCount + " / " + page.accountIds.length, lit: page.linkedCount > 0},
            {label: Lithic.tr("Importers"), value: String(page.importIds.length)},
            {label: "Nexus", value: page.nexus?.stored ? Lithic.tr("Connected") : Lithic.tr("Not linked")}
        ]

        // Segmented mineral connection pip bar
        Row {
            visible: page.accountIds.length > 0
            spacing: 4
            Layout.alignment: Qt.AlignVCenter
            Repeater {
                model: page.accountIds
                delegate: CutRect {
                    required property var modelData
                    readonly property bool live: !!page.sourceById[modelData]?.logged_in
                    width: 18
                    height: 8
                    part: "badge"
                    fill: live ? Lithic.jade : Lithic.field
                    strokeColor: live ? Lithic.jade : Lithic.vein
                    strokeWidth: 1
                    scale: live ? 1.0 : 0.88
                    ChiselColorBehavior on fill { duration: Lithic.style.motion.select }
                    ChiselColorBehavior on strokeColor { duration: Lithic.style.motion.select }
                    ChiselNumberBehavior on scale { duration: Lithic.style.motion.select; mark: true }
                }
            }
        }
    }

    SectionTitle { text: Lithic.tr("Store accounts"); index: 1; total: 3 }

    // 2x2 Credential Matrix on wide viewports; open code flow spans full width
    GridLayout {
        Layout.fillWidth: true
        columns: page.twoCol ? 2 : 1
        columnSpacing: LithicTokens.space.s3
        rowSpacing: LithicTokens.space.s3

        Repeater {
            id: storeRows
            model: page.accountIds
            SpecimenCard {
                id: storeSlab
                required property var modelData
                required property int index
                readonly property string store: modelData
                readonly property var st: page.sourceById[store] || {logged_in: false}
                property bool busy: false
                property var flow: null
                property string loginError: ""
                property int loginSeq: 0
                onStChanged: if (st.logged_in && (flow || loginError)) { flow = null; loginError = ""; codeField.text = "" }
                objectName: "store-" + store
                Layout.fillWidth: true
                Layout.columnSpan: page.twoCol && !!flow ? 2 : 1
                Layout.alignment: Qt.AlignTop
                accentTone: st.logged_in ? "alive" : flow ? "attention" : loginError ? "failed" : ""
                accentEdge: "left"
                showNotch: true
                inset: LithicTokens.space.s3

                function login() {
                    if (busy) return
                    const seq = ++loginSeq
                    busy = true
                    loginError = ""
                    Hikari.call("auth.login.auto", {store}, () => {
                        if (seq !== loginSeq) return
                        busy = false
                        Hikari.refreshStatus()
                        hikari.notify(Lithic.tr("Signed in to %1").arg(page.sourceName(store)))
                    }, error => {
                        if (seq !== loginSeq) return
                        busy = false
                        const msg = String(error || "")
                        if (/no chromium|not available|chromium.*not found/i.test(msg)) {
                            startManual(true)
                        } else {
                            loginError = msg || Lithic.tr("Automatic login failed.")
                            hikari.notify(page.sourceName(store) + ": " + loginError)
                        }
                    }, 7 * 60 * 1000)
                }
                function cancelAutoLogin() {
                    loginSeq++
                    busy = false
                    loginError = ""
                }
                function startManual(openBrowser) {
                    const seq = ++loginSeq
                    busy = true
                    loginError = ""
                    Hikari.call("auth.login", {store}, started => {
                        if (seq !== loginSeq) return
                        busy = false
                        if (started.state !== "pending") return
                        flow = {url: started.url, hint: started.hint}
                        if (openBrowser && started.url) page.openBrowser(started.url)
                        hikari.notify(Lithic.tr("Finish in your browser, then paste the code"))
                    }, error => {
                        if (seq !== loginSeq) return
                        busy = false
                        loginError = String(error || "")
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

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s3

                        CutRect {
                            Layout.preferredWidth: 38
                            Layout.preferredHeight: 38
                            part: "button"
                            fill: Lithic.style.look.engraved ? Lithic.stone1 : Lithic.paint("field")
                            strokeColor: storeSlab.st.logged_in ? Lithic.jade : hikari.tone.guide
                            strokeWidth: 1
                            ChiselColorBehavior on strokeColor { duration: Lithic.style.motion.select }
                            StoreMark {
                                anchors.centerIn: parent
                                store: storeSlab.store
                                size: 18
                                ink: storeSlab.st.logged_in ? Lithic.fg : Lithic.fg3
                            }
                        }

                        ColumnLayout {
                            Layout.fillWidth: true
                            Layout.minimumWidth: 0
                            spacing: 2
                            Label {
                                Layout.fillWidth: true
                                text: page.sourceName(storeSlab.store)
                                typeRole: "title"
                                maximumLineCount: 1
                                elide: Text.ElideRight
                            }
                            Label {
                                Layout.fillWidth: true
                                text: storeSlab.st.logged_in
                                    ? (storeSlab.st.user || Lithic.tr("Session active"))
                                    : storeSlab.busy && !storeSlab.flow ? Lithic.tr("Waiting for login window") : Lithic.tr("Not signed in")
                                typeRole: "detail"
                                inkRole: "fg2"
                                maximumLineCount: 1
                                elide: Text.ElideRight
                            }
                        }

                        Claim {
                            Layout.alignment: Qt.AlignTop
                            tone: storeSlab.st.logged_in ? "alive" : "idle"
                            text: storeSlab.st.logged_in ? Lithic.tr("Connected") : Lithic.tr("Signed out")
                        }
                    }

                    Rectangle {
                        Layout.fillWidth: true
                        height: 1
                        color: hikari.tone.guide
                    }

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        Label {
                            Layout.fillWidth: true
                            text: storeSlab.st.logged_in
                                ? Lithic.tr("Catalogue sync active")
                                : Lithic.tr("Sign in to sync owned titles")
                            typeRole: "caption"
                            inkRole: "fg3"
                            maximumLineCount: 1
                            elide: Text.ElideRight
                        }
                        Action {
                            visible: storeSlab.st.logged_in
                            text: Lithic.tr("Log out")
                            kind: "quiet"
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

                    RowLayout {
                        visible: storeSlab.busy && !storeSlab.flow
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        Waiting {
                            objectName: "waiting-" + storeSlab.store
                            Layout.fillWidth: true
                            active: storeSlab.busy && !storeSlab.flow
                            text: Lithic.tr("Waiting for login window")
                        }
                        Action {
                            objectName: "cancelAuto-" + storeSlab.store
                            text: Lithic.tr("Cancel")
                            kind: "quiet"
                            onClicked: storeSlab.cancelAutoLogin()
                        }
                    }

                    ColumnLayout {
                        visible: !!storeSlab.loginError && !storeSlab.flow && !storeSlab.st.logged_in
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        BodyText {
                            objectName: "loginError-" + storeSlab.store
                            text: storeSlab.loginError
                            ink: Lithic.jasper
                        }
                        RowLayout {
                            spacing: LithicTokens.space.s2
                            Action {
                                objectName: "manualLogin-" + storeSlab.store
                                text: Lithic.tr("Manual login")
                                kind: "tonal"
                                onClicked: storeSlab.startManual(true)
                            }
                            Action {
                                text: Lithic.tr("Dismiss")
                                kind: "quiet"
                                onClicked: storeSlab.loginError = ""
                            }
                        }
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
                                kind: "tonal"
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
    }
    BodyText {
        visible: !page.accountIds.length
        muted: true
        text: Hikari.daemonState === "live" ? Lithic.tr("No store sign-ins are reporting.")
            : Lithic.tr("Store sign-ins appear once the daemon answers.")
    }

    // Side-by-side lower split: Import sources (left) + Nexus Mods & note (right)
    GridLayout {
        Layout.fillWidth: true
        columns: page.twoCol ? 2 : 1
        columnSpacing: LithicTokens.space.s4
        rowSpacing: LithicTokens.space.s4

        ColumnLayout {
            Layout.fillWidth: true
            Layout.preferredWidth: 58
            Layout.alignment: Qt.AlignTop
            spacing: Lithic.style.size.slabTitleGap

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
        }

        ColumnLayout {
            Layout.fillWidth: true
            Layout.preferredWidth: 42
            Layout.alignment: Qt.AlignTop
            spacing: Lithic.style.size.slabTitleGap

            SectionTitle { text: "Nexus Mods"; index: 3; total: 3 }
            SpecimenCard {
                accentTone: page.nexus?.stored ? "alive" : ""
                accentEdge: "top"
                inset: LithicTokens.space.s3
                ColumnLayout {
                    width: parent.width
                    spacing: LithicTokens.space.s3
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        Label {
                            Layout.fillWidth: true
                            text: Lithic.tr("Nexus session")
                            typeRole: "title"
                        }
                        Claim {
                            tone: page.nexus?.stored ? "alive" : "idle"
                            text: page.nexus?.stored ? Lithic.tr("Connected") : Lithic.tr("Not linked")
                        }
                    }
                    BodyText {
                        muted: true
                        text: page.nexus?.stored
                            ? [page.nexus.user ? Lithic.tr("Signed in as %1").arg(page.nexus.user) : Lithic.tr("Stored locally"),
                               page.nexus.premium ? Lithic.tr("Premium") : Lithic.tr("Free tier")].join(" · ")
                            : Lithic.tr("Manage Nexus sign-in or personal API keys from the Mods workspace.")
                    }
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        Action {
                            text: Lithic.tr("Open Mods")
                            kind: "tonal"
                            glyph: "extension"
                            onClicked: hikari.navigate("mods")
                        }
                        Action {
                            visible: !!page.nexus?.stored
                            text: Lithic.tr("Sign out")
                            kind: "quiet"
                            onClicked: {
                                const isKey = page.nexus && page.nexus.mode === "key"
                                Hikari.call(isKey ? "mods.nexus" : "mods.logout",
                                    isKey ? {action: "clear"} : {}, () => {
                                    page.nexus = {stored: false, premium: false}
                                    hikari.notify(Lithic.tr("Signed out of Nexus"))
                                }, error => hikari.notify(Lithic.tr("Sign out failed: %1").arg(error)))
                            }
                        }
                    }
                }
            }

            Slab {
                Layout.fillWidth: true
                inset: LithicTokens.space.s3
                BodyText {
                    width: parent.width
                    muted: true
                    text: Lithic.tr("Automatic login uses a private Chromium window and captures only the authorization code from the final redirect URL. Without Chromium, Hikari opens your default browser.")
                }
            }
        }
    }
}
