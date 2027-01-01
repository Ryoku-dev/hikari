package mods

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func isolateFilegraphLookup(t *testing.T) {
	t.Helper()
	t.Setenv("HIKARI_FILEGRAPH", "")
	t.Setenv("HIKARI_APPIMAGE_DIR", "")
	prev := systemFilegraphDirs
	systemFilegraphDirs = nil
	t.Cleanup(func() { systemFilegraphDirs = prev })
}

func TestSetupAdoptsTheFilegraphExtension(t *testing.T) {
	isolateFilegraphLookup(t)
	root := t.TempDir()
	checkout := t.TempDir()
	native := filepath.Join(checkout, "native", "amethyst_filegraph", "target", "release")
	if err := os.MkdirAll(native, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(native, "amethyst_filegraph.so"), []byte("native"), 0o755); err != nil {
		t.Fatal(err)
	}
	b := New(Options{Root: root, Python: "/bin/sh"})
	b.source = filepath.Join(checkout, "src")

	if err := b.adoptFilegraph(); err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(root, "amethyst_filegraph.so")
	if content, err := os.ReadFile(copied); err != nil || string(content) != "native" {
		t.Fatalf("the extension was not copied next to the bridge: %v", err)
	}
	if b.snapshot().filegraph != copied {
		t.Fatalf("filegraph is %q, want %q", b.snapshot().filegraph, copied)
	}
}

func TestSetupSaysWhenTheFilegraphIsMissing(t *testing.T) {
	isolateFilegraphLookup(t)
	b := New(Options{Root: t.TempDir(), Python: "/bin/sh"})
	b.source = filepath.Join(t.TempDir(), "src")
	err := b.adoptFilegraph()
	if err == nil || !strings.Contains(err.Error(), "build-backend.sh") {
		t.Fatalf("want an actionable sentence about the filegraph, got %v", err)
	}
}

func TestFirstFilegraphUsesTheSourceTree(t *testing.T) {
	isolateFilegraphLookup(t)
	checkout := t.TempDir()
	source := filepath.Join(checkout, "src")
	native := filepath.Join(checkout, "native", "amethyst_filegraph", "target", "release")
	if err := os.MkdirAll(source, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(native, 0o755); err != nil {
		t.Fatal(err)
	}
	so := filepath.Join(native, "amethyst_filegraph.so")
	if err := os.WriteFile(so, []byte("native"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := firstFilegraph(t.TempDir(), "", source); got != so {
		t.Fatalf("firstFilegraph = %q, want %q", got, so)
	}
}

func TestNewerPackagedFilegraphSupersedesCachedCopy(t *testing.T) {
	isolateFilegraphLookup(t)
	root := t.TempDir()
	cached := filepath.Join(root, "amethyst_filegraph.abi3.so")
	if err := os.WriteFile(cached, []byte("stale-v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	appDir := t.TempDir()
	packagedDir := filepath.Join(appDir, "usr", "share", "hikari")
	if err := os.MkdirAll(packagedDir, 0o755); err != nil {
		t.Fatal(err)
	}
	packaged := filepath.Join(packagedDir, "amethyst_filegraph.abi3.so")
	if err := os.WriteFile(packaged, []byte("fresh-v2"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HIKARI_APPIMAGE_DIR", appDir)

	if got := firstFilegraph(root, "", ""); got != packaged {
		t.Fatalf("firstFilegraph = %q, want live packaged copy %q", got, packaged)
	}

	b := New(Options{Root: root, Python: "/bin/sh"})
	if got, err := os.ReadFile(cached); err != nil || string(got) != "fresh-v2" {
		t.Fatalf("New did not refresh cached filegraph: got %q err=%v", got, err)
	}
	if b.snapshot().filegraph != cached {
		t.Fatalf("filegraph = %q, want refreshed cache %q", b.snapshot().filegraph, cached)
	}

	// Simulate an even newer packaged extension appearing after Bridge creation.
	if err := os.WriteFile(packaged, []byte("fresh-v3"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := b.adoptFilegraph(); err != nil {
		t.Fatalf("adoptFilegraph: %v", err)
	}
	if got, err := os.ReadFile(cached); err != nil || string(got) != "fresh-v3" {
		t.Fatalf("adoptFilegraph did not refresh cached filegraph: got %q err=%v", got, err)
	}
}
