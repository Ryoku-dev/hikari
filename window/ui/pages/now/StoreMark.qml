import QtQuick
import Lithic

// A store's mark. The web draws Simple Icons paths; the native window uses
// the icon face's own ligatures, one per store, beside the store's name.
Glyph {
    property string store: ""
    name: {
        const s = store.toLowerCase()
        if (s === "steam") return "sports_esports"
        if (s === "local") return "folder_special"
        if (s === "gog") return "storefront"
        if (s === "amazon") return "shopping_cart"
        return "videogame_asset"
    }
}
