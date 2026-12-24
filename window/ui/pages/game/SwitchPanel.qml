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

    title: Lithic.tr("Launch switches")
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
        detail: Lithic.tr("FPS and frame-time overlay")
    }
    SwitchRow {
        field: "use_gamemode"
        title: "GameMode"
        detail: Lithic.tr("CPU governor and scheduling for the game process")
    }
    SwitchRow {
        field: "enable_fsr"
        title: "FSR (Proton)"
        detail: switches.isProton ? Lithic.tr("Full-screen FSR scaling inside Proton") : ""
        reason: switches.isProton ? "" : Lithic.tr("Proton only")
    }
    SwitchRow {
        field: "offline_mode"
        title: Lithic.tr("Offline mode")
        detail: Lithic.tr("Launch without store checks when allowed")
    }
    SwitchRow {
        field: "disable_umu"
        title: Lithic.tr("Disable umu")
        detail: Lithic.tr("Run the Proton build directly instead of umu-run")
    }
    SwitchRow {
        field: "auto_install_dxvk"
        title: "DXVK"
        detail: switches.isPlainWine ? Lithic.tr("Install DXVK in plain Wine prefix") : ""
        reason: switches.isPlainWine ? "" : Lithic.tr("Plain Wine only")
    }
    SwitchRow {
        field: "auto_install_vkd3d"
        title: "VKD3D-Proton"
        detail: switches.isPlainWine ? Lithic.tr("Direct3D 12 translation for plain Wine") : ""
        reason: switches.isPlainWine ? "" : Lithic.tr("Plain Wine only")
    }
    SwitchRow {
        field: "auto_install_dxvk_nvapi"
        title: "DXVK-NVAPI"
        detail: switches.isPlainWine ? Lithic.tr("DLSS hooks for plain Wine") : ""
        reason: switches.isPlainWine ? "" : Lithic.tr("Plain Wine only")
    }
    SwitchRow {
        field: "eac_runtime"
        title: Lithic.tr("EAC runtime")
        detail: switches.isProton ? Lithic.tr("Easy Anti-Cheat runtime for Proton") : ""
        reason: switches.isProton ? "" : Lithic.tr("Proton only")
    }
    SwitchRow {
        field: "battleye_runtime"
        title: Lithic.tr("BattlEye runtime")
        detail: switches.isProton ? Lithic.tr("BattlEye runtime for Proton") : ""
        reason: switches.isProton ? "" : Lithic.tr("Proton only")
    }
    SwitchRow {
        field: "enable_eos_overlay"
        title: Lithic.tr("Epic EOS overlay")
        detail: switches.store === "epic" ? Lithic.tr("Hooks the game; off by default") : ""
        reason: switches.store === "epic" ? "" : Lithic.tr("Epic titles only")
    }
}