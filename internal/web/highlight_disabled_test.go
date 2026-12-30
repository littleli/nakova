//go:build !highlight

package web

import (
	"strings"
	"testing"
)

func TestHighlightNotCompiled(t *testing.T) {
	f := site(t)
	if _, err := New(Config{Repositories: []Repository{f.repo}, Highlight: true}); err == nil || !strings.Contains(err.Error(), "-tags=highlight") {
		t.Fatalf("missing build support: %v", err)
	}
	s := f.server(Config{})
	expectStatus(t, request(s, "GET", "/r/demo/file?path=README.md&highlight=1"), 400)
}
