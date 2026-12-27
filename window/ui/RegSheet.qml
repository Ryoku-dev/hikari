import QtQuick
import Lithic

// The registration sheet under the page: a quiet drafting dot field with
// restrained + registration marks and crisp corner print-register crosses so
// the paper reads as a precision instrument sheet without visual noise.
Canvas {
    id: root

    property int cell: 28
    property int every: 5
    property int margin: 14
    property color ink: Lithic.fg
    property bool dark: Lithic.dark

    onWidthChanged: requestPaint()
    onHeightChanged: requestPaint()
    onInkChanged: requestPaint()
    onDarkChanged: requestPaint()

    onPaint: {
        const c = getContext("2d");
        c.reset();
        const dot = Lithic.alpha(root.ink, Lithic.dark ? 0.045 : 0.065);
        const plus = Lithic.alpha(root.ink, Lithic.dark ? 0.085 : 0.11);
        for (let gy = 1; gy * root.cell < root.height; gy++) {
            for (let gx = 1; gx * root.cell < root.width; gx++) {
                const x = gx * root.cell, y = gy * root.cell;
                if (gx % root.every === 0 && gy % root.every === 0) {
                    c.fillStyle = plus;
                    c.fillRect(x - 3, y, 7, 1);
                    c.fillRect(x, y - 3, 1, 7);
                } else {
                    c.fillStyle = dot;
                    c.fillRect(x, y, 1, 1);
                }
            }
        }
        c.fillStyle = Lithic.alpha(root.ink, Lithic.dark ? 0.34 : 0.38);
        const m = root.margin;
        // the close button stands in the top right corner
        [[m, m], [m, root.height - m], [root.width - m, root.height - m]].forEach(p => {
            c.fillRect(p[0] - 6, p[1], 13, 1);
            c.fillRect(p[0], p[1] - 6, 1, 13);
        });
    }
}
