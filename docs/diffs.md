# Diff review and downloads

Commit and comparison pages share controls and templates. They remain
server-rendered and use the selected palette without JavaScript.

## Review controls

| Parameter | Values |
| --- | --- |
| `context` | Integer 0–40; default 3 |
| `space` | `include` (default), `change`, `all`, `eol` |
| `view` | `unified` (default), `side`, `stat` |
| `from` | Comparison base on the diff page; defaults to first parent |
| `parent` | One-based parent selection on the commit page |
| `path` | Optional literal file/directory filter on the diff page |

Whitespace modes correspond to Git's `--ignore-space-change`,
`--ignore-all-space` and `--ignore-space-at-eol`. The comparison profile uses
Myers, indentation-aware hunk shifting, no extra inter-hunk context and exact
renames. External diff commands/text conversion are not executed; custom
attribute/driver behavior is outside the audited profile.

The Diff tab, revision/control forms and merge-parent links preserve review
options and explicit comparison bases. Generated links use resolved IDs.
Invalid or repeated options fail with HTTP 400.

Side-by-side rendering pairs deletion/addition runs in order, leaving empty
cells for unequal-length runs. Both sides retain original line numbers. EOF
notes belong to the relevant side and consume no line number. Stat-only mode
retains file metadata/counts without storing hunk text. Stat computation keeps
the internal context needed to match Git's `--numstat` behavior.

File anchors derive from old/new paths, status and modes rather than row
positions. Line anchors append `-old-N` or `-new-N`. IDs remain stable across
context, whitespace, path filtering and unified/side modes while the source line
is displayed. Context lines expose two anchors; EOF notes expose none. Stat-only
tables retain file anchors. The compatibility layer accounts for Git's
zero-context common-tail optimization and form-feed/vertical-tab classification.

## Downloads

```text
/r/NAME/rawdiff?ref=COMMIT&from=BASE&path=FILE&context=3
/r/NAME/patch?ref=COMMIT
```

Raw downloads include all whitespace changes, full object IDs, quoted filenames,
extended mode/rename headers, EOF markers and applicable binary data. Path
filters match either side of a rename. Roots compare with the empty tree;
merges use their explicit available parent/base. Shallow boundaries require an
available base. Downloads accept 3–40 context lines; UI links from smaller
review contexts use at least three. Presentation and whitespace filters do not
produce lossy downloads.

Email patches represent one complete root or single-parent commit, with author
identity/date, UTF-8 mail headers, subject/body and a lossless three-context diff.
Path/review filters do not create partial email commits. Merge, shallow, empty
commits or unsupported mail metadata return HTTP 409; use raw parent diffs for
merge comparisons. Git's usual mail normalization applies, and import creates
new committer metadata rather than preserving the original commit hash/topology.

```sh
# Start with the selected base checked out.
git apply --index change.diff

# Keep CRLF file content intact when importing an email patch.
git am --keep-cr change.patch
```

Filtered raw exports reproduce only selected changes. Complete raw exports and
supported email fixtures are checked against target Git tree IDs.

Exports finish before successful headers are written. Limits, missing objects,
cancellation and serialization errors cannot produce truncated successful
attachments. HEAD, conditional ETags and ranges are supported; ETags describe
actual bytes. Limits include 1,000 files, 100,000 diff rows, 16 MiB output or
individual blobs, 64 MiB total inspected input, and 1 MiB email metadata.
Compatibility comparisons also bound source reads. Limits return HTTP 413;
existing deadlines/concurrency admission remain cooperative across native calls.

## Validation

Fixtures compare context 0/1/3/7/40 and all whitespace modes with Git. They check
unified/side line numbers, source escaping, EOF notes, anchors, merge navigation,
all palettes, binary patches, executable modes, symlinks, type changes, quoted
and non-ASCII paths, raw/email application and concurrent exports.

`TestFullCgitDiffOptions` audits every parent comparison of the pinned cgit
fixture: 21,660 hunk profiles (contexts 0/3/40 × four whitespace modes), 7,220
independent numstat profiles, and 1,805 raw patch tree round trips, including
every extra merge parent. Index/object writes use isolated temporary storage
and read-only alternate objects; the source checkout is not modified. Both
Linux CI jobs require this audit through the parity script, alongside the
existing full-history rendered hunk audit.

```sh
NAKOVA_CGIT_REPO=../cgit CGO_ENABLED=0 go test ./internal/git \
  -run '^TestFullCgitDiffOptions$' -v -count=1 -timeout=15m
```
