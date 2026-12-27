import QtQuick
import QtQuick.Layouts
import Lithic
import "../.."

// The web OptiPanel: clean-room upscaling beside the game executable. The
// install RPC returns before the job finishes, so the outcome arrives on
// opti.progress (done) and the badge refresh on opti.changed, for this game
// only.
Panel {
    id: opti

    property string store: ""
    property string gameId: ""
    property bool installed: false
    property var status: null
    property bool hasPrimaryGold: true

    property string gpu: ""
    property string latest: ""
    property string phase: ""
    property var percent: null
    property bool busy: false
    property string tag: ""
    property string hook: hooks[0]
    property string upscaler: "auto"
    property bool framegen: false

    readonly property var hooks: ["dxgi.dll", "winmm.dll", "version.dll", "d3d12.dll"]
    readonly property bool on: status?.installed ?? false

    signal changed()
    signal failed(string message)

    title: "OptiScaler"

    Component.onCompleted: {
        Hikari.call("opti.detect", {}, result => { gpu = result.gpus?.[0]?.name ?? "" }, () => {})
    }

    Connections {
        target: Hikari
        function onEvent(name, data) {
            if (data?.store !== opti.store || data?.id !== opti.gameId) return
            if (name === "opti.progress") {
                if (data.done) {
                    opti.phase = ""
                    opti.percent = null
                    if (data.phase === "error") {
                        opti.failed(data.error || Lithic.tr("OptiScaler install failed"))
                    } else {
                        hikari.notify(Lithic.tr("OptiScaler installed"))
                        opti.changed()
                    }
                    return
                }
                opti.phase = data.phase
                opti.percent = typeof data.percent === "number" ? Math.round(data.percent) : null
            }
            if (name === "opti.changed") opti.changed()
        }
    }

    function install(advanced) {
        if (busy) return
        busy = true
        const options = advanced ? {
            tag: tag.trim() || latest,
            injection: hook,
            upscaler: upscaler === "auto" ? "" : upscaler,
            framegen: framegen,
            fg_input: framegen ? "fsrfg" : ""
        } : {}
        Hikari.call("opti.install", Object.assign({store: store, id: gameId}, options), () => {
            busy = false
            phase = "starting"
            percent = null
            hikari.notify(Lithic.tr("OptiScaler installing"))
        }, error => {
            busy = false
            opti.failed(error)
        })
    }

    function remove() {
        if (busy) return
        hikari.confirm(Lithic.tr("Remove OptiScaler?"), Lithic.tr("OptiScaler files in the game directory will be removed."), () => {
            busy = true
            Hikari.call("opti.uninstall", {store: store, id: gameId}, () => {
                busy = false
                hikari.notify(Lithic.tr("OptiScaler removed"))
                opti.changed()
            }, error => {
                busy = false
                opti.failed(error)
            })
        })
    }

    BodyText {
        text: Lithic.tr("Clean-room upscaling and frame generation, placed beside the game executable.")
        muted: true
    }

    Flow {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s3
        Claim { tone: opti.on ? "alive" : "idle"; text: opti.on ? Lithic.tr("Installed") : Lithic.tr("Not installed") }
        Claim { visible: !!opti.status?.version; text: opti.status?.version || "" }
        Claim { visible: !!opti.status?.injection_dll; text: opti.status?.injection_dll || "" }
    }
    Label {
        Layout.fillWidth: true
        visible: opti.gpu !== ""
        text: Lithic.tr("Detected GPU: %1").arg(opti.gpu)
        typeRole: "monoSm"
        inkRole: "fg3"
        wrapMode: Text.Wrap
    }

    CutRect {
        Layout.fillWidth: true
        visible: !!opti.status?.launch_options
        part: "card"
        fill: Lithic.stone1
        strokeColor: Lithic.vein
        strokeWidth: 1
        implicitHeight: steamColumn.implicitHeight + LithicTokens.space.s3 * 2
        ColumnLayout {
            id: steamColumn
            anchors.fill: parent
            anchors.margins: LithicTokens.space.s3
            spacing: LithicTokens.space.s1
            Label {
                Layout.fillWidth: true
                text: Lithic.tr("Set this in Steam's launch options for this game:")
                typeRole: "caption"
                inkRole: "fg2"
                wrapMode: Text.Wrap
            }
            Label {
                Layout.fillWidth: true
                text: opti.status?.launch_options || ""
                typeRole: "mono"
                wrapMode: Text.WrapAnywhere
            }
        }
    }

    Flow {
        Layout.fillWidth: true
        spacing: LithicTokens.space.s2
        Plaque {
            visible: opti.on
            kind: "dangerLine"
            small: true
            glyph: "delete"
            text: Lithic.tr("Remove OptiScaler")
            busy: opti.busy
            objectName: "optiRemove"
            onClicked: opti.remove()
        }
        Plaque {
            visible: !opti.on
            kind: opti.hasPrimaryGold ? "tonal" : "gold"
            small: true
            glyph: "auto_fix_high"
            text: Lithic.tr("Enable OptiScaler")
            enabled: opti.installed
            busy: opti.busy
            objectName: "optiEnable"
            onClicked: opti.install(false)
        }
        Label {
            visible: opti.phase !== ""
            text: opti.percent !== null ? Hikari.say(opti.phase) + " " + opti.percent + "%" : Hikari.say(opti.phase)
            typeRole: "mono"
            inkRole: "fg3"
        }
    }

    Disclosure {
        Layout.fillWidth: true
        text: Lithic.tr("Custom installation options")
        objectName: "optiDisclosure"
        onToggled: open => {
            if (!open || opti.latest !== "") return
            Hikari.call("opti.releases", {}, result => {
                opti.latest = result.releases?.[0]?.tag ?? ""
            }, () => {})
        }

        ColumnLayout {
            width: parent.width
            spacing: LithicTokens.space.s3

            TextField {
                Layout.fillWidth: true
                label: Lithic.tr("Version tag")
                mono: true
                placeholderText: opti.latest || "latest"
                onTextChanged: opti.tag = text
            }
            Label { text: Lithic.tr("Injection DLL"); typeRole: "label"; inkRole: "fg2" }
            Picker {
                id: hookPicker
                options: opti.hooks
                onActivated: index => opti.hook = opti.hooks[index]
            }
            Binding {
                target: hookPicker
                property: "currentIndex"
                value: opti.hooks.indexOf(opti.hook)
            }
            Label { text: Lithic.tr("Preferred upscaler"); typeRole: "label"; inkRole: "fg2" }
            Segmented {
                id: upscalerPick
                model: ["AUTO", "FSR", "XESS", "DLSS"]
                onActivated: index => opti.upscaler = ["auto", "fsr", "xess", "dlss"][index]
            }
            Binding {
                target: upscalerPick
                property: "currentIndex"
                value: ["auto", "fsr", "xess", "dlss"].indexOf(opti.upscaler)
            }
            RowLayout {
                spacing: LithicTokens.space.s3
                Toggle {
                    checked: opti.framegen
                    onToggled: opti.framegen = checked
                }
                Label { text: Lithic.tr("Frame generation (fsrfg)") }
            }
            Plaque {
                kind: "line"
                small: true
                text: Lithic.tr("Install with these options")
                enabled: opti.installed
                busy: opti.busy
                objectName: "optiAdvancedInstall"
                onClicked: opti.install(true)
            }
        }
    }
}