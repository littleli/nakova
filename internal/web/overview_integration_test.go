package web

import (
	"context"
	"html"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/littleli/nakova/internal/git"
)

// Reuse the read-only, full cgit fixture used by the hunk/archive audits.
func TestFullCgitOverview(t *testing.T) {
	dir := os.Getenv("NAKOVA_CGIT_REPO")
	if dir == "" {
		t.Skip("set NAKOVA_CGIT_REPO to audit the cgit overview and tags")
	}
	command := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return string(out)
	}
	l, err := git.Load()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	source, err := l.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{Repositories: []Repository{{Name: "cgit", Source: source}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, route := range []string{"summary", "refs", "about"} {
		expectStatus(t, request(s, "GET", "/r/cgit/"+route), 200)
	}
	count := 0
	for _, full := range strings.Fields(command("for-each-ref", "--format=%(refname)", "refs/tags/")) {
		name := strings.TrimPrefix(full, "refs/tags/")
		info, err := source.Tag(context.Background(), name)
		if err != nil {
			t.Fatal(err)
		}
		id := strings.TrimSpace(command("rev-parse", full))
		target := strings.TrimSpace(command("rev-parse", full+"^{}"))
		kind := strings.TrimSpace(command("cat-file", "-t", target))
		if info.ID != id || info.TargetID != target || info.TargetType != kind {
			t.Fatalf("%s: %+v", name, info)
		}
		w := request(s, "GET", "/r/cgit/tag?name="+url.QueryEscape(name))
		expectStatus(t, w, 200)
		body := html.UnescapeString(w.Body.String())
		if !strings.Contains(body, id) || !strings.Contains(body, target) {
			t.Fatalf("tag IDs missing for %s", name)
		}
		if strings.TrimSpace(command("cat-file", "-t", id)) == "tag" {
			raw := command("cat-file", "tag", id)
			_, message, _ := strings.Cut(raw, "\n\n")
			if info.Annotation == nil || info.Annotation.Message != message || !strings.Contains(body, message) {
				t.Fatalf("annotation mismatch for %s", name)
			}
		} else if info.Annotation != nil {
			t.Fatalf("lightweight %s has an annotation", name)
		}
		count++
	}
	if count == 0 {
		t.Fatal("fixture has no tags")
	}
	t.Logf("Verified overview pages and all %d cgit tags against Git, including full annotations", count)
}
