package git

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

type parityHunk struct {
	Header string
	Lines  []Line
}

var parityRange = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+(\d+)(?:,(\d+))? @@`)

// Parse the Git reference independently of the libgit2 hunk/line structures.
func referenceDiff(t *testing.T, data string) map[string][]parityHunk {
	t.Helper()
	out := make(map[string][]parityHunk)
	file := ""
	active := false
	old, new := 0, 0
	for _, line := range strings.SplitAfter(data, "\n") {
		if strings.HasPrefix(line, "diff --git ") {
			file = ""
			active = false
			continue
		}
		if !active && strings.HasPrefix(line, "--- a/") {
			file = strings.TrimSuffix(strings.TrimPrefix(line, "--- a/"), "\n")
		}
		if !active && strings.HasPrefix(line, "+++ b/") {
			file = strings.TrimSuffix(strings.TrimPrefix(line, "+++ b/"), "\n")
		}
		if m := parityRange.FindStringSubmatch(line); m != nil {
			old, _ = strconv.Atoi(m[1])
			new, _ = strconv.Atoi(m[3])
			out[file] = append(out[file], parityHunk{Header: strings.TrimSuffix(line, "\n")})
			active = true
			continue
		}
		if !active || line == "" {
			continue
		}
		hs := out[file]
		h := &hs[len(hs)-1]
		if strings.HasPrefix(line, "\\ No newline at end of file") {
			h.Lines[len(h.Lines)-1].Content = strings.TrimSuffix(h.Lines[len(h.Lines)-1].Content, "\n")
			h.Lines = append(h.Lines, Line{'\\', -1, -1, "\\ No newline at end of file\n"})
			out[file] = hs
			continue
		}
		l := Line{Origin: line[0], OldLine: -1, NewLine: -1, Content: line[1:]}
		switch l.Origin {
		case ' ':
			l.OldLine, l.NewLine = int32(old), int32(new)
			old++
			new++
		case '-':
			l.OldLine = int32(old)
			old++
		case '+':
			l.NewLine = int32(new)
			new++
		default:
			t.Fatalf("unexpected Git patch row %q", line)
		}
		h.Lines = append(h.Lines, l)
		out[file] = hs
	}
	return out
}

func compareOptionHunks(t *testing.T, label, reference string, changes []Change) {
	t.Helper()
	want := referenceDiff(t, reference)
	for _, c := range changes {
		var got []parityHunk
		added, removed := 0, 0
		for _, h := range c.Hunks {
			v := parityHunk{Header: strings.TrimSuffix(h.Header, "\n")}
			for _, l := range h.Lines {
				switch l.Origin {
				case '+':
					added++
				case '-':
					removed++
				case ' ':
				default:
					l.Origin = '\\'
					l.OldLine, l.NewLine = -1, -1
					l.Content = strings.TrimPrefix(l.Content, "\n")
				}
				v.Lines = append(v.Lines, l)
			}
			got = append(got, v)
		}
		if !reflect.DeepEqual(got, want[c.New.Path]) {
			t.Fatalf("hunk mismatch %s path %s\ngot %+v\nwant %+v", label, c.New.Path, got, want[c.New.Path])
		}
		if c.Added != added || c.Removed != removed {
			t.Fatalf("stat counts mismatch %s path %s", label, c.New.Path)
		}
		delete(want, c.New.Path)
	}
	if len(want) != 0 {
		t.Fatalf("missing hunks %s", label)
	}
}

func compareGitStats(t *testing.T, label, data string, changes []Change) {
	t.Helper()
	want := make(map[string][2]int)
	records := strings.Split(data, "\x00")
	for i := 0; i < len(records); i++ {
		if records[i] == "" {
			continue
		}
		fields := strings.SplitN(records[i], "\t", 3)
		if len(fields) != 3 {
			t.Fatalf("invalid numstat %q", records[i])
		}
		path := fields[2]
		if path == "" {
			i += 2
			if i >= len(records) {
				t.Fatal("incomplete rename numstat")
			}
			path = records[i]
		}
		added, removed := 0, 0
		if fields[0] != "-" {
			var err error
			added, err = strconv.Atoi(fields[0])
			if err != nil {
				t.Fatal(err)
			}
			removed, err = strconv.Atoi(fields[1])
			if err != nil {
				t.Fatal(err)
			}
		}
		want[path] = [2]int{added, removed}
	}
	for _, c := range changes {
		expected, ok := want[c.New.Path]
		if !ok || expected != [2]int{c.Added, c.Removed} || len(c.Hunks) != 0 {
			t.Fatalf("stat mismatch %s path %s: %d/%d want %v", label, c.New.Path, c.Added, c.Removed, expected)
		}
		delete(want, c.New.Path)
	}
	if len(want) != 0 {
		t.Fatalf("missing stat records %s: %v", label, want)
	}
}

func TestFullCgitDiffOptions(t *testing.T) {
	dir := os.Getenv("NAKOVA_CGIT_REPO")
	if dir == "" {
		t.Skip("set NAKOVA_CGIT_REPO for full-history diff options and export audit")
	}
	command := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		cmd.Env = gitEnv()
		data, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return string(data)
	}
	commits := strings.Split(strings.TrimSpace(command("rev-list", "--date-order", "--parents", "HEAD")), "\n")
	if len(commits) < 1000 {
		t.Fatal("audit requires full cgit history")
	}
	r := repository(t, library(t), dir)
	verify := newDiffVerifier(t, dir)
	comparisons, profiles, statProfiles := 0, 0, 0
	for _, record := range commits {
		fields := strings.Fields(record)
		tip := fields[0]
		parents := fields[1:]
		if len(parents) == 0 {
			parents = []string{""}
		}
		for _, base := range parents {
			for _, contextLines := range []int{0, 3, 40} {
				for _, space := range []string{"include", "change", "all", "eol"} {
					options := DiffOptions{Context: contextLines, Whitespace: space}
					args := []string{"-c", "core.quotePath=false", "diff-tree", "--no-commit-id", "-p", "-r", "--no-ext-diff", "--no-textconv", "--no-color", "--diff-algorithm=myers", "--indent-heuristic", "--find-renames=100%", "--inter-hunk-context=0", fmt.Sprintf("--unified=%d", contextLines)}
					switch space {
					case "change":
						args = append(args, "--ignore-space-change")
					case "all":
						args = append(args, "--ignore-all-space")
					case "eol":
						args = append(args, "--ignore-space-at-eol")
					}
					if base == "" {
						args = append(args, "--root", tip)
					} else {
						args = append(args, base, tip)
					}
					reference := command(args...)
					changes, err := r.DiffWithOptions(context.Background(), base, tip, options)
					if err != nil {
						t.Fatal(err)
					}
					compareOptionHunks(t, fmt.Sprintf("%s %s context=%d space=%s", base, tip, contextLines, space), reference, changes)
					profiles++
				}
			}
			for _, space := range []string{"include", "change", "all", "eol"} {
				args := []string{"diff-tree", "--no-commit-id", "--numstat", "-z", "-r", "--no-ext-diff", "--no-textconv", "--diff-algorithm=myers", "--indent-heuristic", "--find-renames=100%"}
				switch space {
				case "change":
					args = append(args, "--ignore-space-change")
				case "all":
					args = append(args, "--ignore-all-space")
				case "eol":
					args = append(args, "--ignore-space-at-eol")
				}
				if base == "" {
					args = append(args, "--root", tip)
				} else {
					args = append(args, base, tip)
				}
				data := command(args...)
				stats, err := r.DiffWithOptions(context.Background(), base, tip, DiffOptions{Context: 3, Whitespace: space, StatOnly: true})
				if err != nil {
					t.Fatal(err)
				}
				compareGitStats(t, tip+" "+space, data, stats)
				statProfiles++
			}
			raw, err := r.RawDiff(context.Background(), base, tip, "", 3)
			if err != nil {
				t.Fatalf("raw %s %s: %v", base, tip, err)
			}
			verify(base, tip, raw)
			comparisons++
			if comparisons%100 == 0 {
				t.Logf("Checked %d parent comparisons", comparisons)
			}
		}
	}
	t.Logf("Verified %d Git hunk profiles, %d stat profiles and %d raw patch tree round trips, including every merge parent", profiles, statProfiles, comparisons)
}
