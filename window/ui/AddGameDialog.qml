import QtQuick
import QtQuick.Layouts
import QtQuick.Dialogs
import QtQuick.Templates as T
import Lithic

// Add a local game as a native Lithic Dialog so it launches with the exact
// bowed chamfered morph out of the clicked button (and follows each style's
// dialog motion in Material/Adwaita/Fluent). AddGamePage remains for direct
// route navigation.
Dialog {
    id: dialog
    objectName: "addGameDialog"

    property string origin: "library"
    property string gameTitle: ""
    property string executable: ""
    property string platform: "linux"
    property var covers: []
    property string cover: ""
    property string coverPath: ""
    property string note: ""
    property bool failed: false
    property bool searching: false
    property bool adding: false
    property bool addedNeedsRefresh: false
    property bool coverManual: false
    property bool coverAuto: false
    property int searchReq: 0

    readonly property bool wideBody: dialogWidth >= 560

    title: Lithic.tr("Add a local game")
    dialogWidth: 680
    actions: [
        {text: Lithic.tr("Cancel"), kind: "quiet", enabled: !dialog.adding},
        {text: dialog.addedNeedsRefresh ? Lithic.tr("Retry refresh") : Lithic.tr("Add to library"),
         kind: "gold", busy: dialog.adding, closeOnTrigger: false}
    ]
    onActionTriggered: index => {
        if (index === 0) dialog.close()
        else if (index === 1) dialog.submit()
    }

    function openFor(trigger, fromRoute) {
        origin = fromRoute || "library"
        opener = trigger || null
        resetForm()
        open()
    }

    function resetForm() {
        autoCoverTimer.stop()
        searchReq += 1
        gameTitle = ""
        executable = ""
        platform = "linux"
        covers = []
        cover = ""
        coverPath = ""
        note = ""
        failed = false
        searching = false
        adding = false
        addedNeedsRefresh = false
        coverManual = false
        coverAuto = false
    }

    function artSource(value) { return Hikari.fileUrl(value) }

    function onTitleEdited(next) {
        if (next !== gameTitle) {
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
        gameTitle = next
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
        if (!coverManual && gameTitle.trim().length >= 2) autoCoverTimer.restart()
    }

    function warmCover(url) {
        const clean = String(url || "").trim()
        if (clean === "") return
        Hikari.call("artwork.cover", {url: clean}, result => {
            if (dialog.cover !== clean) return
            const path = result && typeof result.path === "string" ? result.path.trim() : ""
            if (path !== "") dialog.coverPath = path
        }, () => {})
    }

    function autoResolveCover() {
        const queryTitle = gameTitle.trim()
        if (queryTitle.length < 2 || coverManual) return
        const req = ++searchReq
        searching = true
        Hikari.call("artwork.cover", {title: queryTitle}, result => {
            if (req !== searchReq || gameTitle.trim() !== queryTitle) return
            searching = false
            if (dialog.coverManual) return
            const url = result && typeof result.url === "string" ? result.url.trim() : ""
            const path = result && typeof result.path === "string" ? result.path.trim() : ""
            if (url !== "" || path !== "") {
                dialog.cover = url !== "" ? url : path
                dialog.coverPath = path
                dialog.coverAuto = true
                dialog.note = ""
                dialog.failed = false
                if (dialog.covers.length === 0)
                    dialog.covers = [{url: dialog.cover, thumb: path || url, label: Lithic.tr("Suggested cover")}]
            } else {
                dialog.cover = ""
                dialog.coverPath = ""
                dialog.coverAuto = false
                dialog.note = Lithic.tr("No matching covers found.")
                dialog.failed = false
            }
        }, message => {
            if (req !== searchReq || gameTitle.trim() !== queryTitle) return
            searching = false
            if (dialog.coverManual) return
            dialog.note = message
            dialog.failed = true
        })
    }

    function pickCover(url) {
        const clean = String(url || "").trim()
        if (clean === "") return
        dialog.cover = clean
        dialog.coverPath = ""
        dialog.coverAuto = false
        dialog.coverManual = true
        dialog.note = ""
        dialog.failed = false
        dialog.warmCover(clean)
    }

    function coverChoices(candidates) {
        const out = []
        const seen = {}
        for (const candidate of (candidates || [])) {
            const name = typeof candidate?.name === "string" ? candidate.name.trim() : ""
            for (const c of (candidate?.covers || [])) {
                const url = typeof c?.url === "string" ? c.url.trim() : ""
                if (url === "" || seen[url]) continue
                seen[url] = true
                const parts = []
                if (name !== "") parts.push(name)
                if (typeof c?.width === "number" && typeof c?.height === "number" && c.width > 0 && c.height > 0)
                    parts.push(c.width + "×" + c.height)
                const thumb = typeof c?.thumb === "string" ? c.thumb.trim() : ""
                out.push({url, thumb: thumb === "" ? url : thumb, label: parts.join(" · ")})
            }
        }
        return out
    }

    function findCovers() {
        autoCoverTimer.stop()
        const queryTitle = gameTitle.trim()
        if (queryTitle.length < 2) {
            note = Lithic.tr("Enter a title first to search covers.")
            failed = true
            return
        }
        const req = ++searchReq
        searching = true
        Hikari.call("artwork.search", {title: queryTitle}, result => {
            if (req !== searchReq || gameTitle.trim() !== queryTitle) return
            const choices = coverChoices(result.candidates)
            covers = choices
            note = choices.length ? "" : Lithic.tr("No matching covers found.")
            failed = false
            searching = false
            if (!dialog.coverManual && choices.length > 0 && (dialog.cover === "" || dialog.coverAuto)) {
                dialog.cover = choices[0].url
                dialog.coverPath = ""
                dialog.coverAuto = true
                dialog.warmCover(choices[0].url)
            }
        }, message => {
            if (req !== searchReq || gameTitle.trim() !== queryTitle) return
            note = message
            failed = true
            searching = false
        })
    }

    function refreshAfterAdd(cleanTitle) {
        adding = true
        Hikari.call("library.list", {}, () => {
            adding = false
            addedNeedsRefresh = false
            Hikari.notice(Lithic.tr("Added %1 to the library.").arg(cleanTitle))
            dialog.close()
        }, message => {
            adding = false
            addedNeedsRefresh = true
            note = Lithic.tr("Game was added, but the catalogue could not refresh. %1").arg(message)
            failed = true
        })
    }

    function submit() {
        if (adding) return
        const cleanTitle = gameTitle.trim()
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
        onAccepted: {
            const picked = Hikari.localPath(pick.selectedFile)
            if (!picked) { hikari.notify(Lithic.tr("Only local files can be selected.")); return }
            dialog.executable = picked
        }
    }

    Timer {
        id: autoCoverTimer
        interval: 450
        repeat: false
        onTriggered: dialog.autoResolveCover()
    }

    ColumnLayout {
        width: parent.width
        spacing: LithicTokens.space.s3

        Label {
            Layout.fillWidth: true
            text: Lithic.tr("Add a local executable to your library. Type a title to find cover art automatically.")
            typeRole: "detail"
            inkRole: "fg2"
            wrapMode: Text.Wrap
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s4

            ColumnLayout {
                Layout.fillWidth: true
                Layout.minimumWidth: 0
                spacing: LithicTokens.space.s3

                TextField {
                    id: titleField
                    objectName: "addDialogTitle"
                    Layout.fillWidth: true
                    label: Lithic.tr("Title")
                    placeholderText: Lithic.tr("Game name")
                    onTextChanged: dialog.onTitleEdited(text)
                }
                Binding { target: titleField; property: "text"; value: dialog.gameTitle }

                PathField {
                    objectName: "addDialogExe"
                    Layout.fillWidth: true
                    label: Lithic.tr("Executable")
                    kind: "file"
                    placeholder: Lithic.tr("/absolute/path/to/game")
                    path: dialog.executable
                    onEdited: path => dialog.executable = path
                    onChooseRequested: pick.open()
                }

                ColumnLayout {
                    Layout.fillWidth: true
                    spacing: 6
                    Label { text: Lithic.tr("Runtime"); typeRole: "detail"; inkRole: "fg2" }
                    Segmented {
                        accessibleName: Lithic.tr("Runtime")
                        model: [{label: Lithic.tr("Linux (native)")}, {label: Lithic.tr("Windows (Wine/Proton)")}]
                        currentIndex: dialog.platform === "linux" ? 0 : 1
                        onActivated: index => dialog.platform = index === 0 ? "linux" : "windows"
                    }
                }

                RowLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2
                    TextField {
                        id: coverField
                        objectName: "addDialogCover"
                        Layout.fillWidth: true
                        label: Lithic.tr("Cover artwork URL")
                        placeholderText: Lithic.tr("Optional URL or local path")
                        onTextChanged: dialog.onCoverEdited(text)
                    }
                    Binding { target: coverField; property: "text"; value: dialog.cover }
                    Plaque {
                        objectName: "addDialogSearch"
                        Layout.alignment: Qt.AlignBottom
                        kind: "line"
                        glyph: "search"
                        text: Lithic.tr("Search")
                        busy: dialog.searching
                        onClicked: dialog.findCovers()
                    }
                }
            }

            // Compact live card preview right beside the form
            ColumnLayout {
                visible: dialog.wideBody
                Layout.alignment: Qt.AlignTop
                Layout.preferredWidth: 136
                spacing: LithicTokens.space.s2

                Label {
                    text: Lithic.tr("Preview")
                    typeRole: "monoSm"
                    ink: Lithic.goldInk
                    stamp: true
                }
                CutRect {
                    Layout.preferredWidth: 136
                    Layout.preferredHeight: 181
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
                            width: parent.width - 16
                            visible: previewImage.status !== Image.Ready
                            text: dialog.gameTitle.trim() || Lithic.tr("Untitled")
                            typeRole: "detail"
                            inkRole: "fg3"
                            horizontalAlignment: Text.AlignHCenter
                            wrapMode: Text.Wrap
                        }
                        Image {
                            id: previewImage
                            anchors.fill: parent
                            retainWhileLoading: true
                            visible: (dialog.cover !== "" || dialog.coverPath !== "") && status === Image.Ready
                            source: dialog.artSource(dialog.coverPath || dialog.cover)
                            fillMode: Image.PreserveAspectCrop
                            asynchronous: true
                            sourceSize.width: Math.ceil(136 * Screen.devicePixelRatio)
                        }
                    }
                }
                Claim {
                    tone: "alive"
                    text: dialog.platform === "linux" ? Lithic.tr("Linux") : Lithic.tr("Proton/Wine")
                }
            }
        }

        Flow {
            Layout.fillWidth: true
            visible: dialog.covers.length > 0
            spacing: 6
            Repeater {
                model: dialog.covers.slice(0, 8)
                delegate: T.AbstractButton {
                    id: choice
                    required property var modelData
                    required property int index
                    readonly property bool chosen: dialog.cover === modelData.url
                    width: 56
                    height: 75
                    hoverEnabled: true
                    focusPolicy: Qt.StrongFocus
                    Accessible.role: Accessible.Button
                    Accessible.name: modelData.label
                        ? Lithic.tr("Select cover: %1").arg(modelData.label)
                        : Lithic.tr("Select cover %1").arg(index + 1)
                    onClicked: dialog.pickCover(modelData.url)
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
                            retainWhileLoading: true
                            source: dialog.artSource(modelData.thumb || modelData.url)
                            fillMode: Image.PreserveAspectCrop
                            asynchronous: true
                            cache: true
                            sourceSize.width: Math.ceil(56 * Screen.devicePixelRatio)
                            sourceSize.height: Math.ceil(75 * Screen.devicePixelRatio)
                        }
                    }
                }
            }
        }

        Label {
            Layout.fillWidth: true
            visible: dialog.note !== ""
            text: dialog.note
            ink: dialog.failed ? Lithic.jasper : Lithic.fg2
            typeRole: "caption"
            wrapMode: Text.Wrap
        }
    }
}
