package web

import (
	"context"
	"fmt"
	"html"
	"github.com/littleli/nakova/internal/git"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type auditLine struct {
	Origin   string
	Old, New int
	Text     string
}
type auditHunk struct {
	Header                                 string
	OldStart, OldCount, NewStart, NewCount int
	Lines                                  []auditLine
}

var hunkRange = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)
var auditTags = regexp.MustCompile(`<[^>]+>`)

// Parse Git's patch independently, deriving line numbers from each hunk range.
func parseGitHunks(t *testing.T, patch string) map[string][]auditHunk {
	t.Helper()
	out := map[string][]auditHunk{}
	file := ""
	oldLine, newLine := 0, 0
	active := false
	for _, line := range strings.SplitAfter(patch, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			active = false
			file = ""
			continue
		}
		if !active && strings.HasPrefix(line, "--- a/") {
			file = strings.TrimSuffix(strings.TrimPrefix(line, "--- a/"), "\n")
		}
		if !active && strings.HasPrefix(line, "+++ b/") {
			file = strings.TrimSuffix(strings.TrimPrefix(line, "+++ b/"), "\n")
		}
		if m := hunkRange.FindStringSubmatch(line); m != nil {
			n := func(s string, def int) int {
				if s == "" {
					return def
				}
				v, err := strconv.Atoi(s)
				if err != nil {
					t.Fatal(err)
				}
				return v
			}
			h := auditHunk{Header: strings.TrimSuffix(line, "\n"), OldStart: n(m[1], 0), OldCount: n(m[2], 1), NewStart: n(m[3], 0), NewCount: n(m[4], 1)}
			out[file] = append(out[file], h)
			oldLine, newLine = h.OldStart, h.NewStart
			active = true
			continue
		}
		if !active || line == "" {
			continue
		}
		hs := out[file]
		h := &hs[len(hs)-1]
		if strings.HasPrefix(line, "\\ No newline at end of file") {
			if len(h.Lines) == 0 {
				t.Fatal("orphan EOF marker")
			}
			h.Lines[len(h.Lines)-1].Text = strings.TrimSuffix(h.Lines[len(h.Lines)-1].Text, "\n")
			h.Lines = append(h.Lines, auditLine{"\\", -1, -1, "\\ No newline at end of file\n"})
			out[file] = hs
			continue
		}
		l := auditLine{Old: -1, New: -1, Origin: line[:1], Text: line[1:]}
		switch line[0] {
		case ' ':
			l.Old = oldLine
			l.New = newLine
			oldLine++
			newLine++
		case '-':
			l.Old = oldLine
			oldLine++
		case '+':
			l.New = newLine
			newLine++
		default:
			t.Fatalf("unexpected patch line %q", line)
		}
		h.Lines = append(h.Lines, l)
		out[file] = hs
	}
	return out
}

