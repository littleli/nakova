package web

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/littleli/nakova/internal/git"
)

type siteFixture struct {
	t        *testing.T
	path, id string
	lib      *git.Library
	repo     Repository
}

func (f *siteFixture) command(args ...string) string {
	f.t.Helper()
	return strings.TrimSpace(f.commandOutput(args...))
}

func (f *siteFixture) commandOutput(args ...string) string {
	f.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", f.path}, args...)...)
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") {
			cmd.Env = append(cmd.Env, v)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0")
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func site(t *testing.T) *siteFixture {
	t.Helper()
	f := &siteFixture{t: t, path: t.TempDir()}
	f.command("init", "--template=", "--initial-branch=main", "--object-format=sha1")
	f.command("config", "user.name", "Web test")
	f.command("config", "user.email", "web@example.invalid")
	f.command("config", "commit.gpgsign", "false")
	f.command("config", "tag.gpgsign", "false")
	files := map[string][]byte{
		"README.md":              []byte("hello <script>alert('source')</script>\n\nlast line"),
		"docs/a+b ?#%&.txt":      []byte("special content\n"),
		"tab\tand\nnewline.txt":  []byte("odd path\n"),
		"žluťoučký.txt":          []byte("unicode\n"),
		"windows.txt":            []byte("first\r\nsecond\r\n"),
		"<img onerror=alert(1)>": []byte("escaped filename\n"),
		"binary.bin":             {0, 255, 1, 0, 10}, "nonutf8": {255, 254, 253}, "empty": {},
		"preview-limit.txt":  bytes.Repeat([]byte("x"), MaxDisplayBytes+1),
		"line-limit.txt":     bytes.Repeat([]byte("\n"), MaxDisplayLines),
		"too-many-lines.txt": append(bytes.Repeat([]byte("\n"), MaxDisplayLines), byte('x')),
		"blob-limit.bin":     make([]byte, git.MaxBlobBytes+1),
	}
	for p, data := range files {
		full := filepath.Join(f.path, p)
		if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, data, 0644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("../../outside-secret", filepath.Join(f.path, "link")); err != nil {
		t.Fatal(err)
	}
	f.command("add", ".")
	f.command("commit", "-m", "Initial")
	f.id = f.command("rev-parse", "HEAD")
	f.command("branch", "feature/a+b")
	f.command("tag", "-a", "v1", "-m", "Version one")
	f.command("update-index", "--add", "--cacheinfo", "160000,"+f.id+",submodule")
	f.command("commit", "-m", "Gitlink")
	f.id = f.command("rev-parse", "HEAD")
	l, err := git.Load()
	if err != nil {
		t.Fatal(err)
	}
	f.lib = l
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	})
	r, err := l.Open(context.Background(), f.path)
	if err != nil {
		t.Fatal(err)
	}
	f.repo = Repository{Name: "demo", Description: "A <small> repository", Source: r}
	return f
}

func (f *siteFixture) server(cfg Config) *Server {
	f.t.Helper()
	cfg.Repositories = []Repository{f.repo}
	cfg.Title = "Source <archive>"
	cfg.Logger = slog.New(slog.NewTextHandler(io.Discard, nil))
	s, err := New(cfg)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

func request(s http.Handler, method, target string) *httptest.ResponseRecorder {
	w := httptest.NewRecorder()
	s.ServeHTTP(w, httptest.NewRequest(method, target, nil))
	return w
}
func expectStatus(t *testing.T, w *httptest.ResponseRecorder, status int) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("status %d, want %d: %s", w.Code, status, w.Body.String())
	}
}

var hrefPattern = regexp.MustCompile(`href="([^"]*)"`)

func findLink(t *testing.T, body, kind, p string) string {
	t.Helper()
	for _, match := range hrefPattern.FindAllStringSubmatch(body, -1) {
		link := html.UnescapeString(match[1])
		u, err := url.Parse(link)
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(u.Path, "/"+kind) && u.Query().Get("path") == p {
			return link
		}
	}
	t.Fatalf("no %s link to %q", kind, p)
	return ""
}

