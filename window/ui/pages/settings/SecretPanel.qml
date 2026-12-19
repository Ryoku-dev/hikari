import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The SteamGridDB key, write-only: stored, replaced or forgotten through the
// daemon's secrets RPCs. Ported from frontend/web/src/components/SecretPanel.tsx.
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
            hikari.notify("Key stored in system keyring")
            load()
        }, err => error = err)
    }
    function forget() {
        hikari.confirm("Forget SteamGridDB key?", "Remove the stored key from the system keyring?", () => {
            error = ""
            Hikari.call("settings.deleteSecret", {name: "steamgriddb"}, () => {
                hikari.notify("Key removed from keyring")
                load()
            }, err => error = err)
        })
    }

    spacingInside: 0
    SettingRow {
        Layout.fillWidth: true
        first: true
        stacked: true
        title: "SteamGridDB key"
        detail: "Fetches covers for games the stores ship without artwork. Stored in the system keyring and never read back to this window"
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s3
            Claim {
                tone: panel.hasKey ? "alive" : "idle"
                text: panel.hasKey ? "Key set" : "No key"
            }
            Field {
                id: keyField
                objectName: "sgdbKey"
                Layout.fillWidth: true
                label: "API key"
                secret: true
                mono: true
                placeholderText: panel.hasKey ? "Replace the stored key" : "Paste your SteamGridDB key"
                errorText: panel.error
                helpText: panel.hasKey && panel.backend ? "Stored in " + panel.backend : ""
            }
            RowLayout {
                spacing: LithicTokens.space.s2
                Action {
                    text: "Store key"
                    enabled: keyField.text.trim() !== ""
                    onClicked: panel.save()
                }
                Action {
                    visible: panel.hasKey
                    text: "Forget"
                    danger: true
                    onClicked: panel.forget()
                }
            }
        }
    }
}
