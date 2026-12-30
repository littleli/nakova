package web

import (
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/littleli/nakova/internal/git"
)

const HistoryPageSize = 50

type NavLink struct {
	Name, URL string
	Active    bool
}
type CommitView struct {
	ID, URL, Subject, Message, Author, Email, Date, Committer, CommitterEmail, CommitterDate string
	Shallow                                                                                  bool
	PathURL, Path                                                                            string
	Labels                                                                                   []Link
}
type DiffLineView struct{ OldLine, NewLine, Prefix, Text, Class, OldAnchor, NewAnchor, MarkerSide string }
type DiffCellView struct{ Number, Anchor, Text, Class, Note string }
type SideRowView struct{ Old, New DiffCellView }
type HunkView struct {
	Header   string
	Lines    []DiffLineView
	SideRows []SideRowView
}
type ChangeView struct {
	Anchor, Status, OldPath, NewPath, OldURL, NewURL, OldID, NewID, OldMode, NewMode string
	Binary                                                                           bool
	Hunks                                                                            []HunkView
	Added, Removed                                                                   int
}

func withQuery(raw, key, value string) string {
	u, _ := url.Parse(raw)
	q := u.Query()
	q.Set(key, value)
	u.RawQuery = q.Encode()
	return u.String()
}
func displayTime(s git.Signature) string {
	return time.Unix(s.UnixSeconds, 0).In(time.FixedZone("", int(s.OffsetMinutes)*60)).Format("2006-01-02 15:04:05 -0700")
}
func commitView(repo string, c git.Commit) CommitView {
	subject, _, _ := strings.Cut(c.Message, "\n")
	if subject == "" {
		subject = "(no commit message)"
	}
	return CommitView{ID: c.ID, URL: browseURL(repo, "commit", c.ID, ""), Subject: subject, Message: c.Message, Author: c.Author.Name, Email: c.Author.Email, Date: displayTime(c.Author), Committer: c.Committer.Name, CommitterEmail: c.Committer.Email, CommitterDate: displayTime(c.Committer), Shallow: c.Shallow}
}

func (s *Server) history(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selectRequest(w, r, false, "offset", "search", "q", "range", "follow", "showmsg")
	if !ok {
		return
	}
	offset := 0
	if raw, ok := r.URL.Query()["offset"]; ok {
		var err error
		offset, err = strconv.Atoi(raw[0])
		if err != nil || offset < 0 || offset > git.MaxLogOffset {
			s.fail(w, r, 400, "Invalid history offset")
			return
		}
	}
	for _, key := range []string{"follow", "showmsg"} {
		if values, exists := r.URL.Query()[key]; exists && values[0] != "0" && values[0] != "1" {
			s.fail(w, r, 400, "Expected 0 or 1 for "+key)
			return
		}
	}
	q, err := historyInputs(r, v, offset, HistoryPageSize)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	v.FeedURL = historyFeedURL(repo.Name, q)
	page, err := s.historyPage(r.Context(), repo, q)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	v.Commit, v.HistoryRange, v.SearchField, v.SearchQuery, v.Follow, v.ExpandMessages = page.Revision, page.Range, q.SearchField, q.Search, q.Follow, r.URL.Query().Get("showmsg") == "1"
	v.TreeURL = browseURL(repo.Name, "tree", v.Commit, "")
	for i := range v.Breadcrumbs {
		v.Breadcrumbs[i].URL = withQuery(v.Breadcrumbs[i].URL, "ref", v.Commit)
	}
	for _, row := range page.Commits {
		c := commitView(repo.Name, row.Commit)
		if row.Path != "" && row.PathType != 0 {
			kind := "file"
			if row.PathType == 2 {
				kind = "tree"
			}
			if row.PathType != 1 {
				c.PathURL = browseURL(repo.Name, kind, row.ID, row.Path)
				c.Path = row.Path
			}
		}
		v.History = append(v.History, c)
	}
	base := browseURL(repo.Name, "log", v.Commit, v.Path)
	for key, value := range map[string]string{"search": v.SearchField, "q": v.SearchQuery, "range": v.HistoryRange} {
		if value != "" {
			base = withQuery(base, key, value)
		}
	}
	if v.Follow {
		base = withQuery(base, "follow", "1")
	}
	if v.ExpandMessages {
		base = withQuery(base, "showmsg", "1")
	}
	v.HistoryURL = base
	if offset > 0 {
		previous := max(0, offset-HistoryPageSize)
		v.PreviousURL = withQuery(base, "offset", strconv.Itoa(previous))
	}
	if page.More && offset+HistoryPageSize <= git.MaxLogOffset {
		v.NextURL = withQuery(base, "offset", strconv.Itoa(offset+HistoryPageSize))
	}
	if page.More && v.NextURL == "" {
		v.Message = "Older history is beyond the browsing scan limit."
	}
	if page.Shallow && !page.More {
		v.Message = "History ends at a shallow boundary in this repository."
	}
	if err := s.revisions(r, repo, &v); err != nil {
		s.gitError(w, r, err)
		return
	}
	if err := s.historyLabels(r, repo, &v); err != nil {
		s.gitError(w, r, err)
		return
	}
	if v.Path != "" {
		v.Breadcrumbs[len(v.Breadcrumbs)-1].URL = ""
	}
	v.Kind = "log"
	v.Title = "History · " + repo.Name
	s.render(w, r, 200, v)
}

