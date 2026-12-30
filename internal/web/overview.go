package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/littleli/nakova/internal/git"
)

const RefsPageSize = 50

type ReferenceView struct {
	Name, ID, TargetID, Type, Subject, Date, URL, CommitURL string
	Snapshots                                               []Link
	UnixSeconds                                             int64
}
type TagView struct {
	ReferenceView
	Annotated                          bool
	Message, Tagger, Email, TaggerDate string
}
type AboutView struct {
	Path, SourceURL, Text string
	HTML                  template.HTML // Only produced by the safe Markdown renderer.
}

func (s *Server) overviewSelection(w http.ResponseWriter, r *http.Request, extra ...string) (Repository, View, bool) {
	repo, v, ok := s.selectRequest(w, r, false, extra...)
	if !ok {
		return repo, v, false
	}
	if v.Path != "" {
		s.fail(w, r, 400, "This page does not accept a path")
		return repo, v, false
	}
	var err error
	if v.Ref == "HEAD" {
		v.Commit, err = repo.Source.Head(r.Context())
	} else {
		v.Commit, err = repo.Source.Resolve(r.Context(), v.Ref)
	}
	if err != nil {
		s.gitError(w, r, err)
		return repo, v, false
	}
	v.TreeURL = browseURL(repo.Name, "tree", v.Commit, "")
	v.Breadcrumbs = nil
	return repo, v, true
}

func referenceView(repo string, info git.ReferenceInfo) ReferenceView {
	name := strings.TrimPrefix(info.Name, "refs/heads/")
	if strings.HasPrefix(info.Name, "refs/tags/") {
		name = strings.TrimPrefix(info.Name, "refs/tags/")
	}
	v := ReferenceView{Name: name, ID: info.ID, TargetID: info.TargetID, Type: info.TargetType, Subject: info.Subject, UnixSeconds: info.Date}
	if info.Date != 0 {
		v.Date = time.Unix(info.Date, 0).UTC().Format("2006-01-02")
	}
	if info.TargetType == "commit" {
		v.CommitURL = browseURL(repo, "commit", info.TargetID, "")
		v.URL = browseURL(repo, "tree", info.TargetID, "")
		for _, format := range []string{"tar.gz", "zip"} {
			v.Snapshots = append(v.Snapshots, Link{format, withQuery(browseURL(repo, "snapshot", info.TargetID, ""), "format", format)})
		}
	}
	if strings.HasPrefix(info.Name, "refs/tags/") {
		v.URL = withQuery(browseURL(repo, "tag", "", ""), "name", strings.TrimPrefix(info.Name, "refs/tags/"))
	}
	return v
}

func publishedRefs(ctx context.Context, repo Repository) ([]git.Reference, error) {
	all, err := repo.Source.Refs(ctx)
	if err != nil {
		return nil, err
	}
	var out []git.Reference
	for _, ref := range all {
		if strings.HasPrefix(ref.Name, "refs/heads/") || strings.HasPrefix(ref.Name, "refs/tags/") {
			out = append(out, ref)
		}
	}
	return out, nil
}

func (s *Server) appendReference(ctx context.Context, repo Repository, v *View, ref git.Reference) error {
	info, err := s.referenceInfo(ctx, repo, ref)
	if err != nil {
		return err
	}
	item := referenceView(repo.Name, info)
	if strings.HasPrefix(ref.Name, "refs/heads/") {
		v.Branches = append(v.Branches, item)
	} else {
		v.Tags = append(v.Tags, item)
	}
	return nil
}

func (s *Server) summary(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.overviewSelection(w, r)
	if !ok {
		return
	}
	refs, err := publishedRefs(r.Context(), repo)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	for _, ref := range refs {
		if err := s.appendReference(r.Context(), repo, &v, ref); err != nil {
			s.gitError(w, r, err)
			return
		}
		// Keep only the most recent ten from each group while scanning the
		// bounded ref inventory. Never retain all tag messages or commit bodies.
		for _, group := range []*[]ReferenceView{&v.Branches, &v.Tags} {
			sort.Slice(*group, func(i, j int) bool {
				a, b := (*group)[i], (*group)[j]
				if a.UnixSeconds == b.UnixSeconds {
					return a.Name < b.Name
				}
				return a.UnixSeconds > b.UnixSeconds
			})
			if len(*group) > 10 {
				*group = (*group)[:10:10]
			}
		}
	}
	if v.Commit != "" {
		page, err := s.historyPage(r.Context(), repo, git.HistoryQuery{Revision: v.Commit, Limit: 10})
		if err != nil {
			s.gitError(w, r, err)
			return
		}
		for _, c := range page.Commits {
			v.History = append(v.History, commitView(repo.Name, c.Commit))
		}
	}
	if err := s.revisions(r, repo, &v); err != nil {
		s.gitError(w, r, err)
		return
	}
	v.Kind, v.Title = "summary", "Summary · "+repo.Name
	s.render(w, r, 200, v)
}

func (s *Server) refs(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.overviewSelection(w, r, "offset")
	if !ok {
		return
	}
	offset := 0
	if raw, exists := r.URL.Query()["offset"]; exists {
		var err error
		offset, err = strconv.Atoi(raw[0])
		if err != nil || offset < 0 || offset > git.MaxEntries {
			s.fail(w, r, 400, "Invalid reference offset")
			return
		}
	}
	refs, err := publishedRefs(r.Context(), repo)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	for _, ref := range refs[min(offset, len(refs)):min(offset+RefsPageSize, len(refs))] {
		if err := s.appendReference(r.Context(), repo, &v, ref); err != nil {
			s.gitError(w, r, err)
			return
		}
	}
	base := browseURL(repo.Name, "refs", v.Commit, "")
	if offset > 0 {
		v.PreviousURL = withQuery(base, "offset", strconv.Itoa(max(0, offset-RefsPageSize)))
	}
	if offset+RefsPageSize < len(refs) {
		v.NextURL = withQuery(base, "offset", strconv.Itoa(offset+RefsPageSize))
	}
	v.Message = fmt.Sprintf("%d branches and tags · ordered by full reference name", len(refs))
	if err := s.revisions(r, repo, &v); err != nil {
		s.gitError(w, r, err)
		return
	}
	v.Kind, v.Title = "refs", "Refs · "+repo.Name
	s.render(w, r, 200, v)
}

