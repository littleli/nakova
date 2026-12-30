package web

import (
	"context"
	"encoding/xml"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/littleli/nakova/internal/git"
)

func TestCachedRoutesTrackRefUpdates(t *testing.T) {
	f := site(t)
	f.command("rm", "blob-limit.bin")
	f.command("commit", "-m", "Bounded snapshots")
	s := f.server(Config{})
	routes := []string{"/r/demo/summary", "/r/demo/refs", "/r/demo/log?path=README.md", "/r/demo/blame?path=README.md", "/r/demo/atom", "/r/demo/snapshot?format=zip"}
	for repeat := 0; repeat < 2; repeat++ {
		for _, route := range routes {
			expectStatus(t, request(s, "GET", route), 200)
		}
	}
	if s.cache.snapshot().Hits == 0 {
		t.Fatal("routes never warmed cache")
	}
	old := f.command("rev-parse", "HEAD")
	if err := os.WriteFile(filepath.Join(f.path, "README.md"), []byte("updated payload\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.command("add", "README.md")
	f.command("commit", "-m", "Fresh branch content")
	tip := f.command("rev-parse", "HEAD")
	for _, route := range []string{"/r/demo/log?path=README.md", "/r/demo/blame?path=README.md", "/r/demo/summary"} {
		w := request(s, "GET", route)
		expectStatus(t, w, 200)
		if !strings.Contains(w.Body.String(), tip) {
			t.Fatalf("stale ref on %s", route)
		}
	}
	w := request(s, "GET", "/r/demo/atom")
	expectStatus(t, w, 200)
	var feed atomFeed
	if err := xml.Unmarshal(w.Body.Bytes(), &feed); err != nil {
		t.Fatal(err)
	}
	if feed.Entries[0].ID != "urn:git:sha1:"+tip {
		t.Fatal("cached Atom tip did not advance")
	}
	// Annotated tag replacement and ref deletion are read from live inventories.
	f.command("tag", "-f", "v1", tip)
	f.command("branch", "-D", "feature/a+b")
	w = request(s, "GET", "/r/demo/refs")
	expectStatus(t, w, 200)
	if strings.Contains(w.Body.String(), `value="refs/heads/feature/a+b"`) || !strings.Contains(w.Body.String(), tip) {
		t.Fatal("cached ref metadata escaped its target ID")
	}
	expectStatus(t, request(s, "GET", "/r/demo/log?ref=not-created"), 404)
	f.command("branch", "not-created", tip)
	expectStatus(t, request(s, "GET", "/r/demo/log?ref=not-created"), 200)
	// Old pinned content remains stable while named refs advance.
	w = request(s, "GET", "/r/demo/blame?path=README.md&ref="+old)
	expectStatus(t, w, 200)
	if strings.Contains(w.Body.String(), "updated payload") {
		t.Fatal("pinned blame changed")
	}
	zipOld := request(s, "GET", "/r/demo/snapshot?format=zip&ref="+old)
	zipNew := request(s, "GET", "/r/demo/snapshot?format=zip")
	expectStatus(t, zipOld, 200)
	expectStatus(t, zipNew, 200)
	if zipOld.Header().Get("ETag") == zipNew.Header().Get("ETag") {
		t.Fatal("snapshot cache ignored ref update")
	}
	if s.cache.snapshot().Bytes > s.cache.maxBytes {
		t.Fatal("cache exceeded byte budget")
	}
}

func TestCachedAncestryTracksUnshallow(t *testing.T) {
	f := site(t)
	dest := filepath.Join(t.TempDir(), "shallow")
	f.command("clone", "--depth=1", "file://"+f.path, dest)
	source, err := f.lib.Open(context.Background(), dest)
	if err != nil {
		t.Fatal(err)
	}
	f.repo.Source = source
	s := f.server(Config{})
	q := git.HistoryQuery{Revision: "HEAD", Path: "README.md", Limit: 50}
	before, err := s.historyPage(context.Background(), f.repo, q)
	if err != nil {
		t.Fatal(err)
	}
	id := f.command("rev-parse", "HEAD")
	blameBefore, err := s.blamedFile(context.Background(), f.repo, id, "README.md")
	if err != nil {
		t.Fatal(err)
	}
	if !before.Shallow {
		t.Fatal("fixture not shallow")
	}
	f.command("-C", dest, "fetch", "--unshallow", "origin")
	after, err := s.historyPage(context.Background(), f.repo, q)
	if err != nil {
		t.Fatal(err)
	}
	blameAfter, err := s.blamedFile(context.Background(), f.repo, id, "README.md")
	if err != nil {
		t.Fatal(err)
	}
	if after.Shallow || blameBefore.Hunks[0].Commit == blameAfter.Hunks[0].Commit {
		t.Fatal("cache retained shallow attribution after fetch")
	}
}

func TestCacheThemeAndGenerationIsolation(t *testing.T) {
	f := site(t)
	first := f.server(Config{ThemeDir: "../../examples/theme"})
	for repeat := 0; repeat < 2; repeat++ {
		for _, palette := range []string{"neon-retro-noir", "catppuccin-light", "mint-tea"} {
			for _, route := range []string{"/r/demo/log?path=README.md", "/r/demo/blame?path=README.md"} {
				w := withTheme(first, route, palette)
				expectStatus(t, w, 200)
				if !strings.Contains(w.Body.String(), `value="`+palette+`" selected`) || !strings.Contains(w.Header().Get("Vary"), "Cookie") || !strings.Contains(w.Header().Get("Cache-Control"), "private") {
					t.Fatal("warm data cache leaked theme presentation")
				}
			}
		}
	}
	second := f.server(Config{})
	if second.cache == first.cache || second.cache.snapshot().Entries != 0 {
		t.Fatal("server generations shared a cache")
	}
	w := withTheme(second, "/r/demo/log?path=README.md", "server")
	expectStatus(t, w, 200)
	if strings.Contains(w.Body.String(), "A small source archive") {
		t.Fatal("new server inherited old templates")
	}
	// Tiny budgets reject larger snapshots while retaining normal disk behavior.
	f.command("rm", "blob-limit.bin")
	f.command("commit", "-m", "Snapshot fixture")
	small := f.server(Config{CacheBytes: 4096, CacheEntries: 2})
	a := request(small, "GET", "/r/demo/snapshot?format=zip")
	b := request(small, "GET", "/r/demo/snapshot?format=zip")
	expectStatus(t, a, 200)
	expectStatus(t, b, 200)
	if a.Header().Get("ETag") != b.Header().Get("ETag") || small.cache.snapshot().Rejected == 0 {
		t.Fatal("oversized snapshot bypass failed")
	}
}
