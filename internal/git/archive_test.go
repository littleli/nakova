//go:build (darwin || linux) && (amd64 || arm64)

package git

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
)

func TestLogPages(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	want := strings.Fields(f.text("log", "--date-order", "--format=%H", "HEAD"))
	var ids []string
	for offset := 0; offset < len(want); offset += 2 {
		page, more, err := r.LogPage(background, f.tip, offset, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range page {
			ids = append(ids, c.ID)
		}
		if more != (offset+2 < len(want)) {
			t.Fatalf("offset %d: more=%v", offset, more)
		}
	}
	if !reflect.DeepEqual(ids, want) {
		t.Fatalf("pages %v, want %v", ids, want)
	}
	if _, _, err := r.LogPage(background, "HEAD", -1, 2); err == nil {
		t.Fatal("negative offset accepted")
	}
	if _, _, err := r.LogPage(background, "HEAD", MaxLogOffset+1, 2); err == nil {
		t.Fatal("unbounded offset accepted")
	}
}

type archiveItem struct {
	data []byte
	mode int64
	link string
	dir  bool
}

func TestArchives(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	for _, format := range []string{"tar.gz", "zip"} {
		t.Run(format, func(t *testing.T) {
			var b, second bytes.Buffer
			if err := r.Archive(background, "HEAD", format, "snapshot", &b); err != nil {
				t.Fatal(err)
			}
			if err := r.Archive(background, f.tip, format, "snapshot", &second); err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(b.Bytes(), second.Bytes()) {
				t.Fatal("snapshot was not deterministic")
			}
			items := map[string]archiveItem{}
			if format == "zip" {
				z, err := zip.NewReader(bytes.NewReader(b.Bytes()), int64(b.Len()))
				if err != nil {
					t.Fatal(err)
				}
				for _, entry := range z.File {
					rd, err := entry.Open()
					if err != nil {
						t.Fatal(err)
					}
					data, err := io.ReadAll(rd)
					rd.Close()
					if err != nil {
						t.Fatal(err)
					}
					items[entry.Name] = archiveItem{data: data, mode: int64(entry.Mode().Perm()), link: string(data), dir: entry.FileInfo().IsDir()}
				}
			} else {
				gz, err := gzip.NewReader(bytes.NewReader(b.Bytes()))
				if err != nil {
					t.Fatal(err)
				}
				defer gz.Close()
				tr := tar.NewReader(gz)
				for {
					h, err := tr.Next()
					if err == io.EOF {
						break
					}
					if err != nil {
						t.Fatal(err)
					}
					data, err := io.ReadAll(tr)
					if err != nil {
						t.Fatal(err)
					}
					items[h.Name] = archiveItem{data: data, mode: h.Mode, link: h.Linkname, dir: h.Typeflag == tar.TypeDir}
				}
			}
			for _, name := range []string{"README.md", "binary.bin", "empty", "dir/renamed.txt", "tab\tand\nnewline.txt", "žluťoučký.txt"} {
				item, ok := items["snapshot/"+name]
				if !ok {
					t.Fatalf("missing %q", name)
				}
				if want := f.git("show", f.tip+":"+name); !bytes.Equal(item.data, want) {
					t.Fatalf("contents %q", name)
				}
			}
			executableMode := int64(0755)
			if format == "tar.gz" {
				executableMode = 0775
			}
			if items["snapshot/run.sh"].mode != executableMode || items["snapshot/link"].link != "README.md" || !items["snapshot/submodule/"].dir {
				t.Fatal("archive lost executable, symlink or gitlink mode")
			}
			for name := range items {
				if !strings.HasPrefix(name, "snapshot/") {
					t.Fatalf("unprefixed archive entry %q", name)
				}
			}
		})
	}
	ctx, cancel := context.WithCancel(background)
	cancel()
	if err := r.Archive(ctx, "HEAD", "zip", "snapshot", io.Discard); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if err := r.Archive(background, "HEAD", "zip", "../bad", io.Discard); err == nil {
		t.Fatal("unsafe prefix accepted")
	}
	if err := r.Archive(background, "HEAD", "rar", "snapshot", io.Discard); err == nil {
		t.Fatal("unknown format accepted")
	}
	if err := r.Archive(background, "HEAD", "zip", "snapshot", brokenWriter{}); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatalf("writer error: %v", err)
	}
	f.write("huge", make([]byte, MaxBlobBytes+1), 0644)
	f.git("add", "huge")
	f.git("commit", "-m", "Oversized archive blob")
	if err := r.Archive(background, "HEAD", "zip", "snapshot", io.Discard); !errors.Is(err, ErrLimit) {
		t.Fatalf("archive blob limit: %v", err)
	}
}

type brokenWriter struct{}

func TestShallowMetadata(t *testing.T) {
	f := makeFixture(t)
	l := library(t)
	dest := t.TempDir() + "/shallow"
	f.git("clone", "--depth=1", "file://"+f.path, dest)
	r := repository(t, l, dest)
	c, err := r.Commit(background, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if !c.Shallow || len(c.Parents) != 1 || c.Parents[0] != f.text("rev-parse", "HEAD^") {
		t.Fatalf("shallow metadata: %+v", c)
	}
	log, err := r.Log(background, "HEAD", 20)
	if err != nil || len(log) != 1 {
		t.Fatalf("shallow walk: %d %v", len(log), err)
	}
}

func (brokenWriter) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }
