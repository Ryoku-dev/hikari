import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The web Launch switches section: one row per runtime toggle, each applied
// the moment it changes. Rows the current runtime cannot use say why.
Panel {
    id: switches

    property var settings: null
    property string store: ""
    readonly property bool isProton: (settings?.wine_version?.type ?? "") === "proton"
    readonly property bool isPlainWine: !isProton

    signal patch(var patch, string description)

    function patchField(field, value, name) {
        const change = {}
        change[field] = value
        switches.patch(change, name)
    }

    title: "Launch switches"
    spacingInside: 0

    component SwitchRow: SettingRow {
        id: row
        property string field: ""
        property string reason: ""
        Layout.fillWidth: true
        title: row.field
        changed: !!(switches.settings && switches.settings[row.field])
        unavailable: row.reason
        activatable: row.reason === ""
        onActivated: if (switches.settings) switches.patchField(row.field, !switches.settings[row.field], row.title)
        onResetRequested: switches.patchField(row.field, false, row.title)
        Toggle {
            id: knob
            objectName: "switch_" + row.field
            onToggled: switches.patchField(row.field, checked, row.title)
        }
        Binding {
            target: knob
            property: "checked"
            value: !!(switches.settings && switches.settings[row.field])
        }
    }

    SwitchRow {
        first: true
        field: "show_mangohud"
        title: "MangoHud"
        detail: "FPS and frame-time overlay"
    }
    SwitchRow {
        field: "use_gamemode"
        title: "GameMode"
        detail: "CPU governor and scheduling for the game process"
    }
    SwitchRow {
        field: "enable_fsr"
        title: "FSR (Proton)"
        detail: switches.isProton ? "Full-screen FSR scaling inside Proton" : ""
        reason: switches.isProton ? "" : "Proton only"
    }
    SwitchRow {
        field: "offline_mode"
        title: "Offline mode"
        detail: "Launch without store checks when allowed"
    }
    SwitchRow {
        field: "disable_umu"
        title: "Disable umu"
        detail: "Run the Proton build directly instead of umu-run"
    }
    SwitchRow {
        field: "auto_install_dxvk"
        title: "DXVK"
        detail: switches.isPlainWine ? "Install DXVK in plain Wine prefix" : ""
        reason: switches.isPlainWine ? "" : "Plain Wine only"
    }
    SwitchRow {
        field: "auto_install_vkd3d"
        title: "VKD3D-Proton"
        detail: switches.isPlainWine ? "Direct3D 12 translation for plain Wine" : ""
        reason: switches.isPlainWine ? "" : "Plain Wine only"
    }
    SwitchRow {
        field: "auto_install_dxvk_nvapi"
        title: "DXVK-NVAPI"
        detail: switches.isPlainWine ? "DLSS hooks for plain Wine" : ""
        reason: switches.isPlainWine ? "" : "Plain Wine only"
    }
    SwitchRow {
        field: "eac_runtime"
        title: "EAC runtime"
        detail: switches.isProton ? "Easy Anti-Cheat runtime for Proton" : ""
        reason: switches.isProton ? "" : "Proton only"
    }
    SwitchRow {
        field: "battleye_runtime"
        title: "BattlEye runtime"
        detail: switches.isProton ? "BattlEye runtime for Proton" : ""
        reason: switches.isProton ? "" : "Proton only"
    }
    SwitchRow {
        field: "enable_eos_overlay"
        title: "Epic EOS overlay"
        detail: switches.store === "epic" ? "Hooks the game; off by default" : ""
        reason: switches.store === "epic" ? "" : "Epic titles only"
    }
}