// QML JavaScript library, imported by Main.qml and Sidebar.qml as Pages.
// Not a web module: the JS analyzers do not apply (see .pi-lens.json).
.pragma library

// The web router's page set with the registry's index, kanji and glyphs.
// Keep this
// order stable for the Alt+digit shortcuts and --page links.
var pages = [
    {key:"now", name:"Now", index:"00", gloss:"今", glyph:"bolt", view:"NowPage", terms:"play running session resume"},
    {key:"library", name:"Library", index:"01", gloss:"蔵書", glyph:"sports_esports", view:"LibraryPage", terms:"installed games titles local"},
    {key:"store", name:"Store", index:"02", gloss:"目録", glyph:"storefront", view:"StorePage", terms:"catalogue epic gog amazon steam owned buy"},
    {key:"sources", name:"Sources", index:"03", gloss:"出処", glyph:"cloud_download", view:"SourcesPage", terms:"external download catalogs hydra magnet torrent hoster"},
    {key:"hubcap", name:"HubcapDB", index:"04", gloss:"集積", glyph:"inventory_2", view:"HubcapPage", terms:"hubcapdb steam manifests slsteam moon download games key"},
    {key:"mods", name:"Mods", index:"05", gloss:"改変", glyph:"extension", view:"ModsPage", terms:"nexus mod.io amethyst files deploy stage"},
    {key:"downloads", name:"Activity", index:"06", gloss:"進行", glyph:"download", view:"DownloadsPage", terms:"downloads installs jobs queue running sessions"},
    {key:"accounts", name:"Accounts", index:"07", gloss:"口座", glyph:"person", view:"AccountsPage", terms:"sign in login store sessions keys nexus"},
    {key:"settings", name:"Settings", index:"08", gloss:"設定", glyph:"settings", view:"SettingsPage", terms:"daemon engines wine proton dxvk artwork logs updates"},
    {key:"about", name:"About", index:"09", gloss:"奥付", glyph:"info", view:"AboutPage", terms:"version license credits references"}
]

// Detail routes: not in the tree, opened from a page. game carries store/id
// in the subpage, mods may carry a game, add-game is the add dialog.
var details = {
    "game": {name:"Title", index:"01.X", gloss:"作品", glyph:"sports_esports", view:"GamePage"},
    "add-game": {name:"Add a game", index:"01.A", gloss:"追加", glyph:"add", view:"AddGamePage"}
}

var folders = [
    {name:"Play", gloss:"遊ぶ", glyph:"sports_esports", pages:[0, 1, 2, 3, 4]},
    {name:"Manage", gloss:"管理", glyph:"tune", pages:[5, 6, 7]}
]

function pad(n) {
    return String(n).padStart(2, "0")
}

function spec(key) {
    return pages.find(p => p.key === key) || details[key] || null
}

function search(query, tr) {
    const matches = []
    const related = []
    for (const page of pages) {
        if ((tr(page.name) + " " + page.name + " " + page.key).toLowerCase().includes(query)) matches.push(page)
        else if (page.terms.includes(query)) related.push(page)
    }
    return matches.concat(related)
}