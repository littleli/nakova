package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestConcurrentDiffExports(t *testing.T) {
	f := makeFixture(t)
	f.write("compat.txt", []byte("old\n"+strings.Repeat("padding line\n", 300)+"\f\n"), 0644)
	f.git("add", "compat.txt")
	f.git("commit", "-m", "Before compatibility")
	base := f.text("rev-parse", "HEAD")
	f.write("compat.txt", []byte("new\n"+strings.Repeat("padding line\n", 300)+"\n"), 0644)
	f.git("add", "compat.txt")
	f.git("commit", "-m", "After compatibility")
	tip := f.text("rev-parse", "HEAD")
	r := repository(t, library(t), f.path)
	want, err := r.RawDiff(background, base, tip, "", 3)
	if err != nil {
		t.Fatal(err)
	}
	verifyAppliedDiff(t, f.path, base, tip, want)
	var wg sync.WaitGroup
	failures := make(chan error, 8)
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 5; i++ {
				if _, err := r.DiffWithOptions(background, base, tip, DiffOptions{Context: 0, Whitespace: "change", StatOnly: i%2 == 0}); err != nil {
					failures <- err
					return
				}
				raw, err := r.RawDiff(background, base, tip, "", 3)
				if err != nil || !bytes.Equal(raw, want) {
					failures <- fmt.Errorf("concurrent raw export: %v", err)
					return
				}
				if _, err := r.Patch(background, tip); err != nil {
					failures <- err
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
	diffStates.Range(func(_, _ any) bool { t.Error("diff export leaked callback state"); return false })
}

// Every index/object write is isolated, even when the source is the research
// checkout. Alternate objects are read-only and the real index is never used.
func verifyAppliedDiff(t *testing.T, repo, base, target string, patch []byte) {
	t.Helper()
	newDiffVerifier(t, repo)(base, target, patch)
}

func newDiffVerifier(t *testing.T, repo string) func(string, string, []byte) {
	t.Helper()
	cmd := exec.Command("git", "-C", repo, "rev-parse", "--git-path", "objects")
	cmd.Env = gitEnv()
	data, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	objects := strings.TrimSpace(string(data))
	if !filepath.IsAbs(objects) {
		objects = filepath.Join(repo, objects)
	}
	scratch := t.TempDir()
	odb := filepath.Join(scratch, "objects")
	if err := os.Mkdir(odb, 0755); err != nil {
		t.Fatal(err)
	}
	env := append(gitEnv(), "GIT_INDEX_FILE="+filepath.Join(scratch, "index"), "GIT_OBJECT_DIRECTORY="+odb, "GIT_ALTERNATE_OBJECT_DIRECTORIES="+objects)
	run := func(input []byte, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		cmd.Env = env
		cmd.Stdin = bytes.NewReader(input)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	return func(base, target string, patch []byte) {
		if base == "" {
			run(nil, "read-tree", "--empty")
		} else {
			run(nil, "read-tree", base)
		}
		if len(patch) > 0 {
			run(patch, "apply", "--cached", "--binary", "--unidiff-zero", "--whitespace=nowarn", "-")
		}
		got := run(nil, "write-tree")
		want := run(nil, "rev-parse", target+"^{tree}")
		if got != want {
			t.Fatalf("applied tree %s != %s", got, want)
		}
	}
}

func TestRawDiffAndEmailPatch(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	for _, pair := range [][2]string{{"", f.root}, {f.root, f.tip}, {f.text("rev-parse", "HEAD~1^2"), f.text("rev-parse", "HEAD~1")}} {
		for _, contextLines := range []int{3, 10} {
			raw, err := r.RawDiff(background, pair[0], pair[1], "", contextLines)
			if err != nil {
				t.Fatal(err)
			}
			verifyAppliedDiff(t, f.path, pair[0], pair[1], raw)
			if !bytes.Contains(raw, []byte("GIT binary patch")) && pair[0] == "" {
				t.Fatal("binary patch data missing")
			}
		}
	}
	for _, rev := range []string{f.root, f.text("rev-parse", "HEAD~2"), f.tip} {
		patch, err := r.Patch(background, rev)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), "change.patch")
		if err := os.WriteFile(file, patch, 0600); err != nil {
			t.Fatal(err)
		}
		dest := filepath.Join(t.TempDir(), "apply")
		f.git("clone", "--shared", "--no-checkout", "--template=", f.path, dest)
		run := func(args ...string) string {
			t.Helper()
			cmd := exec.Command("git", append([]string{"-C", dest}, args...)...)
			cmd.Env = gitEnv()
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("git %v: %v\n%s\npatch: %.3000s", args, err, out, patch)
			}
			return string(out)
		}
		run("config", "user.name", "Importer")
		run("config", "user.email", "import@example.invalid")
		run("config", "commit.gpgsign", "false")
		c, err := r.Commit(background, rev)
		if err != nil {
			t.Fatal(err)
		}
		if len(c.Parents) == 0 {
			run("switch", "--orphan", "imported")
		} else {
			run("checkout", "--detach", c.Parents[0])
		}
		run("-c", "core.hooksPath=/dev/null", "am", "--keep-cr", "--whitespace=nowarn", file)
		if strings.TrimSpace(run("rev-parse", "HEAD^{tree}")) != f.text("rev-parse", rev+"^{tree}") {
			t.Fatal("email patch tree differs")
		}
		want := f.text("show", "-s", "--format=%an%x00%ae%x00%at%x00%ai%x00%B", rev)
		got := strings.TrimSpace(run("show", "-s", "--format=%an%x00%ae%x00%at%x00%ai%x00%B", "HEAD"))
		if got != want {
			t.Fatalf("email metadata:\ngot %q\nwant %q", got, want)
		}
	}
	if _, err := r.Patch(background, "HEAD~1"); !errors.Is(err, ErrPatchUnavailable) {
		t.Fatalf("merge email patch: %v", err)
	}
	ctx, cancel := context.WithCancel(background)
	cancel()
	if _, err := r.RawDiff(ctx, f.root, f.tip, "", 3); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
}

func TestExportTypeChangesAndEmptyCommits(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	base := f.tip
	if err := os.Remove(filepath.Join(f.path, "README.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../outside", filepath.Join(f.path, "README.md")); err != nil {
		t.Fatal(err)
	}
	f.git("add", "README.md")
	f.git("commit", "-m", "Turn file into symlink")
	tip := f.text("rev-parse", "HEAD")
	changes, err := r.Diff(background, base, tip)
	if err != nil {
		t.Fatal(err)
	}
	if len(changes) != 1 || changes[0].Status != 8 {
		t.Fatalf("type change metadata: %+v", changes)
	}
	raw, err := r.RawDiff(background, base, tip, "", 3)
	if err != nil {
		t.Fatal(err)
	}
	verifyAppliedDiff(t, f.path, base, tip, raw)
	f.git("commit", "--allow-empty", "-m", "Empty")
	if _, err := r.Patch(background, "HEAD"); !errors.Is(err, ErrPatchUnavailable) {
		t.Fatalf("empty patch: %v", err)
	}
}
