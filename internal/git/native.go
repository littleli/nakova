//go:build (darwin || linux) && (amd64 || arm64)

// Package git is an experimental, read-only libgit2 binding. Native pointers
// never escape an operation; returned values are owned by Go.
package git

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const iterOver int32 = -31

// These POD layouts are the standard (non-experimental) libgit2 1.9 ABI on
// 64-bit Unix. tools/abi.c independently checks sizes and offsets against the
// installed C headers. C int/unsigned int are explicitly 32-bit, not Go int.
type oid [20]byte
type nativeOIDArray struct {
	IDs   *oid
	Count uintptr
}
type nativeError struct {
	Message *byte
	Class   int32
}
type nativeTime struct {
	Seconds int64
	Offset  int32
	Sign    byte
}
type nativeSignature struct {
	Name, Email *byte
	When        nativeTime
}
type nativeFile struct {
	ID           oid
	Path         *byte
	Size         uint64
	Flags        uint32
	Mode, Abbrev uint16
}
type nativeDelta struct {
	Status            int32
	Flags             uint32
	Similarity, Files uint16
	Old, New          nativeFile
}
type nativeHunk struct {
	OldStart, OldLines, NewStart, NewLines int32
	HeaderLen                              uintptr
	Header                                 [128]byte
}
type nativeLine struct {
	Origin                     byte
	OldLine, NewLine, NumLines int32
	Length                     uintptr
	Offset                     int64
	Content                    *byte
}
type nativeDiffOptions struct {
	Version, Flags               uint32
	IgnoreSubmodules             int32
	Pathspec                     struct{ Strings, Count uintptr }
	Notify, Progress, Payload    uintptr
	ContextLines, InterhunkLines uint32
	OIDType                      int32
	Abbrev                       uint16
	MaxSize                      int64
	OldPrefix, NewPrefix         uintptr
}
type nativeFindOptions struct {
	Version, Flags                                                   uint32
	RenameThreshold, RewriteThreshold, CopyThreshold, BreakThreshold uint16
	RenameLimit, Metric                                              uintptr
}

type nativeBlameOptions struct {
	Version, Flags   uint32
	MinMatch         uint16
	Newest, Oldest   oid
	MinLine, MaxLine uintptr
}
type nativeBlameHunk struct {
	Lines                          uintptr
	FinalID                        oid
	FinalStart                     uintptr
	FinalSignature, FinalCommitter *nativeSignature
	OrigID                         oid
	OrigPath                       *byte
	OrigStart                      uintptr
	OrigSignature, OrigCommitter   *nativeSignature
	Summary                        *byte
	Boundary                       byte
}

type api struct {
	blameOptionsInit      func(*nativeBlameOptions, uint32) int32
	blameFile             func(*uintptr, uintptr, string, *nativeBlameOptions) int32
	blameHunkCount        func(uintptr) uint32
	blameHunkByIndex      func(uintptr, uint32) *nativeBlameHunk
	blameFree             func(uintptr)
	version               func(*int32, *int32, *int32)
	features              func() int32
	init                  func() int32
	shutdown              func() int32
	lastError             func() *nativeError
	repoOpen              func(*uintptr, string) int32
	repoCommonDir         func(uintptr) string
	repoFree              func(uintptr)
	repoHead              func(*uintptr, uintptr) int32
	repoODB               func(*uintptr, uintptr) int32
	odbReadHeader         func(*uintptr, *int32, uintptr, *oid) int32
	odbFree               func(uintptr)
	revparse              func(*uintptr, uintptr, string) int32
	objectPeel            func(*uintptr, uintptr, int32) int32
	objectID              func(uintptr) *oid
	objectFree            func(uintptr)
	objectLookup          func(*uintptr, uintptr, *oid, int32) int32
	tagTargetID           func(uintptr) *oid
	tagMessage            func(uintptr) string
	tagTagger             func(uintptr) *nativeSignature
	commitLookup          func(*uintptr, uintptr, *oid) int32
	commitMessage         func(uintptr) string
	commitRawHeader       func(uintptr) string
	commitAuthor          func(uintptr) *nativeSignature
	commitCommitter       func(uintptr) *nativeSignature
	commitParentCount     func(uintptr) uint32
	commitParentID        func(uintptr, uint32) *oid
	commitTree            func(*uintptr, uintptr) int32
	referenceIteratorNew  func(*uintptr, uintptr) int32
	referenceLookup       func(*uintptr, uintptr, string) int32
	referenceNext         func(*uintptr, uintptr) int32
	referenceName         func(uintptr) string
	referenceResolve      func(*uintptr, uintptr) int32
	referenceTarget       func(uintptr) *oid
	referenceFree         func(uintptr)
	referenceIteratorFree func(uintptr)
	revwalkNew            func(*uintptr, uintptr) int32
	revwalkSorting        func(uintptr, uint32) int32
	revwalkPush           func(uintptr, *oid) int32
	revwalkHide           func(uintptr, *oid) int32
	mergeBases            func(*nativeOIDArray, uintptr, *oid, *oid) int32
	oidArrayDispose       func(*nativeOIDArray)
	revwalkNext           func(*oid, uintptr) int32
	revwalkFree           func(uintptr)
	treeLookup            func(*uintptr, uintptr, *oid) int32
	treeCount             func(uintptr) uintptr
	treeEntryByIndex      func(uintptr, uintptr) uintptr
	treeEntryByPath       func(*uintptr, uintptr, string) int32
	treeEntryName         func(uintptr) string
	treeEntryID           func(uintptr) *oid
	treeEntryMode         func(uintptr) uint32
	treeEntryType         func(uintptr) int32
	treeEntryFree         func(uintptr)
	blobLookup            func(*uintptr, uintptr, *oid) int32
	blobSize              func(uintptr) uint64
	blobContent           func(uintptr) *byte
	blobIsBinary          func(uintptr) int32
	diffOptionsInit       func(*nativeDiffOptions, uint32) int32
	diffFindOptionsInit   func(*nativeFindOptions, uint32) int32
	diffTrees             func(*uintptr, uintptr, uintptr, uintptr, *nativeDiffOptions) int32
	diffFindSimilar       func(uintptr, *nativeFindOptions) int32
	diffForeach           func(uintptr, uintptr, uintptr, uintptr, uintptr, uintptr) int32
	diffFree              func(uintptr)
	diffNumDeltas         func(uintptr) uintptr
	diffGetDelta          func(uintptr, uintptr) *nativeDelta
	patchFromDiff         func(*uintptr, uintptr, uintptr) int32
	patchPrint            func(uintptr, uintptr, uintptr) int32
	patchFree             func(uintptr)
	diffBuffers           func(unsafe.Pointer, uintptr, string, unsafe.Pointer, uintptr, string, *nativeDiffOptions, uintptr, uintptr, uintptr, uintptr, uintptr) int32
}

