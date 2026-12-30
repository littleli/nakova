package web

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"html/template"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/littleli/nakova/internal/git"
)

const MaxDisplayBytes = 1 << 20
const MaxDisplayLines = 10000

type Repository struct {
	Name, Description, CloneURL string
	Source                      *git.Repository
}

type Config struct {
	Title, ThemeDir string
	BaseURL         string
	Highlight       bool
	CacheBytes      int64
	CacheEntries    int
	DisableCache    bool
	Repositories    []Repository
	MaxConcurrent   int
	RequestTimeout  time.Duration
	Logger          *slog.Logger
}

type Server struct {
	title         string
	repositories  map[string]Repository
	ordered       []Repository
	templates     *template.Template
	css, themeCSS []byte
	slots         chan struct{}
	timeout       time.Duration
	log           *slog.Logger
	mux           *http.ServeMux
	baseURL       *url.URL
	highlight     bool
	cache         *resultCache
}

// View is the template contract. It contains display data and generated URLs,
// never a live repository handle, native object, or local filesystem path.
type View struct {
	SiteTitle, Title, Kind                             string
	Repositories                                       []RepoView
	Repository                                         RepoView
	Ref, Commit, Path, TreeURL, RawURL, ParentURL      string
	Refs                                               []string
	Breadcrumbs                                        []Link
	Entries                                            []EntryView
	File                                               FileView
	Status                                             int
	Message                                            string
	ThemeCSS                                           bool
	Themes                                             []ThemeChoice
	ThemeNext                                          string
	Navigation                                         []NavLink
	Snapshots                                          []Link
	History                                            []CommitView
	PreviousURL, NextURL                               string
	CommitInfo                                         CommitView
	Parents                                            []Link
	ParentCommits                                      []Link
	Base                                               string
	CompareFrom                                        string
	Changes                                            []ChangeView
	Added, Removed                                     int
	Branches, Tags                                     []ReferenceView
	Tag                                                TagView
	About                                              AboutView
	SearchField, SearchQuery, HistoryRange, HistoryURL string
	Follow, ExpandMessages                             bool
	DiffMode, DiffWhitespace, RawDiffURL, PatchURL     string
	DiffContext, SelectedParent                        int
	ContextChoices                                     []int
	FeedURL, BlameURL, FileURL, HighlightURL, PlainURL string
	Blame                                              []BlameLineView
}
type RepoView struct{ Name, Description, URL, CloneURL string }
type Link struct{ Name, URL string }
type EntryView struct {
	Name, ID, Kind, URL string
	HistoryURL          string
	Mode                uint32
}
type FileView struct {
	ID               string
	Size             int
	Binary, TooLarge bool
	Lines            []SourceLine
	Language         string
	Highlighted      bool
}
type SourceLine struct {
	Number int
	Text   string
	HTML   template.HTML
}

