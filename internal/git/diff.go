//go:build (darwin || linux) && (amd64 || arm64)

package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	MaxDiffFiles = 1000
	MaxDiffLines = 100000
	MaxDiffBytes = 16 << 20
)

type DiffFile struct {
	Path, ID string
	Mode     uint16
}
type Change struct {
	Status         int32
	Old, New       DiffFile
	Binary         bool
	Hunks          []Hunk
	Added, Removed int
}
type Hunk struct {
	OldStart, OldLines, NewStart, NewLines int32
	Header                                 string
	Lines                                  []Line
}
type Line struct {
	Origin           byte
	OldLine, NewLine int32
	Content          string
}

type diffState struct {
	ctx          context.Context
	changes      []Change
	bytes, lines int
	generated    int
	err          error
	include      func(*nativeDelta) (bool, error)
	statOnly     bool
	output       []byte
}

// Only seven trampolines are created for the life of the process. Purego cannot
// release trampolines, so callbacks must never be allocated per diff or Load.
// Payloads are integer registry keys, never pointers into the Go heap.
var callbacks struct {
	once                                              sync.Once
	file, binary, hunk, line, progress, notify, print uintptr
}
var diffStates sync.Map
var nextPayload atomic.Uint64

func callback(payload uintptr, fn func(*diffState) error) (code int32) {
	v, ok := diffStates.Load(payload)
	if !ok {
		return -7
	} // GIT_EUSER
	s := v.(*diffState)
	defer func() {
		if p := recover(); p != nil {
			s.err = fmt.Errorf("diff callback panic: %v", p)
			code = -7
		}
	}()
	if s.err == nil {
		s.err = s.ctx.Err()
	}
	if s.err == nil {
		s.err = fn(s)
	}
	if s.err != nil {
		return -7
	}
	return 0
}

func initCallbacks() {
	callbacks.once.Do(func() {
		callbacks.progress = purego.NewCallback(func(_ uintptr, _, _ *byte, payload uintptr) int32 {
			return callback(payload, func(*diffState) error { return nil })
		})
		callbacks.notify = purego.NewCallback(func(_ uintptr, d *nativeDelta, _ *byte, payload uintptr) int32 {
			skip := false
			code := callback(payload, func(s *diffState) error {
				if s.include != nil {
					include, err := s.include(d)
					if err != nil {
						return err
					}
					if !include {
						skip = true
						return nil
					}
				}
				s.generated++
				if s.generated > MaxDiffFiles {
					return ErrLimit
				}
				return nil
			})
			if code == 0 && skip {
				return 1
			}
			return code
		})
		callbacks.file = purego.NewCallback(func(d *nativeDelta, _ float32, payload uintptr) int32 {
			return callback(payload, func(s *diffState) error {
				if len(s.changes) >= MaxDiffFiles {
					return ErrLimit
				}
				copyFile := func(f nativeFile) DiffFile { return DiffFile{cstring(f.Path), oidString(&f.ID), f.Mode} }
				s.changes = append(s.changes, Change{Status: d.Status, Old: copyFile(d.Old), New: copyFile(d.New)})
				return nil
			})
		})
		callbacks.binary = purego.NewCallback(func(_ *nativeDelta, _ unsafe.Pointer, payload uintptr) int32 {
			return callback(payload, func(s *diffState) error { s.changes[len(s.changes)-1].Binary = true; return nil })
		})
		callbacks.hunk = purego.NewCallback(func(_ *nativeDelta, h *nativeHunk, payload uintptr) int32 {
			return callback(payload, func(s *diffState) error {
				if s.statOnly {
					return nil
				}
				if h.HeaderLen > 128 {
					return fmt.Errorf("invalid native hunk header length %d", h.HeaderLen)
				}
				c := &s.changes[len(s.changes)-1]
				header := strings.TrimRight(string(h.Header[:h.HeaderLen]), " \t\r\n") + "\n"
				c.Hunks = append(c.Hunks, Hunk{OldStart: h.OldStart, OldLines: h.OldLines, NewStart: h.NewStart, NewLines: h.NewLines, Header: header})
				return nil
			})
		})
		callbacks.line = purego.NewCallback(func(_ *nativeDelta, _ *nativeHunk, line *nativeLine, payload uintptr) int32 {
			return callback(payload, func(s *diffState) error {
				if s.lines >= MaxDiffLines || line.Length > uintptr(MaxDiffBytes-s.bytes) {
					return ErrLimit
				}
				c := &s.changes[len(s.changes)-1]
				if line.Origin == '+' {
					c.Added++
				}
				if line.Origin == '-' {
					c.Removed++
				}
				s.bytes += int(line.Length)
				s.lines++
				if s.statOnly {
					return nil
				}
				h := &c.Hunks[len(c.Hunks)-1]
				h.Lines = append(h.Lines, Line{line.Origin, line.OldLine, line.NewLine, string(unsafe.Slice(line.Content, int(line.Length)))})
				return nil
			})
		})
		callbacks.print = purego.NewCallback(func(_ *nativeDelta, _ *nativeHunk, line *nativeLine, payload uintptr) int32 {
			return callback(payload, func(s *diffState) error {
				prefix := 0
				if line.Origin == ' ' || line.Origin == '+' || line.Origin == '-' {
					prefix = 1
				}
				remaining := MaxDiffBytes - len(s.output)
				if s.lines >= MaxDiffLines || prefix > remaining || line.Length > uintptr(remaining-prefix) {
					return ErrLimit
				}
				data := unsafe.Slice(line.Content, int(line.Length))
				if prefix != 0 {
					s.output = append(s.output, line.Origin)
				}
				if line.Origin == 'H' {
					s.output = append(s.output, bytes.TrimRight(data, " \t\r\n")...)
					s.output = append(s.output, '\n')
				} else {
					s.output = append(s.output, data...)
				}
				s.lines++
				return nil
			})
		})
	})
}

