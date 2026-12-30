package git

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
)

func TestHistoryConcurrentQueries(t *testing.T) {
	f := makeFixture(t)
	f.write("copied.txt", []byte("hello\n"), 0644)
	f.git("add", "copied.txt")
	f.git("commit", "-m", "Copy source")
	r := repository(t, library(t), f.path)
	queries := []HistoryQuery{
		{Path: "copied.txt", Follow: true},
		{Path: "dir", Range: f.root + "..HEAD"},
		{Path: "README.md", SearchField: "author", Search: "NAKOVA"},
		{Range: f.root + "..HEAD", SearchField: "message", Search: "Feature"},
	}
	wants := make([]string, len(queries))
	for i := range queries {
		q := &queries[i]
		q.Revision = "HEAD"
		q.Limit = 1000
		args := []string{"log", "--date-order", "--format=%H"}
		if q.Follow {
			args = append(args, "--follow", "--find-renames=50%")
		}
		if q.Search != "" {
			field := q.SearchField
			if field == "message" {
				field = "grep"
			}
			args = append(args, "--fixed-strings", "--regexp-ignore-case", "--"+field+"="+q.Search)
		}
		if q.Range != "" {
			args = append(args, q.Range)
		} else {
			args = append(args, q.Revision)
		}
		args = append(args, "--")
		if q.Path != "" {
			args = append(args, q.Path)
		}
		wants[i] = strings.Join(strings.Fields(f.text(args...)), " ")
	}
	var wg sync.WaitGroup
	failures := make(chan error, 8)
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			for repeat := 0; repeat < 8; repeat++ {
				i := (worker + repeat) % len(queries)
				page, err := r.History(background, queries[i])
				if err != nil || strings.Join(historyIDs(page.Commits), " ") != wants[i] {
					failures <- fmt.Errorf("query %d: %v", i, err)
					return
				}
			}
		}(worker)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	diffStates.Range(func(_, _ any) bool { t.Error("history leaked callback state"); return false })
}

func TestHistoryCopyFollowing(t *testing.T) {
	f := makeFixture(t)
	var lines []string
	for i := 0; i < 80; i++ {
		lines = append(lines, fmt.Sprintf("record %03d: original source material for copy detection", i))
	}
	f.write("copy-source.txt", []byte(strings.Join(lines, "\n")+"\n"), 0644)
	f.write("unrelated-large.bin", make([]byte, MaxBlobBytes+1), 0644)
	f.git("add", "copy-source.txt", "unrelated-large.bin")
	f.git("commit", "-m", "Source for copy")
	lines[10] = "An edited line in the copied file"
	f.write("copied.txt", []byte(strings.Join(lines, "\n")+"\n"), 0644)
	f.git("add", "copied.txt")
	f.git("commit", "-m", "Copy and edit")
	r := repository(t, library(t), f.path)
	check := func() {
		t.Helper()
		want := strings.Fields(f.text("log", "--date-order", "--follow", "--find-renames=50%", "--format=%H", "HEAD", "--", "copied.txt"))
		page, err := r.History(background, HistoryQuery{Revision: "HEAD", Path: "copied.txt", Follow: true, Limit: 100})
		if err != nil || strings.Join(historyIDs(page.Commits), " ") != strings.Join(want, " ") {
			t.Fatalf("copy following %v: got %v want %v", err, historyIDs(page.Commits), want)
		}
		if len(page.Commits) < 2 || page.Commits[len(page.Commits)-1].Path != "copy-source.txt" {
			t.Fatal("copy source path was lost")
		}
	}
	check()
	f.git("update-index", "--chmod=+x", "copied.txt")
	f.git("checkout-index", "-f", "copied.txt")
	f.git("commit", "-m", "Executable mode")
	check()
	f.git("rm", "copied.txt")
	f.git("commit", "-m", "Delete copied file")
	check()
}

func historyIDs(rows []HistoryCommit) []string {
	var ids []string
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	return ids
}