func (s *Server) tag(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selectRequest(w, r, false, "name")
	if !ok {
		return
	}
	name := r.URL.Query().Get("name")
	if name == "" || strings.ContainsRune(name, 0) || v.Path != "" || r.URL.Query().Get("ref") != "" {
		s.fail(w, r, 400, "Choose one tag name")
		return
	}
	info, err := repo.Source.Tag(r.Context(), name)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	v.Tag.ReferenceView = referenceView(repo.Name, info)
	if info.Annotation != nil {
		a := info.Annotation
		v.Tag.Annotated, v.Tag.Message, v.Tag.Tagger, v.Tag.Email = true, a.Message, a.Tagger.Name, a.Tagger.Email
		if a.Tagger != (git.Signature{}) {
			v.Tag.TaggerDate = displayTime(a.Tagger)
		}
	}
	if info.TargetType == "commit" {
		v.Commit = info.TargetID
	}
	v.Ref, v.Breadcrumbs = info.Name, nil
	v.Kind, v.Title = "tag", "Tag "+name+" · "+repo.Name
	s.render(w, r, 200, v)
}

// About reads committed root documentation only, never the worktree or symlink
// targets. Root tree entry modes are checked before any blob is loaded.
func (s *Server) about(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.overviewSelection(w, r)
	if !ok {
		return
	}
	v.Kind, v.Title = "about", "About · "+repo.Name
	if v.Commit != "" {
		entries, err := repo.Source.Tree(r.Context(), v.Commit, "")
		if err != nil {
			s.gitError(w, r, err)
			return
		}
		for _, candidate := range []string{"README.md", "README.markdown", "README", "README.txt", "readme.md", "readme"} {
			found := false
			for _, e := range entries {
				if e.Name == candidate && (e.Mode == 0100644 || e.Mode == 0100755) {
					found = true
					break
				}
			}
			if !found {
				continue
			}
			blob, err := repo.Source.Blob(r.Context(), v.Commit, candidate)
			if err != nil {
				s.gitError(w, r, err)
				return
			}
			v.About.Path, v.About.SourceURL = candidate, browseURL(repo.Name, "file", v.Commit, candidate)
			lineCount := bytes.Count(blob.Data, []byte{'\n'})
			if len(blob.Data) > 0 && blob.Data[len(blob.Data)-1] != '\n' {
				lineCount++
			}
			switch {
			case blob.Binary || !utf8.Valid(blob.Data):
				v.Message = "The README is binary or non-UTF-8. Open its source to download it."
			case len(blob.Data) > MaxDisplayBytes || lineCount > MaxDisplayLines:
				v.Message = "The README exceeds the About preview limit. Open its source to download it."
			case strings.HasSuffix(candidate, ".md") || strings.HasSuffix(candidate, ".markdown"):
				v.About.HTML, err = renderMarkdown(r.Context(), repo, v.Commit, blob.Data)
				if err != nil {
					s.gitError(w, r, err)
					return
				}
			default:
				v.About.Text = string(blob.Data)
			}
			break
		}
	}
	if v.About.Path == "" {
		v.Message = "No README is available at this revision."
	}
	if err := s.revisions(r, repo, &v); err != nil {
		s.gitError(w, r, err)
		return
	}
	s.render(w, r, 200, v)
}

// Missing referenced paths are harmless Markdown links, not rendering errors.
func missingPath(err error) bool {
	var native *git.Error
	return errors.As(err, &native) && native.Code == -3
}

func markdownURL(ctx context.Context, repo Repository, commit, dest string, dirs map[string][]git.Entry) (string, error) {
	u, err := url.Parse(dest)
	if err != nil {
		return "", nil
	}
	if u.IsAbs() {
		if u.Scheme == "https" || u.Scheme == "http" || u.Scheme == "mailto" {
			return dest, nil
		}
		return "", nil
	}
	if u.Host != "" || strings.HasPrefix(u.Path, "/") || strings.ContainsAny(u.Path, "\\\x00") {
		return "", nil
	}
	if u.Path == "" {
		if u.RawQuery == "" {
			return "#" + u.EscapedFragment(), nil
		}
		return "", nil
	}
	p := path.Clean(u.Path)
	if p == ".." || strings.HasPrefix(p, "../") {
		return "", nil
	}
	dir := path.Dir(p)
	if dir == "." {
		dir = ""
	}
	entries, exists := dirs[dir]
	if !exists {
		entries, err = repo.Source.Tree(ctx, commit, dir)
		if err != nil && !missingPath(err) && !errors.Is(err, git.ErrObjectType) {
			return "", err
		}
		dirs[dir] = entries
	}
	kind := "file"
	for _, e := range entries {
		if e.Name == path.Base(p) && e.Type == 2 {
			kind = "tree"
			break
		}
	}
	if p == "." {
		p, kind = "", "tree"
	}
	link, _ := url.Parse(browseURL(repo.Name, kind, commit, p))
	link.Fragment = u.Fragment
	return link.String(), nil
}
