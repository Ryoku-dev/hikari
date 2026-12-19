import QtQuick
import "library"

// Installed titles, sorted and ready. The body lives in library/LibraryView
// so Store can share it; this page only sets the mode.
LibraryView {
    mode: "library"
}