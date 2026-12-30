package web

import (
	"context"
	"encoding/xml"
	"fmt"
	"html"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/littleli/nakova/themes"
)

func TestBlameViewsAndThemes(t *testing.T) {
	f := site(t)
	s := f.server(Config{})
	path := "docs/a+b ?#%&.txt"
	w := request(s, "GET", browseURL("demo", "file", f.id, path))
	expectStatus(t, w, 200)
	blameURL := findLink(t, w.Body.String(), "blame", path)
	w = request(s, "GET", blameURL)
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), `aria-label="Blame"`) || !strings.Contains(w.Body.String(), "special content") {
		t.Fatal("blame view lost source")
	}
	for _, m := range hrefPattern.FindAllStringSubmatch(w.Body.String(), -1) {
		u, _ := url.Parse(html.UnescapeString(m[1]))
		if strings.Contains(u.Path, "/file") {
			expectStatus(t, request(s, "GET", u.RequestURI()), 200)
		}
	}
	palettes := []string{"server", "default"}
	for _, theme := range themes.Catalog() {
		palettes = append(palettes, theme.ID)
	}
	for _, palette := range palettes {
		w := withTheme(s, "/r/demo/blame?path=README.md", palette)
		expectStatus(t, w, 200)
		if !strings.Contains(w.Body.String(), `value="`+palette+`" selected`) || strings.Contains(w.Body.String(), "<script>") {
			t.Fatal("theme or source escaping lost")
		}
	}
	for _, target := range []string{"/r/demo/blame", "/r/demo/blame?highlight=bad&path=README.md"} {
		expectStatus(t, request(s, "GET", target), 400)
	}
	expectStatus(t, request(s, "GET", "/r/demo/blame?path=binary.bin"), 409)
	expectStatus(t, request(s, "GET", "/r/demo/blame?path=blob-limit.bin"), 413)
	expectStatus(t, request(s, "HEAD", blameURL), 200)
}

func TestAtomFeeds(t *testing.T) {
	f := site(t)
	for i := 0; i < 25; i++ {
		f.command("commit", "--allow-empty", "-m", fmt.Sprintf("Entry %02d <&> café\n\n<script>body</script>", i))
	}
	s := f.server(Config{BaseURL: "https://git.example"})
	decode := func(target string) (atomFeed, *httptest.ResponseRecorder) {
		t.Helper()
		w := request(s, "GET", target)
		expectStatus(t, w, 200)
		var feed atomFeed
		if err := xml.Unmarshal(w.Body.Bytes(), &feed); err != nil {
			t.Fatal(err)
		}
		if feed.XMLName.Space != "http://www.w3.org/2005/Atom" || !strings.HasPrefix(w.Header().Get("Content-Type"), "application/atom+xml") {
			t.Fatal("invalid Atom namespace/type")
		}
		for _, link := range feed.Links {
			if !strings.HasPrefix(link.Href, "https://git.example/") {
				t.Fatalf("noncanonical feed URL %s", link.Href)
			}
		}
		return feed, w
	}
	feed, w := decode("/r/demo/atom")
	if feed.Author.Name != "Source <archive>" {
		t.Fatal("feed publisher missing")
	}
	want := strings.Fields(f.command("log", "--date-order", "--format=%H", "-20", "HEAD"))
	if len(feed.Entries) != 20 {
		t.Fatal("feed item bound")
	}
	for i, entry := range feed.Entries {
		if entry.ID != "urn:git:sha1:"+want[i] || !strings.HasPrefix(entry.Link.Href, "https://git.example/r/demo/commit?") || entry.Author.Name != "Web test" || entry.Content.Type != "text" {
			t.Fatalf("entry %d: %+v", i, entry)
		}
	}
	if strings.Contains(w.Body.String(), "<script>") || feed.Entries[0].Content.Text != "Entry 24 <&> café\n\n<script>body</script>\n" {
		t.Fatal("feed text escaped incorrectly")
	}
	head := request(s, "HEAD", "/r/demo/atom")
	expectStatus(t, head, 200)
	if head.Body.Len() != 0 {
		t.Fatal("HEAD returned feed body")
	}
	req := httptest.NewRequest("GET", "/r/demo/atom", nil)
	req.Header.Set("If-None-Match", w.Header().Get("ETag"))
	notModified := httptest.NewRecorder()
	s.ServeHTTP(notModified, req)
	expectStatus(t, notModified, 304)
	for _, target := range []string{"/r/demo/atom?path=README.md", "/r/demo/atom?path=README.md&follow=1", "/r/demo/atom?search=author&q=Web", "/r/demo/atom?search=committer&q=Web", "/r/demo/atom?range=HEAD~5..HEAD", "/r/demo/atom?search=message&q=no-match"} {
		got, _ := decode(target)
		if strings.Contains(target, "range=") && len(got.Entries) != 5 {
			t.Fatal("range feed mismatch")
		}
		if strings.Contains(target, "no-match") && len(got.Entries) != 0 {
			t.Fatal("empty search feed mismatch")
		}
	}
	before := feed.ID
	f.command("commit", "--allow-empty", "-m", "New entry")
	after, newResponse := decode("/r/demo/atom")
	if after.ID != before || after.Entries[0].ID == feed.Entries[0].ID || newResponse.Header().Get("ETag") == w.Header().Get("ETag") {
		t.Fatal("live feed did not advance stably")
	}
	for _, bad := range []string{"follow=yes", "follow=1", "offset=1", "search=bad", "range=..HEAD", "q=x&q=y"} {
		expectStatus(t, request(s, "GET", "/r/demo/atom?"+bad), 400)
	}
	for _, bad := range []string{"ftp://git.example", "https://user:pass@git.example", "https://git.example/prefix", "https://git.example/?q=x"} {
		if _, err := parseBaseURL(bad); err == nil {
			t.Fatalf("accepted base URL %s", bad)
		}
	}
}

