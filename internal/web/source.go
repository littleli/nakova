package web

import (
	"bytes"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/littleli/nakova/internal/git"
)

const MaxHighlightBytes = 128 << 10

var ErrSourceOptions = errors.New("invalid source options")

type BlameLineView struct {
	Number, OriginalLine                                  int
	Commit, CommitURL, OriginalURL, Author, Date, Summary string
	Boundary, ShowOrigin                                  bool
	Source                                                SourceLine
}

func (s *Server) sourceView(r *http.Request, v *View, blob git.Blob) error {
	want := s.highlight
	if values, ok := r.URL.Query()["highlight"]; ok {
		if values[0] != "0" && values[0] != "1" {
			return fmt.Errorf("%w: highlight must be 0 or 1", ErrSourceOptions)
		}
		want = values[0] == "1"
		if want && !s.highlight {
			return fmt.Errorf("%w: highlighting is disabled by the server", ErrSourceOptions)
		}
	}
	v.File = FileView{ID: blob.ID, Size: len(blob.Data), Binary: blob.Binary || !utf8.Valid(blob.Data)}
	count := bytes.Count(blob.Data, []byte{'\n'})
	if len(blob.Data) > 0 && blob.Data[len(blob.Data)-1] != '\n' {
		count++
	}
	v.File.TooLarge = len(blob.Data) > MaxDisplayBytes || count > MaxDisplayLines
	if v.File.Binary || v.File.TooLarge {
		return nil
	}
	lines := strings.Split(string(blob.Data), "\n")
	if len(lines) > 0 && lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	for i, line := range lines {
		v.File.Lines = append(v.File.Lines, SourceLine{Number: i + 1, Text: strings.TrimSuffix(line, "\r")})
	}
	if s.highlight && len(blob.Data) <= MaxHighlightBytes {
		v.File.Language = highlightLanguage(v.Path)
		if v.File.Language != "" {
			base := browseURL(v.Repository.Name, v.Kind, v.Commit, v.Path)
			v.HighlightURL, v.PlainURL = withQuery(base, "highlight", "1"), withQuery(base, "highlight", "0")
			if want {
				texts := make([]string, len(v.File.Lines))
				for i, line := range v.File.Lines {
					texts[i] = line.Text
				}
				colored, ok := highlightSource(r.Context(), v.Path, texts)
				if err := r.Context().Err(); err != nil {
					return err
				}
				if ok && len(colored) == len(v.File.Lines) {
					v.File.Highlighted = true
					for i := range colored {
						v.File.Lines[i].HTML = colored[i]
					}
				}
			}
		}
	}
	return nil
}

func (s *Server) blame(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selection(w, r, "highlight")
	if !ok {
		return
	}
	if v.Path == "" {
		s.fail(w, r, 400, "Choose a file path")
		return
	}
	result, err := s.blamedFile(r.Context(), repo, v.Commit, v.Path)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	v.Kind = "blame"
	v.Title = "Blame · " + v.Path
	if err := s.sourceView(r, &v, result.Blob); err != nil {
		s.gitError(w, r, err)
		return
	}
	v.FileURL = browseURL(repo.Name, "file", v.Commit, v.Path)
	if mode := r.URL.Query().Get("highlight"); mode != "" {
		v.FileURL = withQuery(v.FileURL, "highlight", mode)
	}
	for _, h := range result.Hunks {
		for n := 0; n < h.Lines; n++ {
			line := h.Start + n
			original := h.OriginalStart + n
			originalURL := browseURL(repo.Name, "file", h.OriginalCommit, h.OriginalPath)
			if mode := r.URL.Query().Get("highlight"); mode != "" {
				originalURL = withQuery(originalURL, "highlight", mode)
			}
			v.Blame = append(v.Blame, BlameLineView{Number: line, OriginalLine: original, Commit: h.Commit, CommitURL: browseURL(repo.Name, "commit", h.Commit, ""), OriginalURL: originalURL + "#L" + strconv.Itoa(original), Author: h.Author.Name, Date: displayTime(h.Author), Summary: h.Summary, Boundary: h.Boundary, ShowOrigin: n == 0, Source: v.File.Lines[line-1]})
		}
	}
	if err := s.revisions(r, repo, &v); err != nil {
		s.gitError(w, r, err)
		return
	}
	if len(v.Breadcrumbs) > 0 {
		v.Breadcrumbs[len(v.Breadcrumbs)-1].URL = ""
	}
	s.render(w, r, 200, v)
}
