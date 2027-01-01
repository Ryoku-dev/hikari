package main

/*
#cgo pkg-config: Qt6Core Qt6Gui Qt6Qml Qt6Quick
#cgo CXXFLAGS: -std=c++17
#include <stdlib.h>
int runQt(char *page, char *link, char *translations);
void postReply(int id, char *json, char *error);
void postEvent(char *name, char *json);
void postActivate(char *page, char *link);
*/
import "C"

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"time"
	"unsafe"

	"hikari/internal/api"
	"hikari/window/i18n"
)

var window struct {
	link   *link
	cancel context.CancelFunc
	done   chan struct{}
}

func runWindow(page, pendingLink string) int {
	window.link = newLink()
	dir := runtimeDir()
	ln, err := listenInstance(dir, func(msg instanceArgs) {
		withStrings(msg.Page, msg.Link, func(p, l *C.char) {
			C.postActivate(p, l)
		})
	})
	if err != nil {
		log.Printf("hikari: single-instance socket unavailable: %v", err)
	} else {
		defer func() {
			ln.Close()
			_ = os.Remove(instanceSocketPath(dir))
		}()
	}
	cp, cl := C.CString(page), C.CString(pendingLink)
	defer C.free(unsafe.Pointer(cp))
	defer C.free(unsafe.Pointer(cl))
	// an empty catalog marshals to {}, which leaves every string as written
	table, _ := json.Marshal(i18n.Table())
	ct := C.CString(string(table))
	defer C.free(unsafe.Pointer(ct))
	status := C.runQt(cp, cl, ct)
	if window.cancel != nil {
		window.cancel()
		<-window.done
	}
	return int(status)
}

// goStartup runs once the Qt side is ready: the event pump keeps the daemon
// connection and forwards every event to QML.
//
//export goStartup
func goStartup() {
	ctx, cancel := context.WithCancel(context.Background())
	window.cancel = cancel
	window.done = make(chan struct{})
	go func() {
		defer close(window.done)
		window.link.pump(ctx)
	}()
}

// goSay translates what the daemon said, for QML to draw.
//
//export goSay
func goSay(text *C.char) *C.char { return C.CString(say(C.GoString(text))) }

// goCall answers one RPC on its own goroutine and its own socket connection,
// so a call that waits for a person (a browser login takes minutes) never
// blocks the status and library calls behind it.
//
//export goCall
func goCall(id C.int, method, params *C.char, timeoutMs C.int) {
	name, input := C.GoString(method), C.GoString(params)
	timeout := time.Duration(timeoutMs) * time.Millisecond
	go func() {
		data, err := window.link.call(name, json.RawMessage(input), timeout)
		message := ""
		if err != nil {
			var rpcErr *api.Error
			if errors.As(err, &rpcErr) {
				message = rpcErr.Message
			} else {
				message = err.Error()
			}
		}
		withStrings(string(data), message, func(body, problem *C.char) {
			C.postReply(id, body, problem)
		})
	}()
}

func withStrings(a, b string, use func(*C.char, *C.char)) {
	x, y := C.CString(a), C.CString(b)
	defer C.free(unsafe.Pointer(x))
	defer C.free(unsafe.Pointer(y))
	use(x, y)
}

func emitEvent(name string, value any) {
	if data, err := json.Marshal(value); err == nil {
		withStrings(name, string(data), func(event, body *C.char) {
			C.postEvent(event, body)
		})
	}
}
