//go:build (darwin || linux) && (amd64 || arm64)

package git

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type snapshotEntry struct {
	Mode os.FileMode
	Data []byte
	Time int64
}

func snapshotEntries(t *testing.T, format string, data []byte) map[string]snapshotEntry {
	t.Helper()
	entries := map[string]snapshotEntry{}
	add := func(name string, e snapshotEntry) {
		if _, ok := entries[name]; ok {
			t.Fatalf("duplicate snapshot path %q", name)
		}
		entries[name] = e
	}
	if format == "zip" {
		z, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			t.Fatal(err)
		}
		for _, h := range z.File {
			r, err := h.Open()
			if err != nil {
				t.Fatal(err)
			}
			content, err := io.ReadAll(r)
			r.Close()
			if err != nil {
				t.Fatal(err)
			}
			add(h.Name, snapshotEntry{h.Mode(), content, h.Modified.Unix()})
		}
	} else {
		gz, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		defer gz.Close()
		r := tar.NewReader(gz)
		for {
			h, err := r.Next()
			if err == io.EOF {
				break
			}
			if err != nil {
				t.Fatal(err)
			}
			if h.Typeflag == tar.TypeXGlobalHeader {
				continue
			}
			content, err := io.ReadAll(r)
			if err != nil {
				t.Fatal(err)
			}
			mode := os.FileMode(h.Mode)
			switch h.Typeflag {
			case tar.TypeDir:
				mode |= os.ModeDir
			case tar.TypeSymlink:
				mode |= os.ModeSymlink
				content = []byte(h.Linkname)
			case tar.TypeReg, tar.TypeRegA:
			default:
				t.Fatalf("unexpected tar type %d", h.Typeflag)
			}
			add(h.Name, snapshotEntry{mode, content, h.ModTime.Unix()})
		}
	}
	return entries
}
func compareGitArchive(t *testing.T, r *Repository, dir, id, format string) (int, int, int, int) {
	t.Helper()
	var actual bytes.Buffer
	if err := r.Archive(context.Background(), id, format, "snapshot", &actual); err != nil {
		t.Fatalf("%s %s: %v", id, format, err)
	}
	cmd := exec.Command("git", "-C", dir, "-c", "tar.umask=0002", "-c", "core.attributesFile=/dev/null", "archive", "--format="+format, "--prefix=snapshot/", id)
	expected, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	got, want := snapshotEntries(t, format, actual.Bytes()), snapshotEntries(t, format, expected)
	if len(got) != len(want) {
		t.Fatalf("%s %s entry count: got %d want %d", id, format, len(got), len(want))
	}
	files, executables, links, dirs := 0, 0, 0, 0
	for path, e := range want {
		a, ok := got[path]
		if !ok {
			t.Fatalf("%s %s missing %s", id, format, path)
		}
		if !reflect.DeepEqual(a, e) {
			t.Fatalf("%s %s %s mismatch: modes %v vs %v, times %d vs %d, lengths %d vs %d, contents equal=%v", id, format, path, a.Mode, e.Mode, a.Time, e.Time, len(a.Data), len(e.Data), bytes.Equal(a.Data, e.Data))
		}
		switch {
		case e.Mode.IsDir():
			dirs++
		case e.Mode&os.ModeSymlink != 0:
			links++
		default:
			files++
			if e.Mode&0111 != 0 {
				executables++
			}
		}
	}
	return files, executables, links, dirs
}
func TestFullCgitSnapshots(t *testing.T) {
	dir := os.Getenv("NAKOVA_CGIT_REPO")
	if dir == "" {
		t.Skip("set NAKOVA_CGIT_REPO to audit full-history snapshots")
	}
	cmd := exec.Command("git", "-C", dir, "rev-list", "HEAD")
	data, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	ids := strings.Fields(string(data))
	if len(ids) < 1000 {
		t.Fatal("full cgit history required")
	}
	l := library(t)
	r := repository(t, l, dir)
	files, executable, links, dirs := 0, 0, 0, 0
	for i, id := range ids {
		for _, format := range []string{"tar.gz", "zip"} {
			f, x, s, d := compareGitArchive(t, r, dir, id, format)
			files += f
			executable += x
			links += s
			dirs += d
		}
		if (i+1)%100 == 0 {
			t.Logf("Verified %d/%d commits in both formats", i+1, len(ids))
		}
	}
	t.Logf("Verified %d snapshots: %d files, %d executable entries, %d symlinks, %d directories/gitlinks", len(ids)*2, files, executable, links, dirs)
}
func TestGitArchiveMetadataParity(t *testing.T) {
	f := makeFixture(t)
	// Gitlinks need not exist in this object database; symlink targets may be
	// broken or require PAX's long-link representation. Never follow either.
	if err := os.Symlink(strings.Repeat("directory/", 20)+"missing", filepath.Join(f.path, "long-link")); err != nil {
		t.Fatal(err)
	}
	f.git("add", "long-link")
	f.git("update-index", "--add", "--cacheinfo", "160000,"+strings.Repeat("3", 40)+",external-submodule")
	f.git("commit", "-m", "Archive special entries")
	f.tip = f.text("rev-parse", "HEAD")
	r := repository(t, library(t), f.path)
	for _, format := range []string{"tar.gz", "zip"} {
		t.Run(format, func(t *testing.T) { compareGitArchive(t, r, f.path, f.tip, format) })
	}
}
