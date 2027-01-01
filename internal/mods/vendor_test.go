package mods

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"hikari/internal/mods/backend"
)

func TestBackendIsUnpackedFromTheBinary(t *testing.T) {
	root := t.TempDir()
	bridge := New(Options{Root: root, Python: "/bin/sh"})
	if bridge.blocked != "" {
		t.Fatalf("bridge blocked with an embedded backend: %s", bridge.blocked)
	}
	src := filepath.Join(backendRoot(root), backend.Src)
	for _, name := range []string{"app_bootstrap.py", "Utils", "Nexus", "Games"} {
		if _, err := os.Stat(filepath.Join(src, name)); err != nil {
			t.Fatalf("%s missing from the unpacked backend: %v", name, err)
		}
	}
	if bridge.snapshot().source != src {
		t.Fatalf("bridge source = %q, want the unpacked tree %q", bridge.snapshot().source, src)
	}
}

func TestUnpackingDropsFilesAnOlderSnapshotLeft(t *testing.T) {
	root := t.TempDir()
	if err := materializeBackend(root); err != nil {
		t.Fatal(err)
	}
	stale := filepath.Join(backendRoot(root), backend.Src, "Utils", "gone.py")
	if err := os.WriteFile(stale, []byte("#"), 0o644); err != nil {
		t.Fatal(err)
	}
	// An older snapshot is what makes the next start rewrite and prune.
	stamp := filepath.Join(backendRoot(root), "upstream.commit")
	if err := os.WriteFile(stamp, []byte("older\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(backendRoot(root), backend.Src, "Utils", "deployment", "pipeline.py")
	if err := materializeBackend(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(stale); !os.IsNotExist(err) {
		t.Fatal("a file from an older snapshot was left behind")
	}
	if content, err := os.ReadFile(marker); err != nil || len(content) == 0 {
		t.Fatalf("the rewrite lost %s: %v", marker, err)
	}
}

func fileInode(t *testing.T, path string) uint64 {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	st, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		t.Skip("syscall.Stat_t unavailable on this platform")
	}
	return st.Ino
}

func TestAtomicWritesReplaceInode(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "amethyst_filegraph.abi3.so")
	if err := os.WriteFile(target, []byte("v1"), 0o644); err != nil {
		t.Fatal(err)
	}
	before := fileInode(t, target)
	if err := writeIfChanged(target, []byte("v2")); err != nil {
		t.Fatalf("writeIfChanged: %v", err)
	}
	after := fileInode(t, target)
	if after == before {
		t.Fatalf("writeIfChanged truncated in place instead of atomic rename (inode stayed %d)", before)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 {
		t.Fatalf("leftover temp files after writeIfChanged: %v", entries)
	}

	root := t.TempDir()
	if err := materializeBackend(root); err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(backendRoot(root), backend.Src, "app_bootstrap.py")
	stamp := filepath.Join(backendRoot(root), "upstream.commit")
	beforeMarker := fileInode(t, marker)
	beforeStamp := fileInode(t, stamp)
	if err := os.WriteFile(stamp, []byte("older\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := materializeBackend(root); err != nil {
		t.Fatal(err)
	}
	if fileInode(t, marker) == beforeMarker {
		t.Fatalf("materializeBackend overwrote %s in place", marker)
	}
	if fileInode(t, stamp) == beforeStamp {
		t.Fatalf("materializeBackend overwrote %s in place", stamp)
	}
	dstEntries, err := os.ReadDir(filepath.Dir(marker))
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range dstEntries {
		if strings.HasPrefix(entry.Name(), ".app_bootstrap.py.") {
			t.Fatalf("leftover temp file in backend dir: %s", entry.Name())
		}
	}
}
