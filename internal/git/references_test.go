package git

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestReferenceMetadata(t *testing.T) {
	f := makeFixture(t)
	r := repository(t, library(t), f.path)
	commit := f.text("rev-parse", "v1.0^{commit}")
	tagID := f.text("rev-parse", "refs/tags/v1.0")
	for _, tc := range []struct {
		name, id, target, kind string
		annotated              bool
	}{
		{"v1.0", tagID, commit, "commit", true},
		{"lightweight", f.root, f.root, "commit", false},
	} {
		got, err := r.Tag(background, tc.name)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != tc.id || got.TargetID != tc.target || got.TargetType != tc.kind || (got.Annotation != nil) != tc.annotated {
			t.Fatalf("%s: %+v", tc.name, got)
		}
		if tc.annotated && (got.Annotation.Message != "Annotated tag\n" || got.Annotation.Tagger.Email != "test@example.invalid") {
			t.Fatalf("annotation: %+v", got.Annotation)
		}
	}
	for _, kind := range []string{"tree", "blob"} {
		rev := "HEAD^{tree}"
		if kind == "blob" {
			rev = "HEAD:README.md"
		}
		id := f.text("rev-parse", rev)
		f.git("tag", "-a", "object-"+kind, "-m", "Object tag", id)
		f.git("tag", "-a", "nested-"+kind, "-m", "Outer", "object-"+kind)
		got, err := r.Tag(background, "nested-"+kind)
		if err != nil || got.TargetID != id || got.TargetType != kind || got.Annotation.Message != "Outer\n" {
			t.Fatalf("nested %s: %+v %v", kind, got, err)
		}
	}
	// Captured ref IDs remain authoritative even after a branch moves.
	refs, err := r.Refs(background)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range refs {
		if ref.Name != "refs/heads/main" {
			continue
		}
		f.git("update-ref", ref.Name, f.root)
		got, err := r.DescribeReference(background, ref)
		if err != nil || got.TargetID != f.tip {
			t.Fatalf("moving reference: %+v %v", got, err)
		}
	}
	f.git("branch", "branch-only")
	if _, err := r.Tag(background, "branch-only"); err == nil {
		t.Fatal("tag lookup resolved a branch")
	}
	if _, err := r.Tag(background, "v1.0^{commit}"); err == nil {
		t.Fatal("tag lookup accepted a revision expression")
	}
	ctx, cancel := context.WithCancel(background)
	cancel()
	if _, err := r.Tag(ctx, "v1.0"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	// Reject excessively deep annotation chains rather than unbounded peeling.
	last := "v1.0"
	for i := 0; i < 16; i++ {
		next := "deep-" + strings.Repeat("x", i+1)
		f.git("tag", "-a", next, "-m", "Nested", last)
		last = next
	}
	if _, err := r.Tag(background, last); !errors.Is(err, ErrLimit) {
		t.Fatalf("chain limit: %v", err)
	}
}
