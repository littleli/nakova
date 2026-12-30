package web

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"fmt"
	"io"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func TestHistoryPagination(t *testing.T) {
	f := site(t)
	for i := 0; i < 53; i++ {
		f.command("commit", "--allow-empty", "-m", fmt.Sprintf("History %02d", i))
	}
	s := f.server(Config{})
	w := request(s, "GET", "/r/demo/log")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "History 52") || !strings.Contains(w.Body.String(), "Older commits") {
		t.Fatal("first history page missing")
	}
	var next string
	for _, m := range hrefPattern.FindAllStringSubmatch(w.Body.String(), -1) {
		u, _ := url.Parse(strings.ReplaceAll(m[1], "&amp;", "&"))
		if u.Path == "/r/demo/log" && u.Query().Get("offset") == "50" {
			next = u.String()
			break
		}
	}
	if next == "" {
		t.Fatal("missing pagination URL")
	}
	u, _ := url.Parse(next)
	pinned := u.Query().Get("ref")
	if pinned != f.command("rev-parse", "HEAD") {
		t.Fatal("page not pinned")
	}
	f.command("commit", "--allow-empty", "-m", "New after pagination")
	w = request(s, "GET", next)
	expectStatus(t, w, 200)
	if strings.Contains(w.Body.String(), "New after pagination") || !strings.Contains(w.Body.String(), "Initial") || !strings.Contains(w.Body.String(), "Newer commits") {
		t.Fatal("pagination changed snapshot or lost old commits")
	}
	for _, query := range []string{"offset=-1", "offset=100001", "offset=no", "offset=1&offset=2"} {
		expectStatus(t, request(s, "GET", "/r/demo/log?"+query), 400)
	}
}

func TestCommitAndDiff(t *testing.T) {
	f := site(t)
	s := f.server(Config{})
	root := f.command("rev-list", "--max-parents=0", "HEAD")
	w := request(s, "GET", browseURL("demo", "commit", root, ""))
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "Root commit") || !strings.Contains(w.Body.String(), "Empty tree") || !strings.Contains(w.Body.String(), "Web test") {
		t.Fatal("root metadata missing")
	}
	if err := os.WriteFile(filepath.Join(f.path, "README.md"), []byte("new <img onerror=alert(1)>\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.command("add", "README.md")
	f.command("commit", "-m", "Commit <script>\n\nFull body")
	w = request(s, "GET", "/r/demo/commit")
	expectStatus(t, w, 200)
	body := w.Body.String()
	for _, part := range []string{"Commit &lt;script&gt;", "Full body", "new &lt;img onerror=alert(1)&gt;", "addition", "deletion", "Before", "After"} {
		if !strings.Contains(body, part) {
			t.Fatalf("commit view lacks %q", part)
		}
	}
	if strings.Contains(body, "<img onerror=") {
		t.Fatal("diff source was not escaped")
	}
	w = request(s, "GET", "/r/demo/diff?from=HEAD%5E")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "README.md") {
		t.Fatal("comparison missing changed file")
	}
	w = request(s, "GET", "/r/demo/diff?from=HEAD")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "No changes.") {
		t.Fatal("same commit should have empty diff")
	}
	w = request(s, "GET", "/r/demo/diff?path=missing")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "No changes.") {
		t.Fatal("path filter ignored")
	}
	for _, query := range []string{"parent=0", "parent=2", "parent=no", "path=README.md"} {
		expectStatus(t, request(s, "GET", "/r/demo/commit?"+query), 400)
	}
	f.command("checkout", "-b", "side")
	if err := os.WriteFile(filepath.Join(f.path, "side.txt"), []byte("side\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.command("add", "side.txt")
	f.command("commit", "-m", "Side change")
	f.command("checkout", "main")
	f.command("merge", "--no-ff", "side", "-m", "Merge side")
	w = request(s, "GET", "/r/demo/commit?parent=2")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "Parent 2") || !strings.Contains(w.Body.String(), "Merge side") {
		t.Fatal("merge parent selection missing")
	}
	link := findLink(t, w.Body.String(), "diff", "")
	u, _ := url.Parse(link)
	secondParent := f.command("rev-parse", "HEAD^2")
	if u.Query().Get("from") != secondParent {
		t.Fatal("Diff tab discarded selected merge parent")
	}
	w = request(s, "GET", withQuery(browseURL("demo", "diff", "HEAD", "README.md"), "from", secondParent))
	expectStatus(t, w, 200)
	u, _ = url.Parse(findLink(t, w.Body.String(), "diff", "README.md"))
	if u.Query().Get("from") != secondParent {
		t.Fatal("Diff tab discarded comparison base or path")
	}
	form := regexp.MustCompile(`(?s)<form class="ref-form".*?</form>`).FindString(w.Body.String())
	if !strings.Contains(form, `name="from" value="`+secondParent+`"`) {
		t.Fatal("revision form discarded explicit comparison base")
	}
}

