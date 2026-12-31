import QtQuick
import QtQuick.Layouts
import Lithic

// Ryoni's gaming companion mascot (from Oni Helper's controller face).
// Gently bobs & tilts when `working` is true so it feels like the mascot itself
// is tinkering on your game, with an optional live tool badge at bottom-right.
// Requests zero animation frames when idle or when Lithic.reduceMotion is on.
Item {
    id: root

    property real size: 28
    property bool working: false
    property bool breathe: false
    property string badgeGlyph: ""
    property color badgeTint: hikari.tone.accent

    implicitWidth: size
    implicitHeight: size
    width: size
    height: size
    Layout.preferredWidth: size
    Layout.preferredHeight: size
    Layout.minimumWidth: size
    Layout.minimumHeight: size
    Layout.maximumWidth: size
    Layout.maximumHeight: size

    readonly property bool animateWork: root.working && !Lithic.reduceMotion && visible && hikari.active
    readonly property bool animateIdle: !root.working && root.breathe && !Lithic.reduceMotion && visible && hikari.active

    Item {
        id: sprite
        anchors.centerIn: parent
        width: root.size
        height: root.size
        transformOrigin: Item.Center
        transform: Translate { id: bob; y: 0 }

        Image {
            anchors.fill: parent
            source: Qt.resolvedUrl("ryoni-mascot.png")
            fillMode: Image.PreserveAspectFit
            mipmap: true
            smooth: true
            asynchronous: false
        }

        // Playful working bob + tinker tilt while the agent runs tools / thinks
        SequentialAnimation {
            running: root.animateWork
            loops: Animation.Infinite
            alwaysRunToEnd: false
            ParallelAnimation {
                NumberAnimation { target: bob; property: "y"; from: 0; to: -3; duration: Lithic.duration(360); easing.type: Easing.OutQuad }
                NumberAnimation { target: sprite; property: "rotation"; from: 0; to: -7; duration: Lithic.duration(360); easing.type: Easing.InOutSine }
            }
            ParallelAnimation {
                NumberAnimation { target: bob; property: "y"; from: -3; to: 1; duration: Lithic.duration(320); easing.type: Easing.InOutQuad }
                NumberAnimation { target: sprite; property: "rotation"; from: -7; to: 7; duration: Lithic.duration(320); easing.type: Easing.InOutSine }
            }
            ParallelAnimation {
                NumberAnimation { target: bob; property: "y"; from: 1; to: -2; duration: Lithic.duration(300); easing.type: Easing.OutQuad }
                NumberAnimation { target: sprite; property: "rotation"; from: 7; to: -4; duration: Lithic.duration(300); easing.type: Easing.InOutSine }
            }
            ParallelAnimation {
                NumberAnimation { target: bob; property: "y"; from: -2; to: 0; duration: Lithic.duration(340); easing.type: Easing.InOutQuad }
                NumberAnimation { target: sprite; property: "rotation"; from: -4; to: 0; duration: Lithic.duration(340); easing.type: Easing.InOutSine }
            }
            onRunningChanged: {
                if (!running) {
                    bob.y = 0
                    sprite.rotation = 0
                }
            }
        }

        // Subtle calm idle breathe (welcome hero only)
        SequentialAnimation {
            running: root.animateIdle
            loops: Animation.Infinite
            NumberAnimation { target: bob; property: "y"; from: 0; to: -2; duration: Lithic.duration(1400); easing.type: Easing.InOutSine }
            NumberAnimation { target: bob; property: "y"; from: -2; to: 0; duration: Lithic.duration(1400); easing.type: Easing.InOutSine }
            onRunningChanged: {
                if (!running && !root.animateWork) bob.y = 0
            }
        }
    }

    // Tiny live tool badge tucked at bottom-right while working
    CutRect {
        visible: root.working && root.badgeGlyph !== "" && root.size >= 24
        anchors.right: parent.right
        anchors.bottom: parent.bottom
        anchors.rightMargin: -2
        anchors.bottomMargin: -2
        width: Math.max(14, Math.round(root.size * 0.48))
        height: width
        part: "badge"
        fill: Lithic.paint("card")
        strokeWidth: 1
        strokeColor: Lithic.alpha(root.badgeTint, 0.7)

        Glyph {
            anchors.centerIn: parent
            name: root.badgeGlyph
            size: Math.max(9, Math.round(parent.width * 0.65))
            ink: root.badgeTint
        }
    }
}
