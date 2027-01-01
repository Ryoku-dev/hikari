import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// One profile's modlist modeled on ryofiles/DetailsView: single-line quiet
// toolbar, hairline column header, and flat hover-washed rows with toggle
// switches and uninstall buttons. Unconfigured games show a clean folder prompt
// instead of spinning forever.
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
    signal setFolderRequested()

    property var health: null
    property var missing: null
    property string checking: ""
    property bool loadingUpdates: false
    property int _healthSeq: 0
    property int _missingSeq: 0
    property int _updatesSeq: 0
    property int _repairSeq: 0

    readonly property bool configured: !!(game && game.configured)
    readonly property var mods: installed ? installed.mods ?? [] : []
    readonly property string currentProfile: (installed && installed.profile) || profile
    readonly property var problems: (health ?? []).filter(f => f.severity !== "info")
    readonly property var target: ({game: game ? game.id : "", profile: profile})
    readonly property string targetKey: (game ? game.id : "") + "/" + profile

    function resetTransient() {
        _healthSeq += 1
        _missingSeq += 1
        _updatesSeq += 1
        _repairSeq += 1
        health = null
        missing = null
        checking = ""
        loadingUpdates = false
    }

    function syncPicker() {
        profilePicker.currentIndex = game ? game.profiles.indexOf(tab.currentProfile) : -1
    }
    onCurrentProfileChanged: syncPicker()
    onGameChanged: syncPicker()
    onTargetKeyChanged: resetTransient()

    Layout.fillWidth: true
    Layout.minimumWidth: 0
    spacing: LithicTokens.space.s3

    function checkHealth() {
        const seq = ++_healthSeq
        const key = targetKey
        checking = "health"
        Hikari.call("mods.health", target, result => {
            if (seq !== _healthSeq || key !== targetKey) return
            health = result.findings ?? []
            checking = ""
        }, error => {
            if (seq !== _healthSeq || key !== targetKey) return
            checking = ""
            tab.failed(error)
        })
    }

    function repair() {
        if (checking) return
        const seq = ++_repairSeq
        const key = targetKey
        checking = "repair"
        Hikari.call("mods.repair", target, result => {
            if (seq !== _repairSeq || key !== targetKey) return
            checking = ""
            if (!result.job) tab.note(Hikari.say(result.detail) || Lithic.tr("Nothing to repair"), null)
            else { tab.note(Lithic.tr("Repairing mods"), null); health = null }
        }, error => {
            if (seq !== _repairSeq || key !== targetKey) return
            checking = ""
            tab.failed(error)
        })
    }

    function checkMissing() {
        const seq = ++_missingSeq
        const key = targetKey
        checking = "missing"
        Hikari.call("mods.missing", target, result => {
            if (seq !== _missingSeq || key !== targetKey) return
            missing = result.missing ?? []
            checking = ""
        }, error => {
            if (seq !== _missingSeq || key !== targetKey) return
            checking = ""
            tab.failed(error)
        })
    }

    function checkUpdates() {
        const seq = ++_updatesSeq
        const key = targetKey
        loadingUpdates = true
        Hikari.call("mods.updates", target, result => {
            if (seq !== _updatesSeq || key !== targetKey) return
            loadingUpdates = false
            tab.updatesLoaded(result)
        }, error => {
            if (seq !== _updatesSeq || key !== targetKey) return
            loadingUpdates = false
            tab.failed(error)
        })
    }

    function toggle(name) {
        if (busy) return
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
            tab.reloadRequested()
            tab.failed(error)
        })
    }

    function removeMod(name) {
        hikari.confirm(Lithic.tr("Uninstall mod?"), Lithic.tr("Remove %1 from this profile?").arg(name), () => {
            Hikari.call("mods.remove", Object.assign({}, target, {name: name}), () => {
                tab.note(Lithic.tr("Uninstalling %1...").arg(name), null)
                tab.reloadRequested()
            }, error => tab.failed(error))
        })
    }

    Empty {
        visible: !!tab.game && !tab.configured
        Layout.fillWidth: true
        Layout.topMargin: LithicTokens.space.s4
        glyph: "folder_open"
        title: Lithic.tr("Game folder not set")
        body: Lithic.tr("Point Hikari to this game's install folder to manage profiles, check health, or install mods.")
        actions: [{text: Lithic.tr("Set folder"), kind: "gold", glyph: "folder_open"}]
        onActionTriggered: tab.setFolderRequested()
    }

    Flow {
        visible: tab.configured
        Layout.fillWidth: true
        spacing: LithicTokens.space.s1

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
        visible: tab.configured && !!tab.health && tab.problems.length === 0
        tone: "alive"
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s1
            Label { text: Lithic.tr("Loaders healthy"); typeRole: "title" }
            BodyText { text: Lithic.tr("Every loader file is present in the game folder and reports logs."); muted: true }
        }
    }

    Slab {
        visible: tab.configured && tab.problems.length > 0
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
        visible: tab.configured && !!tab.missing && tab.missing.length === 0
        tone: "alive"
        Layout.fillWidth: true
        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s1
            Label { text: Lithic.tr("Requirements satisfied"); typeRole: "title" }
            BodyText { text: Lithic.tr("Every listed dependency is already installed."); muted: true }
        }
    }

    Slab {
        visible: tab.configured && !!tab.missing && tab.missing.length > 0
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
        objectName: "profileWaiting"
        active: tab.configured && !tab.installed
        text: Lithic.tr("Reading profile")
        Layout.fillWidth: true
    }

    Empty {
        visible: tab.configured && !!tab.installed && tab.mods.length === 0
        Layout.fillWidth: true
        glyph: "extension"
        title: Lithic.tr("No mods in this profile")
        body: Lithic.tr("Browse Nexus or install an archive to populate this profile.")
    }

    // ryofiles DetailsView-style ruled table with exact column geometry so
    // #, MOD, STATE, TOGGLE and UNINSTALL stay pixel-aligned across all rows.
    ColumnLayout {
        id: modTable
        visible: tab.configured && tab.mods.length > 0
        Layout.fillWidth: true
        spacing: 0

        readonly property int colIndex: 36
        readonly property int colState: 78
        readonly property int colActions: 148
        readonly property int colPad: 8
        readonly property int colGap: 10

        Item {
            Layout.fillWidth: true
            implicitHeight: 24
            Label {
                x: modTable.colPad
                width: modTable.colIndex
                anchors.verticalCenter: parent.verticalCenter
                text: "#"
                typeRole: "monoSm"
                inkRole: "fg3"
            }
            Label {
                x: modTable.colPad + modTable.colIndex + modTable.colGap
                width: Math.max(0, parent.width - x - modTable.colActions - modTable.colState - modTable.colGap * 2 - modTable.colPad)
                anchors.verticalCenter: parent.verticalCenter
                text: Lithic.tr("Mod")
                typeRole: "monoSm"
                inkRole: "fg3"
                stamp: true
            }
            Label {
                x: parent.width - modTable.colPad - modTable.colActions - modTable.colGap - modTable.colState
                width: modTable.colState
                anchors.verticalCenter: parent.verticalCenter
                text: Lithic.tr("State")
                typeRole: "monoSm"
                inkRole: "fg3"
                stamp: true
            }
        }
        Rectangle { Layout.fillWidth: true; height: 1; color: hikari.tone.guide }

        Repeater {
            model: tab.mods
            delegate: Item {
                id: modRow
                required property var modelData
                required property int index
                Layout.fillWidth: true
                implicitHeight: 46

                HoverHandler { id: rowHover }
                CutRect {
                    anchors.fill: parent
                    anchors.topMargin: 1
                    anchors.bottomMargin: 1
                    part: "row"
                    fill: rowHover.hovered ? hikari.tone.hover : "transparent"
                    ChiselColorBehavior on fill { duration: hikari.tone.quick }
                }

                Label {
                    x: modTable.colPad
                    width: modTable.colIndex
                    anchors.verticalCenter: parent.verticalCenter
                    text: String(modRow.index + 1).padStart(2, "0")
                    typeRole: "monoSm"
                    numeric: true
                    inkRole: "fg3"
                }
                Label {
                    x: modTable.colPad + modTable.colIndex + modTable.colGap
                    width: Math.max(0, parent.width - x - modTable.colActions - modTable.colState - modTable.colGap * 2 - modTable.colPad)
                    anchors.verticalCenter: parent.verticalCenter
                    text: modRow.modelData.name
                    typeRole: "row"
                    font.pixelSize: 14
                    ink: modRow.modelData.enabled ? Lithic.fg : Lithic.fg2
                    elide: Text.ElideRight
                    maximumLineCount: 1
                }
                Label {
                    x: parent.width - modTable.colPad - modTable.colActions - modTable.colGap - modTable.colState
                    width: modTable.colState
                    anchors.verticalCenter: parent.verticalCenter
                    text: modRow.modelData.enabled ? Lithic.tr("Enabled") : Lithic.tr("Disabled")
                    typeRole: "monoSm"
                    ink: modRow.modelData.enabled ? Lithic.jade : Lithic.fg3
                }
                Row {
                    x: parent.width - modTable.colPad - modTable.colActions
                    width: modTable.colActions
                    anchors.verticalCenter: parent.verticalCenter
                    layoutDirection: Qt.RightToLeft
                    spacing: LithicTokens.space.s2

                    Action {
                        text: Lithic.tr("Uninstall")
                        kind: "quiet"
                        enabled: !tab.busy
                        anchors.verticalCenter: parent.verticalCenter
                        onClicked: tab.removeMod(modRow.modelData.name)
                    }
                    Toggle {
                        id: knob
                        enabled: !tab.busy
                        Accessible.name: Lithic.tr("Toggle %1").arg(modRow.modelData.name)
                        anchors.verticalCenter: parent.verticalCenter
                        onToggled: {
                            knob.checked = modRow.modelData.enabled
                            tab.toggle(modRow.modelData.name)
                        }
                    }
                    Binding {
                        target: knob
                        property: "checked"
                        value: modRow.modelData.enabled
                    }
                }
                Rectangle {
                    anchors.left: parent.left
                    anchors.right: parent.right
                    anchors.bottom: parent.bottom
                    height: 1
                    color: Lithic.alpha(Lithic.fg, Lithic.dark ? 0.06 : 0.08)
                }
            }
        }
    }
}