func TestFilteredHistory(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	for _, tc := range []struct {
		name string
		q    HistoryQuery
	}{
		{"all", HistoryQuery{}},
		{"file", HistoryQuery{Path: "README.md"}},
		{"directory", HistoryQuery{Path: "dir"}},
		{"deleted", HistoryQuery{Path: "dir/a+b name.txt"}},
		{"renamed", HistoryQuery{Path: "dir/renamed.txt"}},
		{"missing", HistoryQuery{Path: "does-not-exist"}},
		{"symlink", HistoryQuery{Path: "link"}},
		{"submodule", HistoryQuery{Path: "submodule"}},
		{"follow", HistoryQuery{Path: "dir/renamed.txt", Follow: true}},
		{"follow-missing", HistoryQuery{Path: "does-not-exist", Follow: true}},
		{"message", HistoryQuery{SearchField: "message", Search: "FULL MESSAGE"}},
		{"author", HistoryQuery{SearchField: "author", Search: "NAKOVA"}},
		{"committer", HistoryQuery{SearchField: "committer", Search: "example.invalid"}},
		{"two-dot", HistoryQuery{Range: f.root + "..HEAD"}},
		{"three-dot", HistoryQuery{Range: "feature/a+b...main"}},
		{"range-path", HistoryQuery{Range: f.root + "..HEAD", Path: "README.md"}},
		{"range-follow", HistoryQuery{Range: f.root + "..HEAD", Path: "dir/renamed.txt", Follow: true}},
		{"symmetric-follow", HistoryQuery{Range: "feature/a+b...main", Path: "README.md", Follow: true}},
		{"follow-search", HistoryQuery{Path: "dir/renamed.txt", Follow: true, SearchField: "message", Search: "ROOT"}},
		{"range-search", HistoryQuery{Range: f.root + "..HEAD", SearchField: "message", Search: "feature"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			q := tc.q
			q.Limit = 1000
			q.Revision = "HEAD"
			args := []string{"log", "--date-order", "--format=%H", "--no-show-signature"}
			if q.Follow {
				args = append(args, "--follow", "--find-renames=50%")
			}
			if q.Search != "" {
				field := "grep"
				if q.SearchField != "message" {
					field = q.SearchField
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
			want := strings.Fields(f.text(args...))
			page, err := r.History(background, q)
			if err != nil {
				t.Fatal(err)
			}
			got := historyIDs(page.Commits)
			if strings.Join(got, " ") != strings.Join(want, " ") {
				t.Fatalf("got %v\nwant %v", got, want)
			}
			q.Offset = 1
			q.Limit = 2
			page, err = r.History(background, q)
			if err != nil {
				t.Fatal(err)
			}
			lo := min(1, len(want))
			hi := min(3, len(want))
			if strings.Join(historyIDs(page.Commits), " ") != strings.Join(want[lo:hi], " ") || page.More != (len(want) > 3) {
				t.Fatalf("pagination: %+v want %v", page, want[lo:hi])
			}
		})
	}
	page, err := r.History(background, HistoryQuery{Path: "dir/renamed.txt", Follow: true, Limit: 100})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Commits) < 2 || page.Commits[len(page.Commits)-1].Path != "dir/a+b name.txt" {
		t.Fatalf("lost historical filename: %+v", page.Commits)
	}
	for _, q := range []HistoryQuery{{Follow: true}, {Path: "dir", Follow: true}, {Range: "..HEAD"}, {Range: "main....HEAD"}, {SearchField: "invalid"}, {Path: "../outside"}} {
		q.Limit = 50
		if _, err := r.History(background, q); !errors.Is(err, ErrHistoryQuery) {
			t.Fatalf("query %+v: %v", q, err)
		}
	}
	ctx, cancel := context.WithCancel(background)
	cancel()
	if _, err := r.History(ctx, HistoryQuery{Path: "README.md", Limit: 50}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	// Each endpoint is pinned independently; a moving ref cannot change page 2.
	q := HistoryQuery{Range: f.root + "..HEAD", Limit: 2}
	first, err := r.History(background, q)
	if err != nil {
		t.Fatal(err)
	}
	q.Range = first.Range
	q.Offset = 2
	before, err := r.History(background, q)
	if err != nil {
		t.Fatal(err)
	}
	f.git("commit", "--allow-empty", "-m", "Later")
	after, err := r.History(background, q)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("range moved: %v", err)
	}
}

func TestHistoryMergesAndEditedRenames(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	tree := func(value string) string {
		f.write("tracked", []byte(value), 0644)
		f.git("add", "tracked")
		return f.text("write-tree")
	}
	baseTree, leftTree, rightTree, mergeTree := tree("base\n"), tree("left\n"), tree("right\n"), tree("merge\n")
	commit := func(tick int, tree, msg string, parents ...string) string {
		f.tick = tick
		args := []string{"commit-tree", tree, "-m", msg}
		for _, p := range parents {
			args = append(args, "-p", p)
		}
		return f.text(args...)
	}
	root := commit(0, baseTree, "root")
	left := commit(100, leftTree, "left", root)
	hidden := commit(1, leftTree, "unchanged with skewed timestamp", left)
	right := commit(80, rightTree, "right", root)
	resolved := commit(110, mergeTree, "resolved merge", hidden, right)
	secondSame := commit(120, rightTree, "same as second parent", hidden, right)
	for _, tip := range []string{resolved, secondSame} {
		for _, follow := range []bool{false, true} {
			args := []string{"log", "--date-order", "--format=%H"}
			if follow {
				args = append(args, "--follow", "--find-renames=50%")
			}
			args = append(args, tip, "--", "tracked")
			want := strings.Fields(f.text(args...))
			page, err := r.History(background, HistoryQuery{Revision: tip, Path: "tracked", Follow: follow, Limit: 100})
			if err != nil || strings.Join(historyIDs(page.Commits), " ") != strings.Join(want, " ") {
				t.Fatalf("merge %s follow=%v: %v\ngot %v\nwant %v", tip, follow, err, historyIDs(page.Commits), want)
			}
		}
	}
	// Edited renames must follow content similarity, not just identical blobs.
	var lines []string
	for i := 0; i < 80; i++ {
		lines = append(lines, strings.Repeat(string(rune('a'+i%26)), 40))
	}
	f.write("before.txt", []byte(strings.Join(lines, "\n")+"\n"), 0644)
	f.git("add", "before.txt")
	f.git("commit", "-m", "Original file")
	f.git("mv", "before.txt", "after.txt")
	lines[10] = "Changed line with original text retained elsewhere"
	f.write("after.txt", []byte(strings.Join(lines, "\n")+"\n"), 0644)
	f.git("add", "after.txt")
	f.git("commit", "-m", "Rename and edit")
	page, err := r.History(background, HistoryQuery{Revision: "HEAD", Path: "after.txt", Follow: true, Limit: 100})
	want := strings.Fields(f.text("log", "--date-order", "--follow", "--find-renames=50%", "--format=%H", "HEAD", "--", "after.txt"))
	if err != nil || strings.Join(historyIDs(page.Commits), " ") != strings.Join(want, " ") {
		t.Fatalf("edited rename %v: got %v want %v", err, historyIDs(page.Commits), want)
	}
	if len(page.Commits) != 2 || page.Commits[1].Path != "before.txt" {
		t.Fatal("edited rename lost original path")
	}
	// An unrelated gitlink's target need not exist in this object database.
	f.write("fresh.txt", []byte("new file\n"), 0644)
	f.git("add", "fresh.txt")
	f.git("update-index", "--add", "--cacheinfo", "160000,1111111111111111111111111111111111111111,missing-submodule")
	f.git("commit", "-m", "Add file and absent gitlink target")
	page, err = r.History(background, HistoryQuery{Revision: "HEAD", Path: "fresh.txt", Follow: true, Limit: 100})
	if err != nil || len(page.Commits) != 1 {
		t.Fatalf("unrelated gitlink blocked following: %v %+v", err, page)
	}
	// A rename on one branch and edits under the old name on another branch.
	fileTree := func(name, value string) string {
		f.git("read-tree", "--empty")
		f.write(name, []byte(value), 0644)
		f.git("add", name)
		return f.text("write-tree")
	}
	original := strings.Join(lines, "\n") + "\n"
	rootRename := commit(130, fileTree("original-name", original), "rename root")
	leftRename := commit(140, fileTree("new-name", original), "left rename", rootRename)
	lines[20] = "right side edit"
	for _, tick := range []int{135, 150} {
		rightEdit := commit(tick, fileTree("original-name", strings.Join(lines, "\n")+"\n"), "right edit", rootRename)
		mergedRename := commit(160, fileTree("new-name", strings.Join(lines, "\n")+"\n"), "merged rename", leftRename, rightEdit)
		page, err = r.History(background, HistoryQuery{Revision: mergedRename, Path: "new-name", Follow: true, Limit: 100})
		want = strings.Fields(f.text("log", "--date-order", "--follow", "--find-renames=50%", "--format=%H", mergedRename, "--", "new-name"))
		if err != nil || strings.Join(historyIDs(page.Commits), " ") != strings.Join(want, " ") {
			t.Fatalf("merge rename tick=%d %v: got %v want %v", tick, err, historyIDs(page.Commits), want)
		}
	}
}
