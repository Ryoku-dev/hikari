// QML JavaScript library: the web page's format helpers, so sizes, dates
// and shell quoting read the same as they did in the web window.
.pragma library

function formatBytes(bytes) {
    if (!bytes || bytes <= 0) return ""
    const gib = bytes / 1024 ** 3
    if (gib >= 1) return gib.toFixed(1) + " GiB"
    return Math.round(bytes / 1024 ** 2) + " MiB"
}

function day(value) {
    if (!value) return ""
    const date = new Date(value)
    if (isNaN(date.getTime())) return ""
    return Qt.locale("en_GB").toString(date, "d MMM yyyy")
}

function shellQuote(arg) {
    if (arg === "") return "''"
    if (/^[A-Za-z0-9_@%+=:,./-]+$/.test(arg)) return arg
    return "'" + arg.replace(/'/g, "'\\''") + "'"
}

function middle(text, max) {
    if (!text || text.length <= max) return text
    const keep = Math.max(2, Math.floor((max - 1) / 2))
    return text.slice(0, keep) + "…" + text.slice(text.length - keep)
}

function storeGlyph(store) {
    if (store === "steam") return "sports_esports"
    if (store === "local") return "folder_special"
    if (store === "sources") return "cloud_download"
    return "storefront"
}