// Diff compares commit trees. Empty oldRev means an empty tree (root commit
// diff). Exact-content renames are detected without loading similarity samples.
// Cancellation is cooperative: it is observed between native calls and inside
// tree-comparison and output callbacks, but cannot forcibly interrupt C code.
func (r *Repository) Diff(ctx context.Context, oldRev, newRev string) ([]Change, error) {
	return r.DiffWithOptions(ctx, oldRev, newRev, DefaultDiffOptions())
}

var ErrDiffOptions = errors.New("invalid diff options")

type DiffOptions struct {
	Context    int
	Whitespace string // include, change, all, eol
	StatOnly   bool
}

func DefaultDiffOptions() DiffOptions { return DiffOptions{Context: 3, Whitespace: "include"} }
func (o DiffOptions) validate() error {
	if o.Context < 0 || o.Context > 40 {
		return fmt.Errorf("%w: context must be 0..40", ErrDiffOptions)
	}
	if o.Whitespace != "" && o.Whitespace != "include" && o.Whitespace != "change" && o.Whitespace != "all" && o.Whitespace != "eol" {
		return fmt.Errorf("%w: unknown whitespace mode", ErrDiffOptions)
	}
	return nil
}

func (r *Repository) DiffWithOptions(ctx context.Context, oldRev, newRev string, options DiffOptions) ([]Change, error) {
	if err := options.validate(); err != nil {
		return nil, err
	}
	// Git's stat calculation keeps at least one context line internally, so
	// zero-context tail trimming must not change its edit counts.
	if options.StatOnly && options.Context == 0 {
		options.Context = 1
	}
	var out []Change
	err := r.withDiff(ctx, oldRev, newRev, options, false, func(repo uintptr, diff uintptr, s *diffState, payload uintptr) error {
		code := r.lib.a.diffForeach(diff, callbacks.file, callbacks.binary, callbacks.hunk, callbacks.line, payload)
		if s.err != nil {
			return s.err
		}
		if err := r.lib.check("walk diff", code); err != nil {
			return err
		}
		if options.Context == 0 || (options.Whitespace != "" && options.Whitespace != "include") {
			var err error
			s.changes, err = r.zeroContext(ctx, repo, s.changes, options)
			if err != nil {
				return err
			}
		}
		for _, c := range combineTypeChanges(s.changes) {
			if options.Whitespace != "" && options.Whitespace != "include" && c.Status == 3 && !c.Binary && c.Old.Mode == c.New.Mode && c.Added == 0 && c.Removed == 0 {
				continue
			}
			out = append(out, c)
		}
		return nil
	})
	return out, err
}

func (r *Repository) withDiff(ctx context.Context, oldRev, newRev string, options DiffOptions, binaryPatch bool, fn func(uintptr, uintptr, *diffState, uintptr) error) error {
	if err := options.validate(); err != nil {
		return err
	}
	initCallbacks()
	return r.withRepo(ctx, func(repo uintptr) error {
		a := &r.lib.a
		s := &diffState{ctx: ctx, statOnly: options.StatOnly}
		payload := uintptr(nextPayload.Add(1))
		diffStates.Store(payload, s)
		defer diffStates.Delete(payload)
		var oldTree uintptr
		if oldRev != "" {
			var err error
			oldTree, err = r.tree(repo, oldRev)
			if err != nil {
				return err
			}
			defer a.objectFree(oldTree)
		}
		newTree, err := r.tree(repo, newRev)
		if err != nil {
			return err
		}
		defer a.objectFree(newTree)
		if err := ctx.Err(); err != nil {
			return err
		}
		var diff uintptr
		var opts nativeDiffOptions
		if err := r.lib.check("initialize diff options", a.diffOptionsInit(&opts, 1)); err != nil {
			return err
		}
		opts.MaxSize = MaxBlobBytes
		opts.ContextLines = uint32(options.Context)
		opts.InterhunkLines = 0
		switch options.Whitespace {
		case "all":
			opts.Flags |= 1 << 22
		case "change":
			opts.Flags |= 1 << 23
		case "eol":
			opts.Flags |= 1 << 24
		}
		if binaryPatch {
			opts.Flags |= 1 << 30
			opts.Abbrev = 40
		}
		// Match Git's default hunk shifting around indentation and blank lines.
		opts.Flags |= 1 << 18 // GIT_DIFF_INDENT_HEURISTIC
		opts.Progress = callbacks.progress
		opts.Notify = callbacks.notify
		opts.Payload = payload
		code := a.diffTrees(&diff, repo, oldTree, newTree, &opts)
		if s.err != nil {
			if diff != 0 {
				a.diffFree(diff)
			}
			return s.err
		}
		if err := r.lib.check("compare trees", code); err != nil {
			return err
		}
		defer a.diffFree(diff)
		if err := ctx.Err(); err != nil {
			return err
		}
		var find nativeFindOptions
		if err := r.lib.check("initialize rename options", a.diffFindOptionsInit(&find, 1)); err != nil {
			return err
		}
		find.Flags = 1 | (1 << 14)
		find.RenameLimit = 200
		if err := r.lib.check("detect renames", a.diffFindSimilar(diff, &find)); err != nil {
			return err
		}
		return fn(repo, diff, s, payload)
	})
}
