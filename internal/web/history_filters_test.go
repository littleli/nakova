package web

import (
	"fmt"
	"html"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/littleli/nakova/themes"
)

func historyRowIDs(body string) []string {
	var ids []string
	for _, match := range regexp.MustCompile(`<td class="mono"><a href="[^"]*ref=([a-f0-9]{40})">`).FindAllStringSubmatch(body, -1) {
		ids = append(ids, match[1])
	}
	return ids
}

func TestHistoryFiltersAndPagination(t *testing.T) {
	f := site(t)
	for i := 0; i < 55; i++ {
		if err := os.WriteFile(filepath.Join(f.path, "README.md"), []byte(fmt.Sprintf("Version %d\n", i)), 0644); err != nil {
			t.Fatal(err)
		}
		f.command("add", "README.md")
		f.command("commit", "--author", "Writer <writer@example.invalid>", "-m", fmt.Sprintf("Change %02d\n\nBody <needle>", i))
	}
	tip := f.command("rev-parse", "HEAD")
	base := f.command("rev-parse", "HEAD~55")
	s := f.server(Config{})
	q := url.Values{"ref": {"missing-ignored-by-range"}, "range": {"HEAD~55..HEAD"}, "path": {"README.md"}, "search": {"message"}, "q": {"BODY <needle>"}, "follow": {"1"}, "showmsg": {"1"}}
	w := request(s, "GET", "/r/demo/log?"+q.Encode())
	expectStatus(t, w, 200)
	if len(historyRowIDs(w.Body.String())) != 50 || !strings.Contains(w.Body.String(), "Body &lt;needle&gt;") {
		t.Fatal("wrong filtered rows or expanded message escaping")
	}
	next := ""
	for _, m := range hrefPattern.FindAllStringSubmatch(w.Body.String(), -1) {
		u, _ := url.Parse(html.UnescapeString(m[1]))
		if u.Query().Get("offset") == "50" {
			next = u.String()
			break
		}
	}
	if next == "" {
		t.Fatal("missing next page")
	}
	u, _ := url.Parse(next)
	for key, want := range map[string]string{"ref": tip, "range": base + ".." + tip, "path": "README.md", "search": "message", "q": "BODY <needle>", "follow": "1", "showmsg": "1"} {
		if u.Query().Get(key) != want {
			t.Fatalf("pagination lost %s: %s", key, next)
		}
	}
	f.command("commit", "--allow-empty", "-m", "New BODY <needle> after pagination")
	w = request(s, "GET", next)
	expectStatus(t, w, 200)
	if len(historyRowIDs(w.Body.String())) != 5 || strings.Contains(w.Body.String(), "after pagination") || strings.Contains(w.Body.String(), `rel="next"`) {
		t.Fatal("filtered page moved or wrong page boundary")
	}
	for key, value := range map[string]string{"search": "author", "q": "WRITER@EXAMPLE.INVALID"} {
		q.Set(key, value)
	}
	expectStatus(t, request(s, "GET", "/r/demo/log?"+q.Encode()), 200)
	q.Set("search", "committer")
	q.Set("q", "web@example.invalid")
	w = request(s, "GET", "/r/demo/log?"+q.Encode())
	expectStatus(t, w, 200)
	if len(historyRowIDs(w.Body.String())) == 0 {
		t.Fatal("committer search lost results")
	}
	for _, bad := range []string{"follow=1", "follow=yes&path=README.md", "follow=1&path=docs", "search=invalid", "q=%00", "range=HEAD....HEAD", "range=%00", "range=..HEAD", "showmsg=maybe", "q=a&q=b"} {
		expectStatus(t, request(s, "GET", "/r/demo/log?"+bad), 400)
	}
	for _, target := range []string{"/r/demo/log?path=missing", "/r/demo/log?path=docs", "/r/demo/log?search=author&q=nobody", "/r/demo/log?range=" + tip + ".." + tip} {
		expectStatus(t, request(s, "GET", target), 200)
	}
}

func TestHistoryNavigationAndThemes(t *testing.T) {
	f := site(t)
	s := f.server(Config{ThemeDir: "../../examples/theme"})
	filePath := "docs/a+b ?#%&.txt"
	w := request(s, "GET", browseURL("demo", "file", f.id, filePath))
	expectStatus(t, w, 200)
	logURL := findLink(t, w.Body.String(), "log", filePath)
	u, _ := url.Parse(logURL)
	if u.Query().Get("ref") != f.id {
		t.Fatal("file history is not pinned")
	}
	w = request(s, "GET", "/r/demo/tree")
	if findLink(t, w.Body.String(), "log", "docs") == "" {
		t.Fatal("directory history link missing")
	}
	palettes := []string{"server", "default"}
	for _, theme := range themes.Catalog() {
		palettes = append(palettes, theme.ID)
	}
	for _, palette := range palettes {
		for _, target := range []string{logURL, "/r/demo/log?path=README.md&search=message&q=Initial&follow=1&showmsg=1", "/r/demo/log?path=docs&range=HEAD~1...HEAD"} {
			w := withTheme(s, target, palette)
			expectStatus(t, w, 200)
			for _, want := range []string{`value="` + palette + `" selected`, `class="history-filters"`, "A small source archive"} {
				if !strings.Contains(w.Body.String(), want) {
					t.Fatalf("%s %s lacks %s", palette, target, want)
				}
			}
		}
	}
	// Followed history must link to the filename that existed at each commit.
	f.command("mv", "README.md", "RENAMED.md")
	f.command("commit", "-m", "Rename documentation")
	w = request(s, "GET", "/r/demo/log?path=RENAMED.md&follow=1")
	expectStatus(t, w, 200)
	old := findLink(t, w.Body.String(), "file", "README.md")
	expectStatus(t, request(s, "GET", old), 200)
	if !strings.Contains(w.Body.String(), `class="ref-label"`) {
		t.Fatal("ref decoration missing")
	}
}