func (s *Server) historyLabels(r *http.Request, repo Repository, v *View) error {
	if len(v.History) == 0 {
		return nil
	}
	refs, err := repo.Source.Refs(r.Context())
	if err != nil {
		return err
	}
	rows := make(map[string]int)
	for i, c := range v.History {
		rows[c.ID] = i
	}
	for _, ref := range refs {
		id := ref.Target
		isTag := strings.HasPrefix(ref.Name, "refs/tags/")
		if !isTag && !strings.HasPrefix(ref.Name, "refs/heads/") {
			continue
		}
		if isTag {
			info, err := s.referenceInfo(r.Context(), repo, ref)
			if err != nil {
				if r.Context().Err() != nil {
					return r.Context().Err()
				}
				continue
			}
			if info.TargetType != "commit" {
				continue
			}
			id = info.TargetID
		}
		if index, ok := rows[id]; ok {
			name := strings.TrimPrefix(ref.Name, "refs/heads/")
			link := browseURL(repo.Name, "tree", id, "")
			if isTag {
				name = strings.TrimPrefix(ref.Name, "refs/tags/")
				link = withQuery(browseURL(repo.Name, "tag", "", ""), "name", name)
			}
			v.History[index].Labels = append(v.History[index].Labels, Link{name, link})
		}
	}
	return nil
}

func (s *Server) commit(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selection(w, r, "parent", "context", "space", "view")
	if !ok {
		return
	}
	if v.Path != "" {
		s.fail(w, r, 400, "Commit view does not accept a path")
		return
	}
	options, ok := s.diffOptions(w, r, &v)
	if !ok {
		return
	}
	c, err := repo.Source.Commit(r.Context(), v.Commit)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	v.CommitInfo = commitView(repo.Name, c)
	parent := 1
	if raw, ok := r.URL.Query()["parent"]; ok {
		parent, err = strconv.Atoi(raw[0])
		if err != nil || parent < 1 || parent > len(c.Parents) {
			s.fail(w, r, 400, "Invalid parent selection")
			return
		}
	}
	if len(c.Parents) > 0 {
		v.Base = c.Parents[parent-1]
		v.SelectedParent = parent
	}
	for i, id := range c.Parents {
		v.Parents = append(v.Parents, Link{fmt.Sprintf("Parent %d · %s", i+1, id), diffOptionsURL(withQuery(browseURL(repo.Name, "commit", c.ID, ""), "parent", strconv.Itoa(i+1)), v)})
	}
	for _, id := range c.Parents {
		v.ParentCommits = append(v.ParentCommits, Link{id, browseURL(repo.Name, "commit", id, "")})
	}
	if c.Shallow {
		v.Message = "This is a shallow history boundary. Parent contents are not available for comparison."
		v.Base = ""
		v.Parents = nil
		for i := range v.ParentCommits {
			v.ParentCommits[i].URL = ""
		}
	} else {
		changes, err := repo.Source.DiffWithOptions(r.Context(), v.Base, c.ID, options)
		if err != nil {
			s.gitError(w, r, err)
			return
		}
		v.Changes, v.Added, v.Removed = changeViews(repo.Name, v.Base, c.ID, "", changes)
		populateSideRows(&v)
		setDiffDownloads(&v, len(c.Parents) <= 1)
	}
	if err := s.revisions(r, repo, &v); err != nil {
		s.gitError(w, r, err)
		return
	}
	v.Kind = "commit"
	v.Title = v.CommitInfo.Subject
	s.render(w, r, 200, v)
}

