import QtQuick
import Lithic

// Oni Helper's ModelChip adapted to Hikari's Lithic library:
// shows the model's mark (bolt for Ryoni tiers, initial badge otherwise),
// smart word-trimmed name, and a smoothly rotating chevron that opens the
// grouped searchable model list.
CutRect {
    id: root

    property string name: ""
    property string letter: ""
    property bool oni: true
    property bool compact: false
    property bool open: false
    property bool focusShown: false
    property real room: 190
    readonly property bool hovered: area.containsMouse

    signal clicked()

    FontMetrics {
        id: metrics
        font.family: Lithic.typeStyle("detail").family
        font.pixelSize: Lithic.typeStyle("detail").pixelSize
        font.weight: Font.Medium
    }

    readonly property string shortName: {
        if (!root.name) return Lithic.tr("Default model")
        if (metrics.advanceWidth(root.name) <= root.room) return root.name
        const words = root.name.split(/\s+/)
        for (let n = words.length - 1; n > 0; n--) {
            const candidate = words.slice(0, n).join(" ") + "…"
            if (metrics.advanceWidth(candidate) <= root.room) return candidate
        }
        return metrics.elidedText(root.name, Qt.ElideRight, root.room)
    }

    readonly property color ink: Lithic.paint("chipInk")

    part: "chip"
    height: 30
    implicitWidth: row.implicitWidth + (root.compact ? 12 : 18)
    width: implicitWidth
    fill: Lithic.stateFill(Lithic.paint("chip"), root.ink, root.hovered || root.open, area.pressed)
    strokeColor: {
        if (root.open) return hikari.tone.accent
        const s = Lithic.paint("chipStroke")
        return s.a > 0 ? s : Lithic.vein
    }
    strokeWidth: 1
    activeFocusOnTab: true

    ChiselColorBehavior on fill { duration: Lithic.style.motion.hoverIn }
    ChiselColorBehavior on strokeColor { duration: Lithic.style.motion.hoverIn }

    Keys.onSpacePressed: root.clicked()
    Keys.onReturnPressed: root.clicked()
    Keys.onEnterPressed: root.clicked()

    Accessible.role: Accessible.Button
    Accessible.name: Lithic.tr("Model · %1").arg(root.name)
    Accessible.onPressAction: root.clicked()

    Row {
        id: row
        anchors.centerIn: parent
        spacing: 6

        // Avatar mark (Ryoni bolt or tinted initial badge)
        CutRect {
            anchors.verticalCenter: parent.verticalCenter
            width: 20
            height: 20
            part: "key"
            fill: root.oni ? Lithic.alpha(hikari.tone.accent, Lithic.dark ? 0.22 : 0.16)
                : Lithic.alpha(Lithic.lapis, Lithic.dark ? 0.22 : 0.16)
            strokeWidth: 0
            Glyph {
                anchors.centerIn: parent
                visible: root.oni
                name: "bolt"
                size: 13
                ink: hikari.tone.accent
                filled: true
            }
            Label {
                anchors.centerIn: parent
                visible: !root.oni
                text: (root.letter || root.name.charAt(0) || "?").toUpperCase()
                typeRole: "monoSm"
                font.weight: Font.DemiBold
                ink: Lithic.lapis
            }
        }

        Label {
            anchors.verticalCenter: parent.verticalCenter
            visible: !root.compact
            text: root.shortName
            typeRole: "detail"
            font.weight: Font.Medium
            ink: root.hovered || root.open ? Lithic.fg : root.ink
            elide: Text.ElideNone
        }

        Glyph {
            anchors.verticalCenter: parent.verticalCenter
            name: "expand_more"
            size: 16
            ink: root.open ? hikari.tone.accent : Lithic.fg3
            rotation: root.open ? 180 : 0
            Behavior on rotation {
                NumberAnimation {
                    duration: Lithic.duration(Lithic.style.motion.spatialFast)
                    easing.type: Easing.BezierSpline
                    easing.bezierCurve: Lithic.curveMark
                }
            }
        }
    }

    MouseArea {
        id: area
        anchors.fill: parent
        hoverEnabled: true
        cursorShape: Qt.PointingHandCursor
        onClicked: root.clicked()
    }

    FocusRing {
        anchors.fill: parent
        anchors.margins: -outset
        keyboardFocusVisible: root.focusShown || root.activeFocus
        part: root.part
    }
}