var repositoryName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// New parses embedded defaults followed by trusted operator theme overrides.
// Templates and optional style.css are read once; restart to pick up changes.
// The caller owns the Git library and must close it after HTTP handlers finish.
func New(cfg Config) (*Server, error) {
	if cfg.CacheBytes < 0 || cfg.CacheBytes > 1<<30 || cfg.CacheEntries < 0 || cfg.CacheEntries > 65536 {
		return nil, fmt.Errorf("cache bytes must be 0..1GiB and entries 0..65536")
	}
	if cfg.CacheBytes == 0 {
		cfg.CacheBytes = DefaultCacheBytes
	}
	if cfg.CacheEntries == 0 {
		cfg.CacheEntries = DefaultCacheEntries
	}
	baseURL, err := parseBaseURL(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	if cfg.Highlight && !highlightAvailable() {
		return nil, fmt.Errorf("syntax highlighting not compiled in; rebuild with -tags=highlight")
	}
	if len(cfg.Repositories) == 0 {
		return nil, errors.New("at least one repository is required")
	}
	if cfg.Title == "" {
		cfg.Title = "nakova"
	}
	if cfg.MaxConcurrent == 0 {
		cfg.MaxConcurrent = 8
	}
	if cfg.MaxConcurrent < 1 || cfg.MaxConcurrent > 256 {
		return nil, errors.New("max concurrent requests must be 1..256")
	}
	if cfg.RequestTimeout == 0 {
		cfg.RequestTimeout = 10 * time.Second
	}
	if cfg.RequestTimeout < 0 {
		return nil, errors.New("request timeout must be positive")
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	t, css, err := loadTheme(cfg.ThemeDir)
	if err != nil {
		return nil, err
	}
	s := &Server{
		baseURL: baseURL, highlight: cfg.Highlight,
		title: cfg.Title, repositories: make(map[string]Repository),
		templates: t, css: defaultCSS(), themeCSS: css,
		slots: make(chan struct{}, cfg.MaxConcurrent), timeout: cfg.RequestTimeout,
		log: cfg.Logger, mux: http.NewServeMux(),
	}
	if !cfg.DisableCache {
		s.cache = newResultCache(cfg.CacheBytes, cfg.CacheEntries, cfg.MaxConcurrent)
	}
	for _, repo := range cfg.Repositories {
		if !repositoryName.MatchString(repo.Name) || repo.Source == nil {
			return nil, fmt.Errorf("repository %q needs a URL name (letters, digits, dot, dash or underscore) and source", repo.Name)
		}
		if _, ok := s.repositories[repo.Name]; ok {
			return nil, fmt.Errorf("duplicate repository %q", repo.Name)
		}
		s.repositories[repo.Name] = repo
		s.ordered = append(s.ordered, repo)
	}
	sort.Slice(s.ordered, func(i, j int) bool { return s.ordered[i].Name < s.ordered[j].Name })
	s.mux.HandleFunc("/{$}", s.index)
	s.mux.HandleFunc("/assets/style.css", func(w http.ResponseWriter, r *http.Request) { s.stylesheet(w, r, s.css) })
	s.mux.HandleFunc("/assets/theme.css", func(w http.ResponseWriter, r *http.Request) {
		css := s.selectedCSS(r)
		if len(css) == 0 {
			s.fail(w, r, 404, "Stylesheet not found")
			return
		}
		s.stylesheet(w, r, css)
	})
	s.mux.HandleFunc("/r/{repo}/{$}", s.summary)
	s.mux.HandleFunc("/r/{repo}/summary", s.summary)
	s.mux.HandleFunc("/r/{repo}/refs", s.refs)
	s.mux.HandleFunc("/r/{repo}/tag", s.tag)
	s.mux.HandleFunc("/r/{repo}/about", s.about)
	s.mux.HandleFunc("/r/{repo}/tree", s.tree)
	s.mux.HandleFunc("/r/{repo}/file", s.file)
	s.mux.HandleFunc("/r/{repo}/blame", s.blame)
	s.mux.HandleFunc("/r/{repo}/atom", s.atom)
	s.mux.HandleFunc("/r/{repo}/raw", s.raw)
	s.mux.HandleFunc("/r/{repo}/log", s.history)
	s.mux.HandleFunc("/r/{repo}/commit", s.commit)
	s.mux.HandleFunc("/r/{repo}/diff", s.diff)
	s.mux.HandleFunc("/r/{repo}/rawdiff", s.rawDiff)
	s.mux.HandleFunc("/r/{repo}/patch", s.patch)
	s.mux.HandleFunc("/r/{repo}/snapshot", s.snapshot)
	s.mux.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) { s.fail(w, r, 404, "Page not found") })
	// Validate all page templates at startup, including overrides and references.
	for _, kind := range []string{"index", "summary", "refs", "tag", "about", "tree", "file", "blame", "log", "commit", "diff", "error"} {
		var b bytes.Buffer
		if err := t.ExecuteTemplate(&b, "layout", View{Kind: kind}); err != nil {
			return nil, fmt.Errorf("validate theme %s: %w", kind, err)
		}
	}
	return s, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'self'; img-src 'self'; base-uri 'none'; form-action 'self'; frame-ancestors 'none'")
	w.Header().Set("Cache-Control", "private, no-cache")
	w.Header().Add("Vary", "Cookie")
	if r.URL.Path == "/theme" {
		s.setTheme(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		s.fail(w, r, 405, "Only GET and HEAD are supported")
		return
	}
	if len(r.URL.RawQuery) > 8192 {
		s.fail(w, r, 400, "Query is too long")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), s.timeout)
	defer cancel()
	r = r.WithContext(ctx)
	// Fail promptly when all native-work slots are busy. Timed-out native calls
	// retain their slot until they actually return; no unbounded worker queue.
	select {
	case s.slots <- struct{}{}:
		defer func() { <-s.slots }()
	default:
		w.Header().Set("Retry-After", "1")
		s.fail(w, r, 503, "Server is busy; try again shortly")
		return
	}
	s.mux.ServeHTTP(w, r)
}

