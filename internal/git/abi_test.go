//go:build (darwin || linux) && (amd64 || arm64)

package git

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"
)

// Set NAKOVA_CHECK_ABI=1 to compare every accessed POD field with installed
// headers. This uses a standalone C diagnostic, not cgo; normal builds need no C.
func TestABI(t *testing.T) {
	if os.Getenv("NAKOVA_CHECK_ABI") != "1" {
		t.Skip("set NAKOVA_CHECK_ABI=1 for the independent C-header layout check")
	}
	flags, err := exec.Command("pkg-config", "--cflags", "libgit2").Output()
	if err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(t.TempDir(), "abi")
	args := append(strings.Fields(string(flags)), "../../tools/abi.c", "-o", binary)
	if out, err := exec.Command("cc", args...).CombinedOutput(); err != nil {
		t.Fatalf("compile ABI diagnostic: %v\n%s", err, out)
	}
	data, err := exec.Command(binary).Output()
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]uintptr
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]uintptr{
		"git_blame_options": unsafe.Sizeof(nativeBlameOptions{}), "git_blame_options.flags": unsafe.Offsetof(nativeBlameOptions{}.Flags), "git_blame_options.min_match_characters": unsafe.Offsetof(nativeBlameOptions{}.MinMatch),
		"git_blame_options.newest_commit": unsafe.Offsetof(nativeBlameOptions{}.Newest), "git_blame_options.oldest_commit": unsafe.Offsetof(nativeBlameOptions{}.Oldest),
		"git_blame_options.min_line": unsafe.Offsetof(nativeBlameOptions{}.MinLine), "git_blame_options.max_line": unsafe.Offsetof(nativeBlameOptions{}.MaxLine),
		"git_blame_hunk": unsafe.Sizeof(nativeBlameHunk{}), "git_blame_hunk.final_commit_id": unsafe.Offsetof(nativeBlameHunk{}.FinalID), "git_blame_hunk.final_start_line_number": unsafe.Offsetof(nativeBlameHunk{}.FinalStart),
		"git_blame_hunk.final_signature": unsafe.Offsetof(nativeBlameHunk{}.FinalSignature), "git_blame_hunk.final_committer": unsafe.Offsetof(nativeBlameHunk{}.FinalCommitter), "git_blame_hunk.orig_commit_id": unsafe.Offsetof(nativeBlameHunk{}.OrigID),
		"git_blame_hunk.orig_path": unsafe.Offsetof(nativeBlameHunk{}.OrigPath), "git_blame_hunk.orig_start_line_number": unsafe.Offsetof(nativeBlameHunk{}.OrigStart), "git_blame_hunk.orig_signature": unsafe.Offsetof(nativeBlameHunk{}.OrigSignature),
		"git_blame_hunk.orig_committer": unsafe.Offsetof(nativeBlameHunk{}.OrigCommitter), "git_blame_hunk.summary": unsafe.Offsetof(nativeBlameHunk{}.Summary), "git_blame_hunk.boundary": unsafe.Offsetof(nativeBlameHunk{}.Boundary),
		"git_oidarray": unsafe.Sizeof(nativeOIDArray{}), "git_oidarray.count": unsafe.Offsetof(nativeOIDArray{}.Count),
		"git_diff_options": unsafe.Sizeof(nativeDiffOptions{}), "git_diff_options.pathspec": unsafe.Offsetof(nativeDiffOptions{}.Pathspec),
		"git_diff_options.notify_cb": unsafe.Offsetof(nativeDiffOptions{}.Notify), "git_diff_options.progress_cb": unsafe.Offsetof(nativeDiffOptions{}.Progress),
		"git_diff_options.payload": unsafe.Offsetof(nativeDiffOptions{}.Payload), "git_diff_options.context_lines": unsafe.Offsetof(nativeDiffOptions{}.ContextLines),
		"git_diff_options.oid_type": unsafe.Offsetof(nativeDiffOptions{}.OIDType), "git_diff_options.id_abbrev": unsafe.Offsetof(nativeDiffOptions{}.Abbrev),
		"git_diff_options.max_size": unsafe.Offsetof(nativeDiffOptions{}.MaxSize), "git_diff_options.old_prefix": unsafe.Offsetof(nativeDiffOptions{}.OldPrefix), "git_diff_options.new_prefix": unsafe.Offsetof(nativeDiffOptions{}.NewPrefix),
		"git_diff_find_options": unsafe.Sizeof(nativeFindOptions{}), "git_diff_find_options.rename_threshold": unsafe.Offsetof(nativeFindOptions{}.RenameThreshold),
		"git_diff_find_options.rename_limit": unsafe.Offsetof(nativeFindOptions{}.RenameLimit), "git_diff_find_options.metric": unsafe.Offsetof(nativeFindOptions{}.Metric),
		"libgit2_major": 1, "libgit2_minor": 9,
		"git_oid":   unsafe.Sizeof(oid{}),
		"git_error": unsafe.Sizeof(nativeError{}), "git_error.klass": unsafe.Offsetof(nativeError{}.Class),
		"git_time": unsafe.Sizeof(nativeTime{}), "git_time.offset": unsafe.Offsetof(nativeTime{}.Offset), "git_time.sign": unsafe.Offsetof(nativeTime{}.Sign),
		"git_signature": unsafe.Sizeof(nativeSignature{}), "git_signature.email": unsafe.Offsetof(nativeSignature{}.Email), "git_signature.when": unsafe.Offsetof(nativeSignature{}.When),
		"git_diff_file": unsafe.Sizeof(nativeFile{}), "git_diff_file.path": unsafe.Offsetof(nativeFile{}.Path), "git_diff_file.size": unsafe.Offsetof(nativeFile{}.Size),
		"git_diff_file.flags": unsafe.Offsetof(nativeFile{}.Flags), "git_diff_file.mode": unsafe.Offsetof(nativeFile{}.Mode), "git_diff_file.id_abbrev": unsafe.Offsetof(nativeFile{}.Abbrev),
		"git_diff_delta": unsafe.Sizeof(nativeDelta{}), "git_diff_delta.flags": unsafe.Offsetof(nativeDelta{}.Flags), "git_diff_delta.similarity": unsafe.Offsetof(nativeDelta{}.Similarity),
		"git_diff_delta.nfiles": unsafe.Offsetof(nativeDelta{}.Files), "git_diff_delta.old_file": unsafe.Offsetof(nativeDelta{}.Old), "git_diff_delta.new_file": unsafe.Offsetof(nativeDelta{}.New),
		"git_diff_hunk": unsafe.Sizeof(nativeHunk{}), "git_diff_hunk.old_lines": unsafe.Offsetof(nativeHunk{}.OldLines), "git_diff_hunk.new_start": unsafe.Offsetof(nativeHunk{}.NewStart),
		"git_diff_hunk.new_lines": unsafe.Offsetof(nativeHunk{}.NewLines), "git_diff_hunk.header_len": unsafe.Offsetof(nativeHunk{}.HeaderLen), "git_diff_hunk.header": unsafe.Offsetof(nativeHunk{}.Header),
		"git_diff_line": unsafe.Sizeof(nativeLine{}), "git_diff_line.old_lineno": unsafe.Offsetof(nativeLine{}.OldLine), "git_diff_line.new_lineno": unsafe.Offsetof(nativeLine{}.NewLine),
		"git_diff_line.num_lines": unsafe.Offsetof(nativeLine{}.NumLines), "git_diff_line.content_len": unsafe.Offsetof(nativeLine{}.Length),
		"git_diff_line.content_offset": unsafe.Offsetof(nativeLine{}.Offset), "git_diff_line.content": unsafe.Offsetof(nativeLine{}.Content),
	}
	for key, value := range want {
		actual, ok := got[key]
		if !ok || actual != value {
			t.Errorf("%s: C=%d Go=%d (present=%v)", key, actual, value, ok)
		}
	}
}
