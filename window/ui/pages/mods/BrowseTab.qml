import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The Nexus catalogue for one game: sign-in, search, sort and the results.
// A result opens the mod's file list in the dialog the page owns.
ColumnLayout {
    id: browse

    property var game: null
    property var account: null
    readonly property string gameId: game ? game.id : ""
    // capture only: open the first result's files once the list arrives
    property bool autoOpenFirst: false

    signal openMod(var mod)
    signal apiKeyRequested()
    signal failed(string message)

    property int sortIndex: 2
    property var result: null
    property bool searching: false
    property bool wasStored: false
    readonly property var sorts: ["created", "updated", "downloads", "endorsements"]

    Layout.fillWidth: true
    Layout.minimumWidth: 0
    spacing: LithicTokens.space.s4

    function compact(value) {
        if (value >= 10000000) return Math.round(value / 1000000) + "M"
        if (value >= 1000000) return (value / 1000000).toFixed(1) + "M"
        if (value >= 10000) return Math.round(value / 1000) + "K"
        if (value >= 1000) return (value / 1000).toFixed(1) + "K"
        return String(value)
    }

    function day(value) {
        if (!value) return ""
        const date = new Date(value)
        if (isNaN(date.getTime())) return ""
        return Qt.formatDate(date, "d MMM yyyy")
    }

    function search(page, replace, terms, order) {
        if (!game) return
        searching = true
        Hikari.call("mods.browse", {game: game.id, query: terms, sort: order, page: page}, reply => {
            searching = false
            result = replace || !result
                ? reply
                : Object.assign({}, reply, {results: (result.results ?? []).concat(reply.results ?? [])})
            if (reply.error) browse.failed(reply.error)
            if (autoOpenFirst && (reply.results ?? []).length > 0) {
                autoOpenFirst = false
                browse.openMod(reply.results[0])
            }
        }, error => { searching = false; browse.failed(error) })
    }

    function maybeSearch() {
        wasStored = !!(account && account.stored)
        if (wasStored) search(0, true, "", sorts[sortIndex])
    }

    Component.onCompleted: maybeSearch()
    // A refreshed account or game object must not wipe the results: only
    // the stored flag moving or another game re-runs the initial search,
    // as the web effects keyed on game.id do.
    onAccountChanged: {
        const s = !!(account && account.stored)
        if (s !== wasStored) maybeSearch()
    }
    onGameIdChanged: {
        queryField.text = ""
        sortIndex = 2
        result = null
        maybeSearch()
    }

    Slab {
        visible: !!browse.account && !browse.account.stored
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: Lithic.tr("Sign in to Nexus"); typeRole: "title" }
            BodyText {
                text: Lithic.tr("Browser SSO authorizes the session automatically, or paste a personal API key.")
                muted: true
            }
            RowLayout {
                spacing: LithicTokens.space.s2
                Action { text: Lithic.tr("Use API key"); kind: "line"; onClicked: browse.apiKeyRequested() }
                Action { text: Lithic.tr("Sign in"); primary: true; onClicked: Hikari.call("mods.login", {}, null, error => browse.failed(error)) }
            }
        }
    }

    Flow {
        visible: !!(browse.account && browse.account.stored)
        Layout.fillWidth: true
        spacing: LithicTokens.space.s3

        Search {
            id: queryField
            objectName: "nexusSearch"
            placeholderText: Lithic.tr("Search Nexus...")
            accessibleName: Lithic.tr("Search Nexus")
            onAccepted: browse.search(0, true, text, browse.sorts[browse.sortIndex])
        }
        Action {
            text: Lithic.tr("Search")
            busy: browse.searching
            onClicked: browse.search(0, true, queryField.text, browse.sorts[browse.sortIndex])
        }
        Segmented {
            objectName: "nexusSort"
            model: [Lithic.tr("New"), Lithic.tr("Updated"), Lithic.tr("Popular"), Lithic.tr("Endorsed")]
            currentIndex: browse.sortIndex
            accessibleName: Lithic.tr("Nexus sort order")
            onActivated: index => {
                browse.sortIndex = index
                browse.search(0, true, queryField.text, browse.sorts[index])
            }
        }
        Label {
            visible: !!browse.result
            typeRole: "mono"
            inkRole: "fg3"
            numeric: true
            readonly property int shown: browse.result ? (browse.result.results ?? []).length : 0
            text: shown === 1 ? Lithic.tr("1 mod") : Lithic.tr("%1 mods").arg(shown)
        }
    }

    Repeater {
        model: browse.result ? browse.result.results ?? [] : []
        delegate: BrowseRow {
            required property var modelData
            objectName: "browseRow"
            Layout.fillWidth: true
            mod: modelData
            summary: modelData.summary ?? ""
            facts: [modelData.author || Lithic.tr("Unknown author"),
                    browse.day(modelData.updated || modelData.created),
                    modelData.version,
                    Lithic.tr("%1 downloads").arg(browse.compact(modelData.downloads)),
                    Lithic.tr("%1 endorsements").arg(browse.compact(modelData.endorsements))].filter(Boolean).join(" · ")
            onClicked: browse.openMod(modelData)
            onFiles: browse.openMod(modelData)
        }
    }

    Action {
        visible: !!browse.result && browse.result.more && (browse.result.results ?? []).length > 0
        text: Lithic.tr("Load more")
        kind: "line"
        busy: browse.searching
        Layout.alignment: Qt.AlignHCenter
        onClicked: browse.search(browse.result.page + 1, false, queryField.text, browse.sorts[browse.sortIndex])
    }
}