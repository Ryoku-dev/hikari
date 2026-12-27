import QtQuick
import QtQuick.Templates as T
import Lithic

// Hikari's filter chip strip: keeps Lithic's exact chip styling across all
// four styles AND brings back the smooth sliding selection pill—driven by a
// clamped-dt FrameAnimation so heavy library/store list swaps can never jump
// the pill across intermediate chips in a single frame. Stops at rest.
T.Control {
    id: root
    readonly property var _s: Lithic.styleOf(root)

    property var model: []
    property int currentIndex: 0
    property string accessibleName: Lithic.tr("Filters")

    signal activated(int index)

    readonly property Item _selectedItem: currentIndex >= 0 && currentIndex < chipRepeater.count
        ? chipRepeater.itemAt(currentIndex)
        : null

    focusPolicy: Qt.StrongFocus
    implicitWidth: chipRow.implicitWidth
    implicitHeight: root._s.size.filterHeight
    opacity: enabled ? 1 : Lithic.disabledOpacity

    Accessible.role: Accessible.List
    Accessible.name: accessibleName

    function move(delta) {
        if (!enabled || chipRepeater.count === 0) return
        const next = Math.max(0, Math.min(chipRepeater.count - 1, currentIndex + delta))
        if (next !== currentIndex) {
            currentIndex = next
            activated(next)
        }
        forceActiveFocus()
    }

    Keys.onLeftPressed: event => { move(-1); event.accepted = true }
    Keys.onRightPressed: event => { move(1); event.accepted = true }
    Keys.onPressed: event => {
        if (event.key === Qt.Key_Home && chipRepeater.count > 0) {
            currentIndex = 0
            activated(0)
            event.accepted = true
        } else if (event.key === Qt.Key_End && chipRepeater.count > 0) {
            currentIndex = chipRepeater.count - 1
            activated(currentIndex)
            event.accepted = true
        }
    }

    // Track sliding indicator geometry using a clamped-dt FrameAnimation so
    // a single slow frame during model swaps never teleports the pill across chips.
    property bool _pillPlaced: false
    property int _lastIndex: -1
    property real _pillX: 0
    property real _pillW: 0
    property real _fromX: 0
    property real _fromW: 0
    property real _toX: 0
    property real _toW: 0
    property real _elapsed: 0
    readonly property real _duration: Math.max(0.08, Lithic.duration(220) / 1000)

    function _easeOutCubic(t) {
        const u = 1 - Math.max(0, Math.min(1, t))
        return 1 - u * u * u
    }

    function _placePillNow() {
        const target = root._selectedItem
        if (!target || target.width <= 0) return
        pillTicker.stop()
        _pillX = target.x
        _pillW = target.width
        _toX = target.x
        _toW = target.width
        _lastIndex = root.currentIndex
        _pillPlaced = true
    }

    function _slideToCurrent() {
        const target = root._selectedItem
        if (!target || target.width <= 0) return
        if (!_pillPlaced || Lithic.reduceMotion || _lastIndex === root.currentIndex) {
            _placePillNow()
            return
        }
        _fromX = _pillX
        _fromW = _pillW
        _toX = target.x
        _toW = target.width
        _lastIndex = root.currentIndex
        _elapsed = 0
        pillTicker.start()
    }

    Timer { id: placeTimer; interval: 0; onTriggered: root._placePillNow() }
    Timer { id: slideTimer; interval: 0; onTriggered: root._slideToCurrent() }

    onCurrentIndexChanged: slideTimer.restart()
    onModelChanged: placeTimer.restart()
    Component.onCompleted: placeTimer.restart()

    FrameAnimation {
        id: pillTicker
        onTriggered: {
            // Live-track target width (e.g. Material checkmark expanding)
            const target = root._selectedItem
            if (target && target.width > 0) {
                root._toX = target.x
                root._toW = target.width
            }
            // Clamp dt to 32ms so a single stalled frame never jumps across chips
            const dt = Math.min(0.032, frameTime) / Math.max(0.01, Lithic.motionScale)
            root._elapsed += dt
            if (root._elapsed >= root._duration) {
                root._pillX = root._toX
                root._pillW = root._toW
                stop()
                return
            }
            const t = root._elapsed / root._duration
            const e = root._easeOutCubic(t)
            root._pillX = root._fromX + (root._toX - root._fromX) * e
            root._pillW = root._fromW + (root._toW - root._fromW) * e
        }
    }

    contentItem: Item {
        implicitWidth: chipRow.implicitWidth
        implicitHeight: root._s.size.filterHeight

        // Unselected chip outlines/hover fills sit below the sliding active pill
        Repeater {
            model: chipRepeater.count

            delegate: CutRect {
                required property int index
                readonly property Item chip: index < chipRepeater.count ? chipRepeater.itemAt(index) : null

                visible: chip !== null
                x: chip ? chip.x : 0
                width: chip ? chip.width : 0
                height: root._s.size.filterHeight
                part: "chip"
                partTo: "chipPress"
                morph: chip && chip._pressActive ? 1 : 0
                fill: {
                    if (!chip || chip.selected) return Lithic.alpha(Lithic.field, 0)
                    if (!root._s.look.layer)
                        return chip._hoverActive ? Lithic.field : Lithic.alpha(Lithic.field, 0)
                    return Lithic.stateFill(Lithic.paint("chip", root._s),
                        Lithic.paint("chipInk", root._s),
                        chip._hoverActive, chip._pressActive, chip._focusActive)
                }
                strokeColor: chip && chip.selected ? "transparent" : Lithic.paint("chipStroke", root._s)
                strokeWidth: root._s.size.filterStroke
                pressSource: chip
                pressInk: Lithic.paint(chip && chip.selected ? "chipOnInk" : "chipInk", root._s)

                ChiselColorBehavior on fill {
                    duration: Lithic.style.motion.hoverIn
                }
                ChiselNumberBehavior on morph {
                    duration: Lithic.style.motion.press
                }
            }
        }

        // Smooth non-skipping sliding selection pill
        CutRect {
            id: pill
            visible: root._selectedItem !== null && root._pillW > 0
            x: root._pillX
            width: root._pillW
            height: root._s.size.filterHeight
            part: "chipOn"
            fill: Lithic.paint("chipOn", root._s)
            strokeColor: "transparent"
            strokeWidth: 0
        }

        Row {
            id: chipRow
            spacing: root._s.size.filterGap

            Repeater {
                id: chipRepeater
                model: root.model

                delegate: T.AbstractButton {
                    id: chip
                    required property int index
                    required property var modelData
                    readonly property string chipText: typeof modelData === "string"
                        ? modelData : String(modelData.label || "")
                    readonly property string countText: typeof modelData === "object" && modelData.count !== undefined
                        ? String(modelData.count) : ""
                    readonly property bool selected: index === root.currentIndex
                    readonly property color _ink: Lithic.paint(selected ? "chipOnInk" : "chipInk", root._s)
                    readonly property bool _hoverActive: enabled && hovered
                    readonly property bool _pressActive: enabled && pressed
                    readonly property bool _focusActive: enabled && (visualFocus || (selected && root.visualFocus))

                    hoverEnabled: true
                    focusPolicy: Qt.StrongFocus
                    leftPadding: root._s.size.filterInset
                    rightPadding: root._s.size.filterInset
                    implicitWidth: implicitContentWidth + leftPadding + rightPadding
                    implicitHeight: root._s.size.filterHeight
                    enabled: root.enabled

                    onXChanged: if (selected && !pillTicker.running && root._lastIndex === root.currentIndex) root._pillX = x
                    onWidthChanged: if (selected && !pillTicker.running && root._lastIndex === root.currentIndex) root._pillW = width

                    Accessible.role: Accessible.RadioButton
                    Accessible.name: chipText
                    Accessible.checked: selected

                    onClicked: {
                        root.currentIndex = index
                        root.activated(index)
                    }

                    HoverHandler { cursorShape: Qt.PointingHandCursor }

                    background: Item {
                        FocusRing {
                            x: -outset
                            y: -outset
                            width: parent.width + outset * 2
                            height: parent.height + outset * 2
                            keyboardFocusVisible: chip._focusActive
                            part: chip.selected ? "chipOn" : "chip"
                        }
                    }

                    contentItem: Item {
                        implicitWidth: chipContent.implicitWidth
                        implicitHeight: chipContent.implicitHeight

                        Row {
                            id: chipContent
                            anchors.centerIn: parent
                            spacing: chip.countText.length > 0 ? root._s.size.filterCountGap : 0
                            transform: Translate {
                                y: chip._pressActive && !Lithic.reduceMotion ? Lithic.pressSink : 0
                                Behavior on y {
                                    NumberAnimation {
                                        duration: Lithic.duration(Lithic.style.motion.press)
                                        easing.type: Easing.OutCubic
                                    }
                                }
                            }

                            Item {
                                readonly property real slot: root._s.size.filterCheck
                                visible: slot > 0 && width > 0
                                width: chip.selected ? slot + root._s.size.plaqueGap - chipContent.spacing : 0
                                height: slot
                                anchors.verticalCenter: parent.verticalCenter
                                clip: true
                                Behavior on width {
                                    NumberAnimation {
                                        duration: Lithic.duration(140)
                                        easing.type: Easing.OutCubic
                                    }
                                }

                                Glyph {
                                    name: "check"
                                    size: parent.slot
                                    width: size
                                    height: size
                                    ink: chip._ink
                                }
                            }
                            Label {
                                text: chip.chipText
                                typeRole: "label"
                                ink: chip._ink
                                ChiselColorBehavior on ink {
                                    duration: Lithic.style.motion.hoverIn
                                }
                            }
                            Label {
                                visible: chip.countText.length > 0
                                text: chip.countText
                                typeRole: "caption"
                                numeric: true
                                ink: root._s.look.layer ? chip._ink : chip.selected ? Lithic.fg2 : Lithic.fg3
                                ChiselColorBehavior on ink {
                                    duration: Lithic.style.motion.hoverIn
                                }
                            }
                        }
                    }
                }
            }
        }
    }
}
