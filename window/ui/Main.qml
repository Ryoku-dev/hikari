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
        if (!wide) drawerOpen = true
        sidebar.search.forceActiveFocus()
        sidebar.search.selectAll()
    }
    function notify(text, actionLabel, action) {
        toastText.text = text
        noticeAction.text = actionLabel || ""
        noticeAction.run = action || null
        toastTimer.restart()
    }
    function confirm(title, description, done, requiredText) {
        question.show(title, description, done, requiredText || "")
    }
    function refresh() {
        if (typeof stage.item?.refresh === "function") stage.item.refresh()
        else Hikari.refreshStatus()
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
    }
    Component.onCompleted: {
        Hikari.bridge = nativeBridge
        navigate(initialPage || "now")
        if (pendingLink) navigate("mods")
        Hikari.refreshStatus()
    }

    Shortcut { sequence: "Ctrl+K"; onActivated: hikari.focusSearch() }
    Shortcut { sequence: "Ctrl+F"; onActivated: hikari.focusSearch() }
    Shortcut { sequence: "Escape"; enabled: hikari.drawerOpen; onActivated: hikari.focusPage() }
    Shortcut { sequence: "Ctrl+Q"; onActivated: hikari.close() }
    Shortcut { sequence: "F5"; onActivated: hikari.refresh() }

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
            text: hikari.detailTitle || hikari.spec.name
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
                hikari.notify("Could not load " + hikari.spec.name)
                if (hikari.capturing) Qt.exit(2)
            }
            onLoaded: hikari.capturing ? captureTimer.restart() : arrival.play()
            transform: Translate { id: stageShift }
            transformOrigin: Item.Top
        }
        // A page arrives in its style's own way (the desktop's motion pages):
        // Lithic fades in and settles from below, Material fades through from
        // 0.92, Fluent rises on its settle curve, Adwaita changes at once.
        // Only the stage moves; reduced motion skips it.
        ParallelAnimation {
            id: arrival
            readonly property string style: Lithic.style.id
            readonly property int span: Lithic.duration(style === "material" ? 210 : style === "fluent" ? 300 : 240)
            function play() {
                stop()
                if (Lithic.reduceMotion || style === "adwaita") return
                stage.opacity = 0
                stageShift.y = style === "lithic" ? 14 : style === "fluent" ? 140 : 0
                stage.scale = style === "material" ? 0.92 : 1
                start()
            }
            onStopped: { stage.opacity = 1; stageShift.y = 0; stage.scale = 1 }
            NumberAnimation {
                target: stage; property: "opacity"; to: 1; duration: arrival.span
                easing.type: arrival.style === "material" ? Easing.Linear : Easing.OutCubic
            }
            NumberAnimation {
                target: stageShift; property: "y"; to: 0; duration: Lithic.duration(300)
                easing.type: arrival.style === "fluent" ? Easing.BezierSpline : Easing.OutCubic
                easing.bezierCurve: [0.1, 0.9, 0.2, 1, 1, 1]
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
        actions: [{text:"Cancel"}, {text:"Confirm", kind:"danger",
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
            BodyText { visible: !!question.requiredText; text: "Type “" + question.requiredText + "” to confirm." }
            Field { id: input; visible: !!question.requiredText }
        }
    }
    // Material draws the notice as its snackbar; the other styles as a slab.
    Slab {
        id: notice
        readonly property bool snackbar: Lithic.style.id === "material"
        anchors.bottom: parent.bottom
        anchors.horizontalCenter: pane.horizontalCenter
        anchors.bottomMargin: snackbar ? 12 : 22
        width: Math.min(pane.width - 48, 540)
        fill: snackbar ? Lithic.paint("snackbar") : Lithic.stone4
        inset: snackbar ? Lithic.style.size.placardInset : Lithic.style.size.slabInset
        Binding on cut { when: notice.snackbar; value: Lithic.style.corner.snackbar }
        opacity: toastTimer.running ? 1 : 0
        scale: toastTimer.running || !snackbar ? 1 : 0.8
        visible: opacity > 0
        ChiselNumberBehavior on opacity { enabled: notice.snackbar; duration: Lithic.style.motion.effects }
        ChiselNumberBehavior on scale { enabled: notice.snackbar; duration: Lithic.style.motion.spatialFast }
        RowLayout {
            width: parent.width
            Label {
                id: toastText
                Layout.fillWidth: true
                wrapMode: Text.Wrap
                maximumLineCount: 5
                ink: notice.snackbar ? Lithic.paint("snackbarInk") : Lithic.fg
            }
            Plaque {
                id: noticeAction
                objectName: "noticeAction"
                property var run: null
                visible: !!text
                Layout.alignment: Qt.AlignVCenter
                small: true
                kind: "tonal"
                onClicked: {
                    toastTimer.stop()
                    if (run) run()
                }
            }
        }
        Timer { id: toastTimer; interval: 5500 }
        // takes the tap itself: a passive tap also pressed the row under the notice
        TapHandler { gesturePolicy: TapHandler.WithinBounds; onTapped: toastTimer.stop() }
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