// Library owns one dlopen/init reference. Close waits for in-flight operations.
type Library struct {
	mu            sync.RWMutex
	handle        uintptr
	a             api
	Version, Path string
}

var ErrClosed = errors.New("libgit2 library is closed")

// Load uses NAKOVA_LIBGIT2 when set (without falling back if it is invalid).
// Otherwise it tries versioned system and Homebrew library locations.
func Load() (*Library, error) {
	paths := []string{"libgit2.so.1.9", "libgit2.so"}
	if runtime.GOOS == "darwin" {
		paths = []string{"libgit2.1.9.dylib", "/opt/homebrew/opt/libgit2/lib/libgit2.1.9.dylib", "/usr/local/opt/libgit2/lib/libgit2.1.9.dylib"}
	}
	if p := os.Getenv("NAKOVA_LIBGIT2"); p != "" {
		paths = []string{p}
	}
	var failures []error
	for _, path := range paths {
		handle, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_LOCAL)
		if err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", path, err))
			continue
		}
		l := &Library{handle: handle, Path: path}
		if err = l.bind(); err != nil {
			_ = purego.Dlclose(handle)
			return nil, err
		}
		var major, minor, patch int32
		l.a.version(&major, &minor, &patch)
		l.Version = fmt.Sprintf("%d.%d.%d", major, minor, patch)
		if major != 1 || minor != 9 || l.a.features()&(1<<11) != 0 {
			_ = purego.Dlclose(handle)
			return nil, fmt.Errorf("unsupported libgit2 %s: require standard 1.9.x ABI without experimental SHA256", l.Version)
		}
		if l.a.features()&1 == 0 {
			_ = purego.Dlclose(handle)
			return nil, errors.New("libgit2 must support threads")
		}
		runtime.LockOSThread()
		code := l.a.init()
		err = l.check("initialize", code)
		runtime.UnlockOSThread()
		if err != nil {
			_ = purego.Dlclose(handle)
			return nil, err
		}
		return l, nil
	}
	return nil, fmt.Errorf("load libgit2 (install libgit2 1.9 or set NAKOVA_LIBGIT2): %w", errors.Join(failures...))
}

