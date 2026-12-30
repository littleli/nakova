package web

import (
	"bytes"
	"context"
	"fmt"
	"html"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/littleli/nakova/internal/git"
	"github.com/littleli/nakova/themes"
)

func diffSite(t *testing.T) (*siteFixture, string, string) {
	f := site(t)
	var lines []string
	for i := 1; i <= 60; i++ {
		lines = append(lines, fmt.Sprintf("line %02d original", i))
	}
	write := func(name, data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(f.path, name), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
	}
	write("review.txt", strings.Join(lines, "\n")+"\n")
	write("space.txt", "a b\n")
	write("eol.txt", "a\n")
	write("nospace.txt", "ab\n")
	write("controls.txt", "top\n\f\nmiddle\n\v\nend\n")
	write("zero-tail.txt", "begin\n\none\n\nend\n"+strings.Repeat("same trailing line\n", 200))
	f.command("add", "review.txt", "space.txt", "eol.txt", "nospace.txt", "controls.txt", "zero-tail.txt")
	f.command("commit", "-m", "Before review")
	base := f.command("rev-parse", "HEAD")
	lines[9] = "line 10 <changed>"
	lines[10] = "another replacement"
	write("review.txt", strings.Join(lines, "\n"))
	write("space.txt", "a  b\n")
	write("eol.txt", "a \t\n")
	write("nospace.txt", "a b\n")
	write("controls.txt", "top\n\nmiddle\n\nend\n")
	write("zero-tail.txt", "begin\n\none\ninserted\n\nend\n"+strings.Repeat("same trailing line\n", 200))
	if err := os.WriteFile(filepath.Join(f.path, "binary.bin"), []byte{0, 1, 4, 0, 9}, 0644); err != nil {
		t.Fatal(err)
	}
	f.command("add", "review.txt", "space.txt", "eol.txt", "nospace.txt", "binary.bin", "controls.txt", "zero-tail.txt")
	f.command("commit", "-m", "Review café\n\nFull message body.")
	return f, base, f.command("rev-parse", "HEAD")
}

func auditSide(t *testing.T, patch string, changes []git.Change, body string) {
	t.Helper()
	want := parseGitHunks(t, patch)
	var left, right []string
	for _, c := range changes {
		for _, h := range want[c.New.Path] {
			for _, l := range h.Lines {
				if l.Old > 0 {
					left = append(left, fmt.Sprintf("%d:%s", l.Old, strings.TrimSuffix(l.Text, "\n")))
				}
				if l.New > 0 {
					right = append(right, fmt.Sprintf("%d:%s", l.New, strings.TrimSuffix(l.Text, "\n")))
				}
			}
		}
	}
	pattern := regexp.MustCompile(`(?s)<td class="line-number [^"]*">(.*?)</td><td class="side-code [^"]*">(.*?)</td>`)
	var gotLeft, gotRight []string
	for i, m := range pattern.FindAllStringSubmatch(body, -1) {
		number := auditTags.ReplaceAllString(m[1], "")
		if number == "" {
			continue
		}
		content := regexp.MustCompile(`(?s)<pre>(.*?)</pre>`).FindStringSubmatch(m[2])
		if len(content) != 2 {
			t.Fatal("side cell lost source text")
		}
		value := number + ":" + html.UnescapeString(content[1])
		if i%2 == 0 {
			gotLeft = append(gotLeft, value)
		} else {
			gotRight = append(gotRight, value)
		}
	}
	if strings.Join(left, "\x00") != strings.Join(gotLeft, "\x00") || strings.Join(right, "\x00") != strings.Join(gotRight, "\x00") {
		t.Fatalf("side-by-side line numbers/content differ from Git\nleft %v/%v\nright %v/%v", gotLeft, left, gotRight, right)
	}
}

