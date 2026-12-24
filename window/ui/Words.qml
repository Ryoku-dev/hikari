import QtQuick
import Lithic

// Never instantiated. The catalog's extractor reads only .qml and .go files, so the page and
// folder names in Pages.js, translated where they are drawn, are listed here.
// words_test.go keeps the list complete.
QtObject {
    readonly property var names: [
        Lithic.tr("About"),
        Lithic.tr("Accounts"),
        Lithic.tr("Activity"),
        Lithic.tr("Add a game"),
        Lithic.tr("HubcapDB"),
        Lithic.tr("Library"),
        Lithic.tr("Manage"),
        Lithic.tr("Mods"),
        Lithic.tr("Now"),
        Lithic.tr("Play"),
        Lithic.tr("Settings"),
        Lithic.tr("Sources"),
        Lithic.tr("Store"),
        Lithic.tr("Title")
    ]
}
