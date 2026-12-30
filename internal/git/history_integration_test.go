package git

import (
	"context"
	"os"
	"os/exec"
	"path"
	"sort"
	"strings"
	"testing"
)

func TestFullCgitFilteredHistory(t *testing.T) {
	dir := os.Getenv("NAKOVA_CGIT_REPO")
	if dir == "" {
		t.Skip("set NAKOVA_CGIT_REPO for filtered cgit history parity")
	}
	r := repository(t, library(t), dir)
	command := func(args ...string) []byte {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		data, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return data
	}
	if len(strings.Fields(string(command("rev-list", "HEAD")))) < 1000 {
		t.Fatal("audit requires full cgit history")
	}
	type profile struct {
		name string
		q    HistoryQuery
	}
	var profiles []profile
	dirs := make(map[string]bool)
	for _, record := range strings.Split(string(command("ls-tree", "-r", "-z", "HEAD")), "\x00") {
		if record == "" {
			continue
		}
		header, p, ok := strings.Cut(record, "\t")
		if !ok {
			t.Fatal("invalid ls-tree row")
		}
		profiles = append(profiles, profile{p, HistoryQuery{Path: p}})
		if strings.Fields(header)[1] == "blob" {
			profiles = append(profiles, profile{p + "-follow", HistoryQuery{Path: p, Follow: true}})
		}
		for parent := path.Dir(p); parent != "."; parent = path.Dir(parent) {
			dirs[parent] = true
		}
	}
	var parents []string
	for p := range dirs {
		parents = append(parents, p)
	}
	sort.Strings(parents)
	for _, p := range parents {
		profiles = append(profiles, profile{p + "-directory", HistoryQuery{Path: p}})
	}
	profiles = append(profiles, []profile{
		{"two-dot", HistoryQuery{Range: "HEAD~128..HEAD"}},
		{"three-dot", HistoryQuery{Range: "HEAD~50...HEAD~10"}},
		{"message", HistoryQuery{SearchField: "message", Search: "git"}},
		{"author", HistoryQuery{SearchField: "author", Search: "CHRISTIAN"}},
		{"committer", HistoryQuery{SearchField: "committer", Search: "jason"}},
		{"literal-metacharacters", HistoryQuery{Search: "["}},
		{"range-directory-search", HistoryQuery{Range: "HEAD~500..HEAD", Path: "tests", Search: "test"}},
		{"follow-search", HistoryQuery{Path: "ui-log.c", Follow: true, Search: "fix"}},
		{"follow-symmetric-range", HistoryQuery{Path: "ui-shared.c", Follow: true, Range: "HEAD~50...HEAD"}},
	}...)
	for _, profile := range profiles {
		t.Run(profile.name, func(t *testing.T) {
			q := profile.q
			q.Revision = "HEAD"
			q.Limit = 128
			args := []string{"--literal-pathspecs", "log", "--date-order", "--format=%H", "--no-show-signature"}
			if q.Follow {
				args = append(args, "--follow", "--find-renames=50%")
			}
			if q.Search != "" {
				field := q.SearchField
				if field == "" || field == "message" {
					field = "grep"
				}
				args = append(args, "--fixed-strings", "--regexp-ignore-case", "--"+field+"="+q.Search)
			}
			if q.Range != "" {
				args = append(args, q.Range)
			} else {
				args = append(args, "HEAD")
			}
			args = append(args, "--")
			if q.Path != "" {
				args = append(args, q.Path)
			}
			want := strings.Fields(string(command(args...)))
			var got []string
			for {
				page, err := r.History(context.Background(), q)
				if err != nil {
					t.Fatal(err)
				}
				got = append(got, historyIDs(page.Commits)...)
				if !page.More {
					break
				}
				if len(page.Commits) == 0 {
					t.Fatal("empty page has More")
				}
				q.Offset += len(page.Commits)
				q.Revision, q.Range = page.Revision, page.Range
			}
			if strings.Join(got, " ") != strings.Join(want, " ") {
				for i := 0; i < max(len(got), len(want)); i++ {
					if i >= len(got) || i >= len(want) || got[i] != want[i] {
						t.Fatalf("first mismatch %d, counts %d/%d\ngot %v\nwant %v", i, len(got), len(want), got[max(0, min(i-2, len(got))):min(len(got), i+4)], want[max(0, min(i-2, len(want))):min(len(want), i+4)])
					}
				}
			}
			t.Logf("%d ordered commits match Git across pagination", len(got))
		})
	}
	t.Logf("Verified %d full-history path, follow, search and range profiles", len(profiles))
}
