package git

import (
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestFullCgitBlame(t *testing.T) {
	dir := os.Getenv("NAKOVA_CGIT_REPO")
	if dir == "" {
		t.Skip("set NAKOVA_CGIT_REPO for blame attribution audit")
	}
	r := repository(t, library(t), dir)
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
	ids := strings.Fields(command("rev-list", "--date-order", "HEAD"))
	if len(ids) < 1000 {
		t.Fatal("audit requires full cgit history")
	}
	profiles, lines := 0, 0
	for _, record := range strings.Split(command("ls-tree", "-r", "-z", "HEAD"), "\x00") {
		if record == "" {
			continue
		}
		header, path, _ := strings.Cut(record, "\t")
		if strings.Fields(header)[1] != "blob" {
			continue
		}
		blob, err := r.Blob(context.Background(), ids[0], path)
		if err != nil {
			t.Fatal(err)
		}
		if blob.Binary || !utf8.Valid(blob.Data) || len(blob.Data) > MaxBlameBytes {
			continue
		}
		t.Run(path, func(t *testing.T) { lines += checkBlame(t, r, dir, ids[0], path); profiles++ })
	}
	// Historical versions include ordinary commits, merges and the root.
	for i := 0; i < len(ids); i += 100 {
		t.Run(ids[i][:12], func(t *testing.T) { lines += checkBlame(t, r, dir, ids[i], "cgit.c"); profiles++ })
	}
	t.Logf("Verified %d blame profiles and %d attributed lines against Git", profiles, lines)
}