func TestSnapshots(t *testing.T) {
	f := site(t)
	s := f.server(Config{})
	// An oversized object must fail before any archive headers or bytes escape.
	w := request(s, "GET", "/r/demo/snapshot?format=zip")
	expectStatus(t, w, 413)
	if strings.Contains(w.Header().Get("Content-Type"), "zip") || w.Header().Get("Content-Disposition") != "" {
		t.Fatal("failed snapshot sent download headers")
	}
	f.command("rm", "blob-limit.bin")
	f.command("commit", "-m", "Small snapshot")
	for _, format := range []string{"zip", "tar.gz"} {
		t.Run(format, func(t *testing.T) {
			w := request(s, "GET", "/r/demo/snapshot?format="+format)
			expectStatus(t, w, 200)
			if !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment;") {
				t.Fatal("snapshot is not a download")
			}
			found := false
			if format == "zip" {
				z, err := zip.NewReader(bytes.NewReader(w.Body.Bytes()), int64(w.Body.Len()))
				if err != nil {
					t.Fatal(err)
				}
				for _, file := range z.File {
					if strings.HasSuffix(file.Name, "/README.md") {
						rd, err := file.Open()
						if err != nil {
							t.Fatal(err)
						}
						data, err := io.ReadAll(rd)
						rd.Close()
						if err != nil {
							t.Fatal(err)
						}
						found = bytes.Contains(data, []byte("hello <script>"))
					}
				}
			} else {
				gz, err := gzip.NewReader(bytes.NewReader(w.Body.Bytes()))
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
					if strings.HasSuffix(h.Name, "/README.md") {
						data, err := io.ReadAll(tr)
						if err != nil {
							t.Fatal(err)
						}
						found = bytes.Contains(data, []byte("hello <script>"))
					}
				}
			}
			if !found {
				t.Fatal("snapshot does not contain committed README bytes")
			}
			requestURL := "/r/demo/snapshot?format=" + format
			conditional := httptest.NewRequest("GET", requestURL, nil)
			conditional.Header.Set("If-None-Match", w.Header().Get("ETag"))
			cached := httptest.NewRecorder()
			s.ServeHTTP(cached, conditional)
			expectStatus(t, cached, 304)
			if cached.Body.Len() != 0 {
				t.Fatal("conditional snapshot returned a body")
			}
			// Clients holding the pre-fix, commit-only validator need new bytes.
			conditional = httptest.NewRequest("GET", requestURL, nil)
			conditional.Header.Set("If-None-Match", `"snapshot-`+f.command("rev-parse", "HEAD")+`-`+format+`"`)
			fresh := httptest.NewRecorder()
			s.ServeHTTP(fresh, conditional)
			expectStatus(t, fresh, 200)
			if !bytes.Equal(fresh.Body.Bytes(), w.Body.Bytes()) {
				t.Fatal("snapshot bytes changed between identical requests")
			}
		})
	}
	for _, q := range []string{"format=rar", "path=docs", "format=zip&format=zip"} {
		expectStatus(t, request(s, "GET", "/r/demo/snapshot?"+q), 400)
	}
}

func TestShallowViews(t *testing.T) {
	f := site(t)
	dest := t.TempDir() + "/shallow"
	f.command("clone", "--depth=1", "file://"+f.path, dest)
	repo, err := f.lib.Open(context.Background(), dest)
	if err != nil {
		t.Fatal(err)
	}
	f.repo.Source = repo
	s := f.server(Config{})
	w := request(s, "GET", "/r/demo/commit")
	expectStatus(t, w, 200)
	if strings.Contains(w.Body.String(), "Root commit") || !strings.Contains(w.Body.String(), "shallow history boundary") {
		t.Fatal("shallow boundary mislabeled as root")
	}
	expectStatus(t, request(s, "GET", findLink(t, w.Body.String(), "diff", "")), 409)
	w = request(s, "GET", "/r/demo/diff")
	expectStatus(t, w, 409)
	if !strings.Contains(w.Body.String(), `name="from"`) {
		t.Fatal("shallow comparison needs a usable revision form")
	}
	expectStatus(t, request(s, "GET", "/r/demo/diff?from=HEAD"), 200)
	w = request(s, "GET", "/r/demo/log")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "shallow boundary") {
		t.Fatal("history truncation not explained")
	}
	for _, target := range []string{"/r/demo/log?path=README.md", "/r/demo/log?path=README.md&follow=1", "/r/demo/log?path=docs"} {
		w = request(s, "GET", target)
		expectStatus(t, w, 200)
		if !strings.Contains(w.Body.String(), "shallow boundary") {
			t.Fatalf("filtered boundary not explained: %s", target)
		}
	}
}
