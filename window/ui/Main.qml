import QtQuick
import QtQuick.Layouts
import Lithic
import "Pages.js" as Pages

// The native Hikari window, on the same frame as RyoManager: a registration
// sheet under one pane, the masthead, the numbered sidebar tree and a stage
// that loads one page at a time. Pages talk to the daemon only through
// Hikari (HikariApi.qml); the frame owns routes, focus and notices.
Window {
    id: hikari

    readonly property string capturePath: Lithic.environment("LITHIC_CAPTURE_PATH")
    readonly property bool capturing: capturePath.length > 0

    visible: true
    title: "Hikari"
    color: Lithic.ground
    width: capturing ? 1280 : Math.min(1380, Math.round(Screen.desktopAvailableWidth * 0.9))
    height: capturing ? 800 : Math.min(860, Math.round(Screen.desktopAvailableHeight * 0.9))
    minimumWidth: 680
    minimumHeight: 540

    readonly property Tone tone: Tone {}
    readonly property bool showGloss: nativeBridge.showGloss
    readonly property bool wide: width >= 880
    property bool drawerOpen: false
    onWideChanged: drawerOpen = false

    readonly property var pages: Pages.pages
    // a text input holding the caret keeps its own keys ('/', Escape, undo)
    readonly property bool typingFocus: {
        const f = activeFocusItem
        return !!f && f.cursorPosition !== undefined
    }
    property string routeKey: "now"
    // The part after the key: "epic/<id>" for game, a game for mods.
    property string subpage: ""
    // A detail page names itself here once its data loads; the heading
    // shows it instead of the route's raw id.
    property string detailTitle: ""
    readonly property var spec: Pages.spec(routeKey) || pages[0]
    // Detail routes keep their parent lit in the tree, as the web rail does.
    readonly property int pageIndex: routeKey === "game" || routeKey === "add-game"
        ? 1 : pages.findIndex(p => p.key === routeKey)
    readonly property var page: pageIndex >= 0 ? pages[pageIndex] : spec
    readonly property int folderIndex: Pages.folders.findIndex(f => f.pages.includes(pageIndex))
    readonly property var outline: stage.item?.outline || stage.item?.sectionItems || []
    readonly property int outlineIndex: {
        if (!outline.length) return -1
        if (stage.item?.sectionAt >= 0) return stage.item.sectionAt
        return 0
    }
    readonly property Flickable scrollView: (stage.item as Flickable) || stage.item?.flickable || null
    readonly property real readProgress: scrollView && scrollView.contentHeight > scrollView.height
        ? (scrollView.contentY - scrollView.originY) / (scrollView.contentHeight - scrollView.height) : -1

    // The nxm:// link the desktop handed this window, for the Mods page.
    property string pendingLink: initialLink

    function chooseSection(index) {
        if (!outline[index]) return
        if (stage.item?.sectionItems?.length) {
            stage.item.jumpTo(index)
            focusPage()
        }
    }
    function focusPage() {
        drawerOpen = false
        stage.forceActiveFocus()
    }
    function focusSearch() {
        if (question.visible) return
        // the page's own filter first, as the web focuses its search input
        const field = stage.item?.pageSearch
        if (field) { field.forceActiveFocus(); field.selectAll(); return }
        if (!wide) drawerOpen = true
        sidebar.search.forceActiveFocus()
        sidebar.search.selectAll()
    }
    // Notices stack, newest at the foot, each with its own action and timer,
    // so a newer notice never drops an older one's Undo. A sticky notice (the
    // update placard) stays until dismissed or acted on. At most three show.
    ListModel { id: noticeModel }
    property var noticeRuns: ({})
    property int noticeSeq: 0
    function notify(text, actionLabel, action, options) {
        const opts = options || {}
        const id = ++noticeSeq
        if (action) noticeRuns[id] = action
        noticeModel.append({id: id, text: text, label: actionLabel || "",
                            noticeTone: opts.tone || "", sticky: !!opts.sticky})
        while (noticeModel.count > 3) {
            delete noticeRuns[noticeModel.get(0).id]
            noticeModel.remove(0)
        }
    }
    function dismissNotice(id) {
        for (let i = 0; i < noticeModel.count; ++i) {
            if (noticeModel.get(i).id === id) { noticeModel.remove(i); break }
        }
        delete noticeRuns[id]
    }
    function undoLatest() {
        for (let i = noticeModel.count - 1; i >= 0; --i) {
            const n = noticeModel.get(i)
            if (n.label === Lithic.tr("Undo") && noticeRuns[n.id]) {
                const run = noticeRuns[n.id]
                dismissNotice(n.id)
                run()
                return true
            }
        }
        return false
    }
    function confirm(title, description, done, requiredText) {
        question.show(title, description, done, requiredText || "")
    }
    function openAddGame(opener, origin) {
        if (question.visible) return
        addGameDialog.openFor(opener, origin)
    }
    function refresh() {
        if (typeof stage.item?.refresh === "function") stage.item.refresh()
        else Hikari.refreshStatus()
    }
    // The web checks on every transition to live and keeps a persistent
    // placard with a Settings action; the capture harness checks by hand.
    function checkForUpdate() {
        Hikari.call("app.update.check", {}, result => {
            Hikari.updateInfo = result
            if (result.available) {
                notify(result.version ? Lithic.tr("Hikari %1 is available").arg(result.version) : Lithic.tr("Update available"),
                    Lithic.tr("Settings"), () => hikari.navigate("settings"), {tone: "attention", sticky: true})
            }
        }, () => {})
    }
    function flyCover(item, source, key) {
        flights.queue(item, source, key)
    }
    function landCover(item, key, onLanded) {
        return flights.land(item, key, onLanded)
    }
    function navigate(link) {
        const slash = link.indexOf("/")
        const key = slash < 0 ? link : link.slice(0, slash)
        const spec = Pages.spec(key)
        if (!spec || question.visible) return
        if (key === "game" && !link.slice(slash + 1).includes("/")) return
        sidebar.search.clear()
        const section = slash < 0 ? "" : link.slice(slash + 1)
        const switching = key !== routeKey || !stage.item || (key === "game" && section !== subpage)
        if (switching) {
            if (key !== "game") flights.cancelAll()
            detailTitle = ""
            stage.source = ""
            Hikari.generation++
        }
        routeKey = key
        subpage = section
        if (switching) stage.source = "pages/" + spec.view + ".qml"
        else if (scrollView && !section) scrollView.contentY = scrollView.originY
        sidebar.follow()
        focusPage()
    }

    Connections {
        target: Hikari
        function onNotice(text) { hikari.notify(text) }
        function onDaemonStateChanged() {
            if (Hikari.daemonState === "live" && !hikari.capturing) hikari.checkForUpdate()
        }
    }
    Component.onCompleted: {
        // the desktop's catalog, from the host; empty in English and absent under the tests
        if (typeof translations !== "undefined") {
            const table = JSON.parse(translations)
            Lithic.translator = s => table[s] || s
        }
        Hikari.bridge = nativeBridge
        // the vendored dialog's Ctrl+Z calls the host's undo
        Lithic.undo = hikari.undoLatest
        navigate(initialPage || "now")
        if (pendingLink) navigate("mods")
        Hikari.refreshStatus()
    }

    Shortcut { sequence: "Ctrl+K"; onActivated: hikari.focusSearch() }
    Shortcut { sequence: "Ctrl+F"; onActivated: hikari.focusSearch() }
    // '/' mirrors Ctrl+K but never steals the slash from a field being typed in
    Shortcut { sequence: "/"; enabled: !hikari.typingFocus; onActivated: hikari.focusSearch() }
    Shortcut { sequence: "Escape"; enabled: hikari.drawerOpen; onActivated: hikari.focusPage() }
    // Escape unwinds a detail route back to its list, as the web hotkey does
    Shortcut {
        sequence: "Escape"
        enabled: !hikari.drawerOpen && !question.visible && !hikari.typingFocus
            && (hikari.routeKey === "game" || hikari.routeKey === "add-game")
        onActivated: hikari.navigate(stage.item?.backRoute || "library")
    }
    Shortcut { sequence: "Ctrl+Q"; onActivated: hikari.close() }
    Shortcut { sequence: "F5"; onActivated: hikari.refresh() }
    // a text field holding the caret claims Ctrl+Z before shortcuts are asked
    Shortcut { sequence: "Ctrl+Z"; enabled: !question.visible; onActivated: hikari.undoLatest() }

    Rectangle {
        anchors.fill: parent
        color: hikari.tone.side
    }
    CutRect {
        id: pane
        x: hikari.wide ? sidebar.width : 8
        y: 8
        width: parent.width - x - 8
        height: parent.height - 16
        part: "pane"
        fill: hikari.tone.pane
        lit: hikari.tone.engraved
        strokeWidth: 1
        strokeColor: hikari.tone.paneStroke

        RegSheet { visible: hikari.tone.engraved; anchors.fill: parent }
        Masthead { id: masthead; width: parent.width }
        Label {
            id: pageHeading
            objectName: "pageHeading"
            visible: !masthead.hero
            x: 24
            y: masthead.height + 4
            width: parent.width - 48
            text: hikari.detailTitle || Lithic.tr(hikari.spec.name)
            typeRole: "sentence"
            font.pixelSize: hikari.tone.engraved ? 32 : token.pixelSize
            lineHeight: hikari.tone.engraved ? 40 : token.lineHeight
        }
        Loader {
            id: stage
            objectName: "stage"
            enabled: !hikari.drawerOpen
            focus: true
            y: pageHeading.visible ? pageHeading.y + pageHeading.height + 4 : masthead.height
            width: parent.width
            height: parent.height - y - 8
            onStatusChanged: {
                if (status !== Loader.Error) return
                hikari.notify(Lithic.tr("Could not load %1").arg(Lithic.tr(hikari.spec.name)))
                if (hikari.capturing) Qt.exit(2)
            }
            onLoaded: hikari.capturing ? captureTimer.restart() : arrival.play()
            transform: Translate { id: stageShift }
            transformOrigin: Item.Top
        }
        // A page arrives in its style's own way (the desktop's motion pages):
        // Lithic fades in and rises on its big spring, Material fades through from
        // 0.92, Fluent rises on its settle curve, Adwaita changes at once.
        // Only the stage moves; reduced motion skips it.
        ParallelAnimation {
            id: arrival
            readonly property string style: Lithic.style.id
            readonly property int span: Lithic.duration(style === "material" ? 210 : style === "fluent" ? 300 : 240)
            function play() {
                stop()
                if (Lithic.reduceMotion || style === "adwaita") return
                const flying = hikari.routeKey === "game" && flights.hasPending
                stage.opacity = 0
                stageShift.y = style === "lithic" ? Lithic.style.size.workPaneRise : style === "fluent" ? 140 : 0
                stage.scale = style === "material" && !flying ? 0.92 : 1
                start()
            }
            onStopped: { stage.opacity = 1; stageShift.y = 0; stage.scale = 1 }
            NumberAnimation {
                target: stage; property: "opacity"; to: 1; duration: arrival.span
                easing.type: arrival.style === "material" ? Easing.Linear : Easing.OutCubic
            }
            NumberAnimation {
                target: stageShift; property: "y"; to: 0; duration: Lithic.duration(arrival.style === "lithic" ? Lithic.style.motion.spatial : 300)
                easing.type: Easing.BezierSpline
                easing.bezierCurve: arrival.style === "lithic" ? Lithic.curveMove : [0.1, 0.9, 0.2, 1, 1, 1]
            }
            NumberAnimation {
                target: stage; property: "scale"; to: 1; duration: arrival.span
                easing.type: Easing.BezierSpline
                easing.bezierCurve: Lithic.curve
            }
        }
    }

    Rectangle {
        anchors.fill: parent
        // the round designs dim the window with the style's scrim under the modal sidebar
        color: hikari.tone.engraved ? Lithic.alpha(Lithic.ground, 0.7) : Lithic.scrim
        visible: hikari.drawerOpen
        MouseArea { anchors.fill: parent; onClicked: hikari.focusPage() }
    }
    Sidebar {
        id: sidebar
        objectName: "sidebar"
        width: 272
        height: parent.height
        visible: hikari.wide || hikari.drawerOpen
        onVisibleChanged: if (visible) follow()
    }

    Instantiator {
        model: hikari.pages.length
        delegate: Shortcut {
            required property int index
            sequence: "Alt+" + (index + 1)
            onActivated: hikari.navigate(hikari.pages[index].key)
        }
    }

    Dialog {
        id: question
        objectName: "confirmation"
        property var callback
        property string requiredText
        property string description
        function show(heading, message, action, required) {
            question.title = heading
            question.description = message
            question.callback = action
            question.requiredText = required
            input.text = ""
            open()
        }
        onClosed: question.callback = null
        onOpened: if (input.visible) { input.forceActiveFocus(); input.selectAll() }
        actions: [{text:Lithic.tr("Cancel")}, {text:Lithic.tr("Confirm"), kind:"danger",
                                    enabled:!requiredText || input.text === requiredText}]
        onActionTriggered: index => {
            if (index !== 1 || (requiredText && input.text !== requiredText)) return
            const action = question.callback
            action()
        }
        ColumnLayout {
            width: parent.width
            spacing: 12
            BodyText { text: question.description; maximumLineCount: 10 }
            BodyText { visible: !!question.requiredText; text: Lithic.tr("Type “%1” to confirm.").arg(question.requiredText) }
            Field { id: input; visible: !!question.requiredText }
        }
    }
    AddGameDialog {
        id: addGameDialog
    }
    // Material draws each notice as its snackbar; the other styles as a slab.
    ColumnLayout {
        anchors.bottom: parent.bottom
        anchors.horizontalCenter: pane.horizontalCenter
        anchors.bottomMargin: Lithic.style.id === "material" ? 12 : 22
        spacing: LithicTokens.space.s2
        Repeater {
            model: noticeModel
            delegate: Slab {
                id: placard
                required property int id
                required property string text
                required property string label
                required property string noticeTone
                required property bool sticky
                readonly property bool snackbar: Lithic.style.id === "material"
                objectName: "placard" + id
                Layout.preferredWidth: Math.min(pane.width - 48, 540)
                tone: noticeTone
                fill: snackbar ? Lithic.paint("snackbar")
                    : noticeTone ? Lithic.mineralField(noticeTone) : Lithic.stone4
                inset: snackbar ? Lithic.style.size.placardInset : Lithic.style.size.slabInset
                Binding on cut { when: placard.snackbar; value: Lithic.style.corner.snackbar }
                RowLayout {
                    width: parent.width
                    Label {
                        Layout.fillWidth: true
                        text: placard.text
                        wrapMode: Text.Wrap
                        maximumLineCount: 5
                        ink: placard.snackbar ? Lithic.paint("snackbarInk") : Lithic.fg
                    }
                    Plaque {
                        objectName: "noticeAction"
                        visible: placard.label !== ""
                        text: placard.label
                        Layout.alignment: Qt.AlignVCenter
                        small: true
                        kind: "tonal"
                        onClicked: {
                            const run = hikari.noticeRuns[placard.id]
                            hikari.dismissNotice(placard.id)
                            if (run) run()
                        }
                    }
                }
                Timer {
                    interval: 5500
                    running: !placard.sticky
                    onTriggered: hikari.dismissNotice(placard.id)
                }
                // Crisp ryofiles-style notice rise on mount
                transform: Translate { id: placardShift; y: 0 }
                Component.onCompleted: {
                    if (Lithic.reduceMotion || hikari.capturing) return
                    placard.opacity = 0
                    placardShift.y = 14
                    placardIn.start()
                }
                ParallelAnimation {
                    id: placardIn
                    NumberAnimation {
                        target: placard; property: "opacity"; to: 1
                        duration: Lithic.duration(180); easing.type: Easing.OutCubic
                    }
                    NumberAnimation {
                        target: placardShift; property: "y"; to: 0
                        duration: Lithic.duration(260)
                        easing.type: Easing.BezierSpline; easing.bezierCurve: Lithic.curveMove
                    }
                }
                // takes the tap itself: a passive tap also pressed the row under the notice
                TapHandler { gesturePolicy: TapHandler.WithinBounds; onTapped: hikari.dismissNotice(placard.id) }
            }
        }
    }

    // Shared-element cover flights ride cleanly over the sidebar and pane
    Flights {
        id: flights
        anchors.fill: parent
        z: 50
    }

    // One PNG per run for scripts/capture-window.sh: wait for the page and
    // its first reads, grab the whole window, save and leave.
    Timer {
        id: captureTimer
        interval: 900
        onTriggered: hikari.contentItem.grabToImage(result => {
            if (!result.saveToFile(hikari.capturePath)) Qt.exit(1)
            else Qt.quit()
        }, Qt.size(hikari.width, hikari.height))
    }
}