func repoView(repo Repository) RepoView {
	return RepoView{Name: repo.Name, Description: repo.Description, URL: browseURL(repo.Name, "summary", "", ""), CloneURL: repo.CloneURL}
}

func browseURL(repo, kind, ref, p string) string {
	u := "/r/" + url.PathEscape(repo) + "/" + kind
	q := url.Values{}
	if ref != "" {
		q.Set("ref", ref)
	}
	if p != "" {
		q.Set("path", p)
	}
	if len(q) > 0 {
		u += "?" + q.Encode()
	}
	return u
}

func (s *Server) index(w http.ResponseWriter, r *http.Request) {
	v := View{Title: "Repositories", Kind: "index"}
	for _, repo := range s.ordered {
		v.Repositories = append(v.Repositories, repoView(repo))
	}
	s.render(w, r, 200, v)
}

func (s *Server) selection(w http.ResponseWriter, r *http.Request, extra ...string) (Repository, View, bool) {
	return s.selectRequest(w, r, true, extra...)
}

func (s *Server) selectRequest(w http.ResponseWriter, r *http.Request, resolve bool, extra ...string) (Repository, View, bool) {
	repo, ok := s.repositories[r.PathValue("repo")]
	if !ok {
		s.fail(w, r, 404, "Repository not found")
		return Repository{}, View{}, false
	}
	q, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		s.fail(w, r, 400, "Invalid query encoding")
		return Repository{}, View{}, false
	}
	for k, vs := range q {
		allowed := k == "ref" || k == "path"
		for _, key := range extra {
			allowed = allowed || k == key
		}
		if !allowed || len(vs) != 1 {
			s.fail(w, r, 400, "Expected one ref and path value")
			return Repository{}, View{}, false
		}
	}
	ref, p := q.Get("ref"), q.Get("path")
	if ref == "" {
		ref = "HEAD"
	}
	if strings.ContainsRune(ref, 0) || strings.ContainsRune(p, 0) || strings.HasPrefix(p, "/") || strings.HasSuffix(p, "/") {
		s.fail(w, r, 400, "Invalid revision or repository path")
		return Repository{}, View{}, false
	}
	if p != "" {
		for _, part := range strings.Split(p, "/") {
			if part == "" || part == "." || part == ".." {
				s.fail(w, r, 400, "Invalid repository path")
				return Repository{}, View{}, false
			}
		}
	}
	var id string
	if resolve {
		id, err = repo.Source.Resolve(r.Context(), ref)
		if err != nil {
			s.gitError(w, r, err)
			return Repository{}, View{}, false
		}
	}
	v := View{Repository: repoView(repo), Ref: ref, Commit: id, Path: p, RawURL: browseURL(repo.Name, "raw", id, p)}
	if resolve {
		v.HistoryURL = browseURL(repo.Name, "log", id, p)
	}
	// Navigation is pinned to the resolved commit, so moving branch refs cannot
	// mix tree/blob contents in one response or change existing directory links.
	v.TreeURL = browseURL(repo.Name, "tree", id, "")
	v.Breadcrumbs = append(v.Breadcrumbs, Link{repo.Name, v.TreeURL})
	parts := strings.Split(p, "/")
	if p != "" {
		for i, part := range parts {
			v.Breadcrumbs = append(v.Breadcrumbs, Link{part, browseURL(repo.Name, "tree", id, strings.Join(parts[:i+1], "/"))})
		}
	}
	if p != "" {
		parent := path.Dir(p)
		if parent == "." {
			parent = ""
		}
		v.ParentURL = browseURL(repo.Name, "tree", id, parent)
	}
	return repo, v, true
}

