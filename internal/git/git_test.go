//go:build (darwin || linux) && (amd64 || arm64)

package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var background = context.Background()

type fixture struct {
	t               testing.TB
	path            string
	tick            int
	root, tip, bare string
}

func gitEnv() []string {
	var env []string
	for _, value := range os.Environ() {
		if !strings.HasPrefix(value, "GIT_") {
			env = append(env, value)
		}
	}
	return append(env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_TERMINAL_PROMPT=0", "LC_ALL=C")
}

func (f *fixture) git(args ...string) []byte {
	f.t.Helper()
	f.tick++
	cmd := exec.Command("git", append([]string{"-C", f.path}, args...)...)
	date := fmt.Sprintf("%d +0530", 1700000000+f.tick*60)
	cmd.Env = append(gitEnv(), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)
	out, err := cmd.CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}
func (f *fixture) text(args ...string) string { return strings.TrimSpace(string(f.git(args...))) }
func (f *fixture) write(name string, data []byte, mode os.FileMode) {
	f.t.Helper()
	full := filepath.Join(f.path, name)
	if err := os.MkdirAll(filepath.Dir(full), 0755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(full, data, mode); err != nil {
		f.t.Fatal(err)
	}
}
func makeFixture(t testing.TB) *fixture {
	t.Helper()
	f := &fixture{t: t, path: filepath.Join(t.TempDir(), "repo")}
	if err := os.MkdirAll(f.path, 0755); err != nil {
		t.Fatal(err)
	}
	f.git("init", "--template=", "--initial-branch=main", "--object-format=sha1")
	f.git("config", "user.name", "Nakova Tést")
	f.git("config", "user.email", "test@example.invalid")
	f.git("config", "commit.gpgsign", "false")
	f.git("config", "tag.gpgsign", "false")
	f.git("config", "core.autocrlf", "false")
	f.write("README.md", []byte("one\nkeep\nlast\n"), 0644)
	f.write("dir/a+b name.txt", []byte("hello\n"), 0644)
	f.write("tab\tand\nnewline.txt", []byte("odd path\n"), 0644)
	f.write("žluťoučký.txt", []byte("unicode\n"), 0644)
	f.write("binary.bin", []byte{0, 1, 2, 255, 0, 10}, 0644)
	f.write("empty", nil, 0644)
	f.write("run.sh", []byte("#!/bin/sh\nexit 0\n"), 0755)
	if err := os.Symlink("README.md", filepath.Join(f.path, "link")); err != nil {
		t.Fatal(err)
	}
	f.git("add", ".")
	f.git("commit", "-m", "Root café\n\nFull message body.")
	f.root = f.text("rev-parse", "HEAD")
	f.git("checkout", "-b", "feature/a+b")
	f.write("feature.txt", []byte("feature\n"), 0644)
	f.git("add", ".")
	f.git("commit", "-m", "Feature")
	f.git("checkout", "main")
	f.write("README.md", []byte("two\nkeep\nlast"), 0644)
	f.write("binary.bin", []byte{0, 5, 6, 255, 0, 10}, 0644)
	f.git("mv", "dir/a+b name.txt", "dir/renamed.txt")
	f.git("add", ".")
	f.git("commit", "-m", "Edit and rename")
	f.git("merge", "--no-ff", "feature/a+b", "-m", "Merge feature")
	f.tip = f.text("rev-parse", "HEAD")
	f.git("tag", "lightweight", f.root)
	f.git("tag", "-a", "v1.0", "-m", "Annotated tag", f.tip)
	f.git("symbolic-ref", "refs/heads/alias", "refs/heads/main")
	f.git("update-index", "--add", "--cacheinfo", "160000,"+f.root+",submodule")
	f.git("commit", "-m", "Add gitlink")
	f.tip = f.text("rev-parse", "HEAD")
	f.git("gc", "--prune=now")
	f.bare = filepath.Join(t.TempDir(), "bare.git")
	f.git("clone", "--bare", "--no-local", f.path, f.bare)
	return f
}

func library(t testing.TB) *Library {
	t.Helper()
	l, err := Load()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	})
	return l
}
func repository(t testing.TB, l *Library, path string) *Repository {
	t.Helper()
	r, err := l.Open(background, path)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestEssentialOperations(t *testing.T) {
	f := makeFixture(t)
	l := library(t)
	t.Logf("purego/libgit2 %s; %s/%s; %s", l.Version, runtime.GOOS, runtime.GOARCH, l.Path)
	for _, path := range []string{f.path, f.bare} {
		t.Run(filepath.Base(path), func(t *testing.T) {
			r := repository(t, l, path)
			for _, rev := range []string{"HEAD", "main", "feature/a+b", "v1.0", "lightweight", f.root[:12]} {
				id, err := r.Resolve(background, rev)
				if err != nil {
					t.Fatal(err)
				}
				if want := f.text("rev-parse", rev+"^{commit}"); id != want {
					t.Fatalf("resolve %s: %s != %s", rev, id, want)
				}
			}
			commit, err := r.Commit(background, "v1.0")
			if err != nil {
				t.Fatal(err)
			}
			fields := strings.Split(f.text("show", "-s", "--format=%H%x00%B%x00%an%x00%ae%x00%at%x00%P", "v1.0^{commit}"), "\x00")
			if commit.ID != fields[0] || commit.Message != fields[1] || commit.Author.Name != fields[2] || commit.Author.Email != fields[3] || strconv.FormatInt(commit.Author.UnixSeconds, 10) != fields[4] || strings.Join(commit.Parents, " ") != fields[5] || commit.Author.OffsetMinutes != 330 || !reflect.DeepEqual(commit.Author, commit.Committer) {
				t.Fatalf("metadata mismatch: %+v vs %q", commit, fields)
			}
			if len(commit.Parents) != 2 {
				t.Fatalf("expected merge parents: %+v", commit)
			}
			root, err := r.Commit(background, f.root)
			if err != nil || len(root.Parents) != 0 || root.Message != "Root café\n\nFull message body.\n" {
				t.Fatalf("root: %+v, %v", root, err)
			}
			refs, err := r.Refs(background)
			if err != nil {
				t.Fatal(err)
			}
			var lines []string
			for _, ref := range refs {
				lines = append(lines, ref.Name+" "+ref.Target)
			}
			// Clone --bare may omit symbolic branch alias semantics, but preserves targets.
			cmd := exec.Command("git", "-C", path, "for-each-ref", "--format=%(refname) %(objectname)")
			cmd.Env = gitEnv()
			want, err := cmd.Output()
			if err != nil {
				t.Fatal(err)
			}
			if strings.Join(lines, "\n") != strings.TrimSpace(string(want)) {
				t.Fatalf("refs: %q != %q", lines, want)
			}
			log, err := r.Log(background, "HEAD", 100)
			if err != nil {
				t.Fatal(err)
			}
			var ids []string
			for _, c := range log {
				ids = append(ids, c.ID)
			}
			if want := f.text("log", "--date-order", "--format=%H", "HEAD"); strings.Join(ids, "\n") != want {
				t.Fatalf("history: %v != %s", ids, want)
			}
			short, err := r.Log(background, "HEAD", 2)
			if err != nil || len(short) != 2 {
				t.Fatalf("limited log: %v, %v", short, err)
			}
			for _, dir := range []string{"", "dir"} {
				entries, err := r.Tree(background, "HEAD", dir)
				if err != nil {
					t.Fatal(err)
				}
				var actual []string
				for _, e := range entries {
					kind := map[int32]string{1: "commit", 2: "tree", 3: "blob"}[e.Type]
					actual = append(actual, fmt.Sprintf("%06o %s %s\t%s", e.Mode, kind, e.ID, e.Name))
				}
				spec := "HEAD:" + dir
				want := bytes.TrimSuffix(f.git("ls-tree", "-z", spec), []byte{0})
				if strings.Join(actual, "\x00") != string(want) {
					t.Fatalf("tree %q: %q != %q", dir, actual, want)
				}
			}
			for _, name := range []string{"README.md", "binary.bin", "empty", "link", "dir/renamed.txt", "tab\tand\nnewline.txt", "žluťoučký.txt"} {
				b, err := r.Blob(background, "HEAD", name)
				if err != nil {
					t.Fatal(err)
				}
				if want := f.git("show", "HEAD:"+name); !bytes.Equal(b.Data, want) {
					t.Fatalf("blob %q: %q != %q", name, b.Data, want)
				}
				if b.ID != f.text("rev-parse", "HEAD:"+name) || b.Binary != (name == "binary.bin") {
					t.Fatalf("blob metadata %q: %+v", name, b)
				}
			}
		})
	}
	worktree := filepath.Join(t.TempDir(), "linked")
	f.git("worktree", "add", "--detach", worktree, "HEAD")
	r := repository(t, l, worktree)
	if id, err := r.Resolve(background, "HEAD"); err != nil || id != f.tip {
		t.Fatalf("linked worktree: %s %v", id, err)
	}
}

func TestDiff(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	changes, err := r.Diff(background, f.root, "v1.0")
	if err != nil {
		t.Fatal(err)
	}
	var actual []string
	var readme *Change
	for i := range changes {
		c := &changes[i]
		status := map[int32]string{1: "A", 2: "D", 3: "M", 4: "R100"}[c.Status]
		p := c.New.Path
		if c.Status == 4 {
			p = c.Old.Path + "\x00" + p
		}
		actual = append(actual, status+"\x00"+p)
		if c.New.Path == "README.md" {
			readme = c
		}
		if c.New.Path == "binary.bin" && (!c.Binary || len(c.Hunks) != 0) {
			t.Fatalf("binary diff: %+v", c)
		}
	}
	want := bytes.TrimSuffix(f.git("diff", "--name-status", "-z", "-M", f.root, "v1.0"), []byte{0})
	if strings.Join(actual, "\x00") != string(want) {
		t.Fatalf("diff names/status: %q != %q", actual, want)
	}
	if readme == nil || len(readme.Hunks) != 1 {
		t.Fatalf("missing README hunk: %+v", changes)
	}
	h := readme.Hunks[0]
	if h.OldStart != 1 || h.NewStart != 1 || h.OldLines != 3 || h.NewLines != 3 {
		t.Fatalf("hunk: %+v", h)
	}
	// Reconstruct Git's unified body from structured callbacks, including EOF markers.
	var body strings.Builder
	body.WriteString(h.Header)
	for _, line := range h.Lines {
		if line.Origin == ' ' || line.Origin == '+' || line.Origin == '-' {
			body.WriteByte(line.Origin)
		}
		body.WriteString(line.Content)
		if line.Origin == '+' && line.NewLine < 1 {
			t.Fatalf("bad added line number: %+v", line)
		}
		if line.Origin == '-' && line.OldLine < 1 {
			t.Fatalf("bad removed line number: %+v", line)
		}
	}
	patch := string(f.git("diff", "--no-ext-diff", "--no-color", f.root, "v1.0", "--", "README.md"))
	pos := strings.Index(patch, "@@")
	if pos < 0 || body.String() != patch[pos:] {
		t.Fatalf("hunk body: %q != %q", body.String(), patch)
	}
	root, err := r.Diff(background, "", f.root)
	if err != nil || len(root) != 8 {
		t.Fatalf("root diff: %d %v", len(root), err)
	}
	for _, c := range root {
		if c.Status != 1 {
			t.Fatalf("root status: %+v", c)
		}
	}
	same, err := r.Diff(background, "HEAD", "HEAD")
	if err != nil || len(same) != 0 {
		t.Fatalf("empty diff: %+v %v", same, err)
	}
	// Exercise deletion, executable bit and symlink changes separately.
	f.git("rm", "empty")
	f.git("update-index", "--chmod=-x", "run.sh")
	if err := os.Remove(filepath.Join(f.path, "link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("run.sh", filepath.Join(f.path, "link")); err != nil {
		t.Fatal(err)
	}
	f.git("add", "link")
	f.git("commit", "-m", "Delete and change modes")
	more, err := r.Diff(background, "HEAD^", "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	if len(more) != 3 {
		t.Fatalf("extra changes: %+v", more)
	}
	for _, c := range more {
		switch c.New.Path {
		case "empty":
			if c.Status != 2 {
				t.Fatal(c)
			}
		case "run.sh":
			if c.Old.Mode != 0100755 || c.New.Mode != 0100644 {
				t.Fatal(c)
			}
		case "link":
			if c.New.Mode != 0120000 {
				t.Fatal(c)
			}
		}
	}
}

func TestErrorsAndLimits(t *testing.T) {
	f := makeFixture(t)
	l := library(t)
	r := repository(t, l, f.path)
	if _, err := l.Open(background, filepath.Join(t.TempDir(), "missing")); err == nil {
		t.Fatal("expected missing repository error")
	}
	for _, rev := range []string{"missing-revision", "HEAD:README.md"} {
		if _, err := r.Resolve(background, rev); err == nil {
			t.Fatalf("expected resolution failure for %s", rev)
		}
	}
	for _, path := range []string{"missing", "dir", "../README.md", "README.md\x00junk", "/README.md"} {
		if _, err := r.Blob(background, "HEAD", path); err == nil {
			t.Fatalf("expected blob failure: %q", path)
		}
	}
	if _, err := r.Resolve(background, "HEAD\x00garbage"); err == nil {
		t.Fatal("NUL revision accepted")
	}
	if _, err := r.Tree(background, "HEAD", "README.md"); err == nil {
		t.Fatal("file treated as tree")
	}
	if _, err := r.Log(background, "HEAD", MaxCommits+1); err == nil {
		t.Fatal("unbounded log")
	}
	f.write("huge", make([]byte, MaxBlobBytes+1), 0644)
	f.git("add", "huge")
	f.git("commit", "-m", "Large blob")
	if _, err := r.Blob(background, "HEAD", "huge"); !errors.Is(err, ErrLimit) {
		t.Fatalf("blob limit: %v", err)
	}
	empty := filepath.Join(t.TempDir(), "unborn")
	f.git("init", "--template=", "--initial-branch=main", empty)
	u := repository(t, l, empty)
	if refs, err := u.Refs(background); err != nil || len(refs) != 0 {
		t.Fatalf("empty refs: %+v %v", refs, err)
	}
	if _, err := u.Resolve(background, "HEAD"); err == nil {
		t.Fatal("unborn HEAD resolved")
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Resolve(background, "HEAD"); !errors.Is(err, ErrClosed) {
		t.Fatalf("use after close: %v", err)
	}
}

// This context deterministically becomes canceled during callback traversal.
// It avoids relying on machine speed or timers to reach the native boundary.
type pollingContext struct {
	context.Context
	remaining atomic.Int32
}

func (c *pollingContext) Err() error {
	if c.remaining.Add(-1) <= 0 {
		return context.Canceled
	}
	return nil
}

func TestCancellationAndCallbackCleanup(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	ctx, cancel := context.WithCancel(background)
	cancel()
	checks := []func() error{
		func() error { _, e := r.Resolve(ctx, "HEAD"); return e }, func() error { _, e := r.Refs(ctx); return e },
		func() error { _, e := r.Log(ctx, "HEAD", 20); return e }, func() error { _, e := r.Tree(ctx, "HEAD", ""); return e },
		func() error { _, e := r.Blob(ctx, "HEAD", "README.md"); return e }, func() error { _, e := r.Diff(ctx, f.root, "HEAD"); return e },
	}
	for _, check := range checks {
		if err := check(); !errors.Is(err, context.Canceled) {
			t.Fatalf("pre-cancel: %v", err)
		}
	}
	c := &pollingContext{Context: background}
	c.remaining.Store(8)
	before := nextPayload.Load()
	if _, err := r.Diff(c, "", f.root); !errors.Is(err, context.Canceled) {
		t.Fatalf("callback cancellation: %v", err)
	}
	if nextPayload.Load() == before {
		t.Fatal("did not reach callback registration")
	}
	diffStates.Range(func(k, v any) bool { t.Errorf("leaked callback state %v", k); return true })
	// Beyond purego's 2000-trampoline ceiling: only four shared callbacks exist.
	for i := 0; i < 2100; i++ {
		if _, err := r.Diff(background, "HEAD", "HEAD"); err != nil {
			t.Fatalf("diff %d: %v", i, err)
		}
	}
}

func TestConcurrency(t *testing.T) {
	f := makeFixture(t)
	l := library(t)
	repos := []*Repository{repository(t, l, f.path), repository(t, l, f.bare)}
	const workers = 16
	const iterations = 20
	var wg sync.WaitGroup
	failures := make(chan error, workers)
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func(worker int) {
			defer wg.Done()
			r := repos[worker%len(repos)]
			for i := 0; i < iterations; i++ {
				id, err := r.Resolve(background, "HEAD")
				if err != nil || id != f.tip {
					failures <- fmt.Errorf("resolve: %s %v", id, err)
					return
				}
				if refs, err := r.Refs(background); err != nil || len(refs) != 5 {
					failures <- fmt.Errorf("refs: %d %v", len(refs), err)
					return
				}
				if log, err := r.Log(background, "HEAD", 100); err != nil || len(log) != 5 {
					failures <- fmt.Errorf("log: %d %v", len(log), err)
					return
				}
				if tree, err := r.Tree(background, "HEAD", ""); err != nil || len(tree) != 10 {
					failures <- fmt.Errorf("tree: %d %v", len(tree), err)
					return
				}
				if blob, err := r.Blob(background, "HEAD", "binary.bin"); err != nil || !bytes.Equal(blob.Data, []byte{0, 5, 6, 255, 0, 10}) {
					failures <- fmt.Errorf("blob: %+v %v", blob, err)
					return
				}
				if diff, err := r.Diff(background, f.root, "v1.0"); err != nil || len(diff) != 4 {
					failures <- fmt.Errorf("diff: %d %v", len(diff), err)
					return
				}
				// Distinct names expose accidental cross-thread or stale error messages.
				missing := fmt.Sprintf("missing-worker-%d-iteration-%d", worker, i)
				_, err = r.Resolve(background, missing)
				var native *Error
				if !errors.As(err, &native) || !strings.Contains(native.Message, missing) {
					failures <- fmt.Errorf("error isolation %s: %v", missing, err)
					return
				}
				runtime.Gosched()
			}
		}(worker)
	}
	wg.Wait()
	close(failures)
	for err := range failures {
		t.Error(err)
	}
	runtime.GC()
	diffStates.Range(func(k, v any) bool { t.Errorf("leaked callback state %v", k); return true })
}

func TestCloseWaitsForReaders(t *testing.T) {
	f := makeFixture(t)
	l := library(t)
	r := repository(t, l, f.path)
	entered, release, done := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() { done <- r.withRepo(background, func(uintptr) error { close(entered); <-release; return nil }) }()
	<-entered
	closed := make(chan error, 1)
	go func() { closed <- l.Close() }()
	select {
	case err := <-closed:
		t.Fatalf("closed while reader active: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if err := <-closed; err != nil {
		t.Fatal(err)
	}
	if _, err := r.Refs(background); !errors.Is(err, ErrClosed) {
		t.Fatalf("after close: %v", err)
	}
}

func TestLoadFailure(t *testing.T) {
	t.Setenv("NAKOVA_LIBGIT2", filepath.Join(t.TempDir(), "not-a-library"))
	if l, err := Load(); err == nil {
		l.Close()
		t.Fatal("explicit invalid library should not fall back")
	}
}

func TestDiffLimits(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	// Each failure must unwind through the native callback and release its state.
	assertLimit := func() {
		t.Helper()
		if _, err := r.Diff(background, "HEAD^", "HEAD"); !errors.Is(err, ErrLimit) {
			t.Fatalf("diff limit: %v", err)
		}
		diffStates.Range(func(k, v any) bool { t.Errorf("leaked callback state %v", k); return true })
	}
	f.write("many-lines.txt", bytes.Repeat([]byte("x\n"), MaxDiffLines+1), 0644)
	f.git("add", ".")
	f.git("commit", "-m", "Exceed line limit")
	assertLimit()
	f.write("long-line-a.txt", bytes.Repeat([]byte("x"), 9<<20), 0644)
	f.write("long-line-b.txt", bytes.Repeat([]byte("y"), 9<<20), 0644)
	f.git("add", ".")
	f.git("commit", "-m", "Exceed byte limit")
	assertLimit()
	for i := 0; i <= MaxDiffFiles; i++ {
		f.write(fmt.Sprintf("many-files/%04d", i), nil, 0644)
	}
	f.git("add", ".")
	f.git("commit", "-m", "Exceed file limit")
	assertLimit()
}

func TestMultipleLibraryLifetimes(t *testing.T) {
	f := makeFixture(t)
	l := library(t)
	r := repository(t, l, f.path)
	for i := 0; i < 10; i++ {
		other, err := Load()
		if err != nil {
			t.Fatal(err)
		}
		second := repository(t, other, f.path)
		if _, err := second.Diff(background, f.root, "v1.0"); err != nil {
			t.Fatal(err)
		}
		if err := other.Close(); err != nil {
			t.Fatal(err)
		}
		if id, err := r.Resolve(background, "HEAD"); err != nil || id != f.tip {
			t.Fatalf("other instance shutdown affected reader: %s %v", id, err)
		}
	}
	// Data returned by an operation stays valid after all its native owners close.
	b, err := r.Blob(background, "HEAD", "binary.bin")
	if err != nil {
		t.Fatal(err)
	}
	c, err := r.Commit(background, "HEAD")
	if err != nil {
		t.Fatal(err)
	}
	d, err := r.Diff(background, f.root, "v1.0")
	if err != nil {
		t.Fatal(err)
	}
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	runtime.GC()
	if !bytes.Equal(b.Data, []byte{0, 5, 6, 255, 0, 10}) || c.ID != f.tip || len(d) != 4 {
		t.Fatal("returned data depended on freed native objects")
	}
}

func BenchmarkReadGroup(b *testing.B) {
	f := makeFixture(b)
	r := repository(b, library(b), f.path)
	b.ResetTimer()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			if _, err := r.Log(background, "HEAD", 20); err != nil {
				b.Error(err)
				return
			}
			if _, err := r.Tree(background, "HEAD", ""); err != nil {
				b.Error(err)
				return
			}
			if _, err := r.Blob(background, "HEAD", "README.md"); err != nil {
				b.Error(err)
				return
			}
			if _, err := r.Diff(background, f.root, "v1.0"); err != nil {
				b.Error(err)
				return
			}
		}
	})
}
