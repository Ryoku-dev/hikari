package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

// The window builds against its vendored snapshot of the root module and
// nothing refreshes it automatically. A stale snapshot silently keeps
// compiling deleted code (the websocket server outlived its removal this
// way), so every vendored file must match the root tree byte for byte.
func TestVendoredHikariMatchesRoot(t *testing.T) {
	err := filepath.WalkDir("vendor/hikari", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel("vendor/hikari", path)
		if err != nil {
			return err
		}
		got, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		want, err := os.ReadFile(filepath.Join("..", rel))
		if err != nil {
			t.Errorf("vendor/hikari/%s has no counterpart in the root module: %v", rel, err)
			return nil
		}
		if !bytes.Equal(got, want) {
			t.Errorf("vendor/hikari/%s differs from the root module; refresh it with: cd window && go mod vendor", rel)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