func (s *Server) revisions(r *http.Request, repo Repository, v *View) error {
	refs, err := repo.Source.Refs(r.Context())
	if err != nil {
		return err
	}
	v.Refs = []string{"HEAD"}
	for _, ref := range refs {
		v.Refs = append(v.Refs, ref.Name)
	}
	return nil
}

func (s *Server) tree(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selection(w, r)
	if !ok {
		return
	}
	entries, err := repo.Source.Tree(r.Context(), v.Commit, v.Path)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	if err := s.revisions(r, repo, &v); err != nil {
		s.gitError(w, r, err)
		return
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if (entries[i].Type == 2) != (entries[j].Type == 2) {
			return entries[i].Type == 2
		}
		return entries[i].Name < entries[j].Name
	})
	for _, entry := range entries {
		e := EntryView{Name: entry.Name, ID: entry.ID, Mode: entry.Mode, Kind: "file"}
		p := entry.Name
		if v.Path != "" {
			p = v.Path + "/" + p
		}
		e.HistoryURL = browseURL(repo.Name, "log", v.Commit, p)
		switch entry.Type {
		case 2:
			e.Kind = "directory"
			e.URL = browseURL(repo.Name, "tree", v.Commit, p)
		case 1:
			e.Kind = "submodule"
		case 3:
			e.URL = browseURL(repo.Name, "file", v.Commit, p)
			if entry.Mode == 0120000 {
				e.Kind = "symlink"
			}
		}
		v.Entries = append(v.Entries, e)
	}
	v.Kind = "tree"
	v.Title = repo.Name
	if v.Path != "" {
		v.Title = v.Path
	}
	s.render(w, r, 200, v)
}

func (s *Server) file(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selection(w, r, "highlight")
	if !ok {
		return
	}
	if v.Path == "" {
		s.fail(w, r, 400, "Choose a file path")
		return
	}
	blob, err := repo.Source.Blob(r.Context(), v.Commit, v.Path)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	if err := s.revisions(r, repo, &v); err != nil {
		s.gitError(w, r, err)
		return
	}
	v.Kind = "file"
	if err := s.sourceView(r, &v, blob); err != nil {
		s.gitError(w, r, err)
		return
	}
	v.BlameURL = browseURL(repo.Name, "blame", v.Commit, v.Path)
	if mode := r.URL.Query().Get("highlight"); mode != "" {
		v.BlameURL = withQuery(v.BlameURL, "highlight", mode)
	}
	// The current file's breadcrumb is a label, not a link to a tree route.
	v.Breadcrumbs[len(v.Breadcrumbs)-1].URL = ""
	v.Kind = "file"
	v.Title = v.Path
	s.render(w, r, 200, v)
}

func (s *Server) raw(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selection(w, r)
	if !ok {
		return
	}
	if v.Path == "" {
		s.fail(w, r, 400, "Choose a file path")
		return
	}
	blob, err := repo.Source.Blob(r.Context(), v.Commit, v.Path)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": path.Base(v.Path)}))
	w.Header().Set("ETag", `"`+blob.ID+`"`)
	// ServeContent handles HEAD, conditional requests and byte ranges. Content
	// type is explicit so repository HTML/SVG is downloaded rather than executed.
	http.ServeContent(w, r, path.Base(v.Path), time.Time{}, bytes.NewReader(blob.Data))
}

