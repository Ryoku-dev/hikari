import QtQuick
import QtQuick.Layouts
import Lithic
import "models.js" as Models

// Oni Helper's grouped searchable ModelList adapted to Hikari's Lithic library.
// Displays Ryoni, Ryoku Ember, Pi, and OMP in order, with live type-to-filter
// search, vision/tools/local capability badges, disabled reasons, keyboard
// navigation (Up/Down/Enter/Escape/type anywhere), and smooth reveal motion.
CutRect {
    id: root

    // [{ title, rows: [{ id, name, provider, note, vision, tools, local, disabled, oni, letter, tint, chosen }] }]
    property var groups: []
    property string cursor: ""
    property bool ring: false
    property real maxHeight: 390
    property string query: ""
    property bool shownOpen: false
    property bool loading: false
    property bool bare: false
    property bool suppressLayer: false

    readonly property var shown: Models.filter(root.groups, root.query)
    readonly property var ids: {
        const out = []
        for (let g = 0; g < root.shown.length; ++g)
            for (let r = 0; r < root.shown[g].rows.length; ++r)
                out.push(root.shown[g].rows[r].id)
        return out
    }
    readonly property real searchH: 48
    readonly property real fullHeight: root.searchH + Math.max(56, col.implicitHeight) + 12

    signal pick(string id)
    signal closeRequested()

    onQueryChanged: {
        if (searchInput.text !== query) searchInput.text = query
    }

    onIdsChanged: {
        if (root.query !== "" && root.ids.indexOf(root.cursor) < 0)
            root.cursor = root.ids.length ? root.ids[0] : ""
    }

    onShownOpenChanged: {
        if (shownOpen) {
            query = ""
            // Pre-select the currently chosen model in the cursor.
            let found = ""
            for (let g = 0; g < groups.length; ++g)
                for (let r = 0; r < groups[g].rows.length; ++r)
                    if (groups[g].rows[r].chosen) found = groups[g].rows[r].id
            cursor = found || (ids.length ? ids[0] : "")
            ring = false
            Qt.callLater(reveal)
        }
    }

    function choose(id) {
        if (Models.pickable(root.shown, id)) root.pick(id)
    }

    function move(by) {
        if (!root.ids.length) return
        let i = root.ids.indexOf(root.cursor)
        i = i < 0 ? (by > 0 ? 0 : root.ids.length - 1) : (i + by + root.ids.length) % root.ids.length
        root.cursor = root.ids[i]
        root.ring = true
        Qt.callLater(root.reveal)
    }

    function reveal() {
        const it = col.rowOf(root.cursor)
        if (!it) return
        const y = it.mapToItem(col, 0, 0).y
        if (y < flick.contentY) flick.contentY = y
        else if (y + it.height > flick.contentY + flick.height)
            flick.contentY = Math.min(Math.max(0, flick.contentHeight - flick.height), y + it.height - flick.height)
    }

    function handleKey(event) {
        const k = event.key
        const ctrl = (event.modifiers & (Qt.ControlModifier | Qt.AltModifier | Qt.MetaModifier)) !== 0
        if (k === Qt.Key_Down || k === Qt.Key_Tab) { root.move(1); return true }
        if (k === Qt.Key_Up || k === Qt.Key_Backtab) { root.move(-1); return true }
        if (k === Qt.Key_Return || k === Qt.Key_Enter) { root.choose(root.cursor); return true }
        if (k === Qt.Key_Escape) {
            if (root.query !== "") root.query = ""
            else root.closeRequested()
            return true
        }
        if (k === Qt.Key_Backspace) {
            root.query = ctrl ? root.query.replace(/\S*\s*$/, "") : root.query.slice(0, -1)
            return true
        }
        if (k === Qt.Key_Space && root.query === "") { root.choose(root.cursor); return true }
        if (!ctrl && event.text.length > 0 && event.text.charCodeAt(0) >= 32 && root.query.length < 60) {
            root.query += event.text
            root.ring = true
            return true
        }
        return false
    }

    part: "menu"
    fill: root.bare ? "transparent" : Lithic.paint("menu")
    strokeColor: root.bare ? "transparent" : Lithic.paint("menuStroke")
    strokeWidth: root.bare ? 0 : 1
    shadow: root.bare ? "" : "menu"
    implicitHeight: Math.min(root.fullHeight, root.maxHeight)
    height: implicitHeight
    clip: !root.bare

    // Live type-to-filter search field at the top of the menu
    CutRect {
        id: searchBox
        x: 8
        y: 8
        width: root.width - 16
        height: 34
        part: "search"
        fill: Lithic.field
        strokeColor: root.query !== "" ? hikari.tone.accent : Lithic.vein
        strokeWidth: 1
        ChiselColorBehavior on strokeColor { duration: Lithic.style.motion.focusIn }

        RowLayout {
            anchors.fill: parent
            anchors.leftMargin: 10
            anchors.rightMargin: 4
            spacing: 6

            Glyph {
                name: "search"
                size: 16
                ink: root.query !== "" ? hikari.tone.accent : Lithic.fg3
            }

            Item {
                Layout.fillWidth: true
                Layout.fillHeight: true

                TextInput {
                    id: searchInput
                    anchors.fill: parent
                    verticalAlignment: TextInput.AlignVCenter
                    Component.onCompleted: text = root.query
                    onTextChanged: if (root.query !== text) root.query = text
                    color: Lithic.fg
                    selectionColor: Lithic.sel
                    selectedTextColor: Lithic.onSel
                    font.family: Lithic.typeStyle("detail").family
                    font.pixelSize: Lithic.typeStyle("detail").pixelSize
                    clip: true
                    Keys.onPressed: event => {
                        if (event.key === Qt.Key_Down || event.key === Qt.Key_Up
                            || event.key === Qt.Key_Return || event.key === Qt.Key_Enter
                            || event.key === Qt.Key_Escape) {
                            event.accepted = root.handleKey(event)
                        }
                    }
                }

                Label {
                    anchors.left: parent.left
                    anchors.verticalCenter: parent.verticalCenter
                    visible: root.query === ""
                    text: Lithic.tr("Search models")
                    typeRole: "detail"
                    inkRole: "fg3"
                }
            }

            IconPlaque {
                kind: "quiet"
                small: true
                visible: root.query !== ""
                glyph: "close"
                accessibleName: Lithic.tr("Clear search")
                onClicked: {
                    root.query = ""
                    searchInput.forceActiveFocus()
                }
            }
        }
    }

    Flickable {
        id: flick
        x: 8
        y: root.searchH
        width: root.width - (rail.visible ? 20 : 16)
        height: Math.max(0, root.height - root.searchH - 6)
        contentWidth: width
        contentHeight: col.implicitHeight
        clip: true
        // CutRect/Shape rows ignore scissor clips; use a backing layer while scrollable,
        // except while AskUnfoldDown is mid-morph to avoid nested software-layer artifacts.
        layer.enabled: contentHeight > height && !root.suppressLayer
        boundsBehavior: Flickable.StopAtBounds

        Column {
            id: col
            width: flick.width
            spacing: 0

            function rowOf(id) {
                for (let g = 0; g < groupList.count; ++g) {
                    const grp = groupList.itemAt(g)
                    const it = grp ? grp.rowOf(id) : null
                    if (it) return it
                }
                return null
            }

            // Loading / Empty state
            Item {
                visible: root.shown.length === 0
                width: col.width
                height: 60
                RowLayout {
                    anchors.centerIn: parent
                    spacing: 8
                    Working {
                        visible: root.loading && root.query === ""
                        active: visible && hikari.active
                        size: 14
                        ink: hikari.tone.accent
                    }
                    Label {
                        text: root.loading && root.query === ""
                            ? Lithic.tr("Loading models")
                            : Lithic.tr("No model matches “%1”").arg(root.query)
                        typeRole: "detail"
                        inkRole: "fg3"
                    }
                }
            }

            Repeater {
                id: groupList
                model: root.shown
                delegate: Column {
                    id: grp
                    required property var modelData
                    required property int index
                    width: col.width

                    function rowOf(id) {
                        for (let r = 0; r < rowList.count; ++r) {
                            const it = rowList.itemAt(r)
                            if (it && it.modelData.id === id) return it
                        }
                        return null
                    }

                    Item {
                        visible: grp.index > 0
                        width: parent.width
                        height: 9
                        Rectangle {
                            anchors.centerIn: parent
                            width: parent.width - 16
                            height: 1
                            color: Lithic.vein
                        }
                    }

                    Label {
                        visible: grp.modelData.title !== ""
                        x: 10
                        height: 24
                        verticalAlignment: Text.AlignVCenter
                        text: grp.modelData.title
                        typeRole: "monoSm"
                        inkRole: "fg3"
                        stamp: true
                    }

                    Repeater {
                        id: rowList
                        model: grp.modelData.rows
                        delegate: CutRect {
                            id: r
                            required property var modelData
                            readonly property bool cur: r.modelData.id === root.cursor
                            readonly property string sub: [
                                String(r.modelData.provider || ""),
                                r.modelData.note ? Lithic.tr(r.modelData.note) : "",
                                r.cur && r.modelData.vision ? Lithic.tr("reads pictures") : "",
                                r.cur && r.modelData.tools ? Lithic.tr("uses tools") : "",
                                r.cur && r.modelData.local ? Lithic.tr("local") : ""
                            ].filter(t => t !== "" && t !== String(r.modelData.name)).join(" · ")

                            width: col.width
                            height: Math.max(40, texts.implicitHeight + 14)
                            part: "menuItem"
                            fill: r.modelData.chosen ? Lithic.container
                                : r.cur ? hikari.tone.hover
                                : "transparent"
                            strokeWidth: 0
                            opacity: r.modelData.disabled ? 0.65 : 1

                            Accessible.role: Accessible.MenuItem
                            Accessible.name: r.modelData.name || ""

                            ChiselColorBehavior on fill { duration: Lithic.style.motion.hoverIn }

                            MouseArea {
                                anchors.fill: parent
                                hoverEnabled: true
                                cursorShape: r.modelData.disabled ? Qt.ArrowCursor : Qt.PointingHandCursor
                                onContainsMouseChanged: if (containsMouse) { root.cursor = r.modelData.id; root.ring = false }
                                onClicked: root.choose(r.modelData.id)
                            }

                            // Model avatar
                            CutRect {
                                id: avRect
                                x: 8
                                anchors.verticalCenter: parent.verticalCenter
                                width: 24
                                height: 24
                                part: "key"
                                readonly property color avTint: r.modelData.tint ? Lithic[r.modelData.tint] : Lithic.lapis
                                fill: Lithic.alpha(r.modelData.oni ? hikari.tone.accent : avTint, Lithic.dark ? 0.2 : 0.14)
                                strokeWidth: 0
                                Glyph {
                                    anchors.centerIn: parent
                                    visible: !!r.modelData.oni
                                    name: "bolt"
                                    size: 14
                                    ink: hikari.tone.accent
                                    filled: true
                                }
                                Label {
                                    anchors.centerIn: parent
                                    visible: !r.modelData.oni
                                    text: r.modelData.letter || "?"
                                    typeRole: "monoSm"
                                    font.weight: Font.DemiBold
                                    ink: avRect.avTint
                                }
                            }

                            Column {
                                id: texts
                                x: 40
                                anchors.verticalCenter: parent.verticalCenter
                                width: badges.x - x - 8
                                spacing: 1

                                Label {
                                    width: parent.width
                                    text: r.modelData.name
                                    typeRole: "detail"
                                    font.weight: Font.Medium
                                    wrapMode: Text.WordWrap
                                    ink: r.modelData.disabled ? Lithic.fg3
                                        : r.modelData.chosen ? Lithic.containerInk
                                        : Lithic.fg
                                }

                                Label {
                                    visible: r.sub !== ""
                                    width: parent.width
                                    text: r.sub
                                    typeRole: "monoSm"
                                    wrapMode: Text.WordWrap
                                    inkRole: "fg3"
                                }
                            }

                            // Capability badges (vision / tools / local) from Oni Helper
                            Row {
                                id: badges
                                anchors.right: chk.left
                                anchors.rightMargin: 4
                                anchors.verticalCenter: parent.verticalCenter
                                spacing: 3
                                Repeater {
                                    model: [
                                        { on: !!r.modelData.vision, glyph: "image", tint: Lithic.lapis },
                                        { on: !!r.modelData.tools, glyph: "construction", tint: Lithic.amber },
                                        { on: !!r.modelData.local, glyph: "computer", tint: Lithic.jade }
                                    ].filter(b => b.on)
                                    delegate: CutRect {
                                        id: badge
                                        required property var modelData
                                        width: 22
                                        height: 22
                                        part: "key"
                                        fill: Lithic.alpha(badge.modelData.tint, Lithic.dark ? 0.2 : 0.14)
                                        strokeWidth: 0
                                        Glyph {
                                            anchors.centerIn: parent
                                            name: badge.modelData.glyph
                                            size: 13
                                            ink: badge.modelData.tint
                                        }
                                    }
                                }
                            }

                            Glyph {
                                id: chk
                                anchors.right: parent.right
                                anchors.rightMargin: 8
                                anchors.verticalCenter: parent.verticalCenter
                                width: 18
                                name: "check"
                                size: 17
                                opacity: r.modelData.chosen ? 1 : 0
                                ink: hikari.tone.accent
                                ChiselNumberBehavior on opacity { duration: Lithic.style.motion.hoverIn }
                            }

                            FocusRing {
                                anchors.fill: parent
                                anchors.margins: -outset
                                keyboardFocusVisible: root.ring && r.cur
                                part: "menuItem"
                            }
                        }
                    }
                }
            }
        }
    }

    // Subtle bottom overflow feather when more models scroll below
    Rectangle {
        visible: flick.contentHeight > flick.height && (flick.contentY + flick.height) < (flick.contentHeight - 2)
        x: 4
        y: root.height - 24
        width: root.width - 8
        height: 22
        z: 3
        gradient: Gradient {
            GradientStop { position: 0.0; color: "transparent" }
            GradientStop { position: 1.0; color: Lithic.paint("menu") }
        }
    }

    ScrollRail {
        id: rail
        anchors.right: parent.right
        anchors.rightMargin: 5
        anchors.top: flick.top
        anchors.bottom: flick.bottom
        flickable: flick
    }

    function focusSearch() {
        searchInput.forceActiveFocus()
    }
}
