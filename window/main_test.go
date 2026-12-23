package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStartArgs(t *testing.T) {
	cases := []struct {
		args []string
		page string
		link string
	}{
		{nil, "", ""},
		{[]string{"--page", "library"}, "library", ""},
		{[]string{"--page", "game/epic/abc"}, "game/epic/abc", ""},
		{[]string{"nxm://mods/1/files/2"}, "", "nxm://mods/1/files/2"},
		{[]string{"--page", "mods", "nxm://mods/1/files/2"}, "mods", "nxm://mods/1/files/2"},
		{[]string{"--page"}, "", ""},
	}
	for _, c := range cases {
		page, link := startArgs(c.args)
		if page != c.page || link != c.link {
			t.Errorf("startArgs(%v) = %q, %q; want %q, %q", c.args, page, link, c.page, c.link)
		}
	}
}

func TestSingleInstance(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_RUNTIME_DIR", dir)
	if !singleInstance() {
		t.Fatal("first claim failed")
	}
	if singleInstance() {
		t.Fatal("second claim succeeded while the first holds the lock")
	}
	if _, err := os.Stat(filepath.Join(dir, "hikari-qml.lock")); err != nil {
		t.Fatal(err)
	}
}

// Qt took a 16-bit surface when no depth was asked for: dark tones turned green and banded.
func TestWindowAsksForEightBitColour(t *testing.T) {
	source, err := os.ReadFile("qt.cpp")
	if err != nil {
		t.Fatal(err)
	}
	format := strings.Index(string(source), "QSurfaceFormat::setDefaultFormat(format)")
	app := strings.Index(string(source), "QGuiApplication app(")
	if format < 0 || app < format || !strings.Contains(string(source), "setGreenBufferSize(8)") {
		t.Fatal("the window must ask for 8-bit colour before the application starts")
	}
}
