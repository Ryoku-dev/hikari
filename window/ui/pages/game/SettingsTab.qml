import QtQuick
import QtQuick.Layouts
import QtQuick.Dialogs
import Lithic
import "../.."
import "../settings"

// The web Settings tab: launch option, executable and compatibility paths,
// runtime switches and the installed Wine builds. Every change applies at
// once through the page's settings queue; a failed write rolls back.
ColumnLayout {
    id: tab

    property var game: null
    property var settings: null
    property var options: []
    property var wineList: []
    property string pickedOptionName: ""

    // The page owns the drafts so they survive a tab switch; edits go back
    // through draftEdited and the page binds the new values in.
    property string exeDraft: ""
    property string prefixDraft: ""
    property string savesDraft: ""
    property string argsDraft: ""

    readonly property bool isProton: (settings?.wine_version?.type ?? "") === "proton"
    readonly property string configuredWineBin: settings?.wine_version?.bin ?? ""
    readonly property bool missingConfiguredWine: configuredWineBin !== ""
        && wineList.findIndex(v => v.bin === configuredWineBin) < 0
    readonly property var wineOptions: {
        const base = [{label: Lithic.tr("System Wine")}].concat(
            wineList.map(v => ({label: v.name + " (" + (v.type || "wine") + ")"})))
        if (missingConfiguredWine) {
            const name = settings?.wine_version?.name || configuredWineBin
            base.push({label: Lithic.tr("%1 (missing)").arg(name)})
        }
        return base
    }
    readonly property int wineIndex: {
        if (!configuredWineBin) return 0
        const at = wineList.findIndex(v => v.bin === configuredWineBin)
        return at >= 0 ? at + 1 : wineList.length + 1
    }

    signal patch(var change, string description)
    signal draftEdited(string field, string value)
    signal optionPicked(string name)
    signal syncSaves(string direction)
    signal getLatestProton()
    signal wineChanged()

    readonly property bool split: width >= 820
    spacing: Lithic.style.size.slabTitleGap

    FileDialog {
        id: exePicker
        objectName: "exePicker"
        title: Lithic.tr("Choose game executable")
        onAccepted: {
            const path = Hikari.localPath(exePicker.selectedFile)
            if (!path) { hikari.notify(Lithic.tr("Only local files can be selected.")); return }
            tab.draftEdited("exe", path)
            tab.patch({target_exe: path}, Lithic.tr("Updated executable"))
        }
    }
    FolderDialog {
        id: prefixPicker
        objectName: "prefixPicker"
        title: Lithic.tr("Choose prefix folder")
        onAccepted: {
            const path = Hikari.localPath(prefixPicker.selectedFolder)
            if (!path) { hikari.notify(Lithic.tr("Only local folders can be selected.")); return }
            tab.draftEdited("prefix", path)
            tab.patch({wine_prefix: path}, Lithic.tr("Updated Wine prefix"))
        }
    }
    FolderDialog {
        id: savesPicker
        objectName: "savesPicker"
        title: Lithic.tr("Choose saves folder")
        onAccepted: {
            const path = Hikari.localPath(savesPicker.selectedFolder)
            if (!path) { hikari.notify(Lithic.tr("Only local folders can be selected.")); return }
            tab.draftEdited("saves", path)
            tab.patch({saves_path: path}, Lithic.tr("Updated save path"))
        }
    }

    // The web settings body waits for the per-title settings; rows drawn
    // over null settings would throw on a click.
    Slab {
        visible: !tab.settings
        Layout.fillWidth: true
        BodyText { width: parent.width; text: Lithic.tr("Loading per-title settings..."); muted: true }
    }

    Panel {
        visible: !!tab.settings && tab.options.length > 0
        title: Lithic.tr("Launch option")
        spacingInside: 0
        SettingRow {
            Layout.fillWidth: true
            first: true
            title: Lithic.tr("Active launch configuration")
            detail: Lithic.tr("Select which executable entry starts when you press Play")
            Picker {
                id: optionPicker
                objectName: "optionPicker"
                options: tab.options.map(opt => ({label: opt.name}))
                onActivated: index => tab.optionPicked(tab.options[index].name)
            }
            Binding {
                target: optionPicker
                property: "currentIndex"
                value: Math.max(0, tab.options.findIndex(opt => opt.name === (tab.pickedOptionName || tab.options[0]?.name)))
            }
        }
    }

    GridLayout {
        visible: !!tab.settings
        Layout.fillWidth: true
        columns: tab.split ? 2 : 1
        columnSpacing: LithicTokens.space.s4
        rowSpacing: LithicTokens.space.s4

        Panel {
            Layout.fillWidth: true
            Layout.preferredWidth: 54
            Layout.alignment: Qt.AlignTop
            title: Lithic.tr("Executable and compatibility")
            spacingInside: 0

        SettingRow {
            Layout.fillWidth: true
            first: true
            stacked: true
            title: Lithic.tr("Compatibility layer")
            detail: Lithic.tr("Choose Wine or Proton build for this title")
            changed: !!(tab.settings?.wine_version?.bin)
            onResetRequested: tab.patch({wine_version: null}, Lithic.tr("Reset to system Wine"))
            Flow {
                width: parent.width
                spacing: LithicTokens.space.s2
                Picker {
                    id: winePicker
                    objectName: "winePicker"
                    width: Lithic.translator ? implicitWidth * 1.4 : implicitWidth
                    options: tab.wineOptions
                    onActivated: index => {
                        if (index === 0) {
                            tab.patch({wine_version: null}, Lithic.tr("Using system Wine"))
                            return
                        }
                        const picked = tab.wineList[index - 1]
                        if (!picked) return
                        tab.patch({wine_version: {bin: picked.bin, name: picked.name, type: picked.type, source: picked.source}},
                            Lithic.tr("Runtime: %1").arg(picked.name))
                    }
                }
                Binding {
                    target: winePicker
                    property: "currentIndex"
                    value: tab.wineIndex
                }
                Plaque {
                    kind: "quiet"
                    small: true
                    glyph: "download"
                    text: Lithic.tr("Get latest Proton")
                    objectName: "getProton"
                    onClicked: tab.getLatestProton()
                }
            }
        }

        SettingRow {
            Layout.fillWidth: true
            stacked: true
            title: Lithic.tr("Custom executable")
            detail: Lithic.tr("Override when the launcher needs a pre-loader or mod loader binary")
            changed: !!tab.settings?.target_exe
            onResetRequested: {
                tab.draftEdited("exe", "")
                tab.patch({target_exe: ""}, Lithic.tr("Cleared custom executable"))
            }
            Flow {
                width: parent.width
                spacing: LithicTokens.space.s2
                TextField {
                    id: exeField
                    objectName: "exeField"
                    width: Math.min(300, parent.width)
                    mono: true
                    placeholderText: tab.game?.executable || Lithic.tr("Default game executable")
                    onTextEdited: tab.draftEdited("exe", text)
                }
                Plaque {
                    objectName: "chooseExe"
                    kind: "quiet"
                    small: true
                    glyph: "folder_open"
                    text: Lithic.tr("Choose")
                    onClicked: exePicker.open()
                }
                Plaque {
                    objectName: "applyExe"
                    visible: tab.exeDraft !== (tab.settings?.target_exe ?? "")
                    kind: "tonal"
                    small: true
                    text: Lithic.tr("Apply")
                    onClicked: tab.patch({target_exe: tab.exeDraft.trim()}, Lithic.tr("Updated executable"))
                }
            }
        }

        SettingRow {
            Layout.fillWidth: true
            stacked: true
            title: Lithic.tr("Wine prefix")
            detail: Lithic.tr("Directory holding registry and Windows runtime files")
            changed: !!tab.settings?.wine_prefix
            onResetRequested: {
                tab.draftEdited("prefix", "")
                tab.patch({wine_prefix: ""}, Lithic.tr("Reset Wine prefix"))
            }
            Flow {
                width: parent.width
                spacing: LithicTokens.space.s2
                TextField {
                    id: prefixField
                    objectName: "prefixField"
                    width: Math.min(300, parent.width)
                    mono: true
                    placeholderText: Lithic.tr("One prefix per game")
                    onTextEdited: tab.draftEdited("prefix", text)
                }
                Plaque {
                    objectName: "choosePrefix"
                    kind: "quiet"
                    small: true
                    glyph: "folder_open"
                    text: Lithic.tr("Choose")
                    onClicked: prefixPicker.open()
                }
                Plaque {
                    objectName: "applyPrefix"
                    visible: tab.prefixDraft !== (tab.settings?.wine_prefix ?? "")
                    kind: "tonal"
                    small: true
                    text: Lithic.tr("Apply")
                    onClicked: tab.patch({wine_prefix: tab.prefixDraft.trim()}, Lithic.tr("Updated Wine prefix"))
                }
            }
        }

        SettingRow {
            Layout.fillWidth: true
            stacked: true
            title: Lithic.tr("Launcher arguments")
            detail: Lithic.tr("Additional command-line flags passed to the game process")
            changed: !!tab.settings?.launcher_args
            onResetRequested: {
                tab.draftEdited("args", "")
                tab.patch({launcher_args: ""}, Lithic.tr("Cleared launcher arguments"))
            }
            Flow {
                width: parent.width
                spacing: LithicTokens.space.s2
                TextField {
                    id: argsField
                    objectName: "argsField"
                    width: Math.min(300, parent.width)
                    mono: true
                    placeholderText: "-fullscreen"
                    onTextEdited: tab.draftEdited("args", text)
                }
                Plaque {
                    objectName: "applyArgs"
                    visible: tab.argsDraft !== (tab.settings?.launcher_args ?? "")
                    kind: "tonal"
                    small: true
                    text: Lithic.tr("Apply")
                    onClicked: tab.patch({launcher_args: tab.argsDraft.trim()}, Lithic.tr("Updated arguments"))
                }
            }
        }

        SettingRow {
            Layout.fillWidth: true
            stacked: true
            title: Lithic.tr("Save path")
            detail: Lithic.tr("Folder used when syncing cloud saves")
            changed: !!tab.settings?.saves_path
            onResetRequested: {
                tab.draftEdited("saves", "")
                tab.patch({saves_path: ""}, Lithic.tr("Cleared save path"))
            }
            Flow {
                width: parent.width
                spacing: LithicTokens.space.s2
                TextField {
                    id: savesField
                    objectName: "savesField"
                    width: Math.min(300, parent.width)
                    mono: true
                    placeholderText: Lithic.tr("Save directory")
                    onTextEdited: tab.draftEdited("saves", text)
                }
                Plaque {
                    objectName: "chooseSaves"
                    kind: "quiet"
                    small: true
                    glyph: "folder_open"
                    text: Lithic.tr("Choose")
                    onClicked: savesPicker.open()
                }
                Plaque {
                    objectName: "applySaves"
                    visible: tab.savesDraft !== (tab.settings?.saves_path ?? "")
                    kind: "tonal"
                    small: true
                    text: Lithic.tr("Apply")
                    onClicked: tab.patch({saves_path: tab.savesDraft.trim()}, Lithic.tr("Updated save path"))
                }
                Plaque {
                    visible: tab.game?.store === "epic"
                    kind: "line"
                    small: true
                    text: Lithic.tr("Download saves")
                    objectName: "downloadSaves"
                    onClicked: tab.syncSaves("download")
                }
                Plaque {
                    visible: tab.game?.store === "epic"
                    kind: "line"
                    small: true
                    text: Lithic.tr("Upload saves")
                    objectName: "uploadSaves"
                    onClicked: tab.syncSaves("upload")
                }
            }
        }
    }

        SwitchPanel {
            Layout.fillWidth: true
            Layout.preferredWidth: 46
            Layout.alignment: Qt.AlignTop
            settings: tab.settings
            store: tab.game?.store || ""
            onPatch: (change, description) => tab.patch(change, description)
        }
    }

    SectionTitle { visible: !!tab.settings; text: Lithic.tr("Installed builds") }
    WinePanel {
        visible: !!tab.settings
        onEnginesChanged: tab.wineChanged()
    }

    // The fields report only typed edits; follow the drafts back into them,
    // as the arguments row does, so Apply shows while the reader is typing.
    onExeDraftChanged: exeField.text = exeDraft
    onPrefixDraftChanged: prefixField.text = prefixDraft
    onSavesDraftChanged: savesField.text = savesDraft
    onArgsDraftChanged: argsField.text = argsDraft
}