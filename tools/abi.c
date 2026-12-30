/* Optional diagnostic only; not compiled into the Go program. */
#include <git2.h>
#include <stddef.h>
#include <stdio.h>

#define SIZE(t) printf("\"" #t "\":%zu,", sizeof(t))
#define OFFSET(t, f) printf("\"" #t "." #f "\":%zu,", offsetof(t, f))

int main(void) {
    printf("{");
    SIZE(git_oid);
    SIZE(git_blame_options); OFFSET(git_blame_options, flags); OFFSET(git_blame_options, min_match_characters);
    OFFSET(git_blame_options, newest_commit); OFFSET(git_blame_options, oldest_commit);
    OFFSET(git_blame_options, min_line); OFFSET(git_blame_options, max_line);
    SIZE(git_blame_hunk); OFFSET(git_blame_hunk, final_commit_id); OFFSET(git_blame_hunk, final_start_line_number);
    OFFSET(git_blame_hunk, final_signature); OFFSET(git_blame_hunk, final_committer); OFFSET(git_blame_hunk, orig_commit_id);
    OFFSET(git_blame_hunk, orig_path); OFFSET(git_blame_hunk, orig_start_line_number); OFFSET(git_blame_hunk, orig_signature);
    OFFSET(git_blame_hunk, orig_committer); OFFSET(git_blame_hunk, summary); OFFSET(git_blame_hunk, boundary);
    SIZE(git_oidarray); OFFSET(git_oidarray, count);
    SIZE(git_diff_options); OFFSET(git_diff_options, pathspec);
    OFFSET(git_diff_options, notify_cb); OFFSET(git_diff_options, progress_cb);
    OFFSET(git_diff_options, payload); OFFSET(git_diff_options, context_lines);
    OFFSET(git_diff_options, oid_type); OFFSET(git_diff_options, id_abbrev);
    OFFSET(git_diff_options, max_size); OFFSET(git_diff_options, old_prefix); OFFSET(git_diff_options, new_prefix);
    SIZE(git_diff_find_options); OFFSET(git_diff_find_options, rename_threshold);
    OFFSET(git_diff_find_options, rename_limit); OFFSET(git_diff_find_options, metric);
    SIZE(git_error); OFFSET(git_error, klass);
    SIZE(git_time); OFFSET(git_time, offset); OFFSET(git_time, sign);
    SIZE(git_signature); OFFSET(git_signature, email); OFFSET(git_signature, when);
    SIZE(git_diff_file); OFFSET(git_diff_file, path); OFFSET(git_diff_file, size);
    OFFSET(git_diff_file, flags); OFFSET(git_diff_file, mode); OFFSET(git_diff_file, id_abbrev);
    SIZE(git_diff_delta); OFFSET(git_diff_delta, flags); OFFSET(git_diff_delta, similarity);
    OFFSET(git_diff_delta, nfiles); OFFSET(git_diff_delta, old_file); OFFSET(git_diff_delta, new_file);
    SIZE(git_diff_hunk); OFFSET(git_diff_hunk, old_lines); OFFSET(git_diff_hunk, new_start);
    OFFSET(git_diff_hunk, new_lines); OFFSET(git_diff_hunk, header_len); OFFSET(git_diff_hunk, header);
    SIZE(git_diff_line); OFFSET(git_diff_line, old_lineno); OFFSET(git_diff_line, new_lineno);
    OFFSET(git_diff_line, num_lines); OFFSET(git_diff_line, content_len);
    OFFSET(git_diff_line, content_offset); OFFSET(git_diff_line, content);
    printf("\"libgit2_major\":%d,\"libgit2_minor\":%d}\n", LIBGIT2_VERSION_MAJOR, LIBGIT2_VERSION_MINOR);
    return 0;
}
