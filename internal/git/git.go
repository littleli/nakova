//go:build (darwin || linux) && (amd64 || arm64)

package git

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"unsafe"
)

const (
	MaxBlobBytes = 16 << 20
	MaxEntries   = 10000
	MaxCommits   = 1000
)

var ErrLimit = errors.New("operation exceeds prototype size limit")
var ErrObjectType = errors.New("unexpected Git object type")

// Repository stores a path, not a native handle. Methods are safe to call
// concurrently: each operation gets an independent repository and object set.
type Repository struct {
	lib  *Library
	path string
}
type Signature struct {
	Name, Email   string
	UnixSeconds   int64
	OffsetMinutes int32
}
type Commit struct {
	ID, Message       string
	Author, Committer Signature
	Parents           []string
	Shallow           bool
}
type Reference struct{ Name, Target string }
type Entry struct {
	Name, ID string
	Mode     uint32
	Type     int32
}
type Blob struct {
	ID     string
	Binary bool
	Data   []byte
}

func (l *Library) Open(ctx context.Context, path string) (*Repository, error) {
	if strings.IndexByte(path, 0) >= 0 {
		return nil, errors.New("repository path contains NUL")
	}
	absolute, err := filepath.Abs(path)
	if err != nil {
		return nil, err
	}
	r := &Repository{lib: l, path: absolute}
	err = r.withRepo(ctx, func(uintptr) error { return nil })
	if err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Repository) withRepo(ctx context.Context, fn func(uintptr) error) error {
	l := r.lib
	l.mu.RLock()
	defer l.mu.RUnlock()
	if l.handle == 0 {
		return ErrClosed
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	// Error messages are thread-local. Keep the whole operation on one thread,
	// including callbacks, cleanup and native error capture.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	var repo uintptr
	if err := l.check("open repository", l.a.repoOpen(&repo, r.path)); err != nil {
		return err
	}
	defer l.a.repoFree(repo)
	if err := fn(repo); err != nil {
		return err
	}
	return ctx.Err()
}

func validateRev(rev string) error {
	if rev == "" || strings.IndexByte(rev, 0) >= 0 {
		return errors.New("revision must be nonempty and contain no NUL")
	}
	return nil
}

func validatePath(path string) error {
	if strings.IndexByte(path, 0) >= 0 || strings.HasPrefix(path, "/") {
		return errors.New("expected a relative Git tree path without NUL")
	}
	for _, part := range strings.Split(path, "/") {
		if part == ".." || part == "." {
			return errors.New("dot segments are not allowed in Git tree paths")
		}
	}
	return nil
}

func oidString(id *oid) string {
	if id == nil {
		return ""
	}
	return hex.EncodeToString(id[:])
}

// resolveCommit returns an owned commit, including for annotated tag inputs.
func (r *Repository) resolveCommit(repo uintptr, rev string) (uintptr, error) {
	if err := validateRev(rev); err != nil {
		return 0, err
	}
	a := &r.lib.a
	var obj, commit uintptr
	if err := r.lib.check("resolve revision", a.revparse(&obj, repo, rev)); err != nil {
		return 0, err
	}
	defer a.objectFree(obj)
	if err := r.lib.check("peel commit", a.objectPeel(&commit, obj, 1)); err != nil {
		return 0, err
	}
	return commit, nil
}

func (r *Repository) Resolve(ctx context.Context, rev string) (string, error) {
	var out string
	err := r.withRepo(ctx, func(repo uintptr) error {
		commit, err := r.resolveCommit(repo, rev)
		if err != nil {
			return err
		}
		defer r.lib.a.objectFree(commit)
		out = oidString(r.lib.a.objectID(commit))
		return nil
	})
	return out, err
}

func signature(p *nativeSignature) Signature {
	if p == nil {
		return Signature{}
	}
	return Signature{cstring(p.Name), cstring(p.Email), p.When.Seconds, p.When.Offset}
}

func (r *Repository) copyCommit(commit uintptr) Commit {
	a := &r.lib.a
	out := Commit{ID: oidString(a.objectID(commit)), Message: a.commitMessage(commit), Author: signature(a.commitAuthor(commit)), Committer: signature(a.commitCommitter(commit))}
	// libgit2 hides parent IDs at shallow boundaries. Keep the actual commit
	// metadata while allowing revwalks to respect the repository's boundary.
	for _, line := range strings.Split(a.commitRawHeader(commit), "\n") {
		if id, ok := strings.CutPrefix(line, "parent "); ok {
			out.Parents = append(out.Parents, id)
		}
	}
	out.Shallow = len(out.Parents) > int(a.commitParentCount(commit))
	return out
}

func (r *Repository) Commit(ctx context.Context, rev string) (Commit, error) {
	var out Commit
	err := r.withRepo(ctx, func(repo uintptr) error {
		commit, err := r.resolveCommit(repo, rev)
		if err != nil {
			return err
		}
		defer r.lib.a.objectFree(commit)
		out = r.copyCommit(commit)
		return nil
	})
	return out, err
}

func (r *Repository) Refs(ctx context.Context) ([]Reference, error) {
	var out []Reference
	err := r.withRepo(ctx, func(repo uintptr) error {
		a := &r.lib.a
		var it uintptr
		if err := r.lib.check("create reference iterator", a.referenceIteratorNew(&it, repo)); err != nil {
			return err
		}
		defer a.referenceIteratorFree(it)
		for {
			if err := ctx.Err(); err != nil {
				return err
			}
			var ref uintptr
			code := a.referenceNext(&ref, it)
			if code == iterOver {
				break
			}
			if err := r.lib.check("iterate references", code); err != nil {
				return err
			}
			// Use a small scope so every native reference is freed immediately.
			err := func() error {
				defer a.referenceFree(ref)
				var direct uintptr
				if err := r.lib.check("resolve reference", a.referenceResolve(&direct, ref)); err != nil {
					return err
				}
				defer a.referenceFree(direct)
				out = append(out, Reference{a.referenceName(ref), oidString(a.referenceTarget(direct))})
				return nil
			}()
			if err != nil {
				return err
			}
			if len(out) > MaxEntries {
				return ErrLimit
			}
		}
		return nil
	})
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, err
}

// Log uses topological plus timestamp order, matching git log --date-order.
func (r *Repository) Log(ctx context.Context, rev string, limit int) ([]Commit, error) {
	commits, _, err := r.LogPage(ctx, rev, 0, limit)
	return commits, err
}

const MaxLogOffset = 100000

// LogPage uses a pinned revision plus offset. Scans are capped to bound work;
// no native commit objects are materialized for skipped commits.
func (r *Repository) LogPage(ctx context.Context, rev string, offset, limit int) ([]Commit, bool, error) {
	if limit < 1 || limit > MaxCommits {
		return nil, false, fmt.Errorf("log limit must be 1..%d", MaxCommits)
	}
	if offset < 0 || offset > MaxLogOffset {
		return nil, false, fmt.Errorf("log offset must be 0..%d", MaxLogOffset)
	}
	var out []Commit
	var more bool
	err := r.withRepo(ctx, func(repo uintptr) error {
		a := &r.lib.a
		commit, err := r.resolveCommit(repo, rev)
		if err != nil {
			return err
		}
		defer a.objectFree(commit)
		var walk uintptr
		if err := r.lib.check("create revwalk", a.revwalkNew(&walk, repo)); err != nil {
			return err
		}
		defer a.revwalkFree(walk)
		if err := r.lib.check("sort revwalk", a.revwalkSorting(walk, 1|2)); err != nil {
			return err
		}
		if err := r.lib.check("push revwalk", a.revwalkPush(walk, a.objectID(commit))); err != nil {
			return err
		}
		for index := 0; index <= offset+limit; index++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			var id oid
			code := a.revwalkNext(&id, walk)
			if code == iterOver {
				break
			}
			if err := r.lib.check("advance revwalk", code); err != nil {
				return err
			}
			if index < offset {
				continue
			}
			if len(out) == limit {
				more = true
				break
			}
			var item uintptr
			if err := r.lib.check("lookup commit", a.commitLookup(&item, repo, &id)); err != nil {
				return err
			}
			out = append(out, r.copyCommit(item))
			a.objectFree(item)
		}
		return nil
	})
	return out, more, err
}

