import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The web SecretPanel: the SteamGridDB key, stored in the system keyring and
// never read back to this window.
Panel {
    id: secret

    property bool hasKey: false
    property string backend: ""
    property string key: ""
    property string error: ""

    title: "SteamGridDB key"

    function load() {
        Hikari.call("settings.secretStatus", {}, result => {
            const entry = (result.secrets ?? []).find(item => item.name === "steamgriddb")
            hasKey = !!entry?.set
            backend = entry?.backend ?? ""
            error = ""
        }, message => { error = message })
    }
    Component.onCompleted: load()

    function save() {
        if (key.trim() === "") return
        error = ""
        Hikari.call("settings.setSecret", {name: "steamgriddb", value: key.trim()}, () => {
            key = ""
            keyField.text = ""
            hikari.notify("Key stored in system keyring")
            secret.load()
        }, message => { error = message })
    }

    function forget() {
        hikari.confirm("Forget SteamGridDB key?", "Remove the stored key from the system keyring?", () => {
            error = ""
            Hikari.call("settings.deleteSecret", {name: "steamgriddb"}, () => {
                hikari.notify("Key removed from keyring")
                secret.load()
            }, message => { error = message })
        })
    }

    BodyText {
        text: "Fetches covers for games the stores ship without artwork. Stored in the system keyring and never read back to this window."
        muted: true
    }
    Claim { tone: secret.hasKey ? "alive" : "idle"; text: secret.hasKey ? "Key set" : "No key" }
    Flow {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s3
        TextField {
            id: keyField
            width: 320
            label: "API key"
            secret: true
            mono: true
            placeholderText: secret.hasKey ? "Replace the stored key" : "Paste your SteamGridDB key"
            helpText: secret.hasKey && secret.backend ? "Stored in " + secret.backend : ""
            errorText: secret.error
            onTextEdited: secret.key = text
        }
        Plaque {
            kind: "tonal"
            small: true
            text: "Store key"
            enabled: secret.key.trim() !== ""
            objectName: "storeSecret"
            onClicked: secret.save()
        }
        Plaque {
            visible: secret.hasKey
            kind: "dangerLine"
            small: true
            text: "Forget"
            objectName: "forgetSecret"
            onClicked: secret.forget()
        }
    }
}