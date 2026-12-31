import QtQuick
import QtQuick.Layouts
import Lithic
import "answer.js" as Answer

// Oni Helper's AnswerText + CodeBlock + TableBlock adapted to Hikari's Lithic
// library: renders headings, paragraphs, lists (numbered/bullet/task), quotes,
// tables, rules, clickable links, and syntax-highlighted fenced code blocks
// with a Copy button that turns into a jade checkmark for 1.6s.
Column {
    id: root

    property string text: ""
    property bool caret: false

    signal link(string url)
    signal copyCode(string code)

    readonly property var ink: ({
        mono: Lithic.typeStyle("monoSm").family,
        codePx: 12,
        code: Lithic.fg,
        codeBg: Lithic.alpha(Lithic.fg, Lithic.dark ? 0.09 : 0.07),
        link: hikari.tone.accent,
        kw: Lithic.lapis,
        str: Lithic.jade,
        num: Lithic.amber,
        com: Lithic.fg3,
        fn: Lithic.sel
    })
    readonly property string caretHtml: "<span style=\"color:" + hikari.tone.accent + "\">\u258d</span>"
    readonly property var parts: Answer.blocks(root.text, root.ink, root.caret ? root.caretHtml : "")

    spacing: LithicTokens.space.s2

    component Prose: Text {
        textFormat: Text.RichText
        wrapMode: Text.Wrap
        color: Lithic.fg
        font.family: Lithic.typeStyle("body").family
        font.pixelSize: Lithic.typeStyle("body").pixelSize
        font.weight: Lithic.typeStyle("body").weight
        lineHeightMode: Text.FixedHeight
        lineHeight: 22
        renderType: Text.NativeRendering
        onLinkActivated: url => root.link(url)
        HoverHandler { enabled: parent.hoveredLink !== ""; cursorShape: Qt.PointingHandCursor }
    }

    Repeater {
        model: root.parts.length
        delegate: Loader {
            id: block
            required property int index
            readonly property var part: block.index < root.parts.length ? root.parts[block.index] : ({ kind: "text", html: "" })
            width: root.width
            sourceComponent: block.part.kind === "code" ? codeComp
                : block.part.kind === "table" ? tableComp
                : block.part.kind === "list" ? listComp
                : block.part.kind === "quote" ? quoteComp
                : block.part.kind === "heading" ? headingComp
                : block.part.kind === "rule" ? ruleComp
                : proseComp

            Component {
                id: proseComp
                Prose { width: block.width; text: block.part.html }
            }

            Component {
                id: headingComp
                Prose {
                    readonly property int level: Number(block.part.level || 3)
                    width: block.width
                    topPadding: block.index > 0 ? 4 : 0
                    text: block.part.html
                    font.pixelSize: level === 1 ? 17 : level === 2 ? 15 : 14
                    font.weight: Font.DemiBold
                    lineHeight: level === 1 ? 24 : level === 2 ? 22 : 20
                }
            }

            Component {
                id: ruleComp
                Item {
                    width: block.width
                    height: 9
                    Rectangle {
                        anchors.verticalCenter: parent.verticalCenter
                        width: parent.width
                        height: 1
                        color: hikari.tone.guide
                    }
                }
            }

            Component {
                id: quoteComp
                CutRect {
                    width: block.width
                    implicitHeight: quoteText.implicitHeight + 16
                    part: "row"
                    fill: Lithic.stone1
                    strokeColor: Lithic.vein
                    strokeWidth: 1
                    Glyph {
                        x: 10
                        y: 9
                        name: "format_quote"
                        size: 15
                        ink: Lithic.fg3
                    }
                    Prose {
                        id: quoteText
                        x: 32
                        y: 8
                        width: parent.width - x - 12
                        text: block.part.html
                        color: Lithic.fg2
                        font.italic: true
                    }
                }
            }

            Component {
                id: listComp
                Column {
                    width: block.width
                    spacing: 4
                    Repeater {
                        model: block.part.items
                        delegate: Item {
                            id: item
                            required property var modelData
                            readonly property real indent: Number(item.modelData.depth || 0) * 16
                            width: block.width
                            height: itemText.implicitHeight

                            Item {
                                x: item.indent
                                width: 20
                                height: 22
                                Prose {
                                    visible: item.modelData.check === null && item.modelData.mark !== ""
                                    width: parent.width - 2
                                    horizontalAlignment: Text.AlignRight
                                    textFormat: Text.PlainText
                                    text: String(item.modelData.mark || "")
                                    color: Lithic.fg2
                                    font.weight: Font.Medium
                                }
                                CutRect {
                                    anchors.centerIn: parent
                                    visible: item.modelData.check === null && item.modelData.mark === ""
                                    width: item.modelData.depth > 0 ? 4 : 5
                                    height: width
                                    part: "badge"
                                    fill: item.modelData.depth > 0 ? Lithic.fg3 : hikari.tone.accent
                                    strokeWidth: 0
                                }
                                Glyph {
                                    anchors.centerIn: parent
                                    visible: item.modelData.check !== null
                                    name: item.modelData.check ? "check_box" : "check_box_outline_blank"
                                    size: 16
                                    ink: item.modelData.check ? Lithic.jade : Lithic.fg3
                                }
                            }

                            Prose {
                                id: itemText
                                x: item.indent + 22
                                width: Math.max(0, item.width - x)
                                text: String(item.modelData.html)
                            }
                        }
                    }
                }
            }

            Component {
                id: tableComp
                CutRect {
                    id: tbl
                    readonly property var head: block.part.head || []
                    readonly property var rows: block.part.rows || []
                    readonly property var align: block.part.align || []
                    readonly property var weights: block.part.weights || []
                    readonly property var widths: {
                        const n = Math.max(1, tbl.head.length)
                        let total = 0
                        for (let i = 0; i < n; i++) total += Number(tbl.weights[i] || 4)
                        const room = Math.max(0, tbl.width - 2)
                        const out = []
                        let used = 0
                        for (let i = 0; i < n; i++) {
                            const w = i === n - 1 ? room - used : Math.floor(room * Number(tbl.weights[i] || 4) / total)
                            out.push(w)
                            used += w
                        }
                        return out
                    }
                    width: block.width
                    implicitHeight: tblCol.implicitHeight + 2
                    part: "card"
                    fill: Lithic.stone1
                    strokeColor: Lithic.vein
                    strokeWidth: 1

                    Column {
                        id: tblCol
                        x: 1
                        y: 1
                        width: tbl.width - 2

                        CutRect {
                            width: parent.width
                            height: headRow.implicitHeight
                            part: "card"
                            cutBottomLeft: 0
                            cutBottomRight: 0
                            fill: Lithic.slab
                            strokeWidth: 0
                            Row {
                                id: headRow
                                Repeater {
                                    model: tbl.head
                                    delegate: Text {
                                        required property var modelData
                                        required property int index
                                        readonly property string colAlign: String(tbl.align[index] || "")
                                        width: tbl.widths[index] || 0
                                        padding: 8
                                        text: String(modelData)
                                        textFormat: Text.RichText
                                        wrapMode: Text.Wrap
                                        horizontalAlignment: colAlign === "right" ? Text.AlignRight
                                            : colAlign === "center" ? Text.AlignHCenter
                                            : Text.AlignLeft
                                        color: Lithic.fg
                                        font.family: Lithic.typeStyle("detail").family
                                        font.pixelSize: 12
                                        font.weight: Font.DemiBold
                                        onLinkActivated: url => root.link(url)
                                        HoverHandler { enabled: parent.hoveredLink !== ""; cursorShape: Qt.PointingHandCursor }
                                    }
                                }
                            }
                        }

                        Repeater {
                            model: tbl.rows
                            delegate: Column {
                                required property var modelData
                                width: tblCol.width
                                Rectangle { width: parent.width; height: 1; color: Lithic.vein }
                                Row {
                                    Repeater {
                                        model: modelData
                                        delegate: Text {
                                            required property var modelData
                                            required property int index
                                            readonly property string colAlign: String(tbl.align[index] || "")
                                            width: tbl.widths[index] || 0
                                            padding: 8
                                            text: String(modelData)
                                            textFormat: Text.RichText
                                            wrapMode: Text.Wrap
                                            horizontalAlignment: colAlign === "right" ? Text.AlignRight
                                                : colAlign === "center" ? Text.AlignHCenter
                                                : Text.AlignLeft
                                            color: Lithic.fg2
                                            font.family: Lithic.typeStyle("detail").family
                                            font.pixelSize: 12
                                            onLinkActivated: url => root.link(url)
                                            HoverHandler { enabled: parent.hoveredLink !== ""; cursorShape: Qt.PointingHandCursor }
                                        }
                                    }
                                }
                            }
                        }
                    }
                }
            }

            Component {
                id: codeComp
                CutRect {
                    id: codeCard
                    property bool copied: false
                    width: block.width
                    implicitHeight: codeHead.height + codeText.implicitHeight + 18
                    part: "card"
                    fill: Lithic.stone1
                    strokeColor: Lithic.vein
                    strokeWidth: 1

                    Timer {
                        id: codeReset
                        interval: 1600
                        onTriggered: codeCard.copied = false
                    }

                    CutRect {
                        id: codeHead
                        x: 1
                        y: 1
                        width: Math.max(0, parent.width - 2)
                        height: 32
                        part: "card"
                        cutBottomLeft: 0
                        cutBottomRight: 0
                        fill: Lithic.slab
                        strokeWidth: 0

                        RowLayout {
                            anchors.fill: parent
                            anchors.leftMargin: 10
                            anchors.rightMargin: 4
                            spacing: 6
                            Glyph { name: "code"; size: 14; ink: Lithic.fg3 }
                            Label {
                                Layout.fillWidth: true
                                text: String(block.part.lang || Lithic.tr("Code"))
                                typeRole: "monoSm"
                                inkRole: "fg2"
                                stamp: true
                            }
                            Plaque {
                                small: true
                                kind: "quiet"
                                glyph: codeCard.copied ? "check" : "content_copy"
                                text: codeCard.copied ? Lithic.tr("Copied") : Lithic.tr("Copy")
                                onClicked: {
                                    root.copyCode(String(block.part.code || ""))
                                    codeCard.copied = true
                                    codeReset.restart()
                                }
                            }
                        }
                    }

                    Text {
                        id: codeText
                        x: 10
                        y: codeHead.height + 9
                        width: Math.max(0, parent.width - 20)
                        text: "<pre style=\"white-space:pre-wrap;margin:0;font-family:'" + root.ink.mono + "'\">" + String(block.part.html || "") + "</pre>"
                        textFormat: Text.RichText
                        wrapMode: Text.WrapAtWordBoundaryOrAnywhere
                        color: Lithic.fg
                        font.family: root.ink.mono
                        font.pixelSize: 12
                        renderType: Text.NativeRendering
                    }
                }
            }
        }
    }
}