func TestBrowseAndDownload(t *testing.T) {
	f := site(t)
	s := f.server(Config{})
	w := request(s, "GET", "/")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "A &lt;small&gt; repository") || !strings.Contains(w.Body.String(), "Source &lt;archive&gt;") {
		t.Fatal("index content was not escaped")
	}
	w = request(s, "GET", "/r/demo/tree")
	expectStatus(t, w, 200)
	root := w.Body.String()
	if strings.Contains(root, "<img onerror=") || !strings.Contains(root, "&lt;img onerror=") || !strings.Contains(root, "submodule") {
		t.Fatal("tree did not preserve escaped names or gitlinks")
	}
	dirURL := findLink(t, root, "tree", "docs")
	u, _ := url.Parse(dirURL)
	if u.Query().Get("ref") != f.id {
		t.Fatal("directory link is not pinned to the resolved commit")
	}
	w = request(s, "GET", dirURL)
	expectStatus(t, w, 200)
	fileURL := findLink(t, w.Body.String(), "file", "docs/a+b ?#%&.txt")
	w = request(s, "GET", fileURL)
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "special content") {
		t.Fatal("special path did not round-trip")
	}
	for _, name := range []string{"README.md", "tab\tand\nnewline.txt", "žluťoučký.txt", "windows.txt", "<img onerror=alert(1)>", "binary.bin", "empty", "link", "nonutf8"} {
		fileURL := findLink(t, root, "file", name)
		w = request(s, "GET", fileURL)
		expectStatus(t, w, 200)
		if strings.Contains(w.Body.String(), "<script>alert('source')</script>") {
			t.Fatal("source HTML executed as markup")
		}
		rawURL := findLink(t, w.Body.String(), "raw", name)
		raw := request(s, "GET", rawURL)
		expectStatus(t, raw, 200)
		cmd := exec.Command("git", "-C", f.path, "show", f.id+":"+name)
		want, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(raw.Body.Bytes(), want) {
			t.Fatalf("raw content mismatch for %q", name)
		}
		if raw.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(raw.Header().Get("Content-Disposition"), "attachment;") {
			t.Fatal("raw content must be a download")
		}
		if name == "README.md" && !strings.Contains(w.Body.String(), `id="L3"`) {
			t.Fatal("line anchors missing")
		}
		if name == "windows.txt" && (strings.ContainsRune(w.Body.String(), '\r') || !strings.Contains(w.Body.String(), `id="L2"`) || strings.Contains(w.Body.String(), `id="L3"`)) {
			t.Fatal("CRLF file display did not preserve two lines")
		}
		if name == "binary.bin" && !strings.Contains(w.Body.String(), "Binary or non-UTF-8") {
			t.Fatal("binary preview missing")
		}
		if name == "empty" && !strings.Contains(w.Body.String(), "file is empty") {
			t.Fatal("empty-file view missing")
		}
		if name == "link" && !strings.Contains(w.Body.String(), "../../outside-secret") {
			t.Fatal("symlink was followed instead of showing the Git blob")
		}
	}
	// Previously rendered links keep pointing at the same content after a push.
	if err := os.WriteFile(filepath.Join(f.path, "README.md"), []byte("changed branch\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.command("add", "README.md")
	f.command("commit", "-m", "Advance branch")
	w = request(s, "GET", findLink(t, root, "file", "README.md"))
	expectStatus(t, w, 200)
	if strings.Contains(w.Body.String(), "changed branch") {
		t.Fatal("pinned navigation moved with branch")
	}
	w = request(s, "GET", browseURL("demo", "file", "main", "README.md"))
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "changed branch") {
		t.Fatal("explicit branch did not refresh")
	}
}

func TestHTTPBehavior(t *testing.T) {
	f := site(t)
	s := f.server(Config{})
	cases := []struct {
		method, target string
		status         int
	}{
		{"POST", "/", 405}, {"GET", "/unknown", 404}, {"GET", "/r/missing/tree", 404},
		{"GET", "/r/demo/tree?ref=missing", 404}, {"GET", "/r/demo/tree?path=missing", 404},
		{"GET", "/r/demo/tree?path=README.md", 404}, {"GET", "/r/demo/file?path=docs", 404},
		{"GET", "/r/demo/file?path=submodule", 404}, {"GET", "/r/demo/raw?path=.git/config", 404},
		{"GET", "/r/demo/tree?path=../README.md", 400}, {"GET", "/r/demo/tree?path=/etc/passwd", 400},
		{"GET", "/r/demo/tree?path=a//b", 400}, {"GET", "/r/demo/tree?path=a/", 400},
		{"GET", "/r/demo/tree?ref=HEAD%00other", 400}, {"GET", "/r/demo/tree?path=%00", 400},
		{"GET", "/r/demo/tree?ref=HEAD&ref=main", 400}, {"GET", "/r/demo/tree?path=%zz", 400},
		{"GET", "/r/demo/tree?unknown=x", 400}, {"GET", "/r/demo/file", 400},
		{"GET", "/r/demo/file?path=blob-limit.bin", 413}, {"GET", "/assets/theme.css", 404},
	}
	for _, tc := range cases {
		t.Run(tc.method+tc.target, func(t *testing.T) {
			w := request(s, tc.method, tc.target)
			expectStatus(t, w, tc.status)
			if strings.Contains(w.Body.String(), f.path) || strings.Contains(w.Body.String(), "libgit2") {
				t.Fatal("internal error details exposed")
			}
		})
	}
	get := request(s, "GET", "/r/demo/file?path=README.md")
	head := request(s, "HEAD", "/r/demo/file?path=README.md")
	expectStatus(t, head, 200)
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != get.Header().Get("Content-Length") {
		t.Fatal("incorrect HEAD response")
	}
	if get.Header().Get("X-Content-Type-Options") != "nosniff" || !strings.Contains(get.Header().Get("Content-Security-Policy"), "default-src 'none'") {
		t.Fatal("response protection headers missing")
	}
	post := request(s, "POST", "/")
	if post.Header().Get("Allow") != "GET, HEAD" {
		t.Fatal("Allow header missing")
	}
	rawURL := browseURL("demo", "raw", f.id, "README.md")
	raw := request(s, "GET", rawURL)
	r := httptest.NewRequest("GET", rawURL, nil)
	r.Header.Set("If-None-Match", raw.Header().Get("ETag"))
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	expectStatus(t, w, 304)
	if w.Body.Len() != 0 {
		t.Fatal("304 body")
	}
	r = httptest.NewRequest("GET", rawURL, nil)
	r.Header.Set("Range", "bytes=0-4")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	expectStatus(t, w, 206)
	if w.Body.String() != "hello" {
		t.Fatal("range response")
	}
	for _, name := range []string{"preview-limit.txt", "too-many-lines.txt"} {
		w = request(s, "GET", browseURL("demo", "file", "HEAD", name))
		expectStatus(t, w, 200)
		if !strings.Contains(w.Body.String(), "too large to display") || strings.Contains(w.Body.String(), `id="L1"`) {
			t.Fatalf("display limit %s", name)
		}
	}
	w = request(s, "GET", browseURL("demo", "file", "HEAD", "line-limit.txt"))
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), `id="L10000"`) {
		t.Fatal("exact line limit should display")
	}
	for _, ref := range []string{"feature/a+b", "v1"} {
		expectStatus(t, request(s, "GET", browseURL("demo", "tree", ref, "")), 200)
	}
}

