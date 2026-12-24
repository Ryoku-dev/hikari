import QtQuick
import QtQuick.Layouts
import QtQuick.Dialogs
import QtQuick.Templates as T
import Lithic
import ".."

// Add a local game, the web AddGameDialog as its own route. Title, executable,
// runtime and an optional cover searched from the daemon, with a live card
// preview. Adding writes through game.add_local, then re-reads the catalogue;
// if that re-read fails the reader can retry it without adding twice.
PageView {
    id: page
    objectName: "addGame"

    property string title: ""
    property string executable: ""
    property string platform: "linux"
    property var covers: []
    property string cover: ""
    // The locally cached preview file resolved by artwork.cover; cover still
    // carries the URL (or manually entered path) that is submitted.
    property string coverPath: ""
    property string note: ""
    property bool failed: false
    property bool searching: false
    property bool adding: false
    property bool addedNeedsRefresh: false
    property bool coverManual: false
    property bool coverAuto: false
    property int searchReq: 0
    // close in place: return to the page the reader came from, as the web dialog does
    readonly property string backRoute: hikari.subpage === "store" ? "store" : "library"

    function refresh() {}

    // capture-only: let the screenshot harness reach the cover-choices state
    Component.onCompleted: {
        if (hikari.capturing && Lithic.environment("HIKARI_CAPTURE_STATE") === "covers") {
            title = "Sushi Racer"
            findCovers()
        }
    }

    // A cover may be a remote URL or a cached file on disk (demo mode offers
    // the latter); a bare path needs the file scheme to load.
    function artSource(value) {
        if (!value) return ""
        if (/^(https?:|data:|file:)/.test(value)) return value
        return "file://" + value
    }

    function onTitleEdited(next) {
        if (next !== title) {
            searchReq += 1
            searching = false
            covers = []
            if (!coverManual) {
                cover = ""
                coverPath = ""
                coverAuto = false
            }
            if (!addedNeedsRefresh) {
                note = ""
                failed = false
            }
            if (!coverManual && next.trim().length >= 2) autoCoverTimer.restart()
            else autoCoverTimer.stop()
        }
        title = next
    }

    function onCoverEdited(next) {
        if (next === cover) return
        autoCoverTimer.stop()
        searchReq += 1
        searching = false
        cover = next
        coverPath = ""
        coverAuto = false
        coverManual = next.trim() !== ""
        if (!coverManual && title.trim().length >= 2) autoCoverTimer.restart()
    }

    // Warm the cache for a manually chosen cover and show its local file.
    function warmCover(url) {
        const clean = String(url || "").trim()
        if (clean === "") return
        Hikari.call("artwork.cover", { url: clean }, result => {
            if (page.cover !== clean) return
            const path = result && typeof result.path === "string" ? result.path.trim() : ""
            if (path !== "") page.coverPath = path
        }, () => {})
    }

    // Auto-resolve one cover for the typed title, like the Store's lazy source
    // covers: the daemon downloads it into the artwork cache and we show the
    // local path so the preview appears quickly.
    function autoResolveCover() {
        const queryTitle = title.trim()
        if (queryTitle.length < 2 || coverManual) return
        const req = ++searchReq
        searching = true
        Hikari.call("artwork.cover", { title: queryTitle }, result => {
            if (req !== searchReq || title.trim() !== queryTitle) return
            searching = false
            if (page.coverManual) return
            const url = result && typeof result.url === "string" ? result.url.trim() : ""
            const path = result && typeof result.path === "string" ? result.path.trim() : ""
            if (url !== "" || path !== "") {
                page.cover = url !== "" ? url : path
                page.coverPath = path
                page.coverAuto = true
                page.note = ""
                page.failed = false
                if (page.covers.length === 0) {
                    page.covers = [ { url: page.cover, thumb: path || url, label: Lithic.tr("Suggested cover") } ]
                }
            } else {
                page.cover = ""
                page.coverPath = ""
                page.coverAuto = false
                page.note = Lithic.tr("No matching covers found.")
                page.failed = false
            }
        }, message => {
            if (req !== searchReq || title.trim() !== queryTitle) return
            searching = false
            if (page.coverManual) return
            page.note = message
            page.failed = true
        })
    }

    function pickCover(url) {
        const clean = String(url || "").trim()
        if (clean === "") return
        page.cover = clean
        page.coverPath = ""
        page.coverAuto = false
        page.coverManual = true
        page.note = ""
        page.failed = false
        page.warmCover(clean)
    }

    // Flatten the search's games-with-covers into cover choices, the web
    // coverChoices: one choice per usable URL, deduped, labelled with its game
    // and size so two covers can be told apart.
    function coverChoices(candidates) {
        const out = []
        const seen = {}
        for (const candidate of (candidates || [])) {
            const name = typeof candidate?.name === "string" ? candidate.name.trim() : ""
            for (const cover of (candidate?.covers || [])) {
                const url = typeof cover?.url === "string" ? cover.url.trim() : ""
                if (url === "" || seen[url]) continue
                seen[url] = true
                const parts = []
                if (name !== "") parts.push(name)
                if (typeof cover?.width === "number" && typeof cover?.height === "number" && cover.width > 0 && cover.height > 0)
                    parts.push(cover.width + "×" + cover.height)
                const thumb = typeof cover?.thumb === "string" ? cover.thumb.trim() : ""
                out.push({ url, thumb: thumb === "" ? url : thumb, label: parts.join(" · ") })
            }
        }
        return out
    }

    function findCovers() {
        autoCoverTimer.stop()
        const queryTitle = title.trim()
        if (queryTitle.length < 2) {
            note = Lithic.tr("Enter a title first to search covers.")
            failed = true
            return
        }
        const req = ++searchReq
        searching = true
        Hikari.call("artwork.search", { title: queryTitle }, result => {
            if (req !== searchReq || title.trim() !== queryTitle) return
            const choices = coverChoices(result.candidates)
            covers = choices
            note = choices.length ? "" : Lithic.tr("No matching covers found.")
            failed = false
            searching = false
            if (!page.coverManual && choices.length > 0 && (page.cover === "" || page.coverAuto)) {
                page.cover = choices[0].url
                page.coverPath = ""
                page.coverAuto = true
                page.warmCover(choices[0].url)
            }
        }, message => {
            if (req !== searchReq || title.trim() !== queryTitle) return
            note = message
            failed = true
            searching = false
        })
    }

    function refreshAfterAdd(cleanTitle) {
        adding = true
        // a local list read, not a store re-sync: the add already succeeded
        // and a slow or offline store must not turn it into a false failure
        Hikari.call("library.list", {}, () => {
            adding = false
            addedNeedsRefresh = false
            Hikari.notice(Lithic.tr("Added %1 to the library.").arg(cleanTitle))
            hikari.navigate(page.backRoute)
        }, message => {
            adding = false
            addedNeedsRefresh = true
            note = Lithic.tr("Game was added, but the catalogue could not refresh. %1").arg(message)
            failed = true
        })
    }

    function submit() {
        if (adding) return
        const cleanTitle = title.trim()
        if (addedNeedsRefresh) { refreshAfterAdd(cleanTitle); return }
        const cleanExe = executable.trim()
        if (cleanTitle === "" || cleanExe === "") {
            note = Lithic.tr("A title and an absolute executable path are required.")
            failed = true
            return
        }
        adding = true
        Hikari.call("game.add_local", {
            title: cleanTitle, executable: cleanExe, platform, artwork: cover.trim()
        }, () => refreshAfterAdd(cleanTitle), message => {
            adding = false
            note = message
            failed = true
        })
    }

    FileDialog {
        id: pick
        onAccepted: page.executable = Hikari.localPath(pick.selectedFile)
    }

    Timer {
        id: autoCoverTimer
        interval: 450
        repeat: false
        onTriggered: page.autoResolveCover()
    }

    PageHeader {
        lead: Lithic.tr("Add a local executable to the library. Pick a cover, or leave it to the store mark.")
    }

    DraftColumns {
        Layout.fillWidth: true
        form: Component {
            ColumnLayout {
                width: parent ? parent.width : 0
                spacing: LithicTokens.space.s4

                TextField {
                    objectName: "addTitle"
                    Layout.fillWidth: true
                    label: Lithic.tr("Title")
                    placeholderText: Lithic.tr("Game name")
                    text: page.title
                    onTextChanged: page.onTitleEdited(text)
                }
                PathField {
                    objectName: "addExe"
                    Layout.fillWidth: true
                    label: Lithic.tr("Executable")
                    kind: "file"
                    placeholder: Lithic.tr("/absolute/path/to/game")
                    path: page.executable
                    onEdited: path => page.executable = path
                    onChooseRequested: pick.open()
                }
                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 6
                    Label { text: Lithic.tr("Runtime"); typeRole: "detail"; inkRole: "fg2" }
                    Segmented {
                        accessibleName: Lithic.tr("Runtime")
                        model: [ { label: Lithic.tr("Linux (native)") }, { label: Lithic.tr("Windows (Wine/Proton)") } ]
                        currentIndex: page.platform === "linux" ? 0 : 1
                        onActivated: index => page.platform = index === 0 ? "linux" : "windows"
                    }
                }
                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    RowLayout {
                        Layout.fillWidth: true
                        spacing: LithicTokens.space.s2
                        TextField {
                            id: coverField
                            objectName: "addCover"
                            Layout.fillWidth: true
                            label: Lithic.tr("Cover artwork URL")
                            placeholderText: Lithic.tr("Type a title to find a cover, or paste a URL")
                            onTextChanged: page.onCoverEdited(text)
                        }
                        // typing breaks a plain text binding; a Binding re-applies
                        // the picked cover so the field shows what will be stored
                        Binding { target: coverField; property: "text"; value: page.cover }
                        Plaque {
                            objectName: "addSearch"
                            Layout.alignment: Qt.AlignBottom
                            kind: "line"
                            glyph: "search"
                            text: Lithic.tr("Search")
                            busy: page.searching
                            onClicked: page.findCovers()
                        }
                    }
                    Flow {
                        Layout.fillWidth: true
                        visible: page.covers.length > 0
                        spacing: 8
                        Repeater {
                            model: page.covers.slice(0, 12)
                            delegate: T.AbstractButton {
                                id: choice
                                required property var modelData
                                required property int index
                                readonly property bool chosen: page.cover === modelData.url
                                width: 72
                                height: 96
                                hoverEnabled: true
                                focusPolicy: Qt.StrongFocus
                                Accessible.role: Accessible.Button
                                Accessible.name: modelData.label ? Lithic.tr("Select cover: %1").arg(modelData.label) : Lithic.tr("Select cover %1").arg(index + 1)
                                onClicked: page.pickCover(modelData.url)
                                background: CutRect {
                                    part: "tile"
                                    fill: Lithic.stone3
                                    strokeColor: choice.chosen ? Lithic.gold : Lithic.vein
                                    strokeWidth: choice.chosen ? 2 : 1
                                }
                                contentItem: Item {
                                    clip: true
                                    Image {
                                        anchors.fill: parent
                                        anchors.margins: LithicTokens.space.s1
                                        source: page.artSource(modelData.thumb || modelData.url)
                                        fillMode: Image.PreserveAspectCrop
                                        asynchronous: true
                                        cache: true
                                        sourceSize.width: Math.ceil(72 * Screen.devicePixelRatio)
                                        sourceSize.height: Math.ceil(96 * Screen.devicePixelRatio)
                                    }
                                }
                            }
                        }
                    }
                }
            }
        }
        aside: Component {
            ColumnLayout {
                width: parent ? parent.width : 0
                spacing: LithicTokens.space.s2
                Label { text: Lithic.tr("Card preview"); typeRole: "monoSm"; ink: Lithic.goldInk; stamp: true }
                CutRect {
                    Layout.preferredWidth: 180
                    Layout.preferredHeight: 240
                    part: "tile"
                    fill: Lithic.stone2
                    strokeColor: Lithic.vein
                    strokeWidth: 1
                    Item {
                        anchors.fill: parent
                        anchors.margins: LithicTokens.space.s1
                        clip: true
                        Label {
                            anchors.centerIn: parent
                            width: parent.width - 24
                            visible: previewImage.status !== Image.Ready
                            text: page.title.trim() || Lithic.tr("Untitled")
                            typeRole: "title"
                            inkRole: "fg3"
                            horizontalAlignment: Text.AlignHCenter
                            wrapMode: Text.Wrap
                        }
                        Image {
                            id: previewImage
                            objectName: "addCoverPreview"
                            anchors.fill: parent
                            visible: (page.cover !== "" || page.coverPath !== "") && status === Image.Ready
                            source: page.artSource(page.coverPath || page.cover)
                            fillMode: Image.PreserveAspectCrop
                            asynchronous: true
                            sourceSize.width: Math.ceil(180 * Screen.devicePixelRatio)
                        }
                    }
                }
                Label { text: page.title.trim() || Lithic.tr("Untitled game"); typeRole: "title"; Layout.fillWidth: true; wrapMode: Text.Wrap }
                Claim { tone: "alive"; text: page.platform === "linux" ? Lithic.tr("Local · Linux") : Lithic.tr("Local · Proton/Wine") }
            }
        }
    }

    RowLayout {
        Layout.fillWidth: true
        Layout.topMargin: LithicTokens.space.s3
        spacing: LithicTokens.space.s3
        Label {
            objectName: "addNote"
            Layout.fillWidth: true
            text: page.note
            visible: page.note !== ""
            ink: page.failed ? Lithic.jasper : Lithic.fg2
            typeRole: "caption"
            wrapMode: Text.Wrap
        }
        Plaque { objectName: "addCancel"; kind: "quiet"; text: Lithic.tr("Cancel"); onClicked: hikari.navigate(page.backRoute) }
        Plaque {
            objectName: "addSubmit"
            kind: "gold"
            text: page.addedNeedsRefresh ? Lithic.tr("Retry refresh") : Lithic.tr("Add to library")
            busy: page.adding
            onClicked: page.submit()
        }
    }
}