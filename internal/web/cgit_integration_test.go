package web

import (
	"context"
	"fmt"
	"html"
	"net/url"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/littleli/nakova/internal/git"
)

// Opt-in audit of the supplied real repository. Ordinary CI keeps using the
// isolated fixtures; this audit never fetches or modifies the source checkout.
func TestFullCgitHistory(t *testing.T) {
	dir := os.Getenv("NAKOVA_CGIT_REPO")
	if dir == "" {
		t.Skip("set NAKOVA_CGIT_REPO to audit the full cgit checkout")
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
	ids := strings.Fields(command("log", "--date-order", "--format=%H", "HEAD"))
	if len(ids) < 1000 {
		t.Fatal("audit requires the full cgit history")
	}
	rowID := regexp.MustCompile(`<td class="mono"><a href="[^"]*ref=([a-f0-9]{40})">`)
	for offset := 0; offset < len(ids); offset += HistoryPageSize {
		target := withQuery(browseURL("cgit", "log", ids[0], ""), "offset", strconv.Itoa(offset))
		w := request(s, "GET", target)
		expectStatus(t, w, 200)
		var actual []string
		for _, match := range rowID.FindAllStringSubmatch(w.Body.String(), -1) {
			actual = append(actual, match[1])
		}
		end := min(offset+HistoryPageSize, len(ids))
		if !reflect.DeepEqual(actual, ids[offset:end]) {
			t.Fatalf("history offset %d:\ngot %v\nwant %v", offset, actual, ids[offset:end])
		}
		if strings.Contains(w.Body.String(), `rel="next"`) != (end < len(ids)) {
			t.Fatalf("next link at offset %d", offset)
		}
		if strings.Contains(w.Body.String(), `rel="prev"`) != (offset > 0) {
			t.Fatalf("previous link at offset %d", offset)
		}
	}
	t.Logf("Verified all %d history pages (%d commits)", (len(ids)+49)/50, len(ids))
	fields := strings.Split(command("log", "--date-order", "--format=%H%x00%P%x00%B%x00%an%x00%ae%x00%cn%x00%ce%x00%ai%x00%ci%x00", "HEAD"), "\x00")
	message := regexp.MustCompile(`(?s)<pre class="commit-message">(.*?)</pre>`)
	merges, comparisons := 0, 0
	totalHunks, totalLines := 0, 0
	for index := 0; index+8 < len(fields); index += 9 {
		f := fields[index : index+9]
		id := strings.TrimPrefix(f[0], "\n")
		parents := strings.Fields(f[1])
		c, err := source.Commit(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if c.Message != f[2] || strings.Join(c.Parents, " ") != f[1] || c.Author.Name != f[3] || c.Author.Email != f[4] || c.Committer.Name != f[5] || c.Committer.Email != f[6] || displayTime(c.Author) != f[7] || displayTime(c.Committer) != f[8] || c.Shallow {
			t.Fatalf("metadata mismatch %s: %+v vs %q", id, c, f)
		}
		w := request(s, "GET", browseURL("cgit", "commit", id, ""))
		if w.Code != 200 {
			t.Fatalf("commit %s: %d %s", id, w.Code, w.Body.String())
		}
		match := message.FindStringSubmatch(w.Body.String())
		if len(match) != 2 || html.UnescapeString(match[1]) != c.Message {
			t.Fatalf("rendered message mismatch %s", id)
		}
		bases := parents
		if len(bases) == 0 {
			bases = []string{""}
		}
		if len(parents) > 1 {
			merges++
		}
		for i, base := range bases {
			// Every commit's first-parent diff, plus every additional merge parent.
			changes, err := source.Diff(context.Background(), base, id)
			if err != nil {
				t.Fatalf("diff %s parent %d: %v", id, i+1, err)
			}
			patchArgs := []string{"-c", "core.quotePath=false", "diff-tree", "--no-commit-id", "-p", "-r", "--no-ext-diff", "--no-textconv", "--no-color", "--diff-algorithm=myers", "--indent-heuristic", "--unified=3", "--inter-hunk-context=0", "--find-renames=100%"}
			if base == "" {
				patchArgs = append(patchArgs, "--root", id)
			} else {
				patchArgs = append(patchArgs, base, id)
			}
			patch := command(patchArgs...)
			actual := map[string]string{}
			for _, change := range changes {
				switch change.Status {
				case 1:
					actual[change.New.Path] = "A"
				case 2:
					actual[change.Old.Path] = "D"
				case 3:
					actual[change.New.Path] = "M"
				case 4:
					actual[change.Old.Path] = "D"
					actual[change.New.Path] = "A"
				default:
					t.Fatalf("unexpected delta %s %+v", id, change)
				}
			}
			args := []string{"diff-tree", "--no-commit-id", "--name-status", "--no-renames", "-r", "-z"}
			if base == "" {
				args = append(args, "--root", id)
			} else {
				args = append(args, base, id)
			}
			raw := strings.TrimSuffix(command(args...), "\x00")
			expected := map[string]string{}
			if raw != "" {
				parts := strings.Split(raw, "\x00")
				for j := 0; j < len(parts); j += 2 {
					expected[parts[j+1]] = parts[j]
				}
			}
			if !reflect.DeepEqual(actual, expected) {
				t.Fatalf("file changes %s parent %d:\ngot %v\nwant %v", id, i+1, actual, expected)
			}
			target := browseURL("cgit", "diff", id, "")
			if base != "" {
				target = withQuery(target, "from", base)
			}
			w = request(s, "GET", target)
			if w.Code != 200 {
				t.Fatalf("HTTP diff %s parent %d: %d", id, i+1, w.Code)
			}
			views, added, removed := changeViews("cgit", base, id, "", changes)
			numArgs := []string{"diff-tree", "--no-commit-id", "--numstat", "-r", "-z", "--find-renames=100%"}
			if base == "" {
				numArgs = append(numArgs, "--root", id)
			} else {
				numArgs = append(numArgs, base, id)
			}
			gitAdded, gitRemoved := 0, 0
			for _, record := range strings.Split(command(numArgs...), "\x00") {
				values := strings.SplitN(record, "\t", 3)
				if len(values) != 3 || values[0] == "-" {
					continue
				}
				a, e := strconv.Atoi(values[0])
				if e != nil {
					t.Fatal(e)
				}
				d, e := strconv.Atoi(values[1])
				if e != nil {
					t.Fatal(e)
				}
				gitAdded += a
				gitRemoved += d
			}
			if added != gitAdded || removed != gitRemoved {
				t.Fatalf("line statistics %s parent %d: got +%d -%d want +%d -%d", id, i+1, added, removed, gitAdded, gitRemoved)
			}
			body := w.Body.String()
			hc, lc := auditHunks(t, fmt.Sprintf("%s parent %d", id, i+1), patch, changes, body)
			totalHunks += hc
			totalLines += lc
			if base != "" {
				u, _ := url.Parse(findLink(t, body, "diff", ""))
				if u.Query().Get("from") != base {
					t.Fatalf("comparison navigation lost base %s", base)
				}
			}
			if !strings.Contains(body, fmt.Sprintf("%d files changed", len(views))) || !strings.Contains(body, fmt.Sprintf("+%d", added)) || !strings.Contains(body, fmt.Sprintf("−%d", removed)) {
				t.Fatalf("HTTP diff stats %s parent %d", id, i+1)
			}
			if len(parents) > 1 {
				selected := withQuery(browseURL("cgit", "commit", id, ""), "parent", strconv.Itoa(i+1))
				w = request(s, "GET", selected)
				expectStatus(t, w, 200)
				if !strings.Contains(w.Body.String(), "<code>"+base[:12]+"</code>") {
					t.Fatalf("merge parent selection %s parent %d", id, i+1)
				}
				u, _ := url.Parse(findLink(t, w.Body.String(), "diff", ""))
				if u.Query().Get("from") != base {
					t.Fatalf("Diff tab lost merge parent %s parent %d", id, i+1)
				}
			}
			comparisons++
		}
	}
	t.Logf("Verified %d hunks and %d diff rows against Git", totalHunks, totalLines)
	t.Logf("Verified metadata and commit views for %d commits; %d merges; %d parent comparisons", len(ids), merges, comparisons)
}
