package web

import (
	"mime"
	"github.com/littleli/nakova/themes"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const themeCookie = "nakova_theme"

type ThemeChoice struct {
	ID, Name string
	Selected bool
}

func validTheme(id string) bool {
	if id == "server" || id == "default" {
		return true
	}
	for _, theme := range themes.Catalog() {
		if theme.ID == id {
			return true
		}
	}
	return false
}
func selectedTheme(r *http.Request) string {
	if cookie, err := r.Cookie(themeCookie); err == nil && validTheme(cookie.Value) {
		return cookie.Value
	}
	return "server"
}
func (s *Server) selectedCSS(r *http.Request) []byte {
	switch id := selectedTheme(r); id {
	case "server":
		return s.themeCSS
	case "default":
		return nil
	default:
		css, _ := themes.CSS(id)
		return css
	}
}

// Check decoded paths as browsers normalize backslashes and slashes. The full
// view query is preserved, including encoded special characters in Git paths.
func localReturn(raw string) bool {
	u, err := url.ParseRequestURI(raw)
	if err != nil || u.IsAbs() || u.Host != "" || !strings.HasPrefix(raw, "/") || strings.HasPrefix(u.Path, "//") || u.Path == "/theme" {
		return false
	}
	for _, value := range []string{raw, u.Path} {
		for _, c := range value {
			if c == '\\' || c < 32 || c == 127 {
				return false
			}
		}
	}
	return true
}
func (s *Server) setTheme(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", "POST")
		s.fail(w, r, 405, "Choose a theme using the theme form")
		return
	}
	// Opaque origins from sandboxed in-app browsers are accepted only when
	// browser Fetch Metadata identifies the submission as same-origin.
	opaqueSameOrigin := r.Header.Get("Origin") == "null" && r.Header.Get("Sec-Fetch-Site") == "same-origin"
	if origin := r.Header.Get("Origin"); origin != "" && !opaqueSameOrigin {
		u, err := url.Parse(origin)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || !strings.EqualFold(u.Host, r.Host) {
			s.fail(w, r, 403, "Use this site's theme form")
			return
		}
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		s.fail(w, r, 403, "Use this site's theme form")
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/x-www-form-urlencoded" {
		s.fail(w, r, 400, "Expected a theme form")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	if err := r.ParseForm(); err != nil {
		s.fail(w, r, 400, "Invalid theme form")
		return
	}
	for key, values := range r.PostForm {
		if (key != "theme" && key != "next") || len(values) != 1 {
			s.fail(w, r, 400, "Invalid theme form")
			return
		}
	}
	id, next := r.PostForm.Get("theme"), r.PostForm.Get("next")
	if !validTheme(id) {
		s.fail(w, r, 400, "Unknown theme")
		return
	}
	if next == "" {
		next = "/"
	}
	if !localReturn(next) {
		s.fail(w, r, 400, "Invalid return page")
		return
	}
	http.SetCookie(w, &http.Cookie{Name: themeCookie, Value: id, Path: "/", MaxAge: 365 * 24 * 60 * 60, Expires: time.Now().AddDate(1, 0, 0).UTC(), HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteLaxMode})
	w.Header().Set("Cache-Control", "private, no-store")
	http.Redirect(w, r, next, http.StatusSeeOther)
}
func (s *Server) themeView(r *http.Request, v *View) {
	id := selectedTheme(r)
	v.Themes = []ThemeChoice{{"server", "Server default", id == "server"}, {"default", "Default (system)", id == "default"}}
	for _, theme := range themes.Catalog() {
		v.Themes = append(v.Themes, ThemeChoice{theme.ID, theme.Name, id == theme.ID})
	}
	v.ThemeNext = r.URL.RequestURI()
	if !localReturn(v.ThemeNext) {
		v.ThemeNext = "/"
	}
	v.ThemeCSS = len(s.selectedCSS(r)) > 0
}
