// Package caddytest validates the actual optional Caddy executable over TCP.
package caddytest

import (
	"archive/zip"
	"bytes"
	"crypto/tls"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

func TestLiveReloadConcurrency(t *testing.T) {
	binary := os.Getenv("NAKOVA_CADDY_BIN")
	if binary == "" {
		t.Skip("set NAKOVA_CADDY_BIN to test the optional executable")
	}
	binary, err := filepath.Abs(binary)
	if err != nil {
		t.Fatal(err)
	}
	scratch := t.TempDir()
	var env []string
	for _, v := range os.Environ() {
		if !strings.HasPrefix(v, "GIT_") && !strings.HasPrefix(v, "XDG_CONFIG_HOME=") && !strings.HasPrefix(v, "XDG_DATA_HOME=") {
			env = append(env, v)
		}
	}
	env = append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "XDG_CONFIG_HOME="+filepath.Join(scratch, "config"), "XDG_DATA_HOME="+filepath.Join(scratch, "data"))
	run := func(program string, args ...string) []byte {
		t.Helper()
		cmd := exec.Command(program, args...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v\n%s", program, args, err, out)
		}
		return out
	}
	repos := make([]string, 2)
	for i, label := range []string{"alpha", "beta"} {
		dir := filepath.Join(scratch, label)
		repos[i] = dir
		if err := os.Mkdir(dir, 0755); err != nil {
			t.Fatal(err)
		}
		run("git", "-C", dir, "init", "--template=", "--initial-branch=main", "--object-format=sha1")
		run("git", "-C", dir, "config", "user.name", "Caddy integration")
		run("git", "-C", dir, "config", "user.email", "caddy@example.invalid")
		if err := os.WriteFile(filepath.Join(dir, "README"), []byte("payload-"+label+"\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "sample.go"), []byte("package example\n// payload-"+label+"\nfunc Value() int { return 42 }\n"), 0644); err != nil {
			t.Fatal(err)
		}
		run("git", "-C", dir, "add", "README", "sample.go")
		run("git", "-C", dir, "-c", "commit.gpgsign=false", "commit", "-m", "Initial "+label)
		run("git", "-C", dir, "-c", "tag.gpgsign=false", "tag", "-a", "v1", "-m", "Release "+label)
		run("git", "-C", dir, "branch", "moving", "HEAD")
	}
	freeAddress := func() string {
		t.Helper()
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		address := l.Addr().String()
		l.Close()
		return address
	}
	themeDirs := make([]string, 2)
	for i, label := range []string{"alpha", "beta"} {
		themeDirs[i] = filepath.Join(scratch, "theme-"+label)
		if err := os.Mkdir(themeDirs[i], 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(themeDirs[i], "style.css"), []byte("/* server-palette-"+label+" */ :root { --background: #f0f0f0; }"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	address, admin := freeAddress(), freeAddress()
	for admin == address {
		admin = freeAddress()
	}
	scheme, tlsLine := "http", ""
	var tlsConfig *tls.Config
	if os.Getenv("NAKOVA_CADDY_TLS") == "1" {
		var cert, key string
		tlsConfig, cert, key = testTLS(t, scratch)
		scheme = "https"
		tlsLine = fmt.Sprintf("tls %q %q", cert, key)
	}
	config := func(generation int, repo string) []byte {
		return []byte(fmt.Sprintf(`{
 admin %s
 auto_https off
 persist_config off
}
%s://%s {
 bind 127.0.0.1
 %s
 route {
  nakova {
   repo source %q
   title "Generation %d"
   theme %q
   base_url %s://%s
   highlight %t
   cache_bytes %d
   cache_entries 32
   max_concurrent 64
   request_timeout 30s
  }
 }
}
`, admin, scheme, address, tlsLine, repo, generation, themeDirs[generation%2], scheme, address, os.Getenv("NAKOVA_CADDY_HIGHLIGHT") == "1" && generation%2 == 0, []int{65536, 1048576, 0, 131072}[generation%4]))
	}
	adapt := func(generation int, repo string) []byte {
		t.Helper()
		p := filepath.Join(scratch, fmt.Sprintf("config-%d.Caddyfile", generation))
		if err := os.WriteFile(p, config(generation, repo), 0600); err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command(binary, "adapt", "--config", p, "--adapter", "caddyfile")
		cmd.Env = env
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("adapt: %v %s", err, stderr.String())
		}
		if !json.Valid(out) {
			t.Fatal("adapter did not return JSON")
		}
		return out
	}
	configs := [][]byte{adapt(0, repos[0]), adapt(1, repos[1]), adapt(2, repos[0]), adapt(3, repos[1])}
	initial := filepath.Join(scratch, "initial.json")
	if err := os.WriteFile(initial, configs[0], 0600); err != nil {
		t.Fatal(err)
	}
	run(binary, "validate", "--config", initial)
	logPath := filepath.Join(scratch, "caddy.log")
	log, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(binary, "run", "--config", initial)
	cmd.Env = env
	cmd.Stdout = log
	cmd.Stderr = log
	if err := cmd.Start(); err != nil {
		log.Close()
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			_ = cmd.Process.Kill()
			<-exited
		}
		log.Close()
		if t.Failed() {
			data, _ := os.ReadFile(logPath)
			t.Logf("Caddy log:\n%s", data)
		}
	})
	transport := &http.Transport{MaxIdleConns: 32, MaxIdleConnsPerHost: 16, TLSClientConfig: tlsConfig}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 30 * time.Second}
	base := scheme + "://" + address
	get := func(route string) (int, []byte, error) {
		response, err := client.Get(base + route)
		if err != nil {
			return 0, nil, err
		}
		defer response.Body.Close()
		data, err := io.ReadAll(response.Body)
		return response.StatusCode, data, err
	}
	var asyncFailures <-chan error
	waitFor := func(label string, fn func() bool) {
		t.Helper()
		deadline := time.Now().Add(60 * time.Second)
		for time.Now().Before(deadline) {
			if fn() {
				return
			}
			select {
			case err := <-asyncFailures:
				t.Fatal(err)
			case err := <-exited:
				stopped = true
				t.Fatalf("Caddy exited while %s: %v", label, err)
			default:
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out: %s", label)
	}
	waitFor("starting", func() bool {
		status, body, err := get("/")
		return err == nil && status == 200 && bytes.Contains(body, []byte("Generation 0"))
	})

	sticky := newThemeVisitor(transport)
	if err := sticky.choose(base, "catppuccin-light", true); err != nil {
		t.Fatal(err)
	}
	sticky.reopen(base) // reconstruct a browser session from the saved cookie
	serverVisitor := newThemeVisitor(transport)
	if err := serverVisitor.choose(base, "server", false); err != nil {
		t.Fatal(err)
	}
	themeChecks := func(generation int) {
		t.Helper()
		status, page, err := sticky.get(base, "/r/source/file?path=README")
		if err != nil || status != 200 {
			t.Fatalf("persistent visitor: %d %v", status, err)
		}
		if err := sticky.checkPage(page); err != nil {
			t.Fatal(err)
		}
		if err := sticky.checkCSS(base); err != nil {
			t.Fatal(err)
		}
		status, css, err := serverVisitor.get(base, "/assets/theme.css")
		expected := "server-palette-alpha"
		if generation%2 != 0 {
			expected = "server-palette-beta"
		}
		if err != nil || status != 200 || !strings.Contains(string(css), expected) {
			t.Fatalf("server palette after reload %d: %d %v %.200s", generation, status, err, css)
		}
	}
	themeChecks(0)
	// Warm a named-ref feed/blame/snapshot, then move only that ref while the
	// same Caddy configuration remains active. Main stays fixed for readers.
	movingID := func() string {
		t.Helper()
		status, body, err := sticky.get(base, "/r/source/atom?ref=moving")
		var feed struct {
			Entries []struct {
				ID string `xml:"id"`
			} `xml:"entry"`
		}
		if err != nil || status != 200 || xml.Unmarshal(body, &feed) != nil || len(feed.Entries) == 0 {
			t.Fatal("moving-ref feed failed")
		}
		return feed.Entries[0].ID
	}
	beforeMoving := movingID()
	_, beforeSnapshot, err := sticky.get(base, "/r/source/snapshot?ref=moving&format=zip")
	if err != nil {
		t.Fatal(err)
	}
	if status, _, err := sticky.get(base, "/r/source/blame?ref=moving&path=README"); err != nil || status != 200 {
		t.Fatal("moving blame warmup failed")
	}
	root := strings.TrimSpace(string(run("git", "-C", repos[0], "rev-parse", "HEAD")))
	tree := strings.TrimSpace(string(run("git", "-C", repos[0], "rev-parse", "HEAD^{tree}")))
	advanced := strings.TrimSpace(string(run("git", "-C", repos[0], "commit-tree", tree, "-p", root, "-m", "Moving ref update alpha")))
	run("git", "-C", repos[0], "update-ref", "refs/heads/moving", advanced)
	if after := movingID(); after == beforeMoving || after != "urn:git:sha1:"+advanced {
		t.Fatal("cached feed retained old named ref")
	}
	if status, body, err := sticky.get(base, "/r/source/blame?ref=moving&path=README"); err != nil || status != 200 || !bytes.Contains(body, []byte(advanced)) {
		t.Fatal("cached blame retained old named ref")
	}
	if status, body, err := sticky.get(base, "/r/source/snapshot?ref=moving&format=zip"); err != nil || status != 200 || bytes.Equal(body, beforeSnapshot) {
		t.Fatal("cached snapshot retained old named ref")
	}
	const workers = 8
	var requests atomic.Int64
	var themeChanges, cssChecks atomic.Int64
	var palettesSeen atomic.Uint32
	var seen atomic.Uint32
	stop := make(chan struct{})
	started := make(chan struct{}, workers)
	failures := make(chan error, workers)
	asyncFailures = failures
	var wg sync.WaitGroup
	routes := []string{
		"/r/source/tree", "/r/source/file?path=README", "/r/source/raw?path=README", "/r/source/log", "/r/source/commit", "/r/source/diff", "/r/source/snapshot?format=zip", "/assets/style.css",
		"/r/source/summary", "/r/source/refs", "/r/source/tag?name=v1", "/r/source/about", "/r/source/log?path=README&search=message&q=Initial&follow=1&showmsg=1", "/r/source/log?path=README&range=v1..HEAD",
		"/r/source/diff?context=0&space=all&view=side", "/r/source/commit?context=10&view=stat", "/r/source/rawdiff", "/r/source/patch",
		"/r/source/blame?path=README", "/r/source/atom", "/r/source/atom?path=sample.go", "/r/source/file?path=sample.go",
	}
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			visitor := newThemeVisitor(transport)
			for i := 0; ; i++ {
				stopping := false
				select {
				case <-stop:
					stopping = true
				default:
				}
				if stopping && i >= 20 {
					return
				}
				if i%5 == 0 {
					index := (worker + i/5) % len(visitorThemes)
					if err := visitor.choose(base, visitorThemes[index], worker == 0); err != nil {
						if i == 0 {
							started <- struct{}{}
						}
						failures <- err
						return
					}
					themeChanges.Add(1)
					palettesSeen.Or(1 << index)
				}
				if err := visitor.checkCSS(base); err != nil {
					if i == 0 {
						started <- struct{}{}
					}
					failures <- err
					return
				}
				cssChecks.Add(1)
				route := routes[(i+worker)%len(routes)]
				status, body, err := visitor.get(base, route)
				if i == 0 {
					started <- struct{}{}
				}
				if err != nil || status != 200 {
					failures <- fmt.Errorf("%s: status=%d error=%v body=%.200s", route, status, err, body)
					return
				}
				if strings.Contains(route, "/atom") {
					var feed struct {
						XMLName xml.Name
						Entries []struct {
							Content string `xml:"content"`
						} `xml:"entry"`
					}
					if err := xml.Unmarshal(body, &feed); err != nil || feed.XMLName.Space != "http://www.w3.org/2005/Atom" || len(feed.Entries) != 1 || (feed.Entries[0].Content != "Initial alpha\n" && feed.Entries[0].Content != "Initial beta\n") {
						failures <- fmt.Errorf("invalid Atom feed: %v", err)
						return
					}
				} else if strings.Contains(route, "snapshot") {
					z, e := zip.NewReader(bytes.NewReader(body), int64(len(body)))
					if e != nil {
						failures <- e
						return
					}
					found := false
					for _, entry := range z.File {
						if strings.HasSuffix(entry.Name, "/README") {
							rd, e := entry.Open()
							if e != nil {
								failures <- e
								return
							}
							data, e := io.ReadAll(rd)
							rd.Close()
							if e != nil {
								failures <- e
								return
							}
							found = string(data) == "payload-alpha\n" || string(data) == "payload-beta\n"
						}
					}
					if !found {
						failures <- fmt.Errorf("invalid snapshot content")
						return
					}
				} else if strings.Contains(route, "/rawdiff") || strings.Contains(route, "/patch") {
					alpha, beta := bytes.Contains(body, []byte("+payload-alpha")), bytes.Contains(body, []byte("+payload-beta"))
					if !bytes.Contains(body, []byte("diff --git")) || alpha == beta {
						failures <- fmt.Errorf("invalid diff export content")
						return
					}
				} else if strings.Contains(route, "/raw") {
					if string(body) != "payload-alpha\n" && string(body) != "payload-beta\n" {
						failures <- fmt.Errorf("invalid raw content %q", body)
						return
					}
				} else if strings.Contains(route, "/assets/") {
					if !bytes.Contains(body, []byte(":root")) {
						failures <- fmt.Errorf("invalid stylesheet")
						return
					}
				} else {
					if err := visitor.checkPage(body); err != nil {
						failures <- err
						return
					}
					generation := -1
					for n := 0; n < 4; n++ {
						if bytes.Contains(body, []byte(fmt.Sprintf("Generation %d", n))) {
							generation = n
							break
						}
					}
					if generation < 0 {
						failures <- fmt.Errorf("missing generation in %s", route)
						return
					}
					seen.Or(1 << generation)
					expected := "alpha"
					other := "beta"
					if generation%2 != 0 {
						expected, other = other, expected
					}
					if strings.Contains(route, "view=stat") {
						if !bytes.Contains(body, []byte(`class="diff-stat"`)) || !bytes.Contains(body, []byte("README")) {
							failures <- fmt.Errorf("invalid stat view")
							return
						}
					} else if strings.Contains(route, "/file") || strings.Contains(route, "/commit") || strings.Contains(route, "/diff") || strings.Contains(route, "/about") || strings.Contains(route, "/blame") {
						if !bytes.Contains(body, []byte("payload-"+expected)) || bytes.Contains(body, []byte("payload-"+other)) {
							failures <- fmt.Errorf("mixed configuration/source content in %s generation %d", route, generation)
							return
						}
					}
					if strings.Contains(route, "path=sample.go") && strings.Contains(route, "/file") {
						expectedHighlight := os.Getenv("NAKOVA_CADDY_HIGHLIGHT") == "1" && generation%2 == 0
						if bytes.Contains(body, []byte(`class="syn-keyword"`)) != expectedHighlight {
							failures <- fmt.Errorf("highlight setting did not follow configuration %d", generation)
							return
						}
					}
					if strings.Contains(route, "/summary") || strings.Contains(route, "/refs") || strings.Contains(route, "/log?path=README&search=") {
						if !bytes.Contains(body, []byte("Initial "+expected)) || bytes.Contains(body, []byte("Initial "+other)) {
							failures <- fmt.Errorf("mixed refs in %s generation %d", route, generation)
							return
						}
					}
					if strings.Contains(route, "/tag?") {
						if !bytes.Contains(body, []byte("Release "+expected)) || bytes.Contains(body, []byte("Release "+other)) {
							failures <- fmt.Errorf("mixed tag in generation %d", generation)
							return
						}
					}
				}
				requests.Add(1)
			}
		}(worker)
	}
	t.Cleanup(func() {
		select {
		case <-stop:
		default:
			close(stop)
		}
		wg.Wait()
	})
	for range workers {
		select {
		case <-started:
		case <-time.After(60 * time.Second):
			t.Fatal("concurrent readers did not start")
		}
	}
	load := func(data []byte) int {
		t.Helper()
		response, err := postConfig(client, "http://"+admin+"/load", data)
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil {
			t.Fatal(err)
		}
		if response.StatusCode != 200 {
			t.Logf("reload response (%d): %.500s", response.StatusCode, body)
		}
		return response.StatusCode
	}
	for generation := 1; generation < 4; generation++ {
		if status := load(configs[generation]); status != 200 {
			t.Fatalf("valid reload %d: %d", generation, status)
		}
		expected := "payload-alpha\n"
		if generation%2 != 0 {
			expected = "payload-beta\n"
		}
		waitFor("updated source", func() bool {
			status, body, err := get("/r/source/raw?path=README")
			return err == nil && status == 200 && string(body) == expected
		})
		waitFor("readers observing reloaded config", func() bool { return seen.Load()&(1<<generation) != 0 })
		themeChecks(generation)
		if generation == 1 {
			if status := load(adapt(9, filepath.Join(scratch, "missing"))); status != 400 {
				t.Fatalf("invalid reload accepted: %d", status)
			}
			status, body, err := get("/r/source/raw?path=README")
			if err != nil || status != 200 || string(body) != expected {
				t.Fatalf("failed reload replaced working config: %d %v %q", status, err, body)
			}
		}
	}
	close(stop)
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	if palettesSeen.Load() != 127 {
		t.Errorf("not all palettes exercised: %07b", palettesSeen.Load())
	}
	if requests.Load() < workers*20 {
		t.Errorf("insufficient concurrent reads: %d", requests.Load())
	}
	if seen.Load() != 15 {
		t.Errorf("readers missed generations: %04b", seen.Load())
	}
	// Remove the module completely, then add it back. The process-wide native
	// runtime must remain usable after the old configuration is cleaned up.
	var disabled map[string]any
	if err := json.Unmarshal(configs[3], &disabled); err != nil {
		t.Fatal(err)
	}
	servers := disabled["apps"].(map[string]any)["http"].(map[string]any)["servers"].(map[string]any)
	for _, raw := range servers {
		raw.(map[string]any)["routes"] = []any{map[string]any{"handle": []any{map[string]any{"handler": "static_response", "body": "module removed\n", "status_code": 200}}}}
	}
	disabledJSON, err := json.Marshal(disabled)
	if err != nil {
		t.Fatal(err)
	}
	if load(disabledJSON) != 200 {
		t.Fatal("module removal failed")
	}
	waitFor("module removal", func() bool {
		status, body, err := get("/")
		return err == nil && status == 200 && string(body) == "module removed\n"
	})
	if load(configs[3]) != 200 {
		t.Fatal("module restoration failed")
	}
	waitFor("module restoration", func() bool {
		status, body, err := get("/r/source/raw?path=README")
		return err == nil && status == 200 && string(body) == "payload-beta\n"
	})
	themeChecks(3)
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exited:
		stopped = true
		if err != nil {
			t.Fatalf("shutdown: %v", err)
		}
	case <-time.After(60 * time.Second):
		t.Fatal("Caddy did not shut down")
	}
	serverLog, err := os.ReadFile(logPath)
	if err != nil {
		t.Fatal(err)
	}
	for _, diagnostic := range []string{"WARNING: DATA RACE", "SanitizerTool: CHECK failed", "FATAL: ThreadSanitizer"} {
		if bytes.Contains(serverLog, []byte(diagnostic)) {
			t.Errorf("Caddy emitted sanitizer diagnostic: %s", diagnostic)
		}
	}
	t.Logf("Verified %d theme changes and %d visitor-specific stylesheet checks; cookies survived reloads and module restoration", themeChanges.Load(), cssChecks.Load())
	t.Logf("Verified %d concurrent requests across 3 live reloads, 1 rejected reload and 4 observed configurations; module removal/restoration and graceful shutdown also passed", requests.Load())
}
