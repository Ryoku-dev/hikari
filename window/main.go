// Command hikari-ui is the native Qt Quick window. It is its own Go module
// so the root build and CI do not need Qt; scripts/build-window-qml.sh
// builds it. The daemon stays the only writer: this process only calls RPCs.
package main

import (
	"log"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
)

func init() {
	// Qt creates and runs its event loop on the initial OS thread.
	runtime.LockOSThread()
}

// kept open for the process lifetime so a second launch sees it taken.
var instanceLock *os.File

// singleInstance answers whether this process owns the window slot. The lock
// is separate from the web window's hikari-ui.lock while both windows ship.
func singleInstance() bool {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	file, err := os.OpenFile(filepath.Join(dir, "hikari-qml.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return true
	}
	if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		file.Close()
		return false
	}
	instanceLock = file
	return true
}

func main() {
	page, link := startArgs(os.Args[1:])
	if !singleInstance() {
		log.Print("hikari: the window is already open")
		return
	}
	os.Exit(runWindow(page, link))
}

// startArgs reads "--page library" and the nxm:// link the desktop may hand
// to the window. The page itself checks the name.
func startArgs(args []string) (page, link string) {
	for i := 0; i < len(args); i++ {
		if args[i] == "--page" && i+1 < len(args) {
			page = args[i+1]
			i++
			continue
		}
		if strings.HasPrefix(args[i], "nxm://") {
			link = args[i]
		}
	}
	return page, link
}
