package winemgr

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"fmt"
	"hash"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

type sha512Hasher struct{ h hash.Hash }

func newSHA512() *sha512Hasher { return &sha512Hasher{h: sha512.New()} }

func (s *sha512Hasher) Write(b []byte) (int, error) { return s.h.Write(b) }

func (s *sha512Hasher) hex() string { return hex.EncodeToString(s.h.Sum(nil)) }

func extractStrip1(ctx context.Context, archive, dest string) error {
	if tarBin, err := exec.LookPath("tar"); err == nil {
		cmd := exec.CommandContext(ctx, tarBin, "-xf", archive, "-C", dest, "--strip-components=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			tail := string(out)
			if len(tail) > 300 {
				tail = tail[len(tail)-300:]
			}
			return fmt.Errorf("extracting %s: %s", filepath.Base(archive), strings.TrimSpace(tail))
		}
		return nil
	}
	if !strings.HasSuffix(archive, ".tar.gz") {
		return fmt.Errorf("tar not found and %s is not .tar.gz", filepath.Base(archive))
	}
	return extractTgzStrip1(archive, dest)
}

func containedPath(cleanDest, p string) bool {
	rel, err := filepath.Rel(cleanDest, p)
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func extractTgzStrip1(archive, dest string) error {
	f, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return err
	}
	defer gz.Close()
	cleanDest := filepath.Clean(dest)
	tr := tar.NewReader(gz)
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		name := hdr.Name
		if i := strings.IndexByte(name, '/'); i >= 0 {
			name = name[i+1:]
		}
		if name == "" {
			continue
		}
		cleanName := filepath.Clean(name)
		if filepath.IsAbs(cleanName) || cleanName == ".." || strings.HasPrefix(cleanName, ".."+string(filepath.Separator)) {
			return fmt.Errorf("unsafe path in archive: %q", hdr.Name)
		}
		target := filepath.Join(cleanDest, cleanName)
		if !containedPath(cleanDest, target) {
			return fmt.Errorf("unsafe path in archive: %q", hdr.Name)
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg, tar.TypeRegA:
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			out, err := os.Create(target)
			if err != nil {
				return err
			}
			if _, err := io.Copy(out, tr); err != nil {
				_ = out.Close()
				_ = os.Remove(target)
				return err
			}
			if err := out.Close(); err != nil {
				_ = os.Remove(target)
				return err
			}
			_ = os.Chmod(target, os.FileMode(hdr.Mode)&0o777)
		case tar.TypeSymlink:
			if hdr.Linkname == "" || filepath.IsAbs(hdr.Linkname) {
				return fmt.Errorf("unsafe symlink target %q for %q", hdr.Linkname, hdr.Name)
			}
			resolved := filepath.Clean(filepath.Join(filepath.Dir(target), hdr.Linkname))
			if !containedPath(cleanDest, resolved) {
				return fmt.Errorf("symlink %q escapes destination: %q", hdr.Name, hdr.Linkname)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Symlink(hdr.Linkname, target); err != nil {
				return err
			}
		case tar.TypeLink:
			linkName := hdr.Linkname
			if i := strings.IndexByte(linkName, '/'); i >= 0 {
				linkName = linkName[i+1:]
			}
			cleanLink := filepath.Clean(linkName)
			if cleanLink == "" || filepath.IsAbs(cleanLink) || cleanLink == ".." || strings.HasPrefix(cleanLink, ".."+string(filepath.Separator)) {
				return fmt.Errorf("unsafe hardlink target %q for %q", hdr.Linkname, hdr.Name)
			}
			linkTarget := filepath.Join(cleanDest, cleanLink)
			if !containedPath(cleanDest, linkTarget) {
				return fmt.Errorf("hardlink %q escapes destination: %q", hdr.Name, hdr.Linkname)
			}
			if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
				return err
			}
			_ = os.Remove(target)
			if err := os.Link(linkTarget, target); err != nil {
				return err
			}
		}
	}
}
