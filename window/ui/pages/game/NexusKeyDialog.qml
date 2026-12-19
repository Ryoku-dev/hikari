import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The web NexusKeyDialog: paste a personal Nexus API key, stored locally by
// the daemon. The mods page owns the account refresh after a store.
Dialog {
    id: dialog

    property string key: ""
    property bool busy: false

    signal stored()

    title: "Nexus API key"
    compact: true
    // the plaques rebuild when this array changes, so it must not depend on
    // busy: a rebuild mid-click would pull the delegate out from under it
    actions: [
        {text: "Cancel", kind: "quiet"},
        {text: "Store key", kind: "gold", enabled: dialog.key.trim().length >= 9}
    ]
    onActionTriggered: index => {
        if (index === 0) return
        if (dialog.key.trim().length < 9 || dialog.busy) return
        dialog.busy = true
        Hikari.call("mods.nexus", {action: "set", key: dialog.key.trim()}, () => {
            // the dialog closes itself after the action; reset once the
            // click that started this has finished
            Qt.callLater(() => {
                dialog.busy = false
                dialog.key = ""
                keyField.text = ""
            })
            Hikari.call("mods.account", {}, () => dialog.stored(), () => dialog.stored())
        }, error => {
            Qt.callLater(() => dialog.busy = false)
            hikari.notify("Could not store the Nexus key: " + error)
        })
    }

    ColumnLayout {
        width: parent.width
        spacing: LithicTokens.space.s4
        BodyText {
            text: "Copy your personal API key from nexusmods.com under Account settings. Hikari stores it locally."
        }
        TextField {
            id: keyField
            Layout.fillWidth: true
            label: "Nexus API key"
            secret: true
            mono: true
            placeholderText: "Paste key"
            onTextEdited: dialog.key = text
        }
    }
}