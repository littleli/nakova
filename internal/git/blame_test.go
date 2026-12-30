package git

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"testing"
)

type blameRecord struct {
	ID, Path, Text, Summary string
	Original, Final         int
	Boundary                bool
}

func gitBlame(t *testing.T, dir, rev, path string) []blameRecord {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "-c", "blame.ignoreRevsFile=", "-c", "diff.indentHeuristic=false", "blame", "--diff-algorithm=myers", "--line-porcelain", "--no-progress", "--encoding=UTF-8", rev, "--", path)
	cmd.Env = gitEnv()
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("git blame %s: %v", path, err)
	}
	var rows []blameRecord
	var current blameRecord
	for _, line := range strings.Split(string(data), "\n") {
		if strings.HasPrefix(line, "\t") {
			current.Text = line[1:]
			rows = append(rows, current)
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 3 && len(fields[0]) == 40 {
			current = blameRecord{ID: fields[0]}
			current.Original, _ = strconv.Atoi(fields[1])
			current.Final, _ = strconv.Atoi(fields[2])
			continue
		}
		if strings.HasPrefix(line, "filename ") {
			current.Path = strings.TrimPrefix(line, "filename ")
			if strings.HasPrefix(current.Path, `"`) {
				current.Path, err = strconv.Unquote(current.Path)
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		if strings.HasPrefix(line, "summary ") {
			current.Summary = strings.TrimPrefix(line, "summary ")
		}
		if line == "boundary" {
			current.Boundary = true
		}
	}
	return rows
}

func checkBlame(t *testing.T, r *Repository, dir, rev, path string) int {
	t.Helper()
	want := gitBlame(t, dir, rev, path)
	got, err := r.Blame(background, rev, path)
	if err != nil {
		t.Fatal(err)
	}
	texts := strings.Split(string(got.Blob.Data), "\n")
	if len(texts) > 0 && texts[len(texts)-1] == "" {
		texts = texts[:len(texts)-1]
	}
	var rows []blameRecord
	for _, h := range got.Hunks {
		for n := 0; n < h.Lines; n++ {
			rows = append(rows, blameRecord{ID: h.Commit, Path: h.OriginalPath, Text: texts[h.Start+n-1], Summary: h.Summary, Original: h.OriginalStart + n, Final: h.Start + n, Boundary: h.Boundary})
		}
	}
	if len(rows) != len(want) {
		t.Fatalf("blame %s: %d != %d lines", path, len(rows), len(want))
	}
	for i := range rows {
		if rows[i] != want[i] {
			t.Fatalf("blame %s line %d\ngot %+v\nwant %+v", path, i+1, rows[i], want[i])
		}
	}
	return len(rows)
}

func TestBlame(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	for _, path := range []string{"README.md", "dir/renamed.txt", "empty", "run.sh", "link", "tab\tand\nnewline.txt", "žluťoučký.txt"} {
		t.Run(path, func(t *testing.T) { checkBlame(t, r, f.path, "HEAD", path) })
	}
	checkBlame(t, r, f.path, f.root, "README.md")
	f.git("mv", "README.md", "renamed.md")
	f.write("renamed.md", []byte("three\nkeep\nlast"), 0644)
	f.git("add", "renamed.md")
	f.git("commit", "-m", "Edited rename")
	checkBlame(t, r, f.path, "HEAD", "renamed.md")
	for _, path := range []string{"binary.bin", "dir", "submodule", "missing"} {
		if _, err := r.Blame(background, "HEAD", path); err == nil {
			t.Fatalf("accepted %s", path)
		}
	}
	ctx, cancel := context.WithCancel(background)
	cancel()
	if _, err := r.Blame(ctx, "HEAD", "renamed.md"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	var wg sync.WaitGroup
	failures := make(chan error, 8)
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 5; j++ {
				result, err := r.Blame(background, "HEAD", "renamed.md")
				if err != nil || len(result.Hunks) == 0 {
					failures <- fmt.Errorf("concurrent blame: %v", err)
					return
				}
			}
		}()
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
}