func (s *Server) stylesheet(w http.ResponseWriter, r *http.Request, css []byte) {
	w.Header().Set("Content-Type", "text/css; charset=utf-8")
	http.ServeContent(w, r, "style.css", time.Time{}, bytes.NewReader(css))
}

func (s *Server) render(w http.ResponseWriter, r *http.Request, status int, v View) {
	v.SiteTitle = s.title
	s.themeView(r, &v)
	if v.Repository.Name != "" {
		if v.FeedURL == "" {
			v.FeedURL = browseURL(v.Repository.Name, "atom", v.Ref, v.Path)
		}
		for _, item := range []struct{ name, kind string }{{"Summary", "summary"}, {"Refs", "refs"}, {"Tree", "tree"}, {"History", "log"}, {"Commit", "commit"}, {"Diff", "diff"}, {"About", "about"}} {
			if v.Commit == "" && item.kind != "summary" && item.kind != "refs" && item.kind != "about" {
				continue
			}
			link := browseURL(v.Repository.Name, item.kind, v.Commit, "")
			if item.kind == "log" {
				link = browseURL(v.Repository.Name, "log", v.Commit, v.Path)
				if v.HistoryURL != "" {
					link = v.HistoryURL
				}
			}
			if item.kind == "refs" {
				link = browseURL(v.Repository.Name, "refs", "", "")
			}
			if item.kind == "diff" {
				if v.Kind == "diff" {
					link = browseURL(v.Repository.Name, "diff", v.Commit, v.Path)
				}
				if v.Base != "" && (v.Kind == "commit" || v.Kind == "diff") {
					link = withQuery(link, "from", v.Base)
				}
				link = diffOptionsURL(link, v)
			}
			v.Navigation = append(v.Navigation, NavLink{item.name, link, v.Kind == item.kind})
		}
		for _, format := range []string{"tar.gz", "zip"} {
			if v.Commit == "" {
				break
			}
			v.Snapshots = append(v.Snapshots, Link{format, withQuery(browseURL(v.Repository.Name, "snapshot", v.Commit, ""), "format", format)})
		}
	}
	var b bytes.Buffer
	if err := s.templates.ExecuteTemplate(&b, "layout", v); err != nil {
		s.log.Error("render page", "error", err)
		http.Error(w, "Unable to render page", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Content-Length", strconv.Itoa(b.Len()))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(b.Bytes())
	}
}

func (s *Server) fail(w http.ResponseWriter, r *http.Request, status int, message string) {
	s.render(w, r, status, View{Kind: "error", Title: http.StatusText(status), Status: status, Message: message})
}

func (s *Server) gitError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, ErrSourceOptions):
		s.fail(w, r, 400, err.Error())
	case errors.Is(err, git.ErrBlameUnavailable):
		s.fail(w, r, 409, err.Error())
	case errors.Is(err, git.ErrDiffOptions):
		s.fail(w, r, 400, err.Error())
	case errors.Is(err, git.ErrPatchUnavailable):
		s.fail(w, r, 409, err.Error())
	case errors.Is(err, git.ErrHistoryQuery):
		s.fail(w, r, 400, err.Error())
	case errors.Is(err, git.ErrHistoryLimit):
		s.fail(w, r, 413, "History scan exceeds the browsing limit. Narrow the revision range or disable rename following.")
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		s.fail(w, r, 504, "Repository request timed out or was canceled")
	case errors.Is(err, git.ErrLimit):
		s.fail(w, r, 413, "This object exceeds the browsing size limit")
	case errors.Is(err, git.ErrObjectType):
		s.fail(w, r, 404, "The requested object is not available in this view")
	default:
		var native *git.Error
		if errors.As(err, &native) {
			switch native.Code {
			case -3, -9, -19:
				s.fail(w, r, 404, "Revision or path not found")
				return
			case -5, -12, -21:
				s.fail(w, r, 400, "Invalid or ambiguous revision")
				return
			}
		}
		s.log.Error("read repository", "error", err)
		s.fail(w, r, 500, "Unable to read repository")
	}
}
