import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// API keys, write-only: set or forget through the daemon's secrets RPCs.
// nothing ever reads a stored key back to the window.
Panel {
    id: panel

    property var secretStatus: ({})
    property var errors: ({})
    property string loadError: ""

    function setError(name, err) {
        const next = Object.assign({}, errors)
        next[name] = err
        errors = next
    }
    function clearError(name) {
        if (!errors[name]) return
        const next = Object.assign({}, errors)
        delete next[name]
        errors = next
    }

    function load() {
        Hikari.call("settings.secretStatus", {}, result => {
            const map = {}
            for (const s of (result.secrets || [])) map[s.name] = s
            secretStatus = map
            loadError = ""
        }, err => loadError = err)
    }
    Component.onCompleted: load()

    function save(name) {
        const value = name === "steamgriddb" ? sgdbField.text.trim() : hubcapField.text.trim()
        if (!value) return
        clearError(name)
        Hikari.call("settings.setSecret", {name: name, value: value}, () => {
            if (name === "steamgriddb") sgdbField.text = ""
            else hubcapField.text = ""
            hikari.notify(Lithic.tr("Key stored in system keyring"))
            load()
        }, err => setError(name, err))
    }
    function forget(name) {
        hikari.confirm(name === "steamgriddb" ? Lithic.tr("Forget SteamGridDB key?") : Lithic.tr("Forget hubcapDB key?"),
            Lithic.tr("Remove the stored key from the system keyring?"), () => {
            clearError(name)
            Hikari.call("settings.deleteSecret", {name: name}, () => {
                hikari.notify(Lithic.tr("Key removed from keyring"))
                load()
            }, err => setError(name, err))
        })
    }

    function status(name) { return secretStatus[name] || {} }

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
                tone: panel.status("steamgriddb").set ? "alive" : "idle"
                text: panel.status("steamgriddb").set ? Lithic.tr("Key set") : Lithic.tr("No key")
            }
            Field {
                id: sgdbField
                objectName: "sgdbKey"
                Layout.fillWidth: true
                label: Lithic.tr("API key")
                secret: true
                mono: true
                placeholderText: panel.status("steamgriddb").set ? Lithic.tr("Replace the stored key") : Lithic.tr("Paste your SteamGridDB key")
                errorText: panel.errors["steamgriddb"] || panel.loadError
                helpText: panel.status("steamgriddb").set && panel.status("steamgriddb").backend
                    ? Lithic.tr("Stored in %1").arg(Hikari.say(panel.status("steamgriddb").backend)) : ""
            }
            RowLayout {
                spacing: LithicTokens.space.s2
                Action {
                    text: Lithic.tr("Store key")
                    enabled: sgdbField.text.trim() !== ""
                    onClicked: panel.save("steamgriddb")
                }
                Action {
                    visible: !!panel.status("steamgriddb").set
                    text: Lithic.tr("Forget")
                    danger: true
                    onClicked: panel.forget("steamgriddb")
                }
            }
        }
    }

    SettingRow {
        visible: Hikari.hubcapEnabled
        Layout.fillWidth: true
        stacked: true
        title: Lithic.tr("hubcapDB key")
        detail: Lithic.tr("Accesses Steam depot manifests for slsteam-moon without a Discord login. Stored in the system keyring and never read back to this window")
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s3
            Claim {
                tone: panel.status("hubcapdb").set ? "alive" : "idle"
                text: panel.status("hubcapdb").set ? Lithic.tr("Key set") : Lithic.tr("No key")
            }
            Field {
                id: hubcapField
                objectName: "hubcapKey"
                Layout.fillWidth: true
                label: Lithic.tr("API key")
                secret: true
                mono: true
                placeholderText: panel.status("hubcapdb").set ? Lithic.tr("Replace the stored key") : "smm_..."
                errorText: panel.errors["hubcapdb"] || panel.loadError
                helpText: panel.status("hubcapdb").set && panel.status("hubcapdb").backend
                    ? Lithic.tr("Stored in %1").arg(Hikari.say(panel.status("hubcapdb").backend)) : ""
            }
            RowLayout {
                spacing: LithicTokens.space.s2
                Action {
                    text: Lithic.tr("Store key")
                    enabled: hubcapField.text.trim() !== ""
                    onClicked: panel.save("hubcapdb")
                }
                Action {
                    visible: !!panel.status("hubcapdb").set
                    text: Lithic.tr("Forget")
                    danger: true
                    onClicked: panel.forget("hubcapdb")
                }
            }
        }
    }
}
