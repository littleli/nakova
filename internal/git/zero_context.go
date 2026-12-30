package git

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"unsafe"
)

// Git's zero-context adapter trims common 1 KiB tail blocks, retaining the
// partial boundary line. This can change alignment around repeated lines.
// libgit2 calls xdiff directly, so perform that normalization for text pairs.
func trimDiffTail(old, new []byte) ([]byte, []byte) {
	removed := 0
	for removed+1024 <= min(len(old), len(new)) && bytes.Equal(old[len(old)-removed-1024:len(old)-removed], new[len(new)-removed-1024:len(new)-removed]) {
		removed += 1024
	}
	if removed == 0 {
		return old, new
	}
	boundary := len(old) - removed
	lineEnd := bytes.IndexByte(old[boundary:], '\n')
	if lineEnd < 0 {
		return old, new
	}
	recovered := lineEnd + 1
	return old[:boundary+recovered], new[:len(new)-removed+recovered]
}

func (r *Repository) zeroContext(ctx context.Context, repo uintptr, changes []Change, options DiffOptions) ([]Change, error) {
	a := &r.lib.a
	loaded := 0
	for i, c := range changes {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if c.Binary || c.Old.ID == c.New.ID || c.Old.Mode == 0 || c.New.Mode == 0 || c.Old.Mode == 0160000 || c.New.Mode == 0160000 {
			continue
		}
		oldID, newID := historyOID(c.Old.ID), historyOID(c.New.ID)
		old, err := r.readBlob(ctx, repo, &oldID)
		if err != nil {
			return nil, err
		}
		new, err := r.readBlob(ctx, repo, &newID)
		if err != nil {
			return nil, err
		}
		loaded += len(old.Data) + len(new.Data)
		if loaded > 64<<20 {
			return nil, ErrLimit
		}
		before, after := old.Data, new.Data
		restore := func(s string) string { return s }
		masked := false
		if options.Whitespace != "" && options.Whitespace != "include" {
			before, after, restore, masked, err = maskDiffWhitespace(before, after)
			if err != nil {
				return nil, err
			}
		}
		if options.Context == 0 {
			before, after = trimDiffTail(before, after)
		}
		if len(before) == len(old.Data) && !masked {
			continue
		}
		replacement := c
		replacement.Hunks = nil
		replacement.Added, replacement.Removed = 0, 0
		s := &diffState{ctx: ctx, changes: []Change{replacement}, statOnly: options.StatOnly}
		payload := uintptr(nextPayload.Add(1))
		diffStates.Store(payload, s)
		var opts nativeDiffOptions
		code := a.diffOptionsInit(&opts, 1)
		if err := r.lib.check("initialize zero-context diff", code); err != nil {
			diffStates.Delete(payload)
			return nil, err
		}
		opts.ContextLines = uint32(options.Context)
		opts.InterhunkLines = 0
		opts.MaxSize = MaxBlobBytes
		opts.Flags |= 1 << 18
		switch options.Whitespace {
		case "all":
			opts.Flags |= 1 << 22
		case "change":
			opts.Flags |= 1 << 23
		case "eol":
			opts.Flags |= 1 << 24
		}
		code = a.diffBuffers(unsafe.Pointer(unsafe.SliceData(before)), uintptr(len(before)), c.Old.Path, unsafe.Pointer(unsafe.SliceData(after)), uintptr(len(after)), c.New.Path, &opts, 0, 0, callbacks.hunk, callbacks.line, payload)
		err = r.lib.check("compare zero-context buffers", code)
		runtime.KeepAlive(old)
		runtime.KeepAlive(new)
		runtime.KeepAlive(before)
		runtime.KeepAlive(after)
		diffStates.Delete(payload)
		if s.err != nil {
			return nil, s.err
		}
		if err != nil {
			return nil, err
		}
		replacement = s.changes[0]
		for h := range replacement.Hunks {
			replacement.Hunks[h].Header = restore(replacement.Hunks[h].Header)
			for l := range replacement.Hunks[h].Lines {
				replacement.Hunks[h].Lines[l].Content = restore(replacement.Hunks[h].Lines[l].Content)
			}
		}
		changes[i] = replacement
	}
	return changes, nil
}

// Git's whitespace classification excludes form feed and vertical tab, while
// libgit2's C classification includes them. Use absent non-whitespace control
// bytes during comparison, then restore exact source text in the output.
func maskDiffWhitespace(old, new []byte) ([]byte, []byte, func(string) string, bool, error) {
	identity := func(s string) string { return s }
	if !bytes.ContainsAny(old, "\v\f") && !bytes.ContainsAny(new, "\v\f") {
		return old, new, identity, false, nil
	}
	var used [256]bool
	for _, data := range [][]byte{old, new} {
		for _, b := range data {
			used[b] = true
		}
	}
	var pairs []string
	replace := make(map[byte]byte)
	for _, b := range []byte{'\v', '\f'} {
		if !used[b] {
			continue
		}
		found := false
		for candidate := byte(1); candidate < 32; candidate++ {
			if candidate >= 9 && candidate <= 13 || used[candidate] {
				continue
			}
			replace[b] = candidate
			used[candidate] = true
			pairs = append(pairs, string([]byte{candidate}), string([]byte{b}))
			found = true
			break
		}
		if !found {
			return nil, nil, identity, false, ErrLimit
		}
	}
	encode := func(data []byte) []byte {
		out := append([]byte(nil), data...)
		for i, b := range out {
			if replacement, ok := replace[b]; ok {
				out[i] = replacement
			}
		}
		return out
	}
	replacer := strings.NewReplacer(pairs...)
	return encode(old), encode(new), replacer.Replace, true, nil
}
