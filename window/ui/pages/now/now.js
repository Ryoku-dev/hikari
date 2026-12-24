// QML JavaScript library for the Now page. Not a web module.
.pragma library
.import "../library/Stores.js" as Stores

function key(game) {
    return game.store + "/" + game.id
}

// The web's day(): a short calendar date, "12 Jan 2026".
function day(value) {
    if (!value) return ""
    const date = new Date(value)
    if (isNaN(date.getTime())) return ""
    return Qt.locale("en_GB").toString(date, "d MMM yyyy")
}

// store is the name as shown, translated by the caller when supplied.
function facts(game, store) {
    const label = store
        ? (String(store).toLowerCase() === "hubcap" ? Stores.label(store) : store.toUpperCase())
        : Stores.label(game.store)
    return [label, game.install_size || "", day(game.last_played)]
        .filter(Boolean).join(" · ")
}

// The store colours the web chart uses, as palette roles (never values).
function storeInkRole(store) {
    const s = (store || "").toLowerCase()
    if (s === "gog") return "lapis"
    if (s === "amazon") return "amber"
    if (s === "steam") return "jade"
    if (s === "local") return "gold"
    return "fg"
}