func (r *Repository) tree(repo uintptr, rev string) (uintptr, error) {
	commit, err := r.resolveCommit(repo, rev)
	if err != nil {
		return 0, err
	}
	defer r.lib.a.objectFree(commit)
	var tree uintptr
	err = r.lib.check("get commit tree", r.lib.a.commitTree(&tree, commit))
	return tree, err
}

func (r *Repository) Tree(ctx context.Context, rev, path string) ([]Entry, error) {
	if err := validatePath(path); err != nil {
		return nil, err
	}
	var out []Entry
	err := r.withRepo(ctx, func(repo uintptr) error {
		a := &r.lib.a
		root, err := r.tree(repo, rev)
		if err != nil {
			return err
		}
		defer a.objectFree(root)
		tree := root
		if path != "" {
			var entry uintptr
			if err := r.lib.check("lookup subtree", a.treeEntryByPath(&entry, root, path)); err != nil {
				return err
			}
			defer a.treeEntryFree(entry)
			if a.treeEntryType(entry) != 2 {
				return fmt.Errorf("%w: path is not a tree", ErrObjectType)
			}
			if err := r.lib.check("open subtree", a.treeLookup(&tree, repo, a.treeEntryID(entry))); err != nil {
				return err
			}
			defer a.objectFree(tree)
		}
		n := a.treeCount(tree)
		if n > MaxEntries {
			return ErrLimit
		}
		for i := uintptr(0); i < n; i++ {
			if err := ctx.Err(); err != nil {
				return err
			}
			e := a.treeEntryByIndex(tree, i)
			out = append(out, Entry{a.treeEntryName(e), oidString(a.treeEntryID(e)), a.treeEntryMode(e), a.treeEntryType(e)})
		}
		return nil
	})
	return out, err
}