func auditHunks(t *testing.T, label, patch string, changes []git.Change, rendered string) (int, int) {
	t.Helper()
	expected := parseGitHunks(t, patch)
	var expectedRows []auditLine
	var expectedHeaders []string
	for _, c := range changes {
		for _, h := range expected[c.New.Path] {
			expectedRows = append(expectedRows, h.Lines...)
			expectedHeaders = append(expectedHeaders, h.Header)
		}
	}
	headers := regexp.MustCompile(`(?s)<tr class="hunk"><td colspan="4"><pre>(.*?)</pre></td></tr>`).FindAllStringSubmatch(rendered, -1)
	if len(headers) != len(expectedHeaders) {
		t.Fatalf("rendered hunk count %s", label)
	}
	for i, h := range headers {
		if html.UnescapeString(h[1]) != expectedHeaders[i] {
			t.Fatalf("rendered hunk header %s: %q != %q", label, h[1], expectedHeaders[i])
		}
	}
	rowPattern := regexp.MustCompile(`(?s)<tr class="(context|addition|deletion|marker)"><td class="line-number">(.*?)</td><td class="line-number">(.*?)</td><td class="diff-prefix"><pre>(.*?)</pre></td><td class="line-content"><pre>(.*?)</pre></td></tr>`)
	rows := rowPattern.FindAllStringSubmatch(rendered, -1)
	if len(rows) != len(expectedRows) {
		t.Fatalf("rendered row count %s: %d != %d", label, len(rows), len(expectedRows))
	}
	for i, row := range rows {
		e := expectedRows[i]
		number := func(n int) string {
			if n < 0 {
				return ""
			}
			return strconv.Itoa(n)
		}
		prefix := e.Origin
		if prefix == "\\" {
			prefix = ""
		}
		strip := func(s string) string { return auditTags.ReplaceAllString(s, "") }
		if strip(row[2]) != number(e.Old) || strip(row[3]) != number(e.New) || html.UnescapeString(row[4]) != prefix || html.UnescapeString(row[5]) != strings.TrimSuffix(e.Text, "\n") {
			t.Fatalf("rendered line %s row %d: %q vs %+v", label, i, row, e)
		}
	}

	for _, c := range changes {
		var actual []auditHunk
		for _, h := range c.Hunks {
			v := auditHunk{Header: strings.TrimSuffix(h.Header, "\n"), OldStart: int(h.OldStart), OldCount: int(h.OldLines), NewStart: int(h.NewStart), NewCount: int(h.NewLines)}
			for _, line := range h.Lines {
				l := auditLine{string(line.Origin), int(line.OldLine), int(line.NewLine), line.Content}
				if line.Origin != ' ' && line.Origin != '+' && line.Origin != '-' {
					l.Origin = "\\"
					l.Old = -1
					l.New = -1
					l.Text = strings.TrimPrefix(l.Text, "\n")
				}
				v.Lines = append(v.Lines, l)
			}
			actual = append(actual, v)
		}
		if !reflect.DeepEqual(actual, expected[c.New.Path]) {
			t.Fatalf("hunk mismatch %s path %s\n got: %s\nwant: %s", label, c.New.Path, fmt.Sprintf("%+v", actual), fmt.Sprintf("%+v", expected[c.New.Path]))
		}
		delete(expected, c.New.Path)
	}
	if len(expected) != 0 {
		t.Fatalf("unmatched Git hunks %s: %v", label, expected)
	}
	return len(expectedHeaders), len(expectedRows)
}

func TestHunkParityRegressions(t *testing.T) {
	f := site(t)
	s := f.server(Config{})
	old := "typedef void (*filepair_fn)(struct diff_filepair *pair);\ntypedef void (*linediff_fn)(char *line, int len);\n\ntypedef enum {\n\tABOUT, COMMIT, SOURCE, EMAIL, AUTH\n} filter_type;\n\n"
	newText := strings.Replace(old, "typedef enum {", "typedef enum {\n\tDIFF_UNIFIED, DIFF_SSDIFF\n} diff_type;\n\ntypedef enum {", 1)
	longHeader := "extern void cgit_fprintf_filter(struct cgit_filter *filter, FILE *f, const char *prefix);\n"
	old += longHeader + "one\ntwo\nthree\nfour\nfive\nsix\n"
	newText += longHeader + "one\ntwo\nthree\ninserted\nfour\nfive\nsix\n"
	write := func(data string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(f.path, "parity.h"), []byte(data), 0644); err != nil {
			t.Fatal(err)
		}
		f.command("add", "parity.h")
		f.command("commit", "-m", "Hunk parity")
	}
	write(old)
	base := f.command("rev-parse", "HEAD")
	write(newText)
	compare := func(base string) {
		t.Helper()
		id := f.command("rev-parse", "HEAD")
		changes, err := f.repo.Source.Diff(context.Background(), base, id)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("git", "-C", f.path, "diff", "--no-ext-diff", "--no-textconv", "--no-color", "--diff-algorithm=myers", "--indent-heuristic", "--unified=3", base, id)
		patch, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		target := withQuery(browseURL("demo", "diff", id, ""), "from", base)
		w := request(s, "GET", target)
		expectStatus(t, w, 200)
		auditHunks(t, "isolated hunk regression", string(patch), changes, w.Body.String())
	}
	compare(base)
	base = f.command("rev-parse", "HEAD")
	write(strings.TrimSuffix(newText, "\n"))
	compare(base)
}
