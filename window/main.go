// Command hikari-ui is the native Qt Quick window. It is its own Go module
// so the root build and CI do not need Qt; scripts/build-window-qml.sh
// builds it. The daemon stays the only writer: this process only calls RPCs.
package main

import (
	"bufio"
	"encoding/json"
	"log"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

func init() {
	// Qt creates and runs its event loop on the initial OS thread.
	runtime.LockOSThread()
}

// kept open for the process lifetime so a second launch sees it taken.
var instanceLock *os.File

type instanceArgs struct {
	Page string `json:"page,omitempty"`
	Link string `json:"link,omitempty"`
}

func runtimeDir() string {
	dir := os.Getenv("XDG_RUNTIME_DIR")
	if dir == "" {
		dir = os.TempDir()
	}
	return dir
}

func instanceSocketPath(dir string) string {
	return filepath.Join(dir, "hikari-ui.sock")
}

// singleInstance answers whether this process owns the window slot.
func singleInstance() bool {
	file, err := os.OpenFile(filepath.Join(runtimeDir(), "hikari-qml.lock"), os.O_CREATE|os.O_RDWR, 0o600)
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

func listenInstance(dir string, onArgs func(instanceArgs)) (net.Listener, error) {
	sock := instanceSocketPath(dir)
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		return nil, err
	}
	_ = os.Chmod(sock, 0o600)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				_ = c.SetReadDeadline(time.Now().Add(2 * time.Second))
				sc := bufio.NewScanner(c)
				sc.Buffer(make([]byte, 0, 4096), 64*1024)
				if sc.Scan() {
					var msg instanceArgs
					if json.Unmarshal(sc.Bytes(), &msg) == nil && onArgs != nil {
						onArgs(msg)
					}
				}
			}(conn)
		}
	}()
	return ln, nil
}

func forwardArgs(dir, page, link string) error {
	sock := instanceSocketPath(dir)
	conn, err := net.DialTimeout("unix", sock, 2*time.Second)
	if err != nil {
		return err
	}
	defer conn.Close()
	_ = conn.SetWriteDeadline(time.Now().Add(2 * time.Second))
	data, err := json.Marshal(instanceArgs{Page: page, Link: link})
	if err != nil {
		return err
	}
	data = append(data, '\n')
	_, err = conn.Write(data)
	return err
}

func main() {
	page, link := startArgs(os.Args[1:])
	if !singleInstance() {
		if err := forwardArgs(runtimeDir(), page, link); err != nil {
			log.Printf("hikari: the window is already open (forward failed: %v)", err)
		} else {
			log.Print("hikari: forwarded launch arguments to the open window")
		}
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
		if strings.HasPrefix(strings.ToLower(args[i]), "nxm://") {
			link = args[i]
		}
	}
	return page, link
}