func (r *Repository) Blob(ctx context.Context, rev, path string) (Blob, error) {
	if err := validatePath(path); err != nil {
		return Blob{}, err
	}
	if path == "" {
		return Blob{}, errors.New("blob path must be nonempty")
	}
	var out Blob
	err := r.withRepo(ctx, func(repo uintptr) error {
		a := &r.lib.a
		tree, err := r.tree(repo, rev)
		if err != nil {
			return err
		}
		defer a.objectFree(tree)
		var entry uintptr
		if err := r.lib.check("lookup file", a.treeEntryByPath(&entry, tree, path)); err != nil {
			return err
		}
		defer a.treeEntryFree(entry)
		if a.treeEntryType(entry) != 3 {
			return fmt.Errorf("%w: path is not a blob", ErrObjectType)
		}
		out, err = r.readBlob(ctx, repo, a.treeEntryID(entry))
		return err
	})
	return out, err
}

func (r *Repository) readBlob(ctx context.Context, repo uintptr, id *oid) (Blob, error) {
	return r.readBlobLimit(ctx, repo, id, MaxBlobBytes)
}

func (r *Repository) readBlobLimit(ctx context.Context, repo uintptr, id *oid, limit int) (Blob, error) {
	a := &r.lib.a
	var blob uintptr
	// Check the object header before materializing an oversized blob. Packed
	// deltas may still require native work to determine their final size.
	var odb, headerSize uintptr
	var objectType int32
	if err := r.lib.check("open object database", a.repoODB(&odb, repo)); err != nil {
		return Blob{}, err
	}
	defer a.odbFree(odb)
	if err := r.lib.check("read blob header", a.odbReadHeader(&headerSize, &objectType, odb, id)); err != nil {
		return Blob{}, err
	}
	if headerSize > uintptr(limit) {
		return Blob{}, ErrLimit
	}
	if err := ctx.Err(); err != nil {
		return Blob{}, err
	}
	if err := r.lib.check("open blob", a.blobLookup(&blob, repo, id)); err != nil {
		return Blob{}, err
	}
	defer a.objectFree(blob)
	size := a.blobSize(blob)
	if size > uint64(limit) {
		return Blob{}, ErrLimit
	}
	return Blob{ID: oidString(a.objectID(blob)), Binary: a.blobIsBinary(blob) != 0, Data: append([]byte{}, unsafe.Slice(a.blobContent(blob), int(size))...)}, nil
}
