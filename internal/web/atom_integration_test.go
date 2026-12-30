package web

import (
	"context"
	"encoding/xml"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/littleli/nakova/internal/git"
)

func TestFullCgitAtom(t *testing.T) {
	dir := os.Getenv("NAKOVA_CGIT_REPO")
	if dir == "" {
		t.Skip("set NAKOVA_CGIT_REPO for Atom/Git parity")
	}
	l, err := git.Load()
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	r, err := l.Open(context.Background(), dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(Config{BaseURL: "https://git.example", Repositories: []Repository{{Name: "cgit", Source: r}}})
	if err != nil {
		t.Fatal(err)
	}
	profiles := []url.Values{
		{}, {"path": {"README"}}, {"path": {"ui-log.c"}, "follow": {"1"}},
		{"search": {"author"}, "q": {"CHRISTIAN"}}, {"search": {"committer"}, "q": {"Jason"}},
		{"range": {"HEAD~100..HEAD"}, "search": {"message"}, "q": {"fix"}},
		{"path": {"filters"}, "range": {"HEAD~500..HEAD"}},
	}
	for _, q := range profiles {
		args := []string{"-C", dir, "--literal-pathspecs", "log", "--date-order", "--format=%H", "--max-count=20"}
		if q.Get("follow") == "1" {
			args = append(args, "--follow", "--find-renames=50%")
		}
		if query := q.Get("q"); query != "" {
			field := q.Get("search")
			if field == "message" {
				field = "grep"
			}
			args = append(args, "--fixed-strings", "--regexp-ignore-case", "--"+field+"="+query)
		}
		if revRange := q.Get("range"); revRange != "" {
			args = append(args, revRange)
		} else {
			args = append(args, "HEAD")
		}
		args = append(args, "--")
		if p := q.Get("path"); p != "" {
			args = append(args, p)
		}
		command := exec.Command("git", args...)
		data, err := command.Output()
		if err != nil {
			t.Fatal(err)
		}
		want := strings.Fields(string(data))
		w := request(s, "GET", "/r/cgit/atom?"+q.Encode())
		expectStatus(t, w, 200)
		var feed atomFeed
		if err := xml.Unmarshal(w.Body.Bytes(), &feed); err != nil {
			t.Fatal(err)
		}
		if len(feed.Entries) != len(want) {
			t.Fatalf("feed profile %v count", q)
		}
		for i, entry := range feed.Entries {
			if entry.ID != "urn:git:sha1:"+want[i] {
				t.Fatalf("feed order profile %v", q)
			}
			command := exec.Command("git", "-C", dir, "show", "-s", "--format=%ct%x00%at%x00%an%x00%ae%x00%B", want[i])
			data, err := command.Output()
			if err != nil {
				t.Fatal(err)
			}
			fields := strings.SplitN(string(data), "\x00", 5)
			commit, err := r.Commit(context.Background(), want[i])
			if err != nil {
				t.Fatal(err)
			}
			if entry.Updated != time.Unix(commit.Committer.UnixSeconds, 0).UTC().Format(time.RFC3339) || entry.Published != time.Unix(commit.Author.UnixSeconds, 0).UTC().Format(time.RFC3339) || entry.Author.Name != fields[2] || entry.Author.Email != fields[3] || strings.TrimSpace(entry.Content.Text) != strings.TrimSpace(fields[4]) {
				t.Fatalf("feed metadata mismatch %s", want[i])
			}
		}
	}
	t.Logf("Verified %d filtered Atom profiles against Git", len(profiles))
}
