import QtQuick
import QtQuick.Layouts
import Lithic

// A compact mono key-value specimen cell used in telemetry ribbons, hero spec
// strips, and 2-column datasheet matrices.
ColumnLayout {
    id: cell

    property string label: ""
    property string value: ""
    property string tone: ""
    property bool mono: false
    property bool large: false
    property bool lit: false

    readonly property color valueInk: tone === "gold" ? Lithic.goldInk
        : (tone !== "" && tone !== "idle") ? Lithic.stone(tone)
        : lit ? hikari.tone.accent : Lithic.fg

    spacing: 2
    Layout.minimumWidth: 0

    Label {
        Layout.fillWidth: true
        text: cell.label
        typeRole: "monoSm"
        inkRole: "fg3"
        stamp: true
        maximumLineCount: 1
        elide: Text.ElideRight
    }
    Label {
        Layout.fillWidth: true
        text: cell.value || "-"
        typeRole: cell.large ? "section" : cell.mono ? "mono" : "title"
        ink: cell.valueInk
        numeric: true
        maximumLineCount: 1
        elide: Text.ElideRight
    }
}
