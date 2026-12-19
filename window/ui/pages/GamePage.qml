import QtQuick
import Lithic
import ".."

// Stub: the page agent builds this out. The route is game/<store>/<id>;
// hikari.subpage carries "store/id" with the id URI-encoded.
PageView {
    id: game
    readonly property string store: hikari.subpage.split("/")[0] || ""
    readonly property string gameId: {
        const rest = hikari.subpage.split("/").slice(1).join("/")
        try { return decodeURIComponent(rest) } catch (e) { return rest }
    }

    PageHeader {
        lead: "Launch options, prefix and runtime."
        stateLine: game.store ? "Store: " + game.store : ""
    }
    Empty {
        title: "Not built yet"
        glyph: "sports_esports"
        body: "The native title page is not built yet. It will hold launch, prefix, runtime and mod actions for this game."
    }
}