//go:build highlight

package web

import (
	"context"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/littleli/nakova/themes"
)

func TestSyntaxHighlighting(t *testing.T) {
	f := site(t)
	code := "package example\n\n/* multi-line\n<script>alert(1)</script> */\nvar text = `raw\nstring`\nfunc Value() int { return 42 }\n"
	if err := os.WriteFile(filepath.Join(f.path, "sample.go"), []byte(code), 0644); err != nil {
		t.Fatal(err)
	}
	f.command("add", "sample.go")
	f.command("commit", "-m", "Source sample")
	s := f.server(Config{Highlight: true, ThemeDir: "../../examples/theme"})
	palettes := []string{"server", "default"}
	for _, theme := range themes.Catalog() {
		palettes = append(palettes, theme.ID)
	}
	want := strings.Split(strings.TrimSuffix(code, "\n"), "\n")
	check := func(target, palette string) {
		t.Helper()
		w := withTheme(s, target, palette)
		expectStatus(t, w, 200)
		body := w.Body.String()
		if strings.Contains(body, "<script>") || strings.Contains(body, "style=") {
			t.Fatal("unsafe highlighting markup")
		}
		rows := regexp.MustCompile(`(?s)<td class="line-content"><pre>(.*?)</pre></td>`).FindAllStringSubmatch(body, -1)
		if len(rows) != len(want) {
			t.Fatalf("highlight changed line count: %d != %d", len(rows), len(want))
		}
		for i, m := range rows {
			text := html.UnescapeString(auditTags.ReplaceAllString(m[1], ""))
			if text != want[i] {
				t.Fatalf("highlight changed source line %d: %q", i+1, text)
			}
		}
		if !strings.Contains(body, `value="`+palette+`" selected`) {
			t.Fatal("highlight lost theme")
		}
		if strings.Contains(target, "highlight=0") {
			if strings.Contains(body, `class="syn-`) {
				t.Fatal("plain mode still colored")
			}
		} else if !strings.Contains(body, `class="syn-keyword"`) {
			t.Fatal("no keyword highlighting")
		}
	}
	for _, palette := range palettes {
		check("/r/demo/file?path=sample.go", palette)
		check("/r/demo/blame?path=sample.go", palette)
		check("/r/demo/file?path=sample.go&highlight=0", palette)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, ok := highlightSource(ctx, "sample.go", want); ok {
		t.Fatal("highlight ignored cancellation")
	}
	if _, ok := highlightSource(context.Background(), "sample.go", []string{strings.Repeat("x", MaxHighlightBytes+1)}); ok {
		t.Fatal("highlight ignored size bound")
	}
	// Visitors choose presentation independently; lexer state is request-local.
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			for n := 0; n < 5; n++ {
				target := "/r/demo/file?path=sample.go"
				if i%2 == 0 {
					target += "&highlight=0"
				}
				w := withTheme(s, target, palettes[i%len(palettes)])
				if w.Code != 200 || strings.Contains(w.Body.String(), `class="syn-keyword"`) != (i%2 != 0) {
					t.Errorf("concurrent highlight visitor %d: status %d", i, w.Code)
					return
				}
			}
		}(worker)
	}
	wg.Wait()
}
