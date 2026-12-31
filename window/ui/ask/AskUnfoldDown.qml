import QtQuick
import QtQuick.Shapes
import QtQuick.Effects
import Lithic
import "../vendor/qml/Lithic/spatial.js" as Spatial

// Exact Oni Helper / Ryofiles spatial-morph dropdown animation:
// the connecting edge stays anchored to the model chip while the free edge
// swells outward on open (bend +1) and curls back in on close (bend -1).
// Uses a single QtQuick Shape with stroke + fill while morphing so the border
// follows the bowing crest pixel-for-pixel in all 4 styles (chamfered in Lithic,
// rounded in Material/Adwaita/Fluent), and switches to a zero-frame native
// CutRect at rest.
Item {
    id: root

    property bool open: false
    property string edge: "top"
    property string part: "menu"
    default property alias content: holder.data

    property real r: 0
    property real bend: 1

    readonly property bool rounded: Lithic.style.shape === "round"
    readonly property bool fluent: Lithic.style.id === "fluent"
    readonly property bool adwaita: Lithic.style.id === "adwaita"
    readonly property bool bends: !fluent
    readonly property bool vertical: edge === "bottom" || edge === "top"
    readonly property real crest: LithicTokens.size.dropdownCrest
    readonly property real length: vertical ? height : width
    readonly property real span: vertical ? width : height
    readonly property real shownLength: Spatial.dropdownShown(length, r, bend, crest)
    readonly property real side: (rounded ? 0.14 : 0.19) * span * (1 - r) * (1 - r)
    readonly property bool moving: r > 0 && r < 1
    readonly property real corner: Lithic.partCorner(part, Math.max(1, width), Math.max(1, height))
    readonly property color fillColor: Lithic.paint("menu")
    readonly property color strokeColor: {
        const s = Lithic.paint("menuStroke")
        return s.a > 0 ? s : Lithic.vein
    }
    readonly property real strokeW: strokeColor.a > 0 ? 1 : 0

    // Smooth rounded bowing silhouette for Material / Adwaita / Fluent so
    // non-Lithic styles keep true circular corners even mid-morph.
    function roundedDropdown(w, h, rev, b, rad, cr, ed) {
        if (w <= 2 || h <= 2 || rev <= 0.001) return ""
        const vert = ed === "bottom" || ed === "top"
        const sp = vert ? w : h
        const len = vert ? h : w
        const bow = b === 0 ? 0 : Math.sin(Math.PI * Math.max(0, Math.min(1, rev))) * b
        const sd = 0.14 * sp * (1 - rev) * (1 - rev)
        const reach = Math.max(4, len * rev)
        const c = Math.max(0, Math.min(rad * rev, (sp - 2 * sd) / 2 - 1, reach / 2 - 1))
        const crestAt = Math.max(reach * 0.24, Math.min(len, reach + cr * bow))
        const k = 0.5523
        const xL = sd
        const xR = sp - sd
        const mx = sp / 2
        const farL = xL + c
        const farR = xR - c
        const tSpan = (mx - farL) * 0.48
        const map = ed === "top" ? (x, y) => [x, h - y]
                  : ed === "right" ? (x, y) => [y, x]
                  : ed === "left" ? (x, y) => [w - y, x]
                  : (x, y) => [x, y]
        const pt = (x, y) => {
            const p = map(x, y)
            return (Math.round(p[0] * 100) / 100) + " " + (Math.round(p[1] * 100) / 100)
        }
        return [
            "M" + pt(farL, 0),
            "L" + pt(farR, 0),
            "C" + pt(farR + c * k, 0) + " " + pt(xR, c - c * k) + " " + pt(xR, c),
            "L" + pt(xR, reach - c),
            "C" + pt(xR, reach - c + c * k) + " " + pt(farR + c * k, reach) + " " + pt(farR, reach),
            "C" + pt(mx + tSpan, reach) + " " + pt(mx + tSpan, crestAt) + " " + pt(mx, crestAt),
            "C" + pt(mx - tSpan, crestAt) + " " + pt(mx - tSpan, reach) + " " + pt(farL, reach),
            "C" + pt(farL - c * k, reach) + " " + pt(xL, reach - c + c * k) + " " + pt(xL, reach - c),
            "L" + pt(xL, c),
            "C" + pt(xL, c - c * k) + " " + pt(farL - c * k, 0) + " " + pt(farL, 0),
            "Z"
        ].join(" ")
    }

    function shapePath(w, h, rad) {
        if (w <= 2 || h <= 2) return ""
        return root.rounded
            ? roundedDropdown(w, h, root.r, root.bend, rad, root.crest, root.edge)
            : Spatial.dropdown(w, h, root.r, root.bend, rad, root.crest, root.edge)
    }

    readonly property rect faceRect: {
        const n = Math.max(1, Math.min(shownLength, length * Math.max(r, 0.001)))
        if (edge === "bottom") return Qt.rect(side, 0, Math.max(1, width - 2 * side), n)
        if (edge === "top") return Qt.rect(side, height - n, Math.max(1, width - 2 * side), n)
        if (edge === "right") return Qt.rect(0, side, n, Math.max(1, height - 2 * side))
        return Qt.rect(width - n, side, n, Math.max(1, height - 2 * side))
    }

    visible: r > 0.002

    onOpenChanged: {
        anim.stop()
        if (open) {
            bend = bends ? 1 : 0
            if (Lithic.reduceMotion) {
                r = 1
                return
            }
            anim.to = 1
            anim.duration = Lithic.duration(adwaita ? 380 : fluent ? 250 : 440)
            anim.easing.bezierCurve = fluent ? [0, 0, 0, 1, 1, 1] : LithicTokens.motion.curveOpen.concat([1, 1])
            anim.start()
        } else {
            bend = bends ? -1 : 0
            if (Lithic.reduceMotion || r <= 0) {
                r = 0
                return
            }
            anim.to = 0
            anim.duration = Lithic.duration((adwaita ? 300 : fluent ? 200 : 380) * Math.max(0.3, r))
            anim.easing.bezierCurve = fluent ? [0.7, 0, 1, 0.5, 1, 1] : LithicTokens.motion.curveClose.concat([1, 1])
            anim.start()
        }
    }

    Connections {
        target: Lithic
        function onReduceMotionChanged() {
            if (Lithic.reduceMotion && anim.running) {
                anim.stop()
                root.r = root.open ? 1 : 0
            }
        }
    }

    NumberAnimation {
        id: anim
        target: root
        property: "r"
        easing.type: Easing.BezierSpline
    }

    // At rest: render the exact native CutRect plane with style-aware corners
    // (chamfered in Lithic, rounded in Material/Adwaita/Fluent) and menu shadow.
    CutRect {
        anchors.fill: parent
        visible: root.visible && !root.moving && root.r >= 0.999
        part: root.part
        fill: root.fillColor
        strokeColor: root.strokeColor
        strokeWidth: root.strokeW
        shadow: "menu"
    }

    // While unfolding/folding: soft elevation shadow centered cleanly behind the morphing face
    RectangularShadow {
        visible: root.visible && root.moving
        x: root.faceRect.x + 2
        y: root.faceRect.y + 4
        width: Math.max(0, root.faceRect.width - 4)
        height: Math.max(0, root.faceRect.height - 4)
        offset: Qt.vector2d(0, 6 * root.r)
        blur: 20
        spread: 0
        radius: root.rounded ? root.corner : root.corner * 0.6
        color: Qt.rgba(Lithic.scrim.r, Lithic.scrim.g, Lithic.scrim.b, 0.24 * root.r * root.r)
    }

    // Single unified morphing Shape: fill + exact 1px border follow the entire
    // bowing crest and corners pixel-for-pixel with zero offset drift.
    Shape {
        x: 0.5
        y: 0.5
        width: Math.max(0, root.width - 1)
        height: Math.max(0, root.height - 1)
        visible: root.visible && root.moving
        antialiasing: true
        preferredRendererType: Shape.CurveRenderer

        ShapePath {
            fillColor: root.fillColor
            strokeColor: root.strokeW > 0 ? root.strokeColor : "transparent"
            strokeWidth: root.strokeW
            joinStyle: ShapePath.RoundJoin
            PathSvg {
                path: root.visible && root.moving
                    ? root.shapePath(root.width - 1, root.height - 1, root.corner)
                    : ""
            }
        }
    }

    // Content clipped strictly inside the unfolding face. layer.enabled during
    // motion ensures Lithic CutRect/Shape children never paint outside the clip;
    // the matching fillColor backing avoids Qt software-backend black FBO seams.
    Item {
        x: root.moving ? root.faceRect.x + root.strokeW + 2 : 0
        y: root.moving ? root.faceRect.y + root.strokeW + 2 : 0
        width: root.moving ? Math.max(0, root.faceRect.width - (root.strokeW + 2) * 2) : root.width
        height: root.moving ? Math.max(0, root.faceRect.height - (root.strokeW + 2) * 2) : root.height
        clip: root.moving
        layer.enabled: root.moving && width > 0 && height > 0
        opacity: root.moving ? Math.min(1, root.r * 1.45) : 1

        Rectangle {
            anchors.fill: parent
            visible: root.moving
            radius: Math.max(0, root.corner * root.r - 2)
            color: root.fillColor
            z: -1
        }

        Item {
            id: holder
            x: root.moving ? -(root.width - parent.width) / 2 : 0
            y: 0
            width: root.width
            height: root.height
        }
    }
}
