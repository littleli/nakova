package web

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"mime"
	"net/http"
	"sort"
	"strconv"
	"time"

	"github.com/littleli/nakova/internal/git"
)

func (s *Server) diffOptions(w http.ResponseWriter, r *http.Request, v *View) (git.DiffOptions, bool) {
	options := git.DefaultDiffOptions()
	if raw, ok := r.URL.Query()["context"]; ok {
		var err error
		options.Context, err = strconv.Atoi(raw[0])
		if err != nil || options.Context < 0 || options.Context > 40 {
			s.fail(w, r, 400, "Diff context must be 0..40")
			return options, false
		}
	}
	if space := r.URL.Query().Get("space"); space != "" {
		options.Whitespace = space
	}
	switch options.Whitespace {
	case "include", "all", "change", "eol":
	default:
		s.fail(w, r, 400, "Unknown whitespace mode")
		return options, false
	}
	mode := r.URL.Query().Get("view")
	if mode == "" {
		mode = "unified"
	}
	if mode != "unified" && mode != "side" && mode != "stat" {
		s.fail(w, r, 400, "Unknown diff view")
		return options, false
	}
	options.StatOnly = mode == "stat"
	v.DiffContext, v.DiffWhitespace, v.DiffMode = options.Context, options.Whitespace, mode
	v.ContextChoices = []int{0, 1, 2, 3, 4, 5, 10, 20, 40}
	// An accepted custom value must remain selectable on the next form submit.
	found := false
	for _, n := range v.ContextChoices {
		found = found || n == options.Context
	}
	if !found {
		v.ContextChoices = append(v.ContextChoices, options.Context)
		sort.Ints(v.ContextChoices)
	}
	return options, true
}

func diffOptionsURL(raw string, v View) string {
	if v.DiffMode == "" {
		return raw
	}
	raw = withQuery(raw, "context", strconv.Itoa(v.DiffContext))
	raw = withQuery(raw, "space", v.DiffWhitespace)
	return withQuery(raw, "view", v.DiffMode)
}

func setDiffDownloads(v *View, email bool) {
	v.RawDiffURL = browseURL(v.Repository.Name, "rawdiff", v.Commit, v.Path)
	if v.Base != "" {
		v.RawDiffURL = withQuery(v.RawDiffURL, "from", v.Base)
	}
	v.RawDiffURL = withQuery(v.RawDiffURL, "context", strconv.Itoa(max(3, v.DiffContext)))
	if email {
		v.PatchURL = browseURL(v.Repository.Name, "patch", v.Commit, "")
	}
}

func (s *Server) rawDiff(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selection(w, r, "from", "context")
	if !ok {
		return
	}
	options, ok := s.diffOptions(w, r, &v)
	if !ok {
		return
	}
	var err error
	if from := r.URL.Query().Get("from"); from != "" {
		v.Base, err = repo.Source.Resolve(r.Context(), from)
	} else {
		var c git.Commit
		c, err = repo.Source.Commit(r.Context(), v.Commit)
		if err == nil && c.Shallow {
			s.fail(w, r, 409, "Choose an available comparison base at this shallow boundary")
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
	data, err := repo.Source.RawDiff(r.Context(), v.Base, v.Commit, v.Path, options.Context)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	s.diffDownload(w, r, repo.Name+"-"+v.Commit[:12]+".diff", data)
}

func (s *Server) patch(w http.ResponseWriter, r *http.Request) {
	repo, v, ok := s.selection(w, r)
	if !ok {
		return
	}
	if v.Path != "" {
		s.fail(w, r, 400, "Email patches contain the complete commit")
		return
	}
	data, err := repo.Source.Patch(r.Context(), v.Commit)
	if err != nil {
		s.gitError(w, r, err)
		return
	}
	s.diffDownload(w, r, repo.Name+"-"+v.Commit[:12]+".patch", data)
}

func (s *Server) diffDownload(w http.ResponseWriter, r *http.Request, name string, data []byte) {
	digest := sha256.Sum256(data)
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": name}))
	w.Header().Set("ETag", fmt.Sprintf(`"%x"`, digest))
	http.ServeContent(w, r, name, time.Time{}, bytes.NewReader(data))
}

func sideRows(lines []DiffLineView) []SideRowView {
	var rows []SideRowView
	var old, new []DiffCellView
	flush := func() {
		for i := 0; i < max(len(old), len(new)); i++ {
			row := SideRowView{}
			if i < len(old) {
				row.Old = old[i]
			}
			if i < len(new) {
				row.New = new[i]
			}
			rows = append(rows, row)
		}
		old, new = nil, nil
	}
	for _, line := range lines {
		switch line.Class {
		case "context":
			flush()
			rows = append(rows, SideRowView{DiffCellView{line.OldLine, line.OldAnchor, line.Text, "context", ""}, DiffCellView{line.NewLine, line.NewAnchor, line.Text, "context", ""}})
		case "deletion":
			old = append(old, DiffCellView{line.OldLine, line.OldAnchor, line.Text, "deletion", ""})
		case "addition":
			new = append(new, DiffCellView{line.NewLine, line.NewAnchor, line.Text, "addition", ""})
		case "marker":
			if line.MarkerSide != "new" {
				if len(old) > 0 {
					old[len(old)-1].Note = line.Text
				} else if len(rows) > 0 {
					rows[len(rows)-1].Old.Note = line.Text
				}
			}
			if line.MarkerSide != "old" {
				if len(new) > 0 {
					new[len(new)-1].Note = line.Text
				} else if len(rows) > 0 {
					rows[len(rows)-1].New.Note = line.Text
				}
			}
		}
	}
	flush()
	return rows
}

func populateSideRows(v *View) {
	if v.DiffMode != "side" {
		return
	}
	for i := range v.Changes {
		for j := range v.Changes[i].Hunks {
			h := &v.Changes[i].Hunks[j]
			h.SideRows = sideRows(h.Lines)
		}
	}
}
