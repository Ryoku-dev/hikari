package main

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// Ubuntu CI and Void ship Qt older than 6.12. A QML property added in 6.12
// loads on an Arch box but stops the component loading there, so whole pages
// vanish. Keep the known 6.12-only names out of the shipped QML; set them
// through a Binding, which only warns when the property is missing.
func TestNoQt612OnlyProperties(t *testing.T) {
	banned := regexp.MustCompile(`Accessible\.(expanded|expandable)\s*:`)
	err := filepath.WalkDir("ui", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".qml") {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(data), "\n") {
			if banned.MatchString(line) {
				t.Errorf("%s:%d sets a Qt 6.12-only property directly: %s", path, i+1, strings.TrimSpace(line))
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