func (l *Library) bind() error {
	bindings := []struct {
		name   string
		target any
	}{
		{"git_blame_options_init", &l.a.blameOptionsInit}, {"git_blame_file", &l.a.blameFile},
		{"git_blame_get_hunk_count", &l.a.blameHunkCount}, {"git_blame_get_hunk_byindex", &l.a.blameHunkByIndex}, {"git_blame_free", &l.a.blameFree},
		{"git_libgit2_version", &l.a.version}, {"git_libgit2_features", &l.a.features},
		{"git_libgit2_init", &l.a.init}, {"git_libgit2_shutdown", &l.a.shutdown}, {"git_error_last", &l.a.lastError},
		{"git_repository_open", &l.a.repoOpen}, {"git_repository_free", &l.a.repoFree},
		{"git_repository_commondir", &l.a.repoCommonDir},
		{"git_repository_head", &l.a.repoHead}, {"git_reference_lookup", &l.a.referenceLookup},
		{"git_object_lookup", &l.a.objectLookup}, {"git_tag_target_id", &l.a.tagTargetID},
		{"git_tag_message", &l.a.tagMessage}, {"git_tag_tagger", &l.a.tagTagger},
		{"git_repository_odb", &l.a.repoODB}, {"git_odb_read_header", &l.a.odbReadHeader}, {"git_odb_free", &l.a.odbFree},
		{"git_revparse_single", &l.a.revparse}, {"git_object_peel", &l.a.objectPeel}, {"git_object_id", &l.a.objectID}, {"git_object_free", &l.a.objectFree},
		{"git_commit_lookup", &l.a.commitLookup}, {"git_commit_message_raw", &l.a.commitMessage},
		{"git_commit_raw_header", &l.a.commitRawHeader},
		{"git_commit_author", &l.a.commitAuthor}, {"git_commit_committer", &l.a.commitCommitter},
		{"git_commit_parentcount", &l.a.commitParentCount}, {"git_commit_parent_id", &l.a.commitParentID}, {"git_commit_tree", &l.a.commitTree},
		{"git_reference_iterator_new", &l.a.referenceIteratorNew}, {"git_reference_next", &l.a.referenceNext},
		{"git_reference_name", &l.a.referenceName}, {"git_reference_resolve", &l.a.referenceResolve}, {"git_reference_target", &l.a.referenceTarget},
		{"git_reference_free", &l.a.referenceFree}, {"git_reference_iterator_free", &l.a.referenceIteratorFree},
		{"git_revwalk_new", &l.a.revwalkNew}, {"git_revwalk_sorting", &l.a.revwalkSorting}, {"git_revwalk_push", &l.a.revwalkPush},
		{"git_revwalk_hide", &l.a.revwalkHide}, {"git_merge_bases", &l.a.mergeBases}, {"git_oidarray_dispose", &l.a.oidArrayDispose},
		{"git_revwalk_next", &l.a.revwalkNext}, {"git_revwalk_free", &l.a.revwalkFree},
		{"git_tree_lookup", &l.a.treeLookup}, {"git_tree_entrycount", &l.a.treeCount}, {"git_tree_entry_byindex", &l.a.treeEntryByIndex},
		{"git_tree_entry_bypath", &l.a.treeEntryByPath}, {"git_tree_entry_name", &l.a.treeEntryName}, {"git_tree_entry_id", &l.a.treeEntryID},
		{"git_tree_entry_filemode", &l.a.treeEntryMode}, {"git_tree_entry_type", &l.a.treeEntryType}, {"git_tree_entry_free", &l.a.treeEntryFree},
		{"git_blob_lookup", &l.a.blobLookup}, {"git_blob_rawsize", &l.a.blobSize}, {"git_blob_rawcontent", &l.a.blobContent}, {"git_blob_is_binary", &l.a.blobIsBinary},
		{"git_diff_tree_to_tree", &l.a.diffTrees}, {"git_diff_find_similar", &l.a.diffFindSimilar}, {"git_diff_foreach", &l.a.diffForeach}, {"git_diff_free", &l.a.diffFree},
		{"git_diff_options_init", &l.a.diffOptionsInit}, {"git_diff_find_options_init", &l.a.diffFindOptionsInit},
		{"git_diff_num_deltas", &l.a.diffNumDeltas}, {"git_diff_get_delta", &l.a.diffGetDelta},
		{"git_patch_from_diff", &l.a.patchFromDiff}, {"git_patch_print", &l.a.patchPrint}, {"git_patch_free", &l.a.patchFree},
		{"git_diff_buffers", &l.a.diffBuffers},
	}
	for _, b := range bindings {
		symbol, err := purego.Dlsym(l.handle, b.name)
		if err != nil {
			return fmt.Errorf("bind %s: %w", b.name, err)
		}
		purego.RegisterFunc(b.target, symbol)
	}
	return nil
}

func (l *Library) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.handle == 0 {
		return nil
	}
	l.a.shutdown()
	err := purego.Dlclose(l.handle)
	l.handle = 0
	return err
}

type Error struct {
	Op, Message string
	Code, Class int32
}

func (e *Error) Error() string {
	return fmt.Sprintf("%s: libgit2 %d/%d: %s", e.Op, e.Code, e.Class, e.Message)
}

// check must execute on the same locked OS thread as the failed native call,
// before any native cleanup can overwrite libgit2's thread-local error.
func (l *Library) check(op string, code int32) error {
	if code >= 0 {
		return nil
	}
	e := &Error{Op: op, Code: code}
	if p := l.a.lastError(); p != nil {
		e.Message = cstring(p.Message)
		e.Class = p.Class
	}
	return e
}

func cstring(p *byte) string {
	if p == nil {
		return ""
	}
	n := 0
	for *(*byte)(unsafe.Add(unsafe.Pointer(p), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(p, n))
}