func TestEmptyAndShallowFeedsBlame(t *testing.T) {
	f := site(t)
	shallow := t.TempDir() + "/shallow"
	f.command("clone", "--depth=1", "file://"+f.path, shallow)
	r, err := f.lib.Open(context.Background(), shallow)
	if err != nil {
		t.Fatal(err)
	}
	f.repo.Source = r
	s := f.server(Config{})
	w := request(s, "GET", "/r/demo/blame?path=README.md")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "Boundary commit") {
		t.Fatal("shallow blame lost boundary")
	}
	w = request(s, "GET", "/r/demo/atom")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "shallow boundary") {
		t.Fatal("shallow feed not identified")
	}
	empty := t.TempDir()
	f.command("init", "--bare", "--template=", "--initial-branch=main", empty)
	r, err = f.lib.Open(context.Background(), empty)
	if err != nil {
		t.Fatal(err)
	}
	f.repo.Source = r
	s = f.server(Config{})
	w = request(s, "GET", "/r/demo/atom")
	expectStatus(t, w, 200)
	var feed atomFeed
	if err := xml.Unmarshal(w.Body.Bytes(), &feed); err != nil || len(feed.Entries) != 0 || feed.Updated != "1970-01-01T00:00:00Z" {
		t.Fatalf("empty feed: %v %+v", err, feed)
	}
	// Canonical configuration takes precedence over proxy-supplied headers.
	s = f.server(Config{BaseURL: "https://canonical.example"})
	req := httptest.NewRequest("GET", "http://spoof.invalid/r/demo/atom", nil)
	req.Header.Set("X-Forwarded-Host", "other.invalid")
	req.Header.Set("X-Forwarded-Proto", "ftp")
	out := httptest.NewRecorder()
	s.ServeHTTP(out, req)
	expectStatus(t, out, 200)
	if strings.Contains(out.Body.String(), "spoof.invalid") || strings.Contains(out.Body.String(), "other.invalid") {
		t.Fatal("feed trusted proxy headers")
	}
}
