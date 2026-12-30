# cgit feature comparison and proposed roadmap

Milestones 1–5 are implemented: repository summary, refs, tag details,
About, filtered file/directory history, search, ranges and rename following,
diff controls/modes, stable anchors and raw/email exports, including
standalone/Caddy descriptions and shared theme support. See
[history semantics](history.md), [diff semantics](diffs.md), and
[blame/Atom/highlighting](blame-feeds-highlighting.md), and
[measured bounded caching](performance.md). Optional catalog and statistics
features remain proposals. The comparison below records the baseline before
that implementation; see the README for current behavior.

This proposal compares the original
Nakova source with the public deployment at <https://git.zx2c4.com/cgit/> and the
supplied cgit source checkout. The deployed configuration is the primary target;
cgit's complete configuration and extension surface is broader.

## Evidence and scope

Inspected live summary, refs, log, tree, commit, stats and README views. The web
reader failed for several secondary pages. Paced direct HTTP requests then
returned HTTP 200 for About, blame, annotated tag details, Atom, README history,
author search, actual side-by-side mode (`dt=1`), patch export and raw diff
export. Those failures were access failures, not evidence that the
features were absent. Direct requests used delays and bounded retries.

Live reference pages:

- [Summary](https://git.zx2c4.com/cgit/)
- [Refs](https://git.zx2c4.com/cgit/refs/)
- [Log](https://git.zx2c4.com/cgit/log/)
- [File history](https://git.zx2c4.com/cgit/log/README)
- [Author search](https://git.zx2c4.com/cgit/log/?qt=author&q=Hesse)
- [Commit](https://git.zx2c4.com/cgit/commit/)
- [Diff controls](https://git.zx2c4.com/cgit/diff/)
- [Side-by-side diff](https://git.zx2c4.com/cgit/diff/?dt=1)
- [Patch export](https://git.zx2c4.com/cgit/patch/)
- [Raw diff export](https://git.zx2c4.com/cgit/rawdiff/)
- [Blame](https://git.zx2c4.com/cgit/blame/README)
- [Annotated tag](https://git.zx2c4.com/cgit/tag/?h=v1.3.1)
- [About](https://git.zx2c4.com/cgit/about/)
- [Atom](https://git.zx2c4.com/cgit/atom/)
- [Statistics](https://git.zx2c4.com/cgit/stats/)

Nakova findings come from `internal/web/server.go`, `history.go`, the embedded
templates, `internal/git/git.go`, `diff.go`, and the CLI configuration. cgit
implementation details were cross-checked in `cmd.c`, `ui-log.c`, `ui-diff.c`,
`ui-tag.c`, `ui-patch.c`, and `cgitrc.5.txt` in the sibling checkout.
This was a feature and source review, not a new correctness or performance audit.

## Feature matrix

| Area | cgit deployment / source | Current Nakova | Proposed treatment |
| --- | --- | --- | --- |
| Repository landing | Summary of branches, releases, recent commits and clone URLs | Repository links open the tree | Add summary, retain tree URLs |
| Branches and tags | Dedicated refs tables and tag detail pages | Ref-name suggestions; revisions resolve, but no dedicated pages | Add typed refs and tag metadata |
| History | Pagination, ref labels, message expansion, graph and change counts | Paginated whole-repository history with author/date | Add labels and expansion; make expensive extras optional |
| History search | Message, author, committer and revision-range controls | No search | Add bounded search and explicit range semantics |
| File/directory history | Path-scoped log; separate follow mode for file renames | Nonempty log path returns HTTP 400 | High priority; follow semantics need separate work |
| Commit | Metadata, parents, message, changes, patch and tree links | Metadata, parents, message, changes and merge-parent selection | Add missing cross-links and exports |
| Diff | Context and whitespace controls; unified, side-by-side and stat-only modes | Fixed-context unified hunks; arbitrary revision comparison and path filtering | Add controls, anchors and side-by-side rendering |
| Renames | Git-based comparison and follow behavior | Exact-content rename detection | Evaluate bounded similarity detection; document profiles |
| File reading | Line anchors, plain content, blame; rendering filters available | Line anchors and attachment download; plain text preview | Add blame and optional Go syntax highlighting |
| Project documentation | Rendered About content | No README/About view | Add bounded Markdown/plain text rendering |
| Feeds | Atom | None | Add from shared history query |
| Snapshots | Deployment links ZIP and tar.xz, including signature links | tar.gz and ZIP | Keep current formats initially; xz/signature hosting optional |
| Submodules | Configurable links supported by cgit | Gitlink commit displayed without navigation | Explicit operator-provided URL mappings |
| Repository catalog | Owner/activity and configurable discovery/filtering in cgit | Explicit configured list, name and description columns | Add metadata and list filtering; discovery opt-in |
| Statistics | Author activity by period | None | Low priority, optional |
| Caching | Generated-response cache in cgit | No generated-page cache; raw/archive ETags; private theme-aware responses | Measure, then bounded cache of immutable Git-derived data |
| Customization | CSS and filters, including scripts/Lua | Go templates, CSS, five selectable themes | Preserve current approach; add view blocks as needed |
| Git hosting | cgit advertises dumb HTTP clone support | External clone URL display only | Keep external unless explicitly requested |

The current ref model contains only name and target ID. An annotated tag's
target can be a tag object, so it must not be presented as an already peeled
commit. New models should retain ref ID, peeled target/type, and optional tag
metadata separately. Tags targeting non-commit objects need an explicit display
or unsupported-object result, not a misleading commit link.

## Proposed implementation order

### Milestone 1: repository orientation

Add summary, refs, tag and About views. Reuse existing commit/history/archive
operations; extend the backend for tag objects and ref peeling. Add bounded
recent branches/tags/commits sections and release download links. Preserve
existing tree URLs and define a repository-root landing route deliberately.

Expose repository description through standalone configuration: it already
exists in the web model, but the standalone command currently does not set it.
Keep the initial configuration small; do not introduce a general configuration
framework just to add metadata.

Acceptance: lightweight and annotated tags remain distinct; branch/tag name
collisions are unambiguous; tag messages are escaped; shallow and detached HEAD
repositories render useful results. All new views work with every theme and
existing partial template overrides.

### Milestone 2: history navigation and search

Add file/directory history, search by message/author/committer, explicit revision
ranges, ref labels, and expandable messages. Preserve filters, path and pinned
revision across pagination and navigation. Add History links to tree rows and
file pages. Match case-sensitivity and search syntax deliberately; a literal
substring mode is useful but is not cgit's Git-regex search parity.

Start path history without rename following, then add a separate `follow` option
for a single file. Do not equate "commit changed this tree entry" with Git's
path-history simplification through merges. Specify traversal order, merge
simplification and range semantics, and test them against Git. Follow behavior
deserves its own fixtures, limits and documented differences.

Acceptance: compare ordered IDs, filtered pagination and boundaries with Git;
cover deletions, directories, merges, renames, shallow history, empty results
and changes to the branch while a visitor pages through results. Scanned work,
not only returned rows, must be bounded and cancellation-aware.

### Milestone 3: reviewing and sharing changes

Add context/whitespace options, stable diff line anchors, stat-only mode and
side-by-side rendering. Side-by-side can consume the existing hunk model; pair
replacement lines deterministically and retain correct line numbers. Keep
unified view as the default. Add per-file counts without computing every
historical patch just to display a log page.

Add raw diff export first, then email-style patch export. These are separate
formats: the current HTML-oriented change model is insufficient for a lossless
Git patch. Preserve quoted paths, modes, renames, missing final newlines and
binary semantics. A binary notice alone is not an applicable binary patch.
Explicitly define merge-parent raw diffs and avoid implying that merge commits
have ordinary `format-patch` output.

Acceptance: extend the existing hunk audit for each supported option; apply raw
patches to fixtures and verify resulting tree IDs. Check patch metadata against
Git for root and ordinary commits, plus explicit merge behavior. Test binary,
symlink, executable, unusual path and rename cases. Use semantic comparisons
where email formatting intentionally differs from Git.

### Milestone 4: provenance and subscriptions

Bind libgit2 blame operations with explicit ABI layouts, cleanup and cancellation
checks. Show source commit links and line anchors. Treat rename/copy attribution
as separate options rather than promising every `git blame` heuristic.

Add Atom through the shared history query, with escaped XML, absolute URLs and
conditional requests. Add optional syntax highlighting using a Go library and
theme-aware CSS; plain text remains available and files stay bounded. Render
Markdown with raw HTML disabled and safe URL handling. Keep repository-provided
content separate from trusted operator template overrides.

Acceptance: verify blame IDs, original paths/lines and boundaries against Git
for the supported profile. Parse feeds as XML; test hostile Markdown and source
text, and all palettes. Do not add a JavaScript or asset build requirement.

### Milestone 5: measured operational improvements

Implemented: twenty route benchmarks, a byte/entry-bounded per-handler LRU,
duplicate-work suppression and cache/ref/theme/reload regression tests. Live
ref inventories remain uncached; reference descriptions use captured target IDs.
History and blame include live shallow/graft state in their keys. Defaults are
16 MiB and 256 entries. See [measurements and semantics](performance.md).
The optional catalog/statistics items below remain deferred.

Benchmark representative cold and warm routes before choosing cache sizes.
Cache immutable Git-derived values using resolved object IDs and options, with
size/entry limits and duplicate-work suppression. Expire mutable ref listings
separately. Avoid sharing rendered visitor-themed HTML; preserve theme cookie
isolation and Caddy reload ownership. Consider separate admission budgets for
expensive blame/archive work only if measurement justifies them.

Add repository activity metadata/filtering, optional submodule mappings, and
statistics only when needed. Additional compression formats and release
signature hosting should follow an actual release workflow requirement.

## Architecture and scope recommendation

Keep purego/libgit2, the standalone HTTP server, optional separate Caddy module,
server-rendered templates, and no database or mandatory JavaScript. None of the
observed feature gaps establishes a fundamental purego limitation. New native
bindings still require ABI checks and concurrency tests; this comparison does
not establish their feasibility by itself.

Do not prioritize CGI/FastCGI, arbitrary script/Lua filters, automatic repository
publication, embedded Git protocol hosting, a full-text code index, or a full
cgitrc compatibility layer. Optional cgit URL redirects can be a separate
migration feature if existing installations need them.

The recommended useful parity target is milestones 1–4, with cache work driven
by measurements. Native Linux amd64 race validation remains a release gate
requiring an accessible native runner; this research does not resolve that
previous infrastructure gap. New backend features should also run on native
Linux arm64 and through Caddy reload/concurrency and theme-isolation tests.