func TestThemeOverrides(t *testing.T) {
	f := site(t)
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "brand.html"), []byte(`{{define "header"}}<header>Custom {{.SiteTitle}}</header>{{end}}`), 0644); err != nil {
		t.Fatal(err)
	}
	css := []byte(":root { --link: red; }")
	if err := os.WriteFile(filepath.Join(dir, "style.css"), css, 0644); err != nil {
		t.Fatal(err)
	}
	// Arbitrary theme files must not become public downloads.
	if err := os.WriteFile(filepath.Join(dir, "private.txt"), []byte("secret"), 0644); err != nil {
		t.Fatal(err)
	}
	s := f.server(Config{ThemeDir: dir})
	w := request(s, "GET", "/r/demo/tree")
	expectStatus(t, w, 200)
	if !strings.Contains(w.Body.String(), "Custom Source &lt;archive&gt;") || !strings.Contains(w.Body.String(), "/assets/theme.css") || !strings.Contains(w.Body.String(), "README.md") {
		t.Fatal("partial override lost default page content")
	}
	w = request(s, "GET", "/assets/theme.css")
	expectStatus(t, w, 200)
	if !bytes.Equal(w.Body.Bytes(), css) {
		t.Fatal("custom stylesheet")
	}
	expectStatus(t, request(s, "GET", "/assets/private.txt"), 404)
	expectStatus(t, request(s, "GET", "/assets/style.css"), 200)
	if err := os.WriteFile(filepath.Join(dir, "broken.html"), []byte(`{{define "header"}}{{.MissingField}}{{end}}`), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := New(Config{Repositories: []Repository{f.repo}, ThemeDir: dir}); err == nil {
		t.Fatal("invalid template contract accepted")
	}
	if _, err := New(Config{Repositories: []Repository{f.repo}, ThemeDir: filepath.Join(dir, "missing")}); err == nil {
		t.Fatal("missing theme accepted")
	}
}

func TestHTTPConcurrencyAndDeadlines(t *testing.T) {
	f := site(t)
	s := f.server(Config{MaxConcurrent: 16})
	var wg sync.WaitGroup
	failures := make(chan string, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for range 10 {
				w := request(s, "GET", "/r/demo/file?path=README.md")
				if w.Code != 200 || !strings.Contains(w.Body.String(), "hello &lt;script&gt;") {
					failures <- fmt.Sprintf("%d %s", w.Code, w.Body.String())
					return
				}
			}
		}()
	}
	wg.Wait()
	close(failures)
	for failure := range failures {
		t.Error(failure)
	}
	for range cap(s.slots) {
		s.slots <- struct{}{}
	}
	w := request(s, "GET", "/r/demo/tree")
	expectStatus(t, w, 503)
	if w.Header().Get("Retry-After") != "1" {
		t.Fatal("missing retry hint")
	}
	for range cap(s.slots) {
		<-s.slots
	}
	short := f.server(Config{RequestTimeout: time.Nanosecond})
	expectStatus(t, request(short, "GET", "/r/demo/tree"), 504)
}

func TestConfiguration(t *testing.T) {
	f := site(t)
	for _, cfg := range []Config{
		{}, {Repositories: []Repository{f.repo, f.repo}},
		{Repositories: []Repository{{Name: "../bad", Source: f.repo.Source}}},
		{Repositories: []Repository{{Name: "no-source"}}},
		{Repositories: []Repository{f.repo}, MaxConcurrent: -1},
		{Repositories: []Repository{f.repo}, RequestTimeout: -time.Second},
	} {
		if _, err := New(cfg); err == nil {
			t.Fatalf("invalid config accepted: %+v", cfg)
		}
	}
}
