package web

import (
	"context"
	"io"
	"log/slog"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/littleli/nakova/internal/git"
)

// NAKOVA_BENCH_REPO selects a read-only real repository fixture. Cold/warm
// describe application-cache state; filesystem/libgit2/OS caches are not reset.
func BenchmarkMainRoutes(b *testing.B) {
	dir := os.Getenv("NAKOVA_BENCH_REPO")
	if dir == "" {
		b.Skip("set NAKOVA_BENCH_REPO to the full cgit fixture")
	}
	l, err := git.Load()
	if err != nil {
		b.Fatal(err)
	}
	defer l.Close()
	r, err := l.Open(context.Background(), dir)
	if err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"uncached", "cold", "warm"} {
		b.Run(mode, func(b *testing.B) {
			s, err := New(Config{DisableCache: mode == "uncached", BaseURL: "https://git.example", Repositories: []Repository{{Name: "cgit", Source: r}}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
			if err != nil {
				b.Fatal(err)
			}
			for _, route := range []struct{ name, url string }{
				{"index", "/"}, {"summary", "/r/cgit/summary"}, {"refs", "/r/cgit/refs"}, {"tag", "/r/cgit/tag?name=v1.3.1"},
				{"tree", "/r/cgit/tree"}, {"file", "/r/cgit/file?path=cgit.c"}, {"raw", "/r/cgit/raw?path=cgit.c"},
				{"history", "/r/cgit/log"}, {"file-history", "/r/cgit/log?path=cgit.c"}, {"follow-history", "/r/cgit/log?path=filters%2Femail-libravatar.lua&follow=1"},
				{"commit", "/r/cgit/commit"}, {"diff", "/r/cgit/diff"}, {"side", "/r/cgit/diff?view=side"}, {"stat", "/r/cgit/diff?view=stat"},
				{"blame", "/r/cgit/blame?path=cgit.c"}, {"atom", "/r/cgit/atom"}, {"rawdiff", "/r/cgit/rawdiff"}, {"patch", "/r/cgit/patch"},
				{"tar-gz", "/r/cgit/snapshot"}, {"zip", "/r/cgit/snapshot?format=zip"},
			} {
				b.Run(route.name, func(b *testing.B) {
					req := httptest.NewRequest("GET", route.url, nil)
					// Validate outside timing rather than benchmarking failures/skips.
					w := httptest.NewRecorder()
					s.ServeHTTP(w, req.Clone(context.Background()))
					if w.Code != 200 {
						b.Fatalf("%s: %d %s", route.url, w.Code, w.Body.String())
					}
					b.ReportAllocs()
					b.ResetTimer()
					for i := 0; i < b.N; i++ {
						if mode == "cold" {
							b.StopTimer()
							s.cache.mu.Lock()
							clear(s.cache.entries)
							s.cache.lru.Init()
							s.cache.used = 0
							s.cache.mu.Unlock()
							b.StartTimer()
						}
						w := httptest.NewRecorder()
						s.ServeHTTP(w, req.Clone(context.Background()))
						if w.Code != 200 {
							b.Fatalf("status %d", w.Code)
						}
					}
				})
			}
		})
	}
}
