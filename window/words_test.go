package main

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The catalog's extractor does not read .js files: a page name added there stays
// English unless Words.qml lists it too.
func TestPageNamesAreListed(t *testing.T) {
	list, err := os.ReadFile("ui/Words.qml")
	if err != nil {
		t.Fatal(err)
	}
	pages, err := os.ReadFile("ui/Pages.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range regexp.MustCompile(`\bname:("[^"]*")`).FindAllStringSubmatch(string(pages), -1) {
		if !strings.Contains(string(list), "Lithic.tr("+m[1]+")") {
			t.Errorf("add Lithic.tr(%s) to ui/Words.qml", m[1])
		}
	}
}

// A method or object name that got translated answers nothing in the window.
func TestNamesAreNotTranslated(t *testing.T) {
	wrapped := regexp.MustCompile(`(?:Hikari\.call\(|objectName: *)Lithic\.tr\(`)
	for _, glob := range []string{"ui/*.qml", "ui/pages/*.qml", "ui/pages/*/*.qml"} {
		views, _ := filepath.Glob(glob)
		for _, path := range views {
			source, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if found := wrapped.Find(source); found != nil {
				t.Errorf("%s: %s", path, found)
			}
		}
	}
}

func TestSayTranslatesWhatTheDaemonSends(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("langs.json", `{"languages":[{"code":"xx","name":"Pseudo","native":"Pseudo"}]}`)
	write("xx.json", `{"%s is not installed":"[%s] absent","downloading":"DL",
		"hikarid is not answering: %w":"silent: %w","the daemon connection closed":"closed"}`)
	t.Setenv("RYOKU_I18N_DIR", dir)
	t.Setenv("RYOKU_LANG", "xx")
	t.Setenv("XDG_CONFIG_HOME", dir)

	for in, want := range map[string]string{
		"Sushi Racer is not installed": "[Sushi Racer] absent",
		"downloading":                  "DL",
		"hikarid is not answering: the daemon connection closed": "silent: closed",
		"something else entirely":                                "something else entirely",
	} {
		if got := say(in); got != want {
			t.Errorf("say(%q) = %q, want %q", in, got, want)
		}
	}
}
