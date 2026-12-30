package web

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/littleli/nakova/themes"
)

func TestRepositoryOverviewAndThemes(t *testing.T) {
	f := site(t)
	f.repo.CloneURL = "https://example.invalid/demo.git"
	s := f.server(Config{ThemeDir: "../../examples/theme"})
	if !strings.Contains(request(s, "GET", "/").Body.String(), `href="/r/demo/summary"`) {
		t.Fatal("index does not open summary")
	}
	palettes := []string{"server", "default"}
	for _, theme := range themes.Catalog() {
		palettes = append(palettes, theme.ID)
	}
	for _, palette := range palettes {
		for _, route := range []string{"/r/demo/", "/r/demo/summary", "/r/demo/refs", "/r/demo/tag?name=v1", "/r/demo/about"} {
			w := withTheme(s, route, palette)
			expectStatus(t, w, 200)
			body := w.Body.String()
			for _, want := range []string{"A small source archive", "A &lt;small&gt; repository", `value="` + palette + `" selected`, "https://example.invalid/demo.git"} {
				if !strings.Contains(body, want) {
					t.Fatalf("%s %s missing %s", route, palette, want)
				}
			}
			if strings.Contains(body, "<script>") || strings.Contains(body, "<small> repository") {
				t.Fatal("unescaped repository content")
			}
			if w.Header().Get("Cache-Control") != "private, no-cache" || !strings.Contains(w.Header().Get("Vary"), "Cookie") {
				t.Fatal("theme isolation headers missing")
			}
		}
	}
	for _, route := range []string{"summary", "refs", "about", "tag?name=v1"} {
		w := request(s, "HEAD", "/r/demo/"+route)
		expectStatus(t, w, 200)
		if w.Body.Len() != 0 || w.Header().Get("Content-Length") == "0" {
			t.Fatal("HEAD semantics lost")
		}
	}
	for _, target := range []string{"/r/demo/summary?path=docs", "/r/demo/refs?offset=-1", "/r/demo/refs?offset=0&offset=1", "/r/demo/tag", "/r/demo/tag?name=v1&name=v1", "/r/demo/tag?name=v1&ref=main", "/r/demo/about?unexpected=x"} {
		expectStatus(t, request(s, "GET", target), 400)
	}
	expectStatus(t, request(s, "GET", "/r/demo/tag?name=missing"), 404)
	// A detached HEAD still supplies recent commits and committed About data.
	f.command("checkout", "--detach", f.id)
	expectStatus(t, request(s, "GET", "/r/demo/summary"), 200)
}

