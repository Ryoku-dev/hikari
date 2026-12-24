import QtQuick
import QtQuick.Controls
import QtQuick.Layouts
import Lithic
import "../.."

// The personal API key path into Nexus, for readers who do not use the
// browser sign-in. The daemon stores the key; this dialog only hands it over.
Dialog {
    id: dialog

    property string key: ""
    property bool saving: false
    // the actions row rebuilds when this flips, not on every keystroke
    readonly property bool keyReady: key.trim().length >= 9

    signal stored()
    signal failed(string message)

    parent: Overlay.overlay
    title: Lithic.tr("Nexus API key")
    actions: [
        {text: Lithic.tr("Cancel"), kind: "quiet"},
        {text: Lithic.tr("Store key"), kind: "gold", busy: dialog.saving,
         enabled: dialog.keyReady, closeOnTrigger: false}
    ]
    onActionTriggered: index => { if (index === 1) dialog.save() }
    onOpened: { key = ""; keyField.forceActiveFocus() }

    function save() {
        if (key.trim().length < 9 || saving) return
        saving = true
        Hikari.call("mods.nexus", {action: "set", key: key.trim()}, () => {
            saving = false
            key = ""
            close()
            dialog.stored()
        }, error => { saving = false; dialog.failed(error) })
    }

    ColumnLayout {
        width: parent.width
        spacing: LithicTokens.space.s4

        BodyText {
            text: Lithic.tr("Copy your personal API key from nexusmods.com under Account settings. Hikari stores it locally.")
            muted: true
        }
        TextField {
            id: keyField
            objectName: "keyField"
            label: Lithic.tr("Nexus API key")
            placeholderText: Lithic.tr("Paste key")
            secret: true
            mono: true
            Layout.fillWidth: true
            text: dialog.key
            onTextChanged: dialog.key = text
        }
    }
}