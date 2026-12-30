package caddytest

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"syscall"
	"time"
)

var visitorThemes = []string{"server", "default", "neon-retro-noir", "cyberpunk-2077", "catppuccin-dark", "catppuccin-light", "mint-tea"}
var visitorColors = map[string]string{"neon-retro-noir": "#080910", "cyberpunk-2077": "#0c1018", "catppuccin-dark": "#1e1e2e", "catppuccin-light": "#eff1f5", "mint-tea": "#f6faf5"}

type themeVisitor struct {
	client *http.Client
	id     string
	cookie *http.Cookie
}

// Reload can close a freshly established TLS connection before headers arrive.
// Retry replayable requests only for that transport failure. HTTP failures,
// truncated bodies, incorrect content and sanitizer reports remain failures.
func (v *themeVisitor) do(req *http.Request) (*http.Response, error) {
	return reloadRequest(v.client, req)
}

func reloadRequest(client *http.Client, req *http.Request) (*http.Response, error) {
	for attempt := 0; ; attempt++ {
		response, err := client.Do(req)
		if err == nil {
			return response, nil
		}
		replayable := req.Method == "GET" || req.Method == "HEAD" || (req.Header.Get("Idempotency-Key") != "" && req.GetBody != nil)
		if !replayable || attempt >= 2 || (!errors.Is(err, io.EOF) && !errors.Is(err, syscall.ECONNRESET)) {
			return response, err
		}
		next := req.Clone(req.Context())
		if client.Jar != nil {
			next.Header.Del("Cookie")
		}
		if req.GetBody != nil {
			next.Body, err = req.GetBody()
			if err != nil {
				return nil, err
			}
		}
		req = next
		time.Sleep(time.Duration(attempt+1) * 10 * time.Millisecond)
	}
}

func newThemeVisitor(transport http.RoundTripper) *themeVisitor {
	jar, _ := cookiejar.New(nil)
	return &themeVisitor{client: &http.Client{Transport: transport, Jar: jar, Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}
func (v *themeVisitor) choose(base, id string, opaque bool) error {
	next := "/r/source/diff?path=README&ref=HEAD&from=HEAD"
	values := url.Values{"theme": {id}, "next": {next}}
	req, _ := http.NewRequest("POST", base+"/theme", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// This operation only sets this client's response cookie. Mark it
	// replayable so net/http can reconnect if reload closes a reused idle
	// TLS connection before a response arrives. Never retry HTTP failures.
	req.Header.Set("Idempotency-Key", "theme-"+id)
	req.Header.Set("Origin", base)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	if opaque {
		req.Header.Set("Origin", "null")
	}
	response, err := v.do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(response.Body)
	if response.StatusCode != 303 || response.Header.Get("Location") != next {
		return fmt.Errorf("theme %s: POST status=%d location=%q body=%.200s", id, response.StatusCode, response.Header.Get("Location"), body)
	}
	cookies := response.Cookies()
	if len(cookies) != 1 {
		return fmt.Errorf("theme %s: missing preference cookie", id)
	}
	cookie := cookies[0]
	if cookie.Name != "nakova_theme" || cookie.Value != id || cookie.Path != "/" || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.Secure != strings.HasPrefix(base, "https://") || cookie.MaxAge < 30000000 || !cookie.Expires.After(time.Now()) {
		return fmt.Errorf("invalid persistent theme cookie: %+v", cookie)
	}
	v.id = id
	v.cookie = cookie
	status, page, err := v.get(base, next)
	if err != nil {
		return err
	}
	if status != 200 {
		return fmt.Errorf("theme return status %d", status)
	}
	return v.checkPage(page)
}
func (v *themeVisitor) get(base, route string) (int, []byte, error) {
	req, err := http.NewRequest("GET", base+route, nil)
	if err != nil {
		return 0, nil, err
	}
	response, err := v.do(req)
	if err != nil {
		return 0, nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	return response.StatusCode, data, err
}
func (v *themeVisitor) checkPage(page []byte) error {
	if !strings.Contains(string(page), `value="`+v.id+`" selected`) {
		return fmt.Errorf("visitor %s lost selected theme", v.id)
	}
	return nil
}
func (v *themeVisitor) checkCSS(base string) error {
	req, err := http.NewRequest("GET", base+"/assets/theme.css", nil)
	if err != nil {
		return err
	}
	response, err := v.do(req)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(response.Body)
	if err != nil {
		return err
	}
	if !strings.Contains(response.Header.Get("Vary"), "Cookie") || !strings.Contains(response.Header.Get("Cache-Control"), "private") {
		return fmt.Errorf("theme CSS lacks visitor-specific cache headers")
	}
	if v.id == "default" {
		if response.StatusCode != 404 {
			return fmt.Errorf("system default retained palette CSS: %d", response.StatusCode)
		}
		return nil
	}
	if response.StatusCode != 200 {
		return fmt.Errorf("visitor %s stylesheet status %d", v.id, response.StatusCode)
	}
	if v.id == "server" {
		if !strings.Contains(string(data), "server-palette-") {
			return fmt.Errorf("server default not restored")
		}
		return nil
	}
	if !strings.Contains(string(data), visitorColors[v.id]) {
		return fmt.Errorf("visitor %s received another palette", v.id)
	}
	return nil
}
func (v *themeVisitor) reopen(base string) {
	jar, _ := cookiejar.New(nil)
	u, _ := url.Parse(base)
	jar.SetCookies(u, []*http.Cookie{v.cookie})
	v.client.Jar = jar
}
