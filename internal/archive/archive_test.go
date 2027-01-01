package archive

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoneTar(t *testing.T) {
	dir := t.TempDir()
	data := make([]byte, 512)
	copy(data[257:262], "ustar")
	if err := os.WriteFile(filepath.Join(dir, "eac_runtime"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := loneTar(dir)
	if err != nil {
		t.Fatal(err)
	}
	if got != filepath.Join(dir, "eac_runtime") {
		t.Fatalf("loneTar = %q", got)
	}

	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got, _ := loneTar(dir); got != "" {
		t.Fatalf("two files must not look like an inner tar: %q", got)
	}
}

func TestMergeReplacesSameName(t *testing.T) {
	stage := t.TempDir()
	dest := t.TempDir()
	if err := os.WriteFile(filepath.Join(dest, "eac_runtime"), []byte("tar"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(stage, "eac_runtime", "v2"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := merge(stage, dest); err != nil {
		t.Fatal(err)
	}
	st, err := os.Stat(filepath.Join(dest, "eac_runtime"))
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsDir() {
		t.Fatal("the tar file was not replaced by the extracted directory")
	}
}

func tgz(t *testing.T, entries map[string]string) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range entries {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	tw.Close()
	gz.Close()
	p := filepath.Join(t.TempDir(), "a.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractTgzKeepsPathsInside(t *testing.T) {
	file := tgz(t, map[string]string{
		"hikarid":               "bin",
		"share/hikari/note.txt": "text",
		"../escape":             "nope",
	})
	dest := t.TempDir()
	if err := ExtractTgz(file, dest); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"hikarid", "share/hikari/note.txt", "escape"} {
		if _, err := os.Stat(filepath.Join(dest, p)); err != nil {
			t.Fatalf("%s: %v", p, err)
		}
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(dest), "escape")); err == nil {
		t.Fatal("archive escaped its destination")
	}
}

func TestExtractTgzRejectsATruncatedEntry(t *testing.T) {
	old := maxArchiveEntryBytes
	maxArchiveEntryBytes = 4
	t.Cleanup(func() { maxArchiveEntryBytes = old })

	file := tgz(t, map[string]string{"payload.bin": "12345678"})
	dest := t.TempDir()
	err := ExtractTgz(file, dest)
	if err == nil || !strings.Contains(err.Error(), "truncated") {
		t.Fatalf("a truncated entry must be an error, got %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dest, "payload.bin")); !os.IsNotExist(statErr) {
		t.Fatalf("partial file left behind after truncation error: %v", statErr)
	}
}

func makeCustomTgz(t *testing.T, write func(*tar.Writer)) string {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	write(tw)
	tw.Close()
	gz.Close()
	p := filepath.Join(t.TempDir(), "custom.tar.gz")
	if err := os.WriteFile(p, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestExtractTgzLinks(t *testing.T) {
	safe := makeCustomTgz(t, func(tw *tar.Writer) {
		body := []byte("hello")
		_ = tw.WriteHeader(&tar.Header{Name: "bin/real", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(body)
		_ = tw.WriteHeader(&tar.Header{Name: "bin/sym", Typeflag: tar.TypeSymlink, Linkname: "real"})
		_ = tw.WriteHeader(&tar.Header{Name: "bin/hard", Typeflag: tar.TypeLink, Linkname: "bin/real"})
	})
	dest := t.TempDir()
	if err := ExtractTgz(safe, dest); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(filepath.Join(dest, "bin/sym")); err != nil || target != "real" {
		t.Fatalf("symlink = %q err=%v", target, err)
	}
	if b, err := os.ReadFile(filepath.Join(dest, "bin/hard")); err != nil || string(b) != "hello" {
		t.Fatalf("hardlink = %q err=%v", b, err)
	}

	escapeSym := makeCustomTgz(t, func(tw *tar.Writer) {
		_ = tw.WriteHeader(&tar.Header{Name: "bad", Typeflag: tar.TypeSymlink, Linkname: "../outside"})
	})
	if err := ExtractTgz(escapeSym, t.TempDir()); err == nil {
		t.Fatal("expected symlink escape error")
	}

	escapeHard := makeCustomTgz(t, func(tw *tar.Writer) {
		_ = tw.WriteHeader(&tar.Header{Name: "bad", Typeflag: tar.TypeLink, Linkname: "../outside"})
	})
	if err := ExtractTgz(escapeHard, t.TempDir()); err == nil {
		t.Fatal("expected hardlink escape error")
	}
}

func TestExtractAddsDoubleDashAndCleansInnerTarOnFailure(t *testing.T) {
	binDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "7z.log")
	countFile := filepath.Join(t.TempDir(), "count")
	fake7z := filepath.Join(binDir, "7zz")
	script := `#!/bin/sh
echo "$*" >> "` + logFile + `"
n=0
if [ -f "` + countFile + `" ]; then n=$(cat "` + countFile + `"); fi
n=$((n + 1))
echo "$n" > "` + countFile + `"
if [ "$n" -eq 1 ]; then
  dest=""
  for a in "$@"; do case "$a" in -o*) dest="${a#-o}" ;; esac; done
  dd if=/dev/zero of="$dest/inner.tar" bs=512 count=1 2>/dev/null
  printf "ustar" | dd of="$dest/inner.tar" bs=1 seek=257 conv=notrunc 2>/dev/null
  exit 0
fi
echo "corrupt inner tar" >&2
exit 2
`
	if err := os.WriteFile(fake7z, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+":"+os.Getenv("PATH"))

	dest := t.TempDir()
	err := Extract(context.Background(), "-archive.tar.gz", dest)
	if err == nil {
		t.Fatal("expected error when inner tar extraction fails")
	}
	logBytes, _ := os.ReadFile(logFile)
	if !strings.Contains(string(logBytes), " -- -archive.tar.gz") {
		t.Fatalf("missing -- separator before archive arg:\n%s", logBytes)
	}
	if _, statErr := os.Stat(filepath.Join(dest, "inner.tar")); !os.IsNotExist(statErr) {
		t.Fatalf("inner.tar left behind after failure: %v", statErr)
	}
}

func TestExtractTgzRejectsChainedSymlinkEscape(t *testing.T) {
	outside := t.TempDir()
	victim := filepath.Join(outside, "victim.txt")
	if err := os.WriteFile(victim, []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Step 1: a/b -> .. (inside dest)
	// Step 2: a/b/c -> ../outside (lexical clean stays inside? resolved escapes!)
	// Also test writing a regular file through a chained symlink parent.
	chainDir := makeCustomTgz(t, func(tw *tar.Writer) {
		_ = tw.WriteHeader(&tar.Header{Name: "a/b", Typeflag: tar.TypeSymlink, Linkname: ".."})
		_ = tw.WriteHeader(&tar.Header{Name: "a/b/c", Typeflag: tar.TypeSymlink, Linkname: "../outside"})
	})
	if err := ExtractTgz(chainDir, t.TempDir()); err == nil {
		t.Fatal("expected chained symlink escape error")
	}

	// Regular file via a pre-existing symlink inside dest pointing outside.
	dest := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(dest, "linkout")); err != nil {
		t.Fatal(err)
	}
	writeThrough := makeCustomTgz(t, func(tw *tar.Writer) {
		body := []byte("pwned")
		_ = tw.WriteHeader(&tar.Header{Name: "linkout/victim.txt", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(body)
	})
	if err := ExtractTgz(writeThrough, dest); err == nil {
		t.Fatal("expected write through escaping parent symlink to fail")
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("victim file was overwritten: %q", b)
	}

	// Existing file symlink pointing outside must not be followed by TypeReg.
	dest2 := t.TempDir()
	if err := os.Symlink(victim, filepath.Join(dest2, "victim.txt")); err != nil {
		t.Fatal(err)
	}
	overwriteSym := makeCustomTgz(t, func(tw *tar.Writer) {
		body := []byte("new")
		_ = tw.WriteHeader(&tar.Header{Name: "victim.txt", Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg})
		_, _ = tw.Write(body)
	})
	if err := ExtractTgz(overwriteSym, dest2); err != nil {
		t.Fatalf("replacing symlink target should succeed safely: %v", err)
	}
	if b, _ := os.ReadFile(victim); string(b) != "keep" {
		t.Fatalf("victim file outside dest was clobbered via symlink: %q", b)
	}
}

func TestExtractWithOptionsPasswordAndProgress(t *testing.T) {
	binDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "7z.log")
	fake7z := filepath.Join(binDir, "7zz")
	script := `#!/bin/sh
echo "$*" >> "` + logFile + `"
printf '  0%% 1 - a.bin\r'
printf ' 25%% 2 - foo_99%%.txt\n'
printf ' 25%% 2 - dup.txt\r'
printf '\b\b\b 50%% 3 - c.bin\b\b\b'
printf ' 30%% 4 - regress.bin\r'
printf '100%%\n'
exit 0
`
	if err := os.WriteFile(fake7z, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)

	var seen []float64
	if err := ExtractWithOptions(context.Background(), "a.7z", t.TempDir(), ExtractOptions{
		Password: "secret",
		OnProgress: func(p float64) {
			seen = append(seen, p)
		},
	}); err != nil {
		t.Fatal(err)
	}
	logBytes, _ := os.ReadFile(logFile)
	line := string(logBytes)
	if !strings.Contains(line, "-bsp1") || !strings.Contains(line, "-psecret") {
		t.Fatalf("expected -bsp1 and -psecret in args: %q", line)
	}
	want := []float64{0, 25, 50, 100}
	if len(seen) != len(want) {
		t.Fatalf("progress = %v, want %v", seen, want)
	}
	for i := range want {
		if seen[i] != want[i] {
			t.Fatalf("progress = %v, want %v", seen, want)
		}
	}

	// Empty password still passes bare -p so 7z never waits on stdin.
	if err := os.WriteFile(logFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Extract(context.Background(), "b.7z", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	logBytes, _ = os.ReadFile(logFile)
	if !strings.Contains(string(logBytes), " -p ") {
		t.Fatalf("expected bare -p flag when password is empty: %q", string(logBytes))
	}
}

func TestExtractWithOptionsPasswordErrorsAndDiagTail(t *testing.T) {
	cases := []string{
		"ERROR: Wrong password : secret.bin",
		"Can not open encrypted archive. Wrong password?",
		"Data Error in encrypted file. Wrong password?",
	}
	for _, msg := range cases {
		binDir := t.TempDir()
		noise := strings.Repeat("x", 1200)
		fake7z := filepath.Join(binDir, "7zz")
		script := "#!/bin/sh\necho '" + msg + "'\necho '" + noise + "'\nexit 2\n"
		if err := os.WriteFile(fake7z, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv("PATH", binDir)
		err := ExtractWithOptions(context.Background(), "enc.7z", t.TempDir(), ExtractOptions{})
		if err == nil || err.Error() != "archive requires a password (or password was incorrect)" {
			t.Fatalf("msg=%q -> err=%v", msg, err)
		}
	}

	// Non-password diagnostic output keeps up to 1000 chars (not 300).
	binDir := t.TempDir()
	longErr := strings.Repeat("A", 1200)
	fake7z := filepath.Join(binDir, "7zz")
	if err := os.WriteFile(fake7z, []byte("#!/bin/sh\necho '"+longErr+"'\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	err := Extract(context.Background(), "bad.7z", t.TempDir())
	if err == nil {
		t.Fatal("expected error")
	}
	tail := strings.TrimPrefix(err.Error(), "7z extraction failed: ")
	if len(tail) != 1000 {
		t.Fatalf("diag tail length = %d, want 1000", len(tail))
	}
}

func makeZipFile(t *testing.T, path string, write func(*zip.Writer)) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	write(zw)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExtractWithOptionsTwoPassCapAndZipFallback(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no 7z, unrar, or tar

	// 3-layer nested zip: pass 1 unpacks mid.zip, pass 2 unpacks inner.zip;
	// max 2 passes stops before unpacking inner.zip.
	var innerBuf, midBuf bytes.Buffer
	zwInner := zip.NewWriter(&innerBuf)
	w, _ := zwInner.Create("payload.txt")
	_, _ = w.Write([]byte("deep"))
	_ = zwInner.Close()

	zwMid := zip.NewWriter(&midBuf)
	w, _ = zwMid.Create("inner.zip")
	_, _ = w.Write(innerBuf.Bytes())
	_ = zwMid.Close()

	outer := makeZipFile(t, filepath.Join(t.TempDir(), "outer.zip"), func(zw *zip.Writer) {
		w, _ := zw.Create("mid.zip")
		_, _ = w.Write(midBuf.Bytes())
	})

	dest := t.TempDir()
	var seen []float64
	if err := ExtractWithOptions(context.Background(), outer, dest, ExtractOptions{
		OnProgress: func(p float64) { seen = append(seen, p) },
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dest, "inner.zip")); err != nil {
		t.Fatalf("expected 2-pass extraction to stop with inner.zip intact: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dest, "payload.txt")); !os.IsNotExist(err) {
		t.Fatalf("3rd pass should not have run")
	}
	if len(seen) == 0 || seen[len(seen)-1] != 100 {
		t.Fatalf("expected progress ending at 100, got %v", seen)
	}

	// Zip-slip rejection.
	slip := makeZipFile(t, filepath.Join(t.TempDir(), "slip.zip"), func(zw *zip.Writer) {
		w, _ := zw.Create("../escape.txt")
		_, _ = w.Write([]byte("nope"))
	})
	if err := Extract(context.Background(), slip, t.TempDir()); err == nil {
		t.Fatal("expected zip-slip error")
	}

	// Size cap enforcement.
	old := maxArchiveEntryBytes
	maxArchiveEntryBytes = 4
	t.Cleanup(func() { maxArchiveEntryBytes = old })
	big := makeZipFile(t, filepath.Join(t.TempDir(), "big.zip"), func(zw *zip.Writer) {
		w, _ := zw.Create("big.bin")
		_, _ = w.Write([]byte("12345678"))
	})
	if err := Extract(context.Background(), big, t.TempDir()); err == nil || !strings.Contains(err.Error(), "exceeds max size") {
		t.Fatalf("expected size cap error, got %v", err)
	}
}

func TestExtractZipFallbackEncryptedEntry(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	enc := makeZipFile(t, filepath.Join(t.TempDir(), "enc.zip"), func(zw *zip.Writer) {
		hdr := &zip.FileHeader{Name: "secret.txt", Flags: 0x1, Method: zip.Store}
		w, _ := zw.CreateHeader(hdr)
		_, _ = w.Write([]byte("cipher"))
	})
	err := Extract(context.Background(), enc, t.TempDir())
	if err == nil || !strings.Contains(err.Error(), "requires a password") {
		t.Fatalf("expected password error for encrypted zip entry, got %v", err)
	}
}

func TestExtractUnrarAndTarFallbacks(t *testing.T) {
	// 1. 7z fails with unsupported RAR codec -> falls back to unrar.
	binDir := t.TempDir()
	logFile := filepath.Join(t.TempDir(), "calls.log")
	if err := os.WriteFile(filepath.Join(binDir, "7zz"), []byte("#!/bin/sh\necho 'Unsupported Method'\nexit 2\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "unrar"), []byte("#!/bin/sh\necho \"$*\" >> \""+logFile+"\"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	dest := t.TempDir()
	if err := ExtractWithOptions(context.Background(), "game.rar", dest, ExtractOptions{Password: "pw"}); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(logFile)
	if !strings.Contains(string(got), "x -o+ -y -ppw -- game.rar "+dest+"/") {
		t.Fatalf("unexpected unrar invocation: %q", string(got))
	}

	// 2. No 7z, unrar only with empty password passes -p-.
	if err := os.Remove(filepath.Join(binDir, "7zz")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Extract(context.Background(), "game.rar", dest); err != nil {
		t.Fatal(err)
	}
	got, _ = os.ReadFile(logFile)
	if !strings.Contains(string(got), "x -o+ -y -p- -- game.rar "+dest+"/") {
		t.Fatalf("unexpected unrar empty-pw invocation: %q", string(got))
	}

	// 3. No 7z, tar fallback for .tar.zst.
	tarLog := filepath.Join(t.TempDir(), "tar.log")
	if err := os.WriteFile(filepath.Join(binDir, "tar"), []byte("#!/bin/sh\necho \"$*\" >> \""+tarLog+"\"\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := Extract(context.Background(), "game.tar.zst", dest); err != nil {
		t.Fatal(err)
	}
	gotTar, _ := os.ReadFile(tarLog)
	if !strings.Contains(string(gotTar), "-xf game.tar.zst -C "+dest) {
		t.Fatalf("unexpected tar invocation: %q", string(gotTar))
	}

	// 4. No 7z, .tar.gz falls back to ExtractTgz.
	tgzFile := tgz(t, map[string]string{"hello.txt": "world"})
	tgzDest := t.TempDir()
	if err := Extract(context.Background(), tgzFile, tgzDest); err != nil {
		t.Fatal(err)
	}
	if b, err := os.ReadFile(filepath.Join(tgzDest, "hello.txt")); err != nil || string(b) != "world" {
		t.Fatalf("tgz fallback got %q err=%v", b, err)
	}
}
