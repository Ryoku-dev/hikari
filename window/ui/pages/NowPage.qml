import QtQuick
import QtQuick.Layouts
import Lithic
import ".."
import "library"
import "now"
import "now/now.js" as Now

// What is running and what to resume: Specimen Frontispiece + Asymmetric
// 3-Zone Flight Deck. Reads the library, the sign-ins and the daemon status
// once, then follows library.changed, install.progress, game.state and
// auth.changed. The featured title is the running game, else the installing
// one, else the most recently played, else a favourite, else the first
// installed title.
PageView {
    id: now

    property var games: []
    // the shared copies, so a job that ran while this page was closed shows
    readonly property var installs: LibraryData.installs
    readonly property var running: LibraryData.running
    property var auth: ({})
    property bool loading: true
    property bool loaded: false
    property string loadError: ""
    property bool refreshing: false
    property var launching: ({})

    readonly property bool twoCol: width >= 760
    readonly property int installedCount: games.filter(g => g.installed).length
    readonly property int updatesCount: games.filter(g => g.update_available).length
    readonly property var failedInstalls: Object.values(installs).filter(i => i.state === "failed")
    readonly property var activeInstalls: Object.values(installs).filter(i => i.state !== "failed")
    readonly property int runningCount: Object.keys(running).length
    readonly property int signedInCount: Object.values(auth).filter(s => s.logged_in).length
    readonly property bool needsAttention: updatesCount > 0 || failedInstalls.length > 0 || signedInCount === 0

    readonly property var featured: {
        const runningGame = games.find(g => running[Now.key(g)])
        if (runningGame) return runningGame
        const installingGame = games.find(g => installs[Now.key(g)])
        if (installingGame) return installingGame
        const recent = games.filter(g => g.installed && g.last_played)
            .sort((a, b) => (b.last_played || "").localeCompare(a.last_played || ""))[0]
        if (recent) return recent
        const fav = games.find(g => g.installed && g.favorite)
        if (fav) return fav
        return games.find(g => g.installed) || games[0] || null
    }
    readonly property string featuredKey: featured ? Now.key(featured) : ""
    readonly property var featuredRun: featuredKey ? running[featuredKey] || null : null
    readonly property var featuredInstall: featuredKey ? installs[featuredKey] || null : null
    readonly property string featuredTone: featuredRun ? "alive"
        : featuredInstall?.state === "failed" ? "failed"
        : featuredInstall ? "becoming"
        : featured?.update_available ? "attention"
        : featured?.installed ? "alive" : "idle"
    readonly property string featuredClaim: featuredRun ? Lithic.tr("Running")
        : featuredInstall?.state === "failed" ? Lithic.tr("Install failed")
        : featuredInstall ? Lithic.tr("Installing")
        : featured?.update_available ? Lithic.tr("Update ready")
        : featured?.installed ? Lithic.tr("Ready to launch") : Lithic.tr("In catalogue")

    readonly property var quickShelf: games.filter(g => g.installed)
        .sort((a, b) => {
            if (!!a.favorite !== !!b.favorite) return a.favorite ? -1 : 1
            return (b.last_played || "").localeCompare(a.last_played || "")
        }).slice(0, 5)

    // Hung-print gallery strip: featured game plus top library titles (up to 5)
    readonly property var galleryGames: {
        const list = []
        const seen = {}
        const push = g => {
            if (!g) return
            const k = Now.key(g)
            if (seen[k]) return
            seen[k] = true
            list.push(g)
        }
        push(featured)
        for (const g of quickShelf) { if (list.length >= 5) break; push(g) }
        for (const g of games) { if (list.length >= 5) break; push(g) }
        return list
    }
    property int hoveredPrint: -1
    property int pickedStore: -1

    readonly property var storeBreakdown: {
        const counts = {}
        for (const g of games) {
            const s = g.store.toLowerCase()
            counts[s] = (counts[s] || 0) + 1
        }
        const order = ["epic", "gog", "amazon", "steam", "hubcap", "local"]
        for (const k of Object.keys(counts))
            if (!order.includes(k)) order.push(k)
        return order
            .map(k => ({key: k, label: LibraryData.storeLabel(k), value: counts[k] || 0, inkRole: Now.storeInkRole(k)}))
            .filter(e => e.value > 0)
    }
    readonly property real storeMax: Math.max(1, ...storeBreakdown.map(e => e.value))
    readonly property var engineStats: {
        const entries = Object.values(Hikari.status?.engines || {})
        return {ready: entries.filter(e => e.available).length, total: entries.length}
    }

    function refresh() { syncAll() }
    Component.onCompleted: { reloadLibrary(); LibraryData.loadRunning(); reloadAuth(); Hikari.refreshStatus() }

    function reloadLibrary(done) {
        Hikari.call("library.list", {}, result => {
            games = result.games || []
            loading = false
            loaded = true
            loadError = ""
            if (done) done("")
        }, error => {
            loading = false
            loaded = true
            if (!games.length) loadError = error
            if (done) done(error)
        })
    }
    function reloadAuth() {
        Hikari.call("auth.status", {}, result => { auth = result.stores || {} })
    }
    function syncAll() {
        if (refreshing) return
        refreshing = true
        Hikari.call("library.refresh", {}, () => finishSync(null), error => finishSync(error))
    }
    function finishSync(error) {
        LibraryData.loadRunning()
        reloadAuth()
        Hikari.refreshStatus()
        reloadLibrary(reloadError => {
            refreshing = false
            const problem = error || reloadError
            hikari.notify(problem ? Lithic.tr("Refresh failed. %1").arg(Hikari.say(problem)) : Lithic.tr("Library refreshed."))
        })
    }
    function playOrStop(game) {
        const k = Now.key(game)
        launching = Object.assign({}, launching, {[k]: true})
        const clear = () => {
            const next = Object.assign({}, launching)
            delete next[k]
            launching = next
        }
        if (running[k]) {
            Hikari.call("game.stop", {store: game.store, id: game.id},
                () => { clear(); hikari.notify(Lithic.tr("Stop requested for %1.").arg(game.title)) },
                error => { clear(); hikari.notify(Lithic.tr("Could not stop %1. %2").arg(game.title).arg(error)) })
        } else {
            Hikari.call("game.launch", {store: game.store, id: game.id},
                () => { clear(); hikari.notify(Lithic.tr("Launching %1.").arg(game.title)) },
                error => { clear(); hikari.notify(Lithic.tr("Could not launch %1. %2").arg(game.title).arg(error)) })
        }
    }
    function openSheet(game, artItem) {
        if (artItem) hikari.flyCover(artItem, artItem.resolvedSource, Now.key(game))
        hikari.navigate("game/" + game.store + "/" + encodeURIComponent(game.id))
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (name === "library.changed") now.reloadLibrary()
            else if (name === "auth.changed") now.reloadAuth()
            else if (name === "daemon.state" && data.state === "live") { now.reloadLibrary(); now.reloadAuth() }
        }
    }

    sectionItems: games.length ? [
        {name: Lithic.tr("Quick launch"), item: shelfColumn},
        {name: Lithic.tr("Library breakdown"), item: breakdownColumn}
    ] : []

    PageHeader {
        lead: Lithic.tr("Open, play, leave cleanly.")
        facts: now.games.length ? [
            {label: Lithic.tr("Installed"), value: now.installedCount + " / " + now.games.length},
            {label: Lithic.tr("Running"), value: String(now.runningCount), lit: now.runningCount > 0},
            {label: Lithic.tr("Updates"), value: String(now.updatesCount), lit: now.updatesCount > 0}
        ] : []

        Action {
            text: Lithic.tr("Refresh")
            kind: "quiet"
            glyph: "refresh"
            busy: now.refreshing
            onClicked: now.syncAll()
        }
        Action {
            id: addLocalBtn
            text: Lithic.tr("Add local game")
            kind: "tonal"
            glyph: "add"
            onClicked: hikari.openAddGame(addLocalBtn, "now")
        }
    }

    Waiting {
        objectName: "libraryWaiting"
        Layout.fillWidth: true
        active: now.loading && !now.games.length
        text: Lithic.tr("Reading the library")
    }
    ColumnLayout {
        visible: !!now.loadError && !now.games.length
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        BodyText {
            text: Lithic.tr("Could not read the library. %1").arg(now.loadError)
            ink: Lithic.jasper
        }
        Action {
            text: Lithic.tr("Retry")
            kind: "quiet"
            glyph: "refresh"
            onClicked: { now.loadError = ""; now.loading = true; now.reloadLibrary() }
        }
    }
    Empty {
        visible: now.loaded && !now.loading && !now.games.length && !now.loadError
        Layout.alignment: Qt.AlignHCenter
        glyph: "sports_esports"
        title: Lithic.tr("Nothing on the desk yet")
        body: Lithic.tr("Link a store in Accounts or add a local executable to start building your library.")
        actions: [{text: Lithic.tr("Open Accounts"), kind: "gold"}, {text: Lithic.tr("Add local game"), kind: "line"}]
        onActionTriggered: index => index === 0 ? hikari.navigate("accounts") : hikari.openAddGame(null, "now")
    }

    // Widescreen Specimen Frontispiece Hero: full-width neutral stone slab with
    // mineral left edge rule, cover specimen, structured 4-cell mono spec strip,
    // and right-docked primary launch command.
    SpecimenCard {
        visible: !!now.featured
        accentTone: now.featuredTone
        accentEdge: "left"
        showNotch: true
        inset: LithicTokens.space.s2

        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2

            GridLayout {
                Layout.fillWidth: true
                columns: now.twoCol ? 3 : 1
                columnSpacing: LithicTokens.space.s4
                rowSpacing: LithicTokens.space.s2

                GameArt {
                    id: heroArt
                    Layout.alignment: now.twoCol ? Qt.AlignVCenter : Qt.AlignHCenter
                    Layout.preferredWidth: now.twoCol ? 96 : 120
                    Layout.preferredHeight: Math.round(Layout.preferredWidth * 4 / 3)
                    game: now.featured
                    MouseArea {
                        anchors.fill: parent
                        cursorShape: Qt.PointingHandCursor
                        onClicked: if (now.featured) now.openSheet(now.featured, heroArt)
                    }
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    Layout.minimumWidth: 0
                    Layout.alignment: Qt.AlignVCenter
                    spacing: LithicTokens.space.s2

                    RowLayout {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        Label {
                            text: now.featuredRun ? Lithic.tr("On screen") : Lithic.tr("Up next")
                            typeRole: "monoSm"
                            stamp: true
                            ink: Lithic.goldInk
                        }
                        Rectangle {
                            visible: hikari.tone.engraved
                            width: 1
                            height: 10
                            color: hikari.tone.guideLit
                        }
                        StoreMark { store: now.featured?.store || ""; size: 13; ink: Lithic.fg2 }
                        Label {
                            text: LibraryData.storeLabel(now.featured?.store)
                            typeRole: "monoSm"
                            stamp: true
                            inkRole: "fg2"
                        }
                        Item { Layout.fillWidth: true }
                        Claim { visible: !now.twoCol; tone: now.featuredTone; text: now.featuredClaim }
                    }

                    Label {
                        Layout.fillWidth: true
                        text: now.featured?.title || ""
                        typeRole: "sentence"
                        wrapMode: Text.Wrap
                        maximumLineCount: 2
                        elide: Text.ElideRight
                    }

                    Rectangle {
                        Layout.fillWidth: true
                        height: 1
                        color: hikari.tone.guide
                    }

                    GridLayout {
                        Layout.fillWidth: true
                        columns: now.twoCol ? 3 : 2
                        columnSpacing: LithicTokens.space.s4
                        rowSpacing: LithicTokens.space.s2

                        SpecCell {
                            Layout.fillWidth: true
                            label: Lithic.tr("Studio")
                            value: now.featured?.developer || LibraryData.storeLabel(now.featured?.store)
                        }
                        SpecCell {
                            Layout.fillWidth: true
                            label: Lithic.tr("On disk")
                            value: now.featured?.install_size || "-"
                            mono: true
                        }
                        SpecCell {
                            Layout.fillWidth: true
                            label: Lithic.tr("Last played")
                            value: now.featured?.last_played ? Now.day(now.featured?.last_played) : Lithic.tr("Never")
                        }
                    }
                }

                // Right Command Dock (wide vertical stack) or inline strip (narrow)
                ColumnLayout {
                    Layout.alignment: now.twoCol ? (Qt.AlignRight | Qt.AlignVCenter) : Qt.AlignLeft
                    Layout.preferredWidth: now.twoCol ? 156 : -1
                    Layout.fillWidth: !now.twoCol
                    spacing: LithicTokens.space.s2

                    Claim {
                        visible: now.twoCol
                        Layout.alignment: Qt.AlignRight
                        tone: now.featuredTone
                        text: now.featuredClaim
                    }
                    GridLayout {
                        Layout.fillWidth: true
                        columns: now.twoCol ? 1 : 2
                        columnSpacing: LithicTokens.space.s2
                        rowSpacing: LithicTokens.space.s2

                        Action {
                            objectName: "featuredAction"
                            visible: !!now.featured?.installed
                            Layout.fillWidth: now.twoCol
                            primary: true
                            small: false
                            glyph: now.featuredRun ? "stop" : "play_arrow"
                            text: now.featuredRun ? Lithic.tr("Stop") : Lithic.tr("Play")
                            busy: !!now.launching[now.featuredKey]
                            onClicked: now.playOrStop(now.featured)
                        }
                        Action {
                            visible: !now.featured?.installed
                            Layout.fillWidth: now.twoCol
                            primary: true
                            small: false
                            glyph: "download"
                            text: Lithic.tr("Install")
                            onClicked: now.openSheet(now.featured)
                        }
                        Action {
                            Layout.fillWidth: now.twoCol
                            text: Lithic.tr("Open sheet")
                            kind: "tonal"
                            glyph: "arrow_forward"
                            onClicked: now.openSheet(now.featured, heroArt)
                        }
                    }
                }
            }

            BladeProgress {
                Layout.fillWidth: true
                visible: !!now.featuredInstall && now.featuredInstall.state !== "failed"
                value: (now.featuredInstall?.percent || 0) / 100
                indeterminate: !!now.featuredInstall && now.featuredInstall.percent == null
                active: visible
            }
        }
    }

    // ryofiles Home.qml-inspired flex-accordion shelf: hovering any print expands
    // it smoothly on the style's spring while neighbors compress; clicking flies
    // its cover directly into the GamePage hero.
    ColumnLayout {
        visible: now.twoCol && now.galleryGames.length >= 2
        Layout.fillWidth: true
        spacing: LithicTokens.space.s1

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2
            Label {
                text: Lithic.tr("Shelf preview")
                typeRole: "monoSm"
                stamp: true
                inkRole: "fg3"
            }
            Item { Layout.fillWidth: true }
            Label {
                readonly property var activePrint: now.hoveredPrint >= 0 ? now.galleryGames[now.hoveredPrint] : null
                text: activePrint
                    ? activePrint.title + " · " + LibraryData.storeLabel(activePrint.store)
                    : Lithic.tr("Hover to inspect · Click to open")
                typeRole: "monoSm"
                ink: activePrint ? Lithic.fg : Lithic.fg3
                elide: Text.ElideRight
                maximumLineCount: 1
                ChiselColorBehavior on ink { duration: Lithic.style.motion.hoverIn }
            }
        }

        Item {
            id: printStrip
            Layout.fillWidth: true
            implicitHeight: 74
            readonly property int gap: LithicTokens.space.s2
            readonly property int activeIndex: now.hoveredPrint >= 0 ? now.hoveredPrint : 0
            readonly property real usableWidth: Math.max(1, width - gap * Math.max(0, now.galleryGames.length - 1))
            readonly property real weightSum: {
                const n = now.galleryGames.length
                if (n <= 0) return 1
                return (now.hoveredPrint >= 0 ? 2.65 : 2.0) + (n - 1) * (now.hoveredPrint >= 0 ? 0.85 : 1.0)
            }
            readonly property int fixedDecodeW: Math.min(1024, Math.ceil(Math.max(420, width * 0.45) * Screen.devicePixelRatio))
            readonly property int fixedDecodeH: Math.min(512, Math.ceil(implicitHeight * Screen.devicePixelRatio))
            HoverHandler { onHoveredChanged: if (!hovered) now.hoveredPrint = -1 }

            Row {
                anchors.fill: parent
                spacing: printStrip.gap
                Repeater {
                    id: printRepeater
                    model: now.galleryGames
                    Item {
                        id: printFrame
                        required property int index
                        required property var modelData
                        readonly property bool isHovered: now.hoveredPrint === index
                        readonly property bool isLead: now.hoveredPrint < 0 && index === 0
                        readonly property bool showCaption: isHovered || isLead
                        readonly property real weight: now.hoveredPrint < 0
                            ? (index === 0 ? 2.0 : 1.0)
                            : isHovered ? 2.65 : 0.85
                        readonly property real targetWidth: Math.max(48, printStrip.usableWidth * weight / printStrip.weightSum)
                        width: targetWidth
                        height: printStrip.height
                        Behavior on width {
                            NumberAnimation {
                                duration: Lithic.duration(220)
                                easing.type: Easing.OutCubic
                            }
                        }

                        GameArt {
                            id: printArt
                            anchors.fill: parent
                            game: printFrame.modelData
                            variant: "banner"
                            showFallbackText: false
                            decodeWidth: printStrip.fixedDecodeW
                            decodeHeight: printStrip.fixedDecodeH
                        }
                        // Bottom scrim + title/store caption on the active/expanded print so
                        // the gallery always reads intentionally even at rest
                        Rectangle {
                            anchors.left: parent.left
                            anchors.right: parent.right
                            anchors.bottom: parent.bottom
                            anchors.margins: LithicTokens.space.s1
                            height: printFrame.showCaption ? Math.min(parent.height - 8, 44) : 24
                            gradient: Gradient {
                                GradientStop { position: 0.0; color: "transparent" }
                                GradientStop { position: 1.0; color: Lithic.alpha(Lithic.ground, Lithic.dark ? 0.88 : 0.82) }
                            }
                        }
                        Column {
                            visible: printFrame.showCaption
                            anchors.left: parent.left
                            anchors.right: parent.right
                            anchors.bottom: parent.bottom
                            anchors.leftMargin: 10
                            anchors.rightMargin: 10
                            anchors.bottomMargin: 8
                            spacing: 1
                            Label {
                                width: parent.width
                                text: printFrame.modelData.title || ""
                                typeRole: "detail"
                                font.weight: Font.DemiBold
                                ink: Lithic.fg
                                elide: Text.ElideRight
                                maximumLineCount: 1
                            }
                            Label {
                                width: parent.width
                                text: LibraryData.storeLabel(printFrame.modelData.store)
                                typeRole: "monoSm"
                                stamp: true
                                ink: Lithic.fg2
                                elide: Text.ElideRight
                                maximumLineCount: 1
                            }
                        }
                        Label {
                            visible: !printFrame.showCaption
                            anchors.left: parent.left
                            anchors.bottom: parent.bottom
                            anchors.leftMargin: 8
                            anchors.bottomMargin: 6
                            text: String(printFrame.index + 1).padStart(2, "0")
                            typeRole: "monoSm"
                            numeric: true
                            ink: Lithic.fg2
                        }
                        CutRect {
                            anchors.fill: parent
                            part: "tile"
                            fill: "transparent"
                            strokeColor: printFrame.isHovered ? hikari.tone.accent : (printFrame.isLead ? hikari.tone.guideLit : "transparent")
                            strokeWidth: printFrame.isHovered ? 1.5 : 1
                            ChiselColorBehavior on strokeColor { duration: Lithic.style.motion.hoverIn }
                        }
                        MouseArea {
                            anchors.fill: parent
                            hoverEnabled: true
                            cursorShape: Qt.PointingHandCursor
                            onEntered: now.hoveredPrint = printFrame.index
                            onClicked: now.openSheet(printFrame.modelData, printArt)
                        }
                    }
                }
            }
        }
    }

    // Asymmetric 2-Column Flight Deck:
    // Left (~58%): Framed Quick Launch ledger
    // Right (~42%): Compact Dispatch strip stacked over Library Breakdown
    GridLayout {
        visible: now.games.length > 0
        Layout.fillWidth: true
        columns: now.twoCol ? 2 : 1
        columnSpacing: LithicTokens.space.s4
        rowSpacing: LithicTokens.space.s4

        ColumnLayout {
            id: shelfColumn
            Layout.fillWidth: true
            Layout.preferredWidth: 58
            Layout.alignment: Qt.AlignTop
            spacing: Lithic.style.size.slabTitleGap
            RowLayout {
                Layout.fillWidth: true
                SectionTitle { text: Lithic.tr("Quick launch"); index: 1; total: 2; Layout.fillWidth: true }
                Action {
                    text: Lithic.tr("All installed")
                    kind: "quiet"
                    glyph: "arrow_forward"
                    onClicked: hikari.navigate("library")
                }
            }
            Slab {
                visible: now.quickShelf.length > 0
                Layout.fillWidth: true
                inset: Lithic.style.look.rows === "segmented" || Lithic.style.look.rows === "boxed"
                    ? 0 : LithicTokens.space.s2
                ColumnLayout {
                    width: parent.width
                    spacing: Lithic.style.look.rows === "segmented" || Lithic.style.look.rows === "boxed"
                        ? Lithic.style.size.settingsRowGap : LithicTokens.space.s1
                    Repeater {
                        model: now.quickShelf
                        ShelfRow {
                            required property var modelData
                            required property int index
                            objectName: "shelfRow" + index
                            Layout.fillWidth: true
                            game: modelData
                            orderIndex: index + 1
                            featured: Now.key(modelData) === now.featuredKey
                            running: !!now.running[Now.key(modelData)]
                            busy: !!now.launching[Now.key(modelData)]
                            first: index === 0
                            last: index === now.quickShelf.length - 1
                            onPlayStop: now.playOrStop(modelData)
                        }
                    }
                }
            }
            Slab {
                visible: !now.quickShelf.length
                Layout.fillWidth: true
                BodyText {
                    text: Lithic.tr("Browse the catalogue in Store to install your first game.")
                    muted: true
                }
            }
        }

        ColumnLayout {
            id: breakdownColumn
            Layout.fillWidth: true
            Layout.preferredWidth: 42
            Layout.alignment: Qt.AlignTop
            spacing: LithicTokens.space.s4

            // Compact Dispatch status module (crisp top mineral rule, no olive flood)
            SpecimenCard {
                accentTone: now.needsAttention ? "attention" : "alive"
                accentEdge: "top"
                inset: LithicTokens.space.s3
                ColumnLayout {
                    width: parent.width
                    spacing: LithicTokens.space.s2
                    RowLayout {
                        Layout.fillWidth: true
                        Label {
                            text: now.needsAttention ? Lithic.tr("Needs you") : Lithic.tr("System quiet")
                            typeRole: "title"
                        }
                        Item { Layout.fillWidth: true }
                        Claim {
                            tone: now.needsAttention ? "attention" : "alive"
                            text: now.needsAttention ? Lithic.tr("Attention") : Lithic.tr("Clear")
                        }
                    }
                    ColumnLayout {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s1
                        HighlightRow {
                            visible: now.updatesCount > 0
                            Layout.fillWidth: true
                            tone: "attention"
                            title: Lithic.tr("Updates waiting")
                            facts: now.updatesCount === 1 ? Lithic.tr("1 game") : Lithic.tr("%1 games").arg(now.updatesCount)
                            onClicked: hikari.navigate("library")
                        }
                        HighlightRow {
                            visible: now.failedInstalls.length > 0
                            Layout.fillWidth: true
                            tone: "failed"
                            title: Lithic.tr("Install stopped with errors")
                            facts: Lithic.tr("%1 in Activity").arg(now.failedInstalls.length)
                            onClicked: hikari.navigate("downloads")
                        }
                        HighlightRow {
                            visible: now.signedInCount === 0
                            Layout.fillWidth: true
                            tone: "attention"
                            title: Lithic.tr("No store accounts linked")
                            facts: Lithic.tr("Link Epic, GOG or Amazon to sync your catalogue")
                            onClicked: hikari.navigate("accounts")
                        }
                        HighlightRow {
                            objectName: "liveRow"
                            Layout.fillWidth: true
                            tone: now.runningCount + now.activeInstalls.length > 0 ? "becoming" : "idle"
                            title: now.runningCount + now.activeInstalls.length > 0
                                ? Lithic.tr("Live sessions and transfers") : Lithic.tr("No active transfers")
                            facts: Lithic.tr("%1 running").arg(now.runningCount) + " · " + Lithic.tr("%1 installing").arg(now.activeInstalls.length)
                            onClicked: hikari.navigate("downloads")
                        }
                    }
                }
            }

            ColumnLayout {
                Layout.fillWidth: true
                spacing: Lithic.style.size.slabTitleGap
                SectionTitle { text: Lithic.tr("Library breakdown"); index: 2; total: 2 }
                Slab {
                    Layout.fillWidth: true
                    inset: LithicTokens.space.s3
                    ColumnLayout {
                        width: parent.width
                        spacing: LithicTokens.space.s3
                        RowLayout {
                            Layout.fillWidth: true
                            Label { text: Lithic.tr("Titles by store"); typeRole: "title" }
                            Item { Layout.fillWidth: true }
                            Claim {
                                visible: now.engineStats.total > 0
                                tone: now.engineStats.ready === now.engineStats.total ? "alive" : "attention"
                                text: Lithic.tr("%1/%2 engines").arg(now.engineStats.ready).arg(now.engineStats.total)
                            }
                        }
                        // ryofiles-style interactive proportional store gauge:
                        // segments rise cleanly on hover/select, synced with the legend rows
                        Item {
                            id: storeGauge
                            Layout.fillWidth: true
                            implicitHeight: 26
                            visible: now.storeBreakdown.length > 0
                            readonly property real totalCount: Math.max(1, now.games.length)
                            readonly property var spans: {
                                const gap = 3
                                const room = Math.max(1, width - gap * (now.storeBreakdown.length - 1))
                                const raw = now.storeBreakdown.map(e => Math.max(14, room * e.value / totalCount))
                                const sum = raw.reduce((a, b) => a + b, 0) || 1
                                let x = 0
                                return raw.map(w => {
                                    const span = {x: x, w: w * room / sum}
                                    x += span.w + gap
                                    return span
                                })
                            }
                            Repeater {
                                model: now.storeBreakdown
                                CutRect {
                                    id: seg
                                    required property int index
                                    required property var modelData
                                    readonly property var span: storeGauge.spans[index] || ({x: 0, w: 0})
                                    readonly property bool active: now.pickedStore === index || segMouse.containsMouse
                                    readonly property color baseInk: Lithic[modelData.inkRole]
                                    property real grow: active && !Lithic.reduceMotion ? 1.45 : 1.0
                                    Behavior on grow {
                                        NumberAnimation {
                                            duration: Lithic.duration(220)
                                            easing.type: Easing.BezierSpline
                                            easing.bezierCurve: Lithic.curveMove
                                        }
                                    }
                                    x: span.x
                                    width: span.w
                                    height: Math.round(16 * grow)
                                    y: storeGauge.height - height
                                    part: "badge"
                                    fill: active ? Lithic.mix(baseInk, Lithic.fg, 0.14) : baseInk
                                    opacity: now.pickedStore >= 0 && !active ? 0.45 : 1
                                    ChiselColorBehavior on fill { duration: Lithic.style.motion.hoverIn }
                                    ChiselNumberBehavior on opacity { duration: Lithic.style.motion.hoverIn }
                                    MouseArea {
                                        id: segMouse
                                        anchors.fill: parent
                                        hoverEnabled: true
                                        cursorShape: Qt.PointingHandCursor
                                        onEntered: now.pickedStore = seg.index
                                        onExited: if (now.pickedStore === seg.index) now.pickedStore = -1
                                        onClicked: now.pickedStore = now.pickedStore === seg.index ? -1 : seg.index
                                    }
                                }
                            }
                        }

                        ColumnLayout {
                            Layout.fillWidth: true
                            spacing: 2
                            Repeater {
                                model: now.storeBreakdown
                                Item {
                                    id: legendRow
                                    required property int index
                                    required property var modelData
                                    readonly property bool active: now.pickedStore === index || legendHover.hovered
                                    readonly property int pct: now.games.length ? Math.round(modelData.value * 100 / now.games.length) : 0
                                    Layout.fillWidth: true
                                    implicitHeight: 24

                                    HoverHandler {
                                        id: legendHover
                                        onHoveredChanged: {
                                            if (hovered) now.pickedStore = legendRow.index
                                            else if (now.pickedStore === legendRow.index) now.pickedStore = -1
                                        }
                                    }
                                    CutRect {
                                        anchors.fill: parent
                                        part: "row"
                                        fill: legendRow.active ? hikari.tone.hover : "transparent"
                                        ChiselColorBehavior on fill { duration: Lithic.style.motion.hoverIn }
                                    }
                                    RowLayout {
                                        anchors.fill: parent
                                        anchors.leftMargin: 6
                                        anchors.rightMargin: 6
                                        spacing: LithicTokens.space.s2
                                        CutRect {
                                            Layout.preferredWidth: 8
                                            Layout.preferredHeight: 8
                                            part: "badge"
                                            fill: Lithic[legendRow.modelData.inkRole]
                                        }
                                        Label {
                                            text: legendRow.modelData.label
                                            typeRole: "monoSm"
                                            stamp: true
                                            ink: legendRow.active ? Lithic.fg : Lithic.fg2
                                            Layout.fillWidth: true
                                            elide: Text.ElideRight
                                        }
                                        Label {
                                            visible: legendRow.active
                                            text: legendRow.pct + "%"
                                            typeRole: "monoSm"
                                            numeric: true
                                            inkRole: "fg3"
                                        }
                                        Label {
                                            text: String(legendRow.modelData.value)
                                            typeRole: "monoSm"
                                            numeric: true
                                            ink: legendRow.active ? Lithic.fg : Lithic.fg2
                                            Layout.preferredWidth: 24
                                            horizontalAlignment: Text.AlignRight
                                        }
                                    }
                                }
                            }
                        }
                        BladeMeter {
                            id: storeMeter
                            objectName: "storeMeter"
                            Layout.fillWidth: true
                            value: now.games.length ? now.installedCount / now.games.length : 0
                            bladeInk: Lithic.jade
                            function syncVisibility() {
                                const p = mapToItem(now.contentItem, 0, 0)
                                opacity = p.y < now.contentY + now.height && p.y + height > now.contentY ? 1 : 0
                            }
                            Component.onCompleted: Qt.callLater(syncVisibility)
                            onVisibleChanged: Qt.callLater(syncVisibility)
                            onYChanged: Qt.callLater(syncVisibility)
                            Connections {
                                target: now
                                function onContentYChanged() { storeMeter.syncVisibility() }
                                function onHeightChanged() { storeMeter.syncVisibility() }
                                function onContentHeightChanged() { Qt.callLater(storeMeter.syncVisibility) }
                            }
                            Connections {
                                target: breakdownColumn
                                function onYChanged() { Qt.callLater(storeMeter.syncVisibility) }
                                function onHeightChanged() { Qt.callLater(storeMeter.syncVisibility) }
                            }
                        }
                        RowLayout {
                            spacing: LithicTokens.space.s3
                            Claim { tone: "alive"; text: Lithic.tr("Installed %1").arg(now.installedCount) }
                            Claim { tone: "idle"; text: Lithic.tr("Not installed %1").arg(Math.max(0, now.games.length - now.installedCount)) }
                        }
                    }
                }
            }
        }
    }
}
