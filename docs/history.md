# History navigation and filtering

`/r/NAME/log` works without JavaScript and uses the active visitor theme.
Tree rows and file pages provide History links at the selected commit. The
repository History tab retains the current path; on the history page it also
retains the active filters. Editing the filter form starts again at page one.

## Query parameters

| Parameter | Meaning |
| --- | --- |
| `ref` | Commit-ish to start from; defaults to HEAD |
| `path` | Literal file or directory path; empty for the whole repository |
| `search` | `message` (default), `author`, or `committer` |
| `q` | Case-insensitive literal text, up to 1,024 UTF-8 bytes |
| `range` | Explicit `A..B` or `A...B`; overrides `ref` |
| `follow` | `1` enables following for a single file; `0` or omitted disables it |
| `showmsg` | `1` expands full commit messages |
| `offset` | Number of matching commits to skip; defaults to zero |

Message search covers the complete message, including the body. Identity search
covers the person's name and email address. Text is literal: `fix.*` searches
for those characters. Regex syntax and Git's general revision-list argument
language are not accepted as filter controls.

Both range endpoints must be explicit, so use `HEAD~20..HEAD`, not `..HEAD`.
`A..B` selects commits reachable from B but not A; `A...B` selects commits unique
to either side, excluding their shared ancestry. Branches, tags and commit-ish
expressions are resolved before walking. The right endpoint supplies the tree
and commit navigation context. These range definitions follow the
[Git log documentation](https://git-scm.com/docs/git-log).

Generated page links use resolved IDs for `ref` and both range endpoints, while
retaining path, search text/field, following and message expansion. Moving a
branch between pages cannot change the selected commit set. Decorations show
the current ref inventory and can move independently of the pinned history.

## Path and follow semantics

Directory history includes changes below that directory. Pathnames are exact
Git tree paths, including spaces and punctuation; wildcard/pathspec expressions
are treated as filename text. Deleted paths can still be searched. A symlink
is its committed blob, and a gitlink is a change in the containing repository.
Neither causes a filesystem traversal outside the repository's object database.

Default path history simplifies merges: if the path matches a merge parent,
the walk follows that unchanged parent and omits the merge. If no parent
matches, the merge and all parent histories remain eligible. Commit ordering
uses topological constraints and committer dates, matching the tested
`git log --date-order -- <path>` profiles.

Following uses a single mutable filename through the ordered walk, suppresses
merge rows, and detects renames and copied additions. Detection uses libgit2's
50% similarity settings, with copied-byte validation to reject incidental
boilerplate matches. Exact names and source links are recorded for each returned
commit, including names before renames. Source links are omitted for deletions.
Regular files and symlinks are supported; a directory/gitlink at a selected tip
is rejected for follow mode.

As in Git, message/identity selection precedes filename transitions in follow
mode. A rename excluded by search does not advance the traced filename. Clear
search to inspect the complete chain when investigating a rename.

Shallow boundaries retain their original metadata and produce an explicit
history-boundary notice. Missing parent objects are not read as empty trees.
External diff drivers, working-tree changes and custom Git attributes do not
participate in these history comparisons.

## Bounded work

Pages contain 50 matching commits and offsets are limited to 100,000. Work is
also bounded independently of returned rows:

- 100,000 scanned commits and 64 MiB of commit metadata/path accounting;
- 1 MiB per commit metadata object;
- 10,000 inspected file deltas and 1,000 retained candidates per rename pass;
- 16 MiB per candidate blob and 64 MiB of retained signature inputs;
- libgit2 rename/copy limit of 200 and bounded copied-span maps.

Limits fail explicitly with HTTP 413, rather than claiming that a truncated
history is complete. A narrower range or disabling follow can reduce work.
Existing request deadlines, concurrency admission and cooperative native-call
cancellation also apply. Native calls cannot be forcibly interrupted.

## Validation

Synthetic Git comparisons cover directories, deletion, mode changes, exact and
edited renames, copied additions, an unrelated oversized blob, missing gitlink
targets, merge resolution, unchanged second parents, skewed dates, search,
two-dot/three-dot ranges, cancellation and pinned pagination. Web tests combine
filters across a 55-result boundary, move HEAD between pages, follow historical
file links and exercise all bundled palettes and partial template overrides.

`TestFullCgitFilteredHistory` is an opt-in, read-only audit of the supplied full
cgit checkout. It compares all current file paths, their parent directories,
file-follow profiles and additional search/range combinations against Git,
including pagination. The pinned fixture currently yields 224 profiles. The
required parity script used by both Linux CI jobs includes this audit:

```sh
NAKOVA_CGIT_REPO=../cgit CGO_ENABLED=0 go test ./internal/git \
  -run '^TestFullCgitFilteredHistory$' -v -count=1
```

The live Caddy harness includes filtered and ranged history during overlapping
reloads and concurrent theme changes. Its clients retry at most three attempts
for pre-header EOF/reset failures on replayable requests; HTTP errors, truncated
bodies, content mismatches and sanitizer diagnostics still fail immediately.
