import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The SteamGridDB key, write-only: stored, replaced or forgotten through the
// daemon's secrets RPCs. Ported from the web SecretPanel.
Panel {
    id: panel

    property bool hasKey: false
    property string backend: ""
    property string error: ""

    function load() {
        Hikari.call("settings.secretStatus", {}, result => {
            const entry = (result.secrets || []).find(s => s.name === "steamgriddb")
            hasKey = !!(entry && entry.set)
            backend = entry ? (entry.backend || "") : ""
            error = ""
        }, err => error = err)
    }
    Component.onCompleted: load()

    function save() {
        const value = keyField.text.trim()
        if (!value) return
        error = ""
        Hikari.call("settings.setSecret", {name: "steamgriddb", value}, () => {
            keyField.text = ""
            hikari.notify(Lithic.tr("Key stored in system keyring"))
            load()
        }, err => error = err)
    }
    function forget() {
        hikari.confirm(Lithic.tr("Forget SteamGridDB key?"), Lithic.tr("Remove the stored key from the system keyring?"), () => {
            error = ""
            Hikari.call("settings.deleteSecret", {name: "steamgriddb"}, () => {
                hikari.notify(Lithic.tr("Key removed from keyring"))
                load()
            }, err => error = err)
        })
    }

    spacingInside: 0
    SettingRow {
        Layout.fillWidth: true
        first: true
        stacked: true
        title: Lithic.tr("SteamGridDB key")
        detail: Lithic.tr("Fetches covers for games the stores ship without artwork. Stored in the system keyring and never read back to this window")
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s3
            Claim {
                tone: panel.hasKey ? "alive" : "idle"
                text: panel.hasKey ? Lithic.tr("Key set") : Lithic.tr("No key")
            }
            Field {
                id: keyField
                objectName: "sgdbKey"
                Layout.fillWidth: true
                label: Lithic.tr("API key")
                secret: true
                mono: true
                placeholderText: panel.hasKey ? Lithic.tr("Replace the stored key") : Lithic.tr("Paste your SteamGridDB key")
                errorText: panel.error
                helpText: panel.hasKey && panel.backend ? Lithic.tr("Stored in %1").arg(Hikari.say(panel.backend)) : ""
            }
            RowLayout {
                spacing: LithicTokens.space.s2
                Action {
                    text: Lithic.tr("Store key")
                    enabled: keyField.text.trim() !== ""
                    onClicked: panel.save()
                }
                Action {
                    visible: panel.hasKey
                    text: Lithic.tr("Forget")
                    danger: true
                    onClicked: panel.forget()
                }
            }
        }
    }
}
