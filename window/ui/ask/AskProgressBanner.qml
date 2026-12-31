import QtQuick
import QtQuick.Layouts
import Lithic

// Live animated progress strip featuring Ryoni's cute gaming mascot actively
// working, paired with Lithic's BladeProgress / Material M3 gapped sweep,
// cross-fading status headline, step trail pills, and live tabular elapsed clock.
Item {
    id: root

    property bool active: false
    property string statusText: Lithic.tr("Thinking")
    property string activeGlyph: "bolt"
    property color activeTint: hikari.tone.accent
    property int stepCount: 0
    property bool writing: false
    property var steps: [] // [{ok, running}]

    property double startedMs: 0
    property int elapsedSec: 0
    readonly property string elapsedLabel: {
        const m = Math.floor(elapsedSec / 60)
        const s = elapsedSec % 60
        return (m < 10 ? "0" : "") + m + ":" + (s < 10 ? "0" : "") + s
    }
    readonly property string counterLabel: {
        const parts = []
        if (stepCount > 0) parts.push(Lithic.tr("Step %1").arg(stepCount))
        if (elapsedSec > 0) parts.push(elapsedLabel)
        return parts.join(" · ")
    }

    function syncElapsed() {
        if (!active || startedMs <= 0) {
            elapsedSec = 0
            return
        }
        elapsedSec = Math.max(0, Math.floor((Date.now() - startedMs) / 1000))
    }

    onActiveChanged: {
        if (active) {
            startedMs = Date.now()
            elapsedSec = 0
        } else {
            startedMs = 0
            elapsedSec = 0
        }
    }

    Connections {
        target: hikari
        function onActiveChanged() {
            if (hikari.active && root.active) root.syncElapsed()
        }
    }

    Timer {
        interval: 1000
        repeat: true
        running: root.active && hikari.active && !Lithic.reduceMotion
        onTriggered: root.syncElapsed()
    }

    readonly property real targetHeight: active ? card.implicitHeight + LithicTokens.space.s2 : 0
    property real revealHeight: targetHeight
    Behavior on revealHeight {
        NumberAnimation {
            duration: Lithic.duration(Lithic.style.motion.spatialFast)
            easing.type: Easing.BezierSpline
            easing.bezierCurve: Lithic.curveMove
        }
    }
    implicitHeight: revealHeight
    Layout.preferredHeight: revealHeight
    visible: revealHeight > 1
    clip: true
    layer.enabled: revealHeight > 1 && revealHeight < card.implicitHeight + LithicTokens.space.s2

    CutRect {
        id: card
        anchors.left: parent.left
        anchors.right: parent.right
        anchors.top: parent.top
        anchors.topMargin: LithicTokens.space.s1
        implicitHeight: bodyRow.implicitHeight + LithicTokens.space.s2 * 2 + 5
        part: "card"
        fill: Lithic.paint("card")
        strokeWidth: 1
        strokeColor: Lithic.alpha(hikari.tone.accent, Lithic.dark ? 0.32 : 0.28)
        opacity: root.active ? 1 : 0
        Behavior on opacity {
            NumberAnimation {
                duration: Lithic.duration(Lithic.style.motion.effectsFast)
                easing.type: Easing.OutCubic
            }
        }

        // Real Lithic BladeProgress / Material M3 gapped sweep pinned to the top edge
        BladeProgress {
            id: sweep
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: parent.top
            anchors.leftMargin: 6
            anchors.rightMargin: 6
            anchors.topMargin: 2
            height: 3
            active: root.active && hikari.active
            indeterminate: true
        }

        RowLayout {
            id: bodyRow
            anchors.left: parent.left
            anchors.right: parent.right
            anchors.top: sweep.bottom
            anchors.leftMargin: LithicTokens.space.s3
            anchors.rightMargin: LithicTokens.space.s3
            anchors.topMargin: LithicTokens.space.s2
            spacing: LithicTokens.space.s2 + 2

            AskMascot {
                size: 30
                working: root.active
                badgeGlyph: root.writing ? "edit" : root.activeGlyph
                badgeTint: root.writing ? Lithic.jade : root.activeTint
                Layout.alignment: Qt.AlignVCenter
            }

            ColumnLayout {
                Layout.fillWidth: true
                spacing: LithicTokens.space.s1 + 1

                RowLayout {
                    Layout.fillWidth: true
                    spacing: LithicTokens.space.s2

                    Label {
                        id: statusLbl
                        Layout.fillWidth: true
                        text: root.statusText
                        typeRole: "detail"
                        font.weight: Font.Medium
                        inkRole: "fg"
                        elide: Text.ElideRight
                        maximumLineCount: 1
                        onTextChanged: {
                            if (Lithic.reduceMotion || !root.active) return
                            statusFade.restart()
                        }
                        SequentialAnimation {
                            id: statusFade
                            NumberAnimation { target: statusLbl; property: "opacity"; from: 0.45; to: 1; duration: Lithic.duration(180); easing.type: Easing.OutCubic }
                        }
                    }

                    Label {
                        visible: root.counterLabel !== ""
                        text: root.counterLabel
                        typeRole: "monoSm"
                        inkRole: "fg3"
                    }
                }

                // Animated step trail pills when tools run
                Row {
                    visible: root.steps.length > 0
                    spacing: 4
                    Repeater {
                        model: root.steps.slice(-14)
                        delegate: CutRect {
                            id: dot
                            required property var modelData
                            width: modelData.running ? 18 : 7
                            height: 4
                            part: "badge"
                            fill: modelData.running ? hikari.tone.accent
                                : modelData.ok ? Lithic.jade : Lithic.jasper
                            strokeWidth: 0
                            ChiselNumberBehavior on width { mark: true }
                            ChiselColorBehavior on fill { duration: Lithic.style.motion.hoverIn }
                        }
                    }
                }
            }
        }
    }
}
