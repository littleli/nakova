package caddynakova

import (
	"context"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/caddyserver/caddy/v2"
	"github.com/caddyserver/caddy/v2/caddyconfig/caddyfile"
)

func TestCaddyfile(t *testing.T) {
	var h Handler
	err := h.UnmarshalCaddyfile(caddyfile.NewTestDispenser(`nakova {
	 repo source /srv/git/source.git
	 clone_url source https://example.com/source.git
	 description source "A small repository"
	 title "Source archive"
	 theme /srv/theme
	 base_url https://git.example
	 highlight false
	 cache_bytes 65536
	 cache_entries 16
	 max_concurrent 4
	 request_timeout 5s
}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(h.Repositories) != 1 || h.Repositories[0].CloneURL != "https://example.com/source.git" || h.Repositories[0].Description != "A small repository" || h.Title != "Source archive" || h.MaxConcurrent != 4 || h.BaseURL != "https://git.example" || h.Highlight {
		t.Fatalf("parsed config: %+v", h)
	}
	if h.CacheBytes == nil || *h.CacheBytes != 65536 || h.CacheEntries == nil || *h.CacheEntries != 16 {
		t.Fatal("cache settings lost")
	}
	for _, input := range []string{
		"nakova unexpected", "nakova {\n unknown true\n}", "nakova {\n repo only-one\n}",
		"nakova {\n clone_url missing https://example.com\n}", "nakova {\n max_concurrent 0\n}",
		"nakova {\n request_timeout -1s\n}",
		"nakova {\n highlight yes\n}", "nakova {\n base_url one two\n}",
		"nakova {\n cache_bytes -1\n}", "nakova {\n cache_entries bad\n}",
		"nakova {\n description missing text\n}",
		"nakova {\n repo source /path extra\n}",
		"nakova {\n repo source /path {\n title unexpected\n }\n}",
		"nakova {\n title Source {\n repo source /path\n }\n}",
	} {
		var bad Handler
		if err := bad.UnmarshalCaddyfile(caddyfile.NewTestDispenser(input)); err == nil {
			t.Fatalf("invalid input accepted: %s", input)
		}
	}
}

func TestOverlappingConfigurations(t *testing.T) {
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		for _, v := range os.Environ() {
			if !strings.HasPrefix(v, "GIT_") {
				cmd.Env = append(cmd.Env, v)
			}
		}
		cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git: %v %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--template=", "--initial-branch=main", "--object-format=sha1")
	git("config", "user.name", "Caddy test")
	git("config", "user.email", "caddy@example.invalid")
	if err := os.WriteFile(filepath.Join(dir, "README"), []byte("shared native runtime\n"), 0644); err != nil {
		t.Fatal(err)
	}
	git("add", "README")
	git("-c", "commit.gpgsign=false", "commit", "-m", "Initial")
	var handlers []*Handler
	for i := 0; i < 3; i++ {
		ctx, cancel := caddy.NewContext(caddy.Context{Context: context.Background()})
		defer cancel()
		h := &Handler{Repositories: []Repository{{Name: "source", Path: dir}}}
		if err := h.Provision(ctx); err != nil {
			t.Fatal(err)
		}
		handlers = append(handlers, h)
		if i == 0 {
			cancel()
		} // cancel old configuration while replacements provision
	}
	var wg sync.WaitGroup
	for _, h := range handlers {
		wg.Add(1)
		go func(h *Handler) {
			defer wg.Done()
			for range 10 {
				w := httptest.NewRecorder()
				if err := h.ServeHTTP(w, httptest.NewRequest("GET", "/r/source/file?path=README", nil), nil); err != nil {
					t.Error(err)
					return
				}
				if w.Code != 200 || !strings.Contains(w.Body.String(), "shared native runtime") {
					t.Errorf("response: %d %s", w.Code, w.Body.String())
					return
				}
			}
		}(h)
	}
	wg.Wait()
	l1, err := library()
	if err != nil {
		t.Fatal(err)
	}
	l2, err := library()
	if err != nil {
		t.Fatal(err)
	}
	if l1 != l2 {
		t.Fatal("configuration reload created a new native runtime")
	}
}
