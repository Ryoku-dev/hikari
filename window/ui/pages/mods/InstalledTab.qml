import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// One profile's modlist: the profile picker, the checks (updates, health,
// repair, requirements), and a row per mod with its toggle and uninstall.
ColumnLayout {
    id: tab

    property var game: null
    property string profile: ""
    property var installed: null
    property bool busy: false

    signal reloadRequested()
    signal updatesLoaded(var updates)
    signal failed(string message)
    signal note(string text, var action)
    signal profileSelected(string profile)

    property var health: null
    property var missing: null
    property string checking: ""
    property bool loadingUpdates: false

    readonly property var mods: installed ? installed.mods ?? [] : []
    readonly property string currentProfile: (installed && installed.profile) || profile
    readonly property var problems: (health ?? []).filter(f => f.severity !== "info")
    readonly property var target: ({game: game ? game.id : "", profile: profile})

    // The picker writes currentIndex itself on selection, breaking the
    // binding below; follow the real profile again whenever it moves.
    function syncPicker() {
        profilePicker.currentIndex = game ? game.profiles.indexOf(tab.currentProfile) : -1
    }
    onCurrentProfileChanged: syncPicker()
    onGameChanged: syncPicker()

    Layout.fillWidth: true
    Layout.minimumWidth: 0
    spacing: LithicTokens.space.s4

    function checkHealth() {
        checking = "health"
        Hikari.call("mods.health", target, result => {
            health = result.findings ?? []
            checking = ""
        }, error => { checking = ""; tab.failed(error) })
    }

    function repair() {
        if (checking) return
        checking = "repair"
        Hikari.call("mods.repair", target, result => {
            checking = ""
            if (!result.job) tab.note(Hikari.say(result.detail) || Lithic.tr("Nothing to repair"), null)
            else { tab.note(Lithic.tr("Repairing mods"), null); health = null }
        }, error => { checking = ""; tab.failed(error) })
    }

    function checkMissing() {
        checking = "missing"
        Hikari.call("mods.missing", target, result => {
            missing = result.missing ?? []
            checking = ""
        }, error => { checking = ""; tab.failed(error) })
    }

    function checkUpdates() {
        loadingUpdates = true
        Hikari.call("mods.updates", target, result => {
            loadingUpdates = false
            tab.updatesLoaded(result)
        }, error => { loadingUpdates = false; tab.failed(error) })
    }

    function toggle(name) {
        if (busy) return
        // Undo runs from the frame toast, after a profile switch or after
        // this page is gone: carry a plain snapshot of the target, and keep
        // its callbacks off page-owned objects.
        const params = Object.assign({}, target, {name: name})
        const gen = Hikari.generation
        Hikari.call("mods.toggle", params, result => {
            tab.reloadRequested()
            tab.note((result.enabled ? Lithic.tr("%1: Enabled. Deploy to apply to the game folder.")
                : Lithic.tr("%1: Disabled. Deploy to apply to the game folder.")).arg(name),
                () => Hikari.call("mods.toggle", params,
                    () => { if (Hikari.generation === gen) tab.reloadRequested() },
                    message => hikari.notify(message)))
        }, error => {
            // Refetch so the list matches the backend even when it changed
            // the mod before failing.
            tab.reloadRequested()
            tab.failed(error)
        })
    }

    function removeMod(name) {
        hikari.confirm(Lithic.tr("Uninstall mod?"), Lithic.tr("Remove %1 from this profile?").arg(name), () => {
            Hikari.call("mods.remove", Object.assign({}, target, {name: name}), () => {
                tab.note(Lithic.tr("Uninstalled %1").arg(name), null)
                tab.reloadRequested()
            }, error => tab.failed(error))
        })
    }

    Flow {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2

        Picker {
            id: profilePicker
            objectName: "profilePicker"
            visible: !!game && game.profiles.length > 1
            options: game ? game.profiles : []
            currentIndex: game ? game.profiles.indexOf(tab.currentProfile) : -1
            onActivated: index => tab.profileSelected(game.profiles[index])
        }
        Label {
            visible: !game || game.profiles.length <= 1
            typeRole: "mono"
            inkRole: "fg2"
            text: tab.currentProfile || Lithic.tr("Default profile")
        }
        Action {
            text: Lithic.tr("Check updates")
            kind: "quiet"
            glyph: "update"
            busy: tab.loadingUpdates
            onClicked: tab.checkUpdates()
        }
        Action {
            text: Lithic.tr("Check health")
            kind: "quiet"
            glyph: "build"
            busy: tab.checking === "health"
            onClicked: tab.checkHealth()
        }
        Action {
            text: Lithic.tr("Repair")
            kind: "quiet"
            glyph: "auto_fix_high"
            busy: tab.checking === "repair"
            onClicked: tab.repair()
        }
        Action {
            text: Lithic.tr("Requirements")
            kind: "quiet"
            glyph: "link"
            busy: tab.checking === "missing"
            onClicked: tab.checkMissing()
        }
        Action {
            text: Lithic.tr("Refresh")
            kind: "quiet"
            glyph: "refresh"
            onClicked: tab.reloadRequested()
        }
    }

    Slab {
        visible: !!tab.health && tab.problems.length === 0
        tone: "alive"
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: Lithic.tr("Loaders healthy"); typeRole: "title" }
            BodyText { text: Lithic.tr("Every loader file is present in the game folder and reports logs."); muted: true }
        }
    }

    Slab {
        visible: tab.problems.length > 0
        tone: "failed"
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: Lithic.tr("Health issues found"); typeRole: "title" }
            Repeater {
                model: tab.problems
                delegate: Tablet {
                    required property var modelData
                    Layout.fillWidth: true
                    compact: true
                    tone: modelData.severity === "error" ? "failed" : "attention"
                    title: Hikari.say(modelData.detail)
                    facts: modelData.mod ?? ""
                    claim: ""
                }
            }
        }
    }

    Slab {
        visible: !!tab.missing && tab.missing.length === 0
        tone: "alive"
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: Lithic.tr("Requirements satisfied"); typeRole: "title" }
            BodyText { text: Lithic.tr("Every listed dependency is already installed."); muted: true }
        }
    }

    Slab {
        visible: !!tab.missing && tab.missing.length > 0
        tone: "attention"
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s2
            Label { text: Lithic.tr("Missing dependencies"); typeRole: "title" }
            Repeater {
                model: tab.missing ?? []
                delegate: Tablet {
                    required property var modelData
                    Layout.fillWidth: true
                    compact: true
                    tone: "attention"
                    title: modelData.mod
                    facts: Lithic.tr("Needs: %1").arg((modelData.needs ?? [])
                        .map(need => need.external ? Lithic.tr("%1 (external)").arg(need.name) : need.name).join(", "))
                    claim: ""
                }
            }
        }
    }

    Waiting {
        active: !tab.installed
        text: Lithic.tr("Reading profile")
        Layout.fillWidth: true
    }

    Empty {
        visible: !!tab.installed && tab.mods.length === 0
        Layout.fillWidth: true
        glyph: "extension"
        title: Lithic.tr("No mods in this profile")
        body: Lithic.tr("Browse Nexus or install an archive to populate this profile.")
    }

    Repeater {
        model: tab.mods
        delegate: SettingRow {
            required property var modelData
            required property int index
            Layout.fillWidth: true
            title: modelData.name
            detail: "#" + (index + 1) + " · " + (modelData.enabled ? Lithic.tr("Enabled") : Lithic.tr("Disabled"))
            RowLayout {
                spacing: LithicTokens.space.s3
                Toggle {
                    id: knob
                    enabled: !tab.busy
                    Accessible.name: Lithic.tr("Toggle %1").arg(modelData.name)
                    Layout.alignment: Qt.AlignVCenter
                    // Controlled like the web switch: a click never flips the
                    // row itself, the refetched enabled state does, so a
                    // failed toggle cannot leave the switch lying.
                    onToggled: {
                        knob.checked = modelData.enabled
                        tab.toggle(modelData.name)
                    }
                }
                Binding {
                    target: knob
                    property: "checked"
                    value: modelData.enabled
                }
                Action {
                    text: Lithic.tr("Uninstall")
                    danger: true
                    enabled: !tab.busy
                    Layout.alignment: Qt.AlignVCenter
                    onClicked: tab.removeMod(modelData.name)
                }
            }
        }
    }
}