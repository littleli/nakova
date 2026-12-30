package git

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
)

// ReferenceInfo retains the direct object ID separately from its final target.
// A lightweight tag has no Annotation. A final target need not be a commit.
type ReferenceInfo struct {
	Name, ID, TargetID, TargetType, Subject string
	Date                                    int64
	Annotation                              *TagAnnotation
}

type TagAnnotation struct {
	Message string
	Tagger  Signature
}

// Head returns an empty ID for an unborn branch, including an empty repository.
func (r *Repository) Head(ctx context.Context) (string, error) {
	var id string
	err := r.withRepo(ctx, func(repo uintptr) error {
		var ref uintptr
		code := r.lib.a.repoHead(&ref, repo)
		if code == -9 { // GIT_EUNBORNBRANCH
			return nil
		}
		if err := r.lib.check("read HEAD", code); err != nil {
			return err
		}
		defer r.lib.a.referenceFree(ref)
		id = oidString(r.lib.a.referenceTarget(ref))
		return nil
	})
	return id, err
}

// DescribeReference reads the captured direct target, so moving a ref cannot
// mix metadata from two generations. All native objects remain operation-local.
func (r *Repository) DescribeReference(ctx context.Context, ref Reference) (ReferenceInfo, error) {
	var out ReferenceInfo
	err := r.withRepo(ctx, func(repo uintptr) error {
		var err error
		out, err = r.describeReference(ctx, repo, ref)
		return err
	})
	return out, err
}

// Tag looks up a full tag ref, never a revision expression or an ambiguous
// branch shorthand. Nested tags are peeled with a bounded traversal.
func (r *Repository) Tag(ctx context.Context, name string) (ReferenceInfo, error) {
	var out ReferenceInfo
	if name == "" || strings.ContainsRune(name, 0) {
		return out, fmt.Errorf("invalid tag name")
	}
	err := r.withRepo(ctx, func(repo uintptr) error {
		a := &r.lib.a
		var ref uintptr
		full := "refs/tags/" + name
		if err := r.lib.check("lookup tag reference", a.referenceLookup(&ref, repo, full)); err != nil {
			return err
		}
		defer a.referenceFree(ref)
		var direct uintptr
		if err := r.lib.check("resolve tag reference", a.referenceResolve(&direct, ref)); err != nil {
			return err
		}
		defer a.referenceFree(direct)
		var err error
		out, err = r.describeReference(ctx, repo, Reference{full, oidString(a.referenceTarget(direct))})
		return err
	})
	return out, err
}

func (r *Repository) describeReference(ctx context.Context, repo uintptr, ref Reference) (ReferenceInfo, error) {
	out := ReferenceInfo{Name: ref.Name, ID: ref.Target}
	data, err := hex.DecodeString(ref.Target)
	if err != nil || len(data) != 20 {
		return out, fmt.Errorf("invalid reference target")
	}
	var id oid
	copy(id[:], data)
	a := &r.lib.a
	var odb uintptr
	if err := r.lib.check("open reference database", a.repoODB(&odb, repo)); err != nil {
		return out, err
	}
	defer a.odbFree(odb)
	for depth := 0; depth < 16; depth++ {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		var size uintptr
		var kind int32
		if err := r.lib.check("read reference target header", a.odbReadHeader(&size, &kind, odb, &id)); err != nil {
			return out, err
		}
		out.TargetID = oidString(&id)
		switch kind {
		case 1:
			out.TargetType = "commit"
		case 2:
			out.TargetType = "tree"
			return out, nil
		case 3:
			out.TargetType = "blob"
			return out, nil
		case 4: // annotated tag
		default:
			return out, ErrObjectType
		}
		// Inspect headers before asking libgit2 to materialize metadata.
		if size > 1<<20 {
			return out, ErrLimit
		}
		var obj uintptr
		if err := r.lib.check("read reference object", a.objectLookup(&obj, repo, &id, kind)); err != nil {
			return out, err
		}
		if kind == 1 {
			c := r.copyCommit(obj)
			a.objectFree(obj)
			out.Subject, _, _ = strings.Cut(c.Message, "\n")
			if out.Date == 0 {
				out.Date = c.Committer.UnixSeconds
			}
			return out, nil
		}
		if depth == 0 {
			out.Annotation = &TagAnnotation{Message: a.tagMessage(obj), Tagger: signature(a.tagTagger(obj))}
			out.Date = out.Annotation.Tagger.UnixSeconds
		}
		id = *a.tagTargetID(obj)
		a.objectFree(obj)
	}
	return out, ErrLimit
}
