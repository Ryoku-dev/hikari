import QtQuick
import QtQuick.Layouts
import Lithic

// A neutral Lithic specimen card on the style's card plane (side -> pane -> card),
// carrying mineral state only through Lithic's chamfered corner Notch (no side
// or top accent bars).
Slab {
    id: card

    // "", "alive", "becoming", "attention", "failed", "gold"
    property string accentTone: ""
    // Kept for caller compatibility; SpecimenCard never draws stripe bars.
    property string accentEdge: "none"
    property bool showNotch: false

    readonly property string effectiveTone: accentTone !== "" ? accentTone : tone
    readonly property bool hasAccent: effectiveTone !== "" && effectiveTone !== "idle"
    readonly property color accentColor: effectiveTone === "gold" ? Lithic.gold : Lithic.stone(effectiveTone)
    readonly property bool engraved: Lithic.style.look.engraved

    // Keep the card strictly on the neutral card plane even when `tone` is set
    fill: Lithic.paint("card", _s)

    Layout.fillWidth: true
    Layout.minimumWidth: 0

    // Corner notch is Lithic's chamfered signature jewel; round styles use Claim badges inside
    Notch {
        parent: card
        z: 2
        anchors.right: parent.right
        anchors.top: parent.top
        visible: card.showNotch && card.hasAccent && card.engraved
        corner: "topRight"
        fill: card.accentColor
    }
}
