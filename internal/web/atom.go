package web

import (
	"bytes"
	"crypto/sha256"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/littleli/nakova/internal/git"
)

const MaxFeedEntries = 20
const MaxFeedBytes = 4 << 20

type atomText struct {
	Type string `xml:"type,attr"`
	Text string `xml:",chardata"`
}
type atomLink struct {
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr,omitempty"`
	Href string `xml:"href,attr"`
}
type atomPerson struct {
	Name  string `xml:"name"`
	Email string `xml:"email,omitempty"`
}
type atomEntry struct {
	ID        string     `xml:"id"`
	Title     atomText   `xml:"title"`
	Updated   string     `xml:"updated"`
	Published string     `xml:"published"`
	Author    atomPerson `xml:"author"`
	Link      atomLink   `xml:"link"`
	Content   atomText   `xml:"content"`
}
type atomFeed struct {
	XMLName  xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	ID       string      `xml:"id"`
	Title    atomText    `xml:"title"`
	Subtitle atomText    `xml:"subtitle"`
	Updated  string      `xml:"updated"`
	Author   atomPerson  `xml:"author"`
	Links    []atomLink  `xml:"link"`
	Entries  []atomEntry `xml:"entry"`
}

func parseBaseURL(raw string) (*url.URL, error) {
	if raw == "" {
		return nil, nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return nil, fmt.Errorf("base URL must be an HTTP(S) origin without credentials, path, query or fragment")
	}
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return nil, fmt.Errorf("invalid base URL port")
		}
	}
	u.Path = ""
	return u, nil
}

func (s *Server) requestBase(r *http.Request) (*url.URL, error) {
	if s.baseURL != nil {
		copy := *s.baseURL
		return &copy, nil
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	if len(r.Host) > 512 || strings.ContainsAny(r.Host, "/?#\\\r\n\x00") {
		return nil, fmt.Errorf("invalid request host")
	}
	return parseBaseURL(scheme + "://" + r.Host)
}

func historyInputs(r *http.Request, v View, offset, limit int) (git.HistoryQuery, error) {
	if raw, ok := r.URL.Query()["follow"]; ok && raw[0] != "0" && raw[0] != "1" {
		return git.HistoryQuery{}, fmt.Errorf("%w: follow must be 0 or 1", git.ErrHistoryQuery)
	}
	q := git.HistoryQuery{Revision: v.Ref, Path: v.Path, SearchField: r.URL.Query().Get("search"), Search: r.URL.Query().Get("q"), Range: r.URL.Query().Get("range"), Follow: r.URL.Query().Get("follow") == "1", Offset: offset, Limit: limit}
	if q.SearchField == "" {
		q.SearchField = "message"
	}
	return q, q.Validate()
}

func historyFeedURL(repo string, q git.HistoryQuery) string {
	link := browseURL(repo, "atom", q.Revision, q.Path)
	for key, value := range map[string]string{"search": q.SearchField, "q": q.Search, "range": q.Range} {
		if value != "" {
			link = withQuery(link, key, value)
		}
	}
	if q.Follow {
		link = withQuery(link, "follow", "1")
	}
	return link
}

func xmlText(s string, limit int) string {
	s = strings.ToValidUTF8(s, "\uFFFD")
	if len(s) > limit {
		s = s[:limit]
		for !utf8.ValidString(s) {
			s = s[:len(s)-1]
		}
		s += "\n[truncated]"
	}
	return strings.Map(func(r rune) rune {
		if r == 9 || r == 10 || r == 13 || r >= 0x20 && r <= 0xD7FF || r >= 0xE000 && r <= 0xFFFD || r >= 0x10000 && r <= 0x10FFFF {
			return r
		}
		return '\uFFFD'
	}, s)
}

func feedDate(seconds int64) (string, error) {
	t := time.Unix(seconds, 0).UTC()
	if t.Year() < 1 || t.Year() > 9999 {
		return "", fmt.Errorf("feed timestamp is outside RFC 3339")
	}
	return t.Format(time.RFC3339), nil
}

func (s *Server) atom(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selectRequest(w, r, false, "search", "q", "range", "follow")
	if !ok {
		return
	}
	q, err := historyInputs(r, v, 0, MaxFeedEntries)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	base, err := s.requestBase(r)
	if err != nil {
		s.fail(w, r, 400, "Configure a base URL or provide a valid request host")
		return
	}
	absolute := func(relative string) string { u, _ := url.Parse(relative); return base.ResolveReference(u).String() }
	self := historyFeedURL(repo.Name, q)
	page := git.HistoryPage{}
	empty := false
	if q.Range == "" && q.Revision == "HEAD" {
		head, err := repo.Source.Head(r.Context())
		if err != nil {
			s.gitError(w, r, err)
			return
		}
		empty = head == ""
	}
	if !empty {
		page, err = s.historyPage(r.Context(), repo, q)
		if err != nil {
			s.gitError(w, r, err)
			return
		}
	}
	alternateURL, _ := url.Parse(self)
	alternateURL.Path = "/r/" + repo.Name + "/log"
	alternate := alternateURL.String()
	if empty {
		alternate = repoView(repo).URL
	}
	feed := atomFeed{ID: absolute(self), Title: atomText{"text", xmlText(repo.Name+" · "+s.title, 4096)}, Subtitle: atomText{"text", xmlText(repo.Description, 4096)}, Links: []atomLink{{"self", "application/atom+xml", absolute(self)}, {"alternate", "text/html", absolute(alternate)}}}
	feed.Author = atomPerson{Name: xmlText(s.title, 4096)}
	latest := int64(0)
	for _, row := range page.Commits {
		c := row.Commit
		subject, _, _ := strings.Cut(c.Message, "\n")
		if subject == "" {
			subject = "(no commit message)"
		}
		updated, e := feedDate(c.Committer.UnixSeconds)
		if e != nil {
			s.fail(w, r, 409, e.Error())
			return
		}
		published, e := feedDate(c.Author.UnixSeconds)
		if e != nil {
			s.fail(w, r, 409, e.Error())
			return
		}
		if len(feed.Entries) == 0 || c.Committer.UnixSeconds > latest {
			latest = c.Committer.UnixSeconds
		}
		name := c.Author.Name
		if name == "" {
			name = "Unknown author"
		}
		feed.Entries = append(feed.Entries, atomEntry{ID: "urn:git:sha1:" + c.ID, Title: atomText{"text", xmlText(subject, 4096)}, Updated: updated, Published: published, Author: atomPerson{xmlText(name, 4096), xmlText(c.Author.Email, 4096)}, Link: atomLink{"alternate", "text/html", absolute(browseURL(repo.Name, "commit", c.ID, ""))}, Content: atomText{"text", xmlText(c.Message, 64<<10)}})
	}
	feed.Updated, err = feedDate(latest)
	if err != nil {
		s.fail(w, r, 409, err.Error())
		return
	}
	if page.Shallow {
		feed.Subtitle.Text += " · Available history ends at a shallow boundary"
	}
	data, err := xml.Marshal(feed)
	if err != nil {
		s.fail(w, r, 500, "Unable to encode feed")
		return
	}
	data = append([]byte(xml.Header), data...)
	if len(data) > MaxFeedBytes {
		s.gitError(w, r, git.ErrLimit)
		return
	}
	digest := sha256.Sum256(data)
	w.Header().Set("Content-Type", "application/atom+xml; charset=utf-8")
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, digest))
	http.ServeContent(w, r, "history.atom", time.Time{}, bytes.NewReader(data))
}
