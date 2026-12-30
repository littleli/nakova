// Package web serves a small, read-only Git browser as a reusable http.Handler.
package web

import (
	"embed"
	"fmt"
	"html/template"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

//go:embed templates/*.html assets/style.css
var builtin embed.FS

func loadTheme(dir string) (*template.Template, []byte, error) {
	t, err := template.New("site").Funcs(template.FuncMap{
		"short": func(id string) string {
			if len(id) > 12 {
				return id[:12]
			}
			return id
		},
		"octal": func(mode uint32) string { return fmt.Sprintf("%06o", mode) },
	}).ParseFS(builtin, "templates/*.html")
	if err != nil {
		return nil, nil, err
	}
	var css []byte
	if dir != "" {
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, nil, fmt.Errorf("theme directory: %w", err)
		}
		for _, e := range entries {
			if !e.IsDir() && strings.HasSuffix(e.Name(), ".html") {
				data, err := os.ReadFile(filepath.Join(dir, e.Name()))
				if err != nil {
					return nil, nil, err
				}
				if _, err = t.New(e.Name()).Parse(string(data)); err != nil {
					return nil, nil, fmt.Errorf("theme %s: %w", e.Name(), err)
				}
			}
		}
		css, err = os.ReadFile(filepath.Join(dir, "style.css"))
		if err != nil && !os.IsNotExist(err) {
			return nil, nil, err
		}
	}
	for _, name := range []string{"layout", "index", "summary", "refs", "tag", "about", "tree", "file", "blame", "log", "commit", "diff", "error"} {
		if t.Lookup(name) == nil {
			return nil, nil, fmt.Errorf("theme is missing template %q", name)
		}
	}
	return t, css, nil
}

func defaultCSS() []byte {
	b, err := fs.ReadFile(builtin, "assets/style.css")
	if err != nil {
		panic(err)
	}
	return b
}