func TestTagViews(t *testing.T) {
	f := site(t)
	f.command("tag", "same", f.id)
	f.command("branch", "same", "HEAD~1")
	f.command("tag", "-a", "nested", "-m", "Outer <script>message</script>", "v1")
	f.command("tag", "blob", f.command("rev-parse", "HEAD:README.md"))
	f.command("tag", "-a", "tree-tag", "-m", "Tree tag", f.command("rev-parse", "HEAD^{tree}"))
	// Historical annotations can lack a tagger header. Construct this raw
	// fixture explicitly; modern Git fsck rejects creating it normally.
	rawTag := filepath.Join(t.TempDir(), "tag-object")
	if err := os.WriteFile(rawTag, []byte("object "+f.id+"\ntype commit\ntag no-tagger\n\nNo tagger\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.command("update-ref", "refs/tags/no-tagger", f.command("hash-object", "--literally", "-t", "tag", "-w", rawTag))
	s := f.server(Config{})
	for _, tc := range []struct {
		name, kind, message string
		commit              bool
	}{
		{"same", "Lightweight tag", "", true}, {"v1", "Annotated tag", "Version one", true},
		{"nested", "Annotated tag", "Outer &lt;script&gt;message&lt;/script&gt;", true},
		{"blob", "Lightweight tag", "points to a blob", false}, {"tree-tag", "Annotated tag", "points to a tree", false},
		{"no-tagger", "Annotated tag", "No tagger", true},
	} {
		w := request(s, "GET", "/r/demo/tag?name="+url.QueryEscape(tc.name))
		expectStatus(t, w, 200)
		body := w.Body.String()
		if !strings.Contains(body, tc.kind) || !strings.Contains(body, tc.message) {
			t.Fatalf("%s: %s", tc.name, body)
		}
		if strings.Contains(body, "/snapshot?") != tc.commit {
			t.Fatalf("%s: wrong snapshots", tc.name)
		}
		if strings.Contains(body, "<script>") {
			t.Fatal("unsafe tag message")
		}
		if tc.name == "same" && !strings.Contains(body, f.id) {
			t.Fatal("tag lookup chose same-named branch")
		}
		if tc.name == "no-tagger" && strings.Contains(body, "1970-") {
			t.Fatal("fabricated tagger date")
		}
	}
	refs := request(s, "GET", "/r/demo/refs").Body.String()
	if !strings.Contains(refs, "name=tree-tag") || !strings.Contains(refs, "name=blob") {
		t.Fatal("non-commit tags missing")
	}
}

func TestReferencePagination(t *testing.T) {
	f := site(t)
	for i := 0; i < 55; i++ {
		f.command("tag", fmt.Sprintf("release-%02d", i), f.id)
	}
	s := f.server(Config{})
	first := request(s, "GET", "/r/demo/refs")
	expectStatus(t, first, 200)
	next := ""
	for _, match := range hrefPattern.FindAllStringSubmatch(first.Body.String(), -1) {
		u, _ := url.Parse(html.UnescapeString(match[1]))
		if u.Query().Get("offset") != "" {
			next = u.String()
			break
		}
	}
	if next == "" {
		t.Fatal("missing next refs page")
	}
	second := request(s, "GET", next)
	expectStatus(t, second, 200)
	if !strings.Contains(second.Body.String(), "name=release-54") || strings.Contains(first.Body.String(), "name=release-54") {
		t.Fatal("reference page boundary")
	}
	if !strings.Contains(second.Body.String(), `rel="prev"`) || strings.Contains(second.Body.String(), `rel="next"`) {
		t.Fatal("reference navigation")
	}
	// Summary includes ten tags, and does not inherit the refs page size.
	body := request(s, "GET", "/r/demo/summary").Body.String()
	if strings.Count(body, `href="/r/demo/tag?name=`) != 10 {
		t.Fatal("summary tag bound")
	}
}

func TestAboutCommittedMarkdown(t *testing.T) {
	f := site(t)
	readme := "# Documentation\n\n**Welcome**. [file](docs/a+b%20%3F%23%25%26.txt#L1) [directory](docs)\n\n![Image](https://tracker.invalid/image.png) [after](README.md)\n\n<script>alert(1)</script>\n\n[bad](javascript:alert%281%29) [outside](../../secret) [external](https://example.invalid/)\n"
	if err := os.WriteFile(filepath.Join(f.path, "README.md"), []byte(readme), 0644); err != nil {
		t.Fatal(err)
	}
	f.command("add", "README.md")
	f.command("commit", "-m", "Documentation")
	id := f.command("rev-parse", "HEAD")
	// Dirty worktree contents must never enter About.
	if err := os.WriteFile(filepath.Join(f.path, "README.md"), []byte("WORKTREE SECRET"), 0644); err != nil {
		t.Fatal(err)
	}
	s := f.server(Config{})
	w := request(s, "GET", "/r/demo/about")
	expectStatus(t, w, 200)
	body := w.Body.String()
	for _, want := range []string{`<h1 id="documentation">Documentation</h1>`, "<strong>Welcome</strong>", html.EscapeString(browseURL("demo", "file", id, "docs/a+b ?#%&.txt") + "#L1"), html.EscapeString(browseURL("demo", "tree", id, "docs")), html.EscapeString(browseURL("demo", "file", id, "README.md")), `href="https://example.invalid/"`} {
		if !strings.Contains(body, want) {
			t.Fatalf("missing %q: %s", want, body)
		}
	}
	for _, bad := range []string{"WORKTREE SECRET", "<script>", "javascript:", "tracker.invalid", "../../secret", "<img"} {
		if strings.Contains(body, bad) {
			t.Fatalf("About leaked %s", bad)
		}
	}
	old := request(s, "GET", "/r/demo/about?ref="+f.id)
	expectStatus(t, old, 200)
	if strings.Contains(old.Body.String(), "<strong>Welcome</strong>") {
		t.Fatal("About ignored selected revision")
	}
	// A committed symlink is never used as the README body.
	if err := os.Remove(filepath.Join(f.path, "README.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("outside-secret", filepath.Join(f.path, "README.md")); err != nil {
		t.Fatal(err)
	}
	f.command("add", "README.md")
	f.command("commit", "-m", "Symlink README")
	w = request(s, "GET", "/r/demo/about")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "No README is available") {
		t.Fatal("About followed symlink")
	}
}

func TestEmptyRepositoryOverview(t *testing.T) {
	f := site(t)
	empty := t.TempDir()
	f.command("init", "--bare", "--template=", "--initial-branch=main", empty)
	r, err := f.lib.Open(context.Background(), empty)
	if err != nil {
		t.Fatal(err)
	}
	f.repo.Source = r
	s := f.server(Config{})
	for _, route := range []string{"summary", "refs", "about"} {
		w := request(s, "GET", "/r/demo/"+route)
		expectStatus(t, w, 200)
		if strings.Contains(w.Body.String(), "/snapshot?") {
			t.Fatal("empty repository offers snapshot")
		}
	}
}

func TestAboutFallbackAndLimits(t *testing.T) {
	f := site(t)
	f.command("rm", "README.md")
	if err := os.WriteFile(filepath.Join(f.path, "README.txt"), []byte("plain <script>text</script>\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.command("add", ".")
	f.command("commit", "-m", "Plain README")
	s := f.server(Config{})
	w := request(s, "GET", "/r/demo/about")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "plain &lt;script&gt;text&lt;/script&gt;") {
		t.Fatal("plain README missing or unescaped")
	}
	for _, tc := range []struct {
		name   string
		data   []byte
		status int
		notice string
	}{
		{"binary", []byte{0, 255, 1}, 200, "binary or non-UTF-8"},
		{"oversized", []byte(strings.Repeat("x", MaxDisplayBytes+1)), 200, "exceeds the About preview limit"},
		{"line-limit", []byte(strings.Repeat("\n", MaxDisplayLines)), 200, ""},
		{"too-many-lines", []byte(strings.Repeat("\n", MaxDisplayLines) + "x"), 200, "exceeds the About preview limit"},
		{"too-many-links", []byte(strings.Repeat("[link](README.txt)\n\n", 257)), 413, "browsing size limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(filepath.Join(f.path, "README.md"), tc.data, 0644); err != nil {
				t.Fatal(err)
			}
			f.command("add", "README.md")
			f.command("commit", "-m", tc.name)
			w := request(s, "GET", "/r/demo/about")
			expectStatus(t, w, tc.status)
			if !strings.Contains(w.Body.String(), tc.notice) {
				t.Fatalf("missing notice %s", tc.notice)
			}
			if tc.notice == "" && strings.Contains(w.Body.String(), "exceeds the About preview limit") {
				t.Fatal("exact line limit rejected")
			}
		})
	}
}