func (s *Server) diff(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selection(w, r, "from", "context", "space", "view")
	if !ok {
		return
	}
	options, ok := s.diffOptions(w, r, &v)
	if !ok {
		return
	}
	var err error
	v.CompareFrom = r.URL.Query().Get("from")
	if from := r.URL.Query().Get("from"); from != "" {
		v.Base, err = repo.Source.Resolve(r.Context(), from)
	} else {
		var c git.Commit
		c, err = repo.Source.Commit(r.Context(), v.Commit)
		if err == nil && c.Shallow {
			v.Kind = "diff"
			v.Title = "Compare revisions"
			v.Message = "Earlier history is not available in this shallow repository. Choose an available starting revision to compare."
			if err := s.revisions(r, repo, &v); err != nil {
				s.gitError(w, r, err)
				return
			}
			s.render(w, r, 409, v)
			return
		}
		if len(c.Parents) > 0 {
			v.Base = c.Parents[0]
		}
	}
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	changes, err := repo.Source.DiffWithOptions(r.Context(), v.Base, v.Commit, options)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	v.Changes, v.Added, v.Removed = changeViews(repo.Name, v.Base, v.Commit, v.Path, changes)
	populateSideRows(&v)
	c, err := repo.Source.Commit(r.Context(), v.Commit)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	first := ""
	if len(c.Parents) > 0 {
		first = c.Parents[0]
	}
	setDiffDownloads(&v, !c.Shallow && len(c.Parents) <= 1 && first == v.Base && v.Path == "")
	if err := s.revisions(r, repo, &v); err != nil {
		s.gitError(w, r, err)
		return
	}
	v.Kind = "diff"
	v.Title = "Diff · " + repo.Name
	s.render(w, r, 200, v)
}

func changeViews(repo, oldID, newID, filter string, changes []git.Change) (out []ChangeView, added, removed int) {
	for _, c := range changes {
		matches := func(p string) bool { return filter == "" || p == filter || strings.HasPrefix(p, filter+"/") }
		if !matches(c.Old.Path) && !matches(c.New.Path) {
			continue
		}
		status := map[int32]string{1: "added", 2: "deleted", 3: "modified", 4: "renamed", 5: "copied", 8: "type changed"}[c.Status]
		if status == "" {
			status = "changed"
		}
		key := sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%d:%o:%o", c.Old.Path, c.New.Path, c.Status, c.Old.Mode, c.New.Mode)))
		v := ChangeView{Anchor: fmt.Sprintf("change-%x", key), Status: status, OldPath: c.Old.Path, NewPath: c.New.Path, OldID: c.Old.ID, NewID: c.New.ID, OldMode: fmt.Sprintf("%06o", c.Old.Mode), NewMode: fmt.Sprintf("%06o", c.New.Mode), Binary: c.Binary, Added: c.Added, Removed: c.Removed}
		if oldID != "" && c.Old.Mode != 0 && c.Old.Mode != 0160000 {
			v.OldURL = browseURL(repo, "file", oldID, c.Old.Path)
		}
		if c.New.Mode != 0 && c.New.Mode != 0160000 {
			v.NewURL = browseURL(repo, "file", newID, c.New.Path)
		}
		for _, h := range c.Hunks {
			hv := HunkView{Header: strings.TrimSuffix(h.Header, "\n")}
			for _, line := range h.Lines {
				lv := DiffLineView{Text: strings.TrimSuffix(line.Content, "\n"), Class: "context"}
				if line.OldLine >= 0 {
					lv.OldLine = strconv.Itoa(int(line.OldLine))
				}
				if line.NewLine >= 0 {
					lv.NewLine = strconv.Itoa(int(line.NewLine))
				}
				switch line.Origin {
				case '+':
					lv.Prefix = "+"
					lv.Class = "addition"
				case '-':
					lv.Prefix = "-"
					lv.Class = "deletion"
				case ' ':
					lv.Prefix = " "
				default:
					lv.Class = "marker"
					// EOF annotations describe the preceding line; they are not
					// source lines and must not display or advance line numbers.
					lv.OldLine, lv.NewLine = "", ""
					lv.Text = strings.TrimPrefix(lv.Text, "\n")
					switch line.Origin {
					case '>':
						lv.MarkerSide = "old"
					case '<':
						lv.MarkerSide = "new"
					default:
						lv.MarkerSide = "both"
					}
				}
				if lv.OldLine != "" {
					lv.OldAnchor = v.Anchor + "-old-" + lv.OldLine
				}
				if lv.NewLine != "" {
					lv.NewAnchor = v.Anchor + "-new-" + lv.NewLine
				}
				hv.Lines = append(hv.Lines, lv)
			}
			v.Hunks = append(v.Hunks, hv)
		}
		added += v.Added
		removed += v.Removed
		out = append(out, v)
	}
	return
}
