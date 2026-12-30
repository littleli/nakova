package git

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"
)

var ErrPatchUnavailable = errors.New("email patch unavailable")

// RawDiff emits an applicable Git patch, including binary data and extended
// headers. Context is independent of review whitespace options. Filtering is
// applied after exact rename detection, matching either side of a rename.
func (r *Repository) RawDiff(ctx context.Context, oldRev, newRev, path string, contextLines int) ([]byte, error) {
	if contextLines < 3 {
		return nil, fmt.Errorf("%w: downloads require at least three context lines", ErrDiffOptions)
	}
	if err := validatePath(path); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrDiffOptions, err)
	}
	options := DefaultDiffOptions()
	options.Context = contextLines
	var out []byte
	err := r.withDiff(ctx, oldRev, newRev, options, true, func(repo, diff uintptr, s *diffState, payload uintptr) error {
		a := &r.lib.a
		var odb uintptr
		if err := r.lib.check("open export database", a.repoODB(&odb, repo)); err != nil {
			return err
		}
		defer a.odbFree(odb)
		seen := make(map[oid]bool)
		var total uintptr
		for i := uintptr(0); i < a.diffNumDeltas(diff); i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			d := a.diffGetDelta(diff, i)
			if !diffPathMatches(path, cstring(d.Old.Path), cstring(d.New.Path)) {
				continue
			}
			for _, f := range []nativeFile{d.Old, d.New} {
				mode := f.Mode & 0170000
				if f.ID == (oid{}) || seen[f.ID] || (mode != 0100000 && mode != 0120000) {
					continue
				}
				var size uintptr
				var kind int32
				if err := r.lib.check("read export blob header", a.odbReadHeader(&size, &kind, odb, &f.ID)); err != nil {
					return err
				}
				if size > MaxBlobBytes {
					return ErrLimit
				}
				total += size
				seen[f.ID] = true
				if total > 64<<20 {
					return ErrLimit
				}
			}
			var patch uintptr
			if err := r.lib.check("create file patch", a.patchFromDiff(&patch, diff, i)); err != nil {
				return err
			}
			if patch == 0 {
				return fmt.Errorf("%w: native patch has no data", ErrPatchUnavailable)
			}
			code := a.patchPrint(patch, callbacks.print, payload)
			printErr := r.lib.check("print file patch", code)
			a.patchFree(patch)
			if s.err != nil {
				return s.err
			}
			if printErr != nil {
				return printErr
			}
		}
		out = s.output
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func diffPathMatches(filter, oldPath, newPath string) bool {
	return filter == "" || oldPath == filter || newPath == filter || strings.HasPrefix(oldPath, filter+"/") || strings.HasPrefix(newPath, filter+"/")
}

// Patch produces one conventional email-style patch for a root or ordinary
// commit. A merge's topology cannot be represented by an ordinary email patch;
// its explicit parent comparisons remain available through RawDiff.
func (r *Repository) Patch(ctx context.Context, revision string) ([]byte, error) {
	c, err := r.Commit(ctx, revision)
	if err != nil {
		return nil, err
	}
	if c.Shallow || len(c.Parents) > 1 {
		return nil, fmt.Errorf("%w: use a raw parent diff for merge or shallow commits", ErrPatchUnavailable)
	}
	if len(c.Message)+len(c.Author.Name)+len(c.Author.Email) > 1<<20 {
		return nil, ErrLimit
	}
	subject, body, _ := strings.Cut(c.Message, "\n")
	subject = strings.TrimSuffix(subject, "\r")
	if !utf8.ValidString(c.Message) || !utf8.ValidString(c.Author.Name) || !utf8.ValidString(c.Author.Email) || strings.ContainsAny(c.Author.Name+c.Author.Email+subject, "\r\n\x00") {
		return nil, fmt.Errorf("%w: invalid UTF-8 or mail header metadata", ErrPatchUnavailable)
	}
	address := (&mail.Address{Name: c.Author.Name, Address: c.Author.Email}).String()
	if _, err := mail.ParseAddress(address); err != nil {
		return nil, fmt.Errorf("%w: invalid author address", ErrPatchUnavailable)
	}
	base := ""
	if len(c.Parents) > 0 {
		base = c.Parents[0]
	}
	diff, err := r.RawDiff(ctx, base, c.ID, "", 3)
	if err != nil {
		return nil, err
	}
	if len(diff) == 0 {
		return nil, fmt.Errorf("%w: commit has no changes", ErrPatchUnavailable)
	}
	date := time.Unix(c.Author.UnixSeconds, 0).In(time.FixedZone("", int(c.Author.OffsetMinutes)*60)).Format(time.RFC1123Z)
	var out strings.Builder
	fmt.Fprintf(&out, "From %s Mon Sep 17 00:00:00 2001\nFrom: %s\nDate: %s\nSubject: %s\nMIME-Version: 1.0\nContent-Type: text/plain; charset=UTF-8\nContent-Transfer-Encoding: 8bit\n\n", c.ID, address, date, mime.QEncoding.Encode("UTF-8", "[PATCH] "+subject))
	body = strings.TrimPrefix(body, "\n")
	if body != "" {
		out.WriteString(body)
		if !strings.HasSuffix(body, "\n") {
			out.WriteByte('\n')
		}
	}
	out.WriteString("\n---\n\n")
	if out.Len()+len(diff)+16 > MaxDiffBytes {
		return nil, ErrLimit
	}
	out.Write(diff)
	out.WriteString("-- \nnakova\n")
	return []byte(out.String()), ctx.Err()
}
