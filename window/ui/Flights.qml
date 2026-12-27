import QtQuick
import Lithic

// Shared-element cover flights modeled on ryofiles/Flights.qml: when a reader
// opens a game from a tile, shelf row, gallery print or inspector, its cover
// arcs across the window on the active style's spring and lands directly in the
// GamePage hero. Uses an analytic damped spring solved inside a FrameAnimation
// that stops the instant the last flight lands (zero frames at rest).
Item {
    id: layer
    enabled: false

    property var _pending: null
    property var _activeFlights: []
    readonly property bool hasPending: _pending !== null && !Lithic.reduceMotion && !hikari.capturing && Date.now() - _pending.at <= 900

    readonly property var _moveSpring: {
        const s = Lithic.style.spring.move
        return s && s[1] > 0 ? [Math.max(0.55, s[0]), Math.sqrt(s[1])] : [0.9, 18]
    }

    function _springPos(z, w, t) {
        if (z >= 1) return 1 - Math.exp(-w * t) * (1 + w * t)
        const d = w * Math.sqrt(1 - z * z)
        return 1 - Math.exp(-z * w * t) * (Math.cos(d * t) + z * w / d * Math.sin(d * t))
    }

    function _springDuration(z, w) {
        return (z >= 1 ? 9.2 : 6.9 / z) / w
    }

    function rectOf(item) {
        if (!item || !item.visible || item.width <= 0 || item.height <= 0) return null
        const p = item.mapToItem(layer, 0, 0)
        return {x: p.x, y: p.y, w: item.width, h: item.height}
    }

    function queue(item, source, key) {
        if (Lithic.reduceMotion || hikari.capturing || !source || String(source) === "") {
            _pending = null
            return
        }
        const from = rectOf(item)
        if (!from) { _pending = null; return }
        _pending = {source: source, from: from, key: key || "", at: Date.now()}
    }

    // Returns true if a flight was started (caller should keep destination hidden
    // until onLanded runs). Returns false when it landed immediately.
    function land(targetItem, key, onLanded) {
        const p = _pending
        _pending = null
        if (!p || Lithic.reduceMotion || hikari.capturing || Date.now() - p.at > 900) {
            if (onLanded) onLanded()
            return false
        }
        if (p.key && key && p.key !== key) {
            if (onLanded) onLanded()
            return false
        }
        const to = rectOf(targetItem)
        if (!to) {
            if (onLanded) onLanded()
            return false
        }
        const dist = Math.hypot(to.x - p.from.x, to.y - p.from.y) + Math.abs(to.w - p.from.w)
        if (dist < 12) {
            if (onLanded) onLanded()
            return false
        }
        const flyer = flyerComponent.createObject(layer, {
            source: p.source,
            x: p.from.x,
            y: p.from.y,
            width: p.from.w,
            height: p.from.h
        })
        if (!flyer) {
            if (onLanded) onLanded()
            return false
        }
        const z = _moveSpring[0]
        const w = _moveSpring[1]
        const arc = Math.min(28, Math.max(8, Math.hypot(to.x - p.from.x, to.y - p.from.y) * 0.06))
        _activeFlights.push({
            item: flyer,
            targetItem: targetItem,
            from: p.from,
            to: to,
            z: z,
            w: w,
            arc: arc,
            t: 0,
            lasts: _springDuration(z, w),
            done: onLanded || null
        })
        ticker.start()
        return true
    }

    function cancelAll() {
        _pending = null
        for (const f of _activeFlights) {
            if (f.done) f.done()
            if (f.item) f.item.destroy()
        }
        _activeFlights = []
        ticker.stop()
    }

    Component {
        id: flyerComponent
        Item {
            property url source: ""
            CutRect {
                anchors.fill: parent
                part: "tile"
                fill: Lithic.stone3
                strokeColor: Lithic.style.look.engraved ? hikari.tone.guideLit : "transparent"
                strokeWidth: Lithic.style.size.hairline
                shadow: "card"
            }
            Item {
                anchors.fill: parent
                anchors.margins: LithicTokens.space.s1
                clip: true
                Image {
                    anchors.fill: parent
                    source: parent.parent.source
                    fillMode: Image.PreserveAspectCrop
                    asynchronous: false
                    cache: true
                    smooth: true
                }
            }
        }
    }

    FrameAnimation {
        id: ticker
        onTriggered: {
            const dt = Math.min(0.05, frameTime) / Math.max(0.01, Lithic.motionScale)
            const keep = []
            for (const f of layer._activeFlights) {
                f.t += dt
                if (f.t >= f.lasts) {
                    if (f.done) f.done()
                    if (f.item) f.item.destroy()
                    continue
                }
                const liveTo = layer.rectOf(f.targetItem)
                if (liveTo) f.to = liveTo
                const v = Math.max(0, Math.min(1, layer._springPos(f.z, f.w, f.t)))
                f.item.x = f.from.x + (f.to.x - f.from.x) * v
                f.item.y = f.from.y + (f.to.y - f.from.y) * v - Math.sin(Math.PI * v) * f.arc
                f.item.width = Math.max(4, f.from.w + (f.to.w - f.from.w) * v)
                f.item.height = Math.max(4, f.from.h + (f.to.h - f.from.h) * v)
                keep.push(f)
            }
            layer._activeFlights = keep
            if (keep.length === 0) ticker.stop()
        }
    }

    Connections {
        target: Lithic
        function onReduceMotionChanged() {
            if (Lithic.reduceMotion) layer.cancelAll()
        }
    }
}
