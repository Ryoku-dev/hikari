import QtQuick
import QtQuick.Layouts
import Lithic

// Floating plan review bar shown at the bottom of the main pane when an
// external Ryoni / Oni Helper job lands while the docked sidebar is closed.
Slab {
    id: root
    property var plan: null
    signal applyRequested(string id)
    signal dismissRequested(string id)

    readonly property bool engraved: hikari.tone.engraved
    readonly property bool warned: !!(plan && plan.warn)
    readonly property bool running: !!(plan && plan.state === "running")
    readonly property var rows: (plan && plan.rows) || []

    visible: !!plan
    tone: warned ? "attention" : "becoming"
    inset: LithicTokens.space.s3
    implicitHeight: layout.implicitHeight + inset * 2

    Notch {
        visible: root.engraved
        anchors.top: parent.top
        anchors.right: parent.right
        anchors.topMargin: -root.inset
        anchors.rightMargin: -root.inset
        corner: "topRight"
        fill: root.warned ? Lithic.amber : Lithic.lapis
    }

    ColumnLayout {
        id: layout
        width: parent.width
        spacing: LithicTokens.space.s2

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2

            Claim {
                tone: root.warned ? "attention" : "becoming"
                text: root.running ? Lithic.tr("Applying")
                    : root.warned ? Lithic.tr("Warning")
                    : Lithic.tr("Plan")
            }

            Label {
                Layout.fillWidth: true
                text: root.plan ? (root.plan.title || "") : ""
                typeRole: "row"
                inkRole: "fg"
                wrapMode: Text.Wrap
                maximumLineCount: 2
            }

            Working {
                visible: root.running
                active: root.running
                size: 14
                ink: Lithic.fg
            }
        }

        ColumnLayout {
            Layout.fillWidth: true
            visible: root.rows.length > 0
            spacing: LithicTokens.space.s1

            Repeater {
                model: root.rows.slice(0, 6)
                delegate: RowLayout {
                    required property var modelData
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2

                    Label {
                        Layout.fillWidth: true
                        text: modelData.label || ""
                        typeRole: "detail"
                        inkRole: "fg"
                        elide: Text.ElideRight
                    }

                    Label {
                        visible: (modelData.from || "") !== "" || (modelData.to || "") !== ""
                        text: modelData.from && modelData.to
                            ? modelData.from + "  →  " + modelData.to
                            : (modelData.to || modelData.from || "")
                        typeRole: "monoSm"
                        inkRole: "fg2"
                        elide: Text.ElideRight
                        Layout.maximumWidth: 240
                    }
                }
            }

            Label {
                visible: root.rows.length > 6
                text: Lithic.tr("and %1 more").arg(root.rows.length - 6)
                typeRole: "monoSm"
                inkRole: "fg3"
            }
        }

        Label {
            Layout.fillWidth: true
            visible: !!(root.plan && root.plan.note)
            text: root.plan ? (root.plan.note || "") : ""
            typeRole: "detail"
            inkRole: "fg2"
            wrapMode: Text.Wrap
            maximumLineCount: 3
        }

        RowLayout {
            Layout.fillWidth: true
            spacing: LithicTokens.space.s2

            Item { Layout.fillWidth: true }

            Plaque {
                objectName: "askPlanDismiss"
                small: true
                kind: "quiet"
                text: Lithic.tr("Dismiss")
                enabled: !root.running
                onClicked: if (root.plan) root.dismissRequested(root.plan.id)
            }

            Plaque {
                objectName: "askPlanApply"
                small: true
                kind: root.warned ? "danger" : "gold"
                text: root.plan ? (root.plan.yes || Lithic.tr("Apply")) : Lithic.tr("Apply")
                enabled: !root.running
                onClicked: if (root.plan) root.applyRequested(root.plan.id)
            }
        }
    }
}
