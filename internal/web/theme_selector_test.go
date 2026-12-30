package web

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
)

func themePost(s http.Handler, id, next string) *httptest.ResponseRecorder {
	values := url.Values{"theme": {id}, "next": {next}}
	r := httptest.NewRequest("POST", "/theme", strings.NewReader(values.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
func withTheme(s http.Handler, target, id string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("GET", target, nil)
	r.AddCookie(&http.Cookie{Name: themeCookie, Value: id})
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}
func TestThemeSelection(t *testing.T) {
	f := site(t)
	s := f.server(Config{})
	next := "/r/demo/diff?ref=feature%2Fa%2Bb&from=v1&path=docs%2Fa%2Bb+%3F%23%25%26.txt"
	palettes := map[string]string{"neon-retro-noir": "#080910", "cyberpunk-2077": "#0c1018", "catppuccin-dark": "#1e1e2e", "catppuccin-light": "#eff1f5", "mint-tea": "#f6faf5"}
	for id, color := range palettes {
		t.Run(id, func(t *testing.T) {
			w := themePost(s, id, next)
			expectStatus(t, w, 303)
			if w.Header().Get("Location") != next {
				t.Fatalf("lost current view: %s", w.Header().Get("Location"))
			}
			cookies := w.Result().Cookies()
			if len(cookies) != 1 {
				t.Fatal("missing theme cookie")
			}
			c := cookies[0]
			if c.Name != themeCookie || c.Value != id || c.Path != "/" || !c.HttpOnly || c.MaxAge < 30000000 || c.SameSite != http.SameSiteLaxMode {
				t.Fatalf("cookie: %+v", c)
			}
			r := httptest.NewRequest("GET", "/r/demo/tree", nil)
			r.AddCookie(c)
			page := httptest.NewRecorder()
			s.ServeHTTP(page, r)
			expectStatus(t, page, 200)
			if !strings.Contains(page.Body.String(), `value="`+id+`" selected`) || !strings.Contains(page.Body.String(), `href="/assets/theme.css"`) {
				t.Fatal("selected palette was not persisted in page")
			}
			css := withTheme(s, "/assets/theme.css", id)
			expectStatus(t, css, 200)
			if !strings.Contains(css.Body.String(), color) {
				t.Fatal("wrong visitor stylesheet")
			}
			if !strings.Contains(css.Header().Get("Vary"), "Cookie") || !strings.Contains(css.Header().Get("Cache-Control"), "private") {
				t.Fatal("visitor stylesheet can be shared across users")
			}
		})
	}
	// Another browser and an invalid stale cookie both retain the server default.
	for _, id := range []string{"server", "bogus", "../catppuccin-dark"} {
		w := withTheme(s, "/r/demo/tree", id)
		expectStatus(t, w, 200)
		if strings.Contains(w.Body.String(), `href="/assets/theme.css"`) {
			t.Fatal("default browser inherited another visitor's palette")
		}
	}
}
func TestThemeDefaultsAndCustomTemplates(t *testing.T) {
	f := site(t)
	s := f.server(Config{ThemeDir: "../../examples/theme"})
	for _, id := range []string{"server", "mint-tea", "default"} {
		w := withTheme(s, "/r/demo/tree", id)
		expectStatus(t, w, 200)
		if !strings.Contains(w.Body.String(), "A small source archive") || !strings.Contains(w.Body.String(), `class="theme-selector"`) {
			t.Fatal("custom header or selector lost")
		}
		css := withTheme(s, "/assets/theme.css", id)
		if id == "default" {
			expectStatus(t, css, 404)
			if strings.Contains(w.Body.String(), `href="/assets/theme.css"`) {
				t.Fatal("explicit default retained custom CSS")
			}
		} else {
			expectStatus(t, css, 200)
		}
	}
	// An already running server renders a different selection on the next request.
	expectStatus(t, themePost(s, "mint-tea", "/"), 303)
	if !strings.Contains(withTheme(s, "/assets/theme.css", "mint-tea").Body.String(), "#f6faf5") {
		t.Fatal("theme did not change without restart")
	}
	if !strings.Contains(withTheme(s, "/assets/theme.css", "server").Body.String(), "#fffcf5") {
		t.Fatal("server CSS was mutated")
	}
}
func TestThemeFormValidation(t *testing.T) {
	f := site(t)
	s := f.server(Config{})
	for _, next := range []string{"https://example.org/", "//example.org/", "/%2fexample.org/", "/\\example.org/", "/%5cexample.org/", "/theme", "/x%0d%0aevil"} {
		w := themePost(s, "mint-tea", next)
		expectStatus(t, w, 400)
		if len(w.Result().Cookies()) > 0 {
			t.Fatal("invalid return set cookie")
		}
	}
	expectStatus(t, themePost(s, "../../README.md", "/"), 400)
	r := httptest.NewRequest("POST", "/theme", strings.NewReader("theme=mint-tea&theme=default"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	expectStatus(t, w, 400)
	r = httptest.NewRequest("POST", "/theme", strings.NewReader("theme=mint-tea"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://elsewhere.example")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	expectStatus(t, w, 403)
	expectStatus(t, request(s, "GET", "/theme"), 405)
	expectStatus(t, request(s, "POST", "/r/demo/tree"), 405)
	r = httptest.NewRequest("POST", "https://example.com/theme", strings.NewReader("theme=mint-tea&next=%2F"))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://example.com")
	w = httptest.NewRecorder()
	s.ServeHTTP(w, r)
	expectStatus(t, w, 303)
	if !w.Result().Cookies()[0].Secure {
		t.Fatal("TLS preference cookie lacks Secure")
	}
}
func TestThemeConcurrentVisitors(t *testing.T) {
	f := site(t)
	s := f.server(Config{MaxConcurrent: 32})
	var wg sync.WaitGroup
	failures := make(chan string, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			id, color := "catppuccin-dark", "#1e1e2e"
			if i%2 == 0 {
				id, color = "catppuccin-light", "#eff1f5"
			}
			for range 20 {
				w := withTheme(s, "/assets/theme.css", id)
				if w.Code != 200 || !strings.Contains(w.Body.String(), color) {
					failures <- fmt.Sprintf("visitor %d got wrong CSS", i)
					return
				}
			}
		}(i)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
}

func TestThemeOpaqueBrowserOrigin(t *testing.T) {
	f := site(t)
	s := f.server(Config{})
	for _, tc := range []struct {
		site   string
		status int
	}{{"same-origin", 303}, {"cross-site", 403}, {"", 403}} {
		r := httptest.NewRequest("POST", "/theme", strings.NewReader("theme=catppuccin-light&next=%2F"))
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		r.Header.Set("Origin", "null")
		r.Header.Set("Sec-Fetch-Site", tc.site)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		expectStatus(t, w, tc.status)
	}
}