func TestDiffOptionsAndViews(t *testing.T) {
	f, base, tip := diffSite(t)
	s := f.server(Config{})
	for _, contextLines := range []int{0, 1, 3, 7, 40} {
		for _, space := range []string{"include", "change", "all", "eol"} {
			t.Run(fmt.Sprintf("%d-%s", contextLines, space), func(t *testing.T) {
				options := git.DiffOptions{Context: contextLines, Whitespace: space}
				changes, err := f.repo.Source.DiffWithOptions(context.Background(), base, tip, options)
				if err != nil {
					t.Fatal(err)
				}
				args := []string{"diff", "--no-ext-diff", "--no-textconv", "--no-color", "--diff-algorithm=myers", "--indent-heuristic", "--find-renames=100%", "--inter-hunk-context=0", fmt.Sprintf("--unified=%d", contextLines)}
				switch space {
				case "change":
					args = append(args, "--ignore-space-change")
				case "all":
					args = append(args, "--ignore-all-space")
				case "eol":
					args = append(args, "--ignore-space-at-eol")
				}
				patch := f.commandOutput(append(args, base, tip)...)
				target := withQuery(withQuery(withQuery(browseURL("demo", "diff", tip, ""), "from", base), "context", strconv.Itoa(contextLines)), "space", space)
				w := request(s, "GET", target)
				expectStatus(t, w, 200)
				auditHunks(t, target, patch, changes, w.Body.String())
				side := request(s, "GET", withQuery(target, "view", "side"))
				expectStatus(t, side, 200)
				auditSide(t, patch, changes, side.Body.String())
				stat := request(s, "GET", withQuery(target, "view", "stat"))
				expectStatus(t, stat, 200)
				if strings.Contains(stat.Body.String(), `class="diff-lines"`) || strings.Contains(stat.Body.String(), `class="diff-side"`) || !strings.Contains(stat.Body.String(), `class="diff-stat"`) {
					t.Fatal("stat-only view retained hunks")
				}
				options.StatOnly = true
				stats, err := f.repo.Source.DiffWithOptions(context.Background(), base, tip, options)
				if err != nil {
					t.Fatal(err)
				}
				if len(stats) != len(changes) {
					t.Fatal("stat file count differs")
				}
				for i, c := range stats {
					if len(c.Hunks) != 0 || c.Added != changes[i].Added || c.Removed != changes[i].Removed {
						t.Fatal("stat-only counts/storage differ")
					}
				}
			})
		}
	}
	palettes := []string{"server", "default"}
	for _, theme := range themes.Catalog() {
		palettes = append(palettes, theme.ID)
	}
	for _, palette := range palettes {
		for _, mode := range []string{"unified", "side", "stat"} {
			target := withQuery(withQuery(browseURL("demo", "diff", tip, ""), "from", base), "view", mode)
			w := withTheme(s, target, palette)
			expectStatus(t, w, 200)
			if !strings.Contains(w.Body.String(), `value="`+palette+`" selected`) {
				t.Fatal("palette selection lost")
			}
		}
	}
	for _, bad := range []string{"context=-1", "context=41", "context=no", "context=3&context=4", "space=bad", "view=bad"} {
		expectStatus(t, request(s, "GET", "/r/demo/diff?"+bad), 400)
		expectStatus(t, request(s, "GET", "/r/demo/commit?"+bad), 400)
	}
	// Per-file anchors survive path filtering and switches in context/view.
	anchorSet := func(body string) map[string]bool {
		set := make(map[string]bool)
		for _, m := range regexp.MustCompile(`id="(change-[a-f0-9]{64}(?:-(?:old|new)-\d+)?)"`).FindAllStringSubmatch(body, -1) {
			if set[m[1]] {
				t.Fatal("duplicate anchor")
			}
			set[m[1]] = true
		}
		return set
	}
	a := request(s, "GET", withQuery(browseURL("demo", "diff", tip, ""), "from", base))
	b := request(s, "GET", withQuery(withQuery(withQuery(browseURL("demo", "diff", tip, "review.txt"), "from", base), "context", "40"), "view", "side"))
	aIDs, bIDs := anchorSet(a.Body.String()), anchorSet(b.Body.String())
	shared := 0
	for id := range aIDs {
		if bIDs[id] {
			shared++
		}
	}
	if shared < 5 {
		t.Fatal("anchors changed across context/path/mode")
	}
	if !strings.Contains(b.Body.String(), `class="diff-note"`) {
		t.Fatal("missing-newline annotation lost in side view")
	}
}

