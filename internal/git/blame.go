package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const MaxBlameBytes = 1 << 20
const MaxBlameLines = 10000
const MaxBlameCommits = 10000

var ErrBlameUnavailable = errors.New("blame unavailable")

type BlameHunk struct {
	Commit, OriginalCommit, OriginalPath, Summary string
	Start, OriginalStart, Lines                   int
	Author, Committer                             Signature
	Boundary                                      bool
}
type BlameResult struct {
	Commit string
	Blob   Blob
	Hunks  []BlameHunk
}

// Blame reads committed blobs only. Default attribution follows file renames;
// optional move/copy heuristics and worktree mailmaps are not enabled.
func (r *Repository) Blame(ctx context.Context, revision, path string) (BlameResult, error) {
	var out BlameResult
	if err := validatePath(path); err != nil {
		return out, fmt.Errorf("%w: %v", ErrBlameUnavailable, err)
	}
	if path == "" {
		return out, fmt.Errorf("%w: choose a file", ErrBlameUnavailable)
	}
	err := r.withRepo(ctx, func(repo uintptr) error {
		a := &r.lib.a
		commit, err := r.resolveCommit(repo, revision)
		if err != nil {
			return err
		}
		defer a.objectFree(commit)
		out.Commit = oidString(a.objectID(commit))
		var tree uintptr
		if err := r.lib.check("read blame tree", a.commitTree(&tree, commit)); err != nil {
			return err
		}
		defer a.objectFree(tree)
		var entry uintptr
		if err := r.lib.check("read blame path", a.treeEntryByPath(&entry, tree, path)); err != nil {
			return err
		}
		defer a.treeEntryFree(entry)
		if a.treeEntryType(entry) != 3 {
			return ErrObjectType
		}
		out.Blob, err = r.readBlobLimit(ctx, repo, a.treeEntryID(entry), MaxBlameBytes)
		if err != nil {
			return err
		}
		if out.Blob.Binary || !utf8.Valid(out.Blob.Data) {
			return fmt.Errorf("%w: binary or non-UTF-8 file", ErrBlameUnavailable)
		}
		lines := bytes.Count(out.Blob.Data, []byte{'\n'})
		if len(out.Blob.Data) > 0 && out.Blob.Data[len(out.Blob.Data)-1] != '\n' {
			lines++
		}
		if lines > MaxBlameLines {
			return ErrLimit
		}
		if lines == 0 {
			return nil
		}
		// Bound ancestry before entering blame, which exposes no cancellation
		// callback. The library lease and HTTP slot remain held until it returns.
		var walk uintptr
		var odb uintptr
		if err := r.lib.check("open blame metadata database", a.repoODB(&odb, repo)); err != nil {
			return err
		}
		defer a.odbFree(odb)
		metadataBytes := uintptr(0)
		if err := r.lib.check("create blame preflight", a.revwalkNew(&walk, repo)); err != nil {
			return err
		}
		defer a.revwalkFree(walk)
		if err := r.lib.check("push blame preflight", a.revwalkPush(walk, a.objectID(commit))); err != nil {
			return err
		}
		for i := 0; ; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			var id oid
			code := a.revwalkNext(&id, walk)
			if code == iterOver {
				break
			}
			if err := r.lib.check("advance blame preflight", code); err != nil {
				return err
			}
			if i >= MaxBlameCommits {
				return ErrLimit
			}
			var size uintptr
			var kind int32
			if err := r.lib.check("read blame metadata header", a.odbReadHeader(&size, &kind, odb, &id)); err != nil {
				return err
			}
			metadataBytes += size
			if size > 1<<20 || metadataBytes > 64<<20 {
				return ErrLimit
			}
		}
		var options nativeBlameOptions
		if err := r.lib.check("initialize blame options", a.blameOptionsInit(&options, 1)); err != nil {
			return err
		}
		options.Newest = *a.objectID(commit)
		var blame uintptr
		if err := r.lib.check("blame file", a.blameFile(&blame, repo, path, &options)); err != nil {
			return err
		}
		defer a.blameFree(blame)
		if err := ctx.Err(); err != nil {
			return err
		}
		count := a.blameHunkCount(blame)
		if count > MaxBlameLines {
			return ErrLimit
		}
		covered := 0
		type metadata struct {
			summary           string
			author, committer Signature
		}
		commits := make(map[string]metadata)
		for i := uint32(0); i < count; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			h := a.blameHunkByIndex(blame, i)
			if h == nil || h.FinalStart != uintptr(covered+1) || h.Lines == 0 || h.Lines > uintptr(lines-covered) {
				return fmt.Errorf("%w: invalid native hunk coverage", ErrBlameUnavailable)
			}
			id := oidString(&h.FinalID)
			info, ok := commits[id]
			if !ok {
				var source uintptr
				if err := r.lib.check("read blame summary", a.commitLookup(&source, repo, &h.FinalID)); err != nil {
					return err
				}
				message := a.commitMessage(source)
				summary, _, _ := strings.Cut(message, "\n")
				info = metadata{strings.Clone(summary), signature(a.commitAuthor(source)), signature(a.commitCommitter(source))}
				a.objectFree(source)
				commits[id] = info
			}
			out.Hunks = append(out.Hunks, BlameHunk{Commit: id, OriginalCommit: oidString(&h.OrigID), OriginalPath: cstring(h.OrigPath), Summary: info.summary, Start: int(h.FinalStart), OriginalStart: int(h.OrigStart), Lines: int(h.Lines), Author: info.author, Committer: info.committer, Boundary: h.Boundary != 0})
			covered += int(h.Lines)
		}
		if covered != lines {
			return fmt.Errorf("%w: incomplete native blame", ErrBlameUnavailable)
		}
		return nil
	})
	if err != nil {
		return BlameResult{}, err
	}
	return out, nil
}
