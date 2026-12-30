package web

import (
	"bytes"
	"context"
	"os"
	"testing"

	"github.com/littleli/nakova/internal/git"
)

func TestFullCgitCache(t *testing.T) {
	dir := os.Getenv("NAKOVA_CGIT_REPO")
	if dir == "" {
		t.Skip("set NAKOVA_CGIT_REPO for cache response parity")
	}
	l, err := git.Load()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	r, err := l.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	config := Config{BaseURL: "https://git.example", Repositories: []Repository{{Name: "cgit", Source: r}}}
	cached, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	config.DisableCache = true
	uncached, err := New(config)
	if err != nil {
		t.Fatal(err)
	}
	routes := []string{"/", "/r/cgit/summary", "/r/cgit/refs", "/r/cgit/tag?name=v1.3.1", "/r/cgit/tree", "/r/cgit/file?path=cgit.c", "/r/cgit/log", "/r/cgit/log?path=cgit.c", "/r/cgit/log?path=filters%2Femail-libravatar.lua&follow=1", "/r/cgit/commit", "/r/cgit/diff?view=side", "/r/cgit/diff?view=stat", "/r/cgit/blame?path=cgit.c", "/r/cgit/atom", "/r/cgit/rawdiff", "/r/cgit/patch", "/r/cgit/snapshot", "/r/cgit/snapshot?format=zip"}
	for _, palette := range []string{"server", "catppuccin-light", "neon-retro-noir"} {
		for _, route := range routes {
			want := withTheme(uncached, route, palette)
			expectStatus(t, want, 200)
			for repeat := 0; repeat < 2; repeat++ {
				got := withTheme(cached, route, palette)
				expectStatus(t, got, 200)
				if !bytes.Equal(got.Body.Bytes(), want.Body.Bytes()) || got.Header().Get("ETag") != want.Header().Get("ETag") {
					t.Fatalf("cache changed %s palette %s", route, palette)
				}
			}
		}
	}
	stats := cached.cache.snapshot()
	if stats.Hits == 0 || stats.Bytes > DefaultCacheBytes || stats.Entries > DefaultCacheEntries {
		t.Fatalf("cache stats: %+v", stats)
	}
	t.Logf("Verified %d routes across three palettes, cold/warm responses and uncached parity; retained %d bytes in %d entries", len(routes), stats.Bytes, stats.Entries)
}