func TestDiffDownloadsAndMergeControls(t *testing.T) {
	f, base, tip := diffSite(t)
	s := f.server(Config{})
	target := withQuery(browseURL("demo", "rawdiff", tip, ""), "from", base)
	w := request(s, "GET", target)
	expectStatus(t, w, 200)
	if !strings.Contains(w.Header().Get("Content-Disposition"), "attachment") || !strings.Contains(w.Body.String(), "GIT binary patch") {
		t.Fatal("raw download lost disposition/binary data")
	}
	want, err := f.repo.Source.RawDiff(context.Background(), base, tip, "", 3)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(w.Body.Bytes(), want) {
		t.Fatal("HTTP raw bytes differ")
	}
	head := request(s, "HEAD", target)
	expectStatus(t, head, 200)
	if head.Body.Len() != 0 || head.Header().Get("Content-Length") != strconv.Itoa(w.Body.Len()) {
		t.Fatal("HEAD semantics lost")
	}
	req := httptest.NewRequest("GET", target, nil)
	req.Header.Set("If-None-Match", w.Header().Get("ETag"))
	notModified := httptest.NewRecorder()
	s.ServeHTTP(notModified, req)
	expectStatus(t, notModified, 304)
	patch := request(s, "GET", browseURL("demo", "patch", tip, ""))
	expectStatus(t, patch, 200)
	if !strings.HasPrefix(patch.Body.String(), "From "+tip+" ") || !strings.Contains(patch.Body.String(), "GIT binary patch") {
		t.Fatal("email patch data missing")
	}
	// Unrelated oversized objects must not prevent a filtered export.
	root := f.command("rev-list", "--max-parents=0", "HEAD")
	limited := request(s, "GET", browseURL("demo", "rawdiff", root, "README.md"))
	expectStatus(t, limited, 200)
	for _, kind := range []string{"rawdiff", "patch"} {
		large := request(s, "GET", browseURL("demo", kind, root, ""))
		expectStatus(t, large, 413)
		if large.Header().Get("Content-Disposition") != "" || large.Header().Get("ETag") != "" {
			t.Fatal("failed export sent success headers")
		}
	}
	for _, target := range []string{"/r/demo/patch?path=README.md", "/r/demo/patch?from=HEAD", "/r/demo/rawdiff?space=all", "/r/demo/rawdiff?context=41"} {
		expectStatus(t, request(s, "GET", target), 400)
	}
	f.command("checkout", "-b", "side")
	if err := os.WriteFile(filepath.Join(f.path, "side.txt"), []byte("side\n"), 0644); err != nil {
		t.Fatal(err)
	}
	f.command("add", "side.txt")
	f.command("commit", "-m", "Side")
	f.command("checkout", "main")
	f.command("merge", "--no-ff", "side", "-m", "Merge")
	w = request(s, "GET", "/r/demo/commit?parent=2&context=7&space=eol&view=side")
	expectStatus(t, w, 200)
	link := findLink(t, w.Body.String(), "diff", "")
	u, _ := url.Parse(link)
	for key, want := range map[string]string{"from": f.command("rev-parse", "HEAD^2"), "context": "7", "space": "eol", "view": "side"} {
		if u.Query().Get(key) != want {
			t.Fatalf("Diff tab lost %s", key)
		}
	}
	if strings.Contains(w.Body.String(), "Download commit patch") {
		t.Fatal("merge offered a misleading email patch")
	}
	for _, m := range hrefPattern.FindAllStringSubmatch(w.Body.String(), -1) {
		u, _ := url.Parse(html.UnescapeString(m[1]))
		if u.Query().Get("parent") == "1" && u.Query().Get("view") != "side" {
			t.Fatal("parent selection lost diff options")
		}
	}
	expectStatus(t, request(s, "GET", "/r/demo/patch"), 409)
}
