package git

import (
	"os"
	"path/filepath"
	"testing"
)

func TestHistoryStateReadsContent(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	file := filepath.Join(f.path, ".git", "shallow")
	if err := os.WriteFile(file, []byte(f.root+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	stat, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	a, err := r.HistoryState(background)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(f.tip+"\n"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(file, stat.ModTime(), stat.ModTime()); err != nil {
		t.Fatal(err)
	}
	b, err := r.HistoryState(background)
	if err != nil {
		t.Fatal(err)
	}
	if a == b {
		t.Fatal("same-size, same-mtime shallow rewrite was missed")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	pinned, err := r.PinHistory(background, HistoryQuery{Range: f.root + "..HEAD", Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if pinned.Revision != f.tip || pinned.Range != f.root+".."+f.tip {
		t.Fatal("range was not pinned")
	}
}
