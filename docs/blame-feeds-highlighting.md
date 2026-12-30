# Blame, Atom and optional highlighting

## Blame

`/r/NAME/blame?ref=REV&path=FILE` shows committed source with line attribution,
commit links, author/date, first-line summaries and original file/line links.
File views link to Blame, and blame uses the same `#L<number>` source anchors.
Original links retain filenames from before renames. Boundary hunks are marked
`^`, including roots and shallow boundaries. Empty files have an empty view;
binary/non-UTF-8 files, directories and submodules are not blamed.

The explicit attribution profile is libgit2's normal Myers blame, with the
indent heuristic off. The reference command is:

```sh
git -c diff.indentHeuristic=false blame --diff-algorithm=myers \
  --line-porcelain REV -- FILE
```

Modern Git's default indent heuristic can assign repeated lines differently.
The profile is shown in the UI. Moved/copied-line heuristics (`-M`/`-C`) are not
enabled: libgit2 1.9 reserves those flags without implementing them. Whole-file
renames are followed. Authors/committers are raw commit identities, consistent
with Nakova's commit pages; worktree mailmaps are not enabled. The cgit audit
compares commit IDs, original paths/lines, summaries and boundary flags against
Git. Raw metadata remains independently covered by commit/history audits.

Blame accepts at most 1 MiB and 10,000 source lines. Ancestry preflight caps
10,000 commits, 1 MiB per metadata object and 64 MiB total metadata. Native
blame has no progress/cancellation callback, so cancellation is checked before
and after that call. The native library lease and HTTP concurrency slot remain
held until it returns. Older file versions can still require native work beyond
the selected blob's size; deadlines cannot forcibly interrupt C code.

## Atom

`/r/NAME/atom` returns an Atom 1.0 document containing the latest 20 matching
commits. It accepts history's `ref`, `path`, `search`, `q`, `range` and `follow`
parameters. Pagination and presentation controls are not feed parameters.
Repository navigation and HTML discovery links expose the feed. A history
page's feed link retains its filters and requested revision/range expression.

Named refs/ranges are resolved again on each poll so subscriptions advance.
Explicit commit IDs remain fixed. Feed self IDs are stable subscription URLs;
entry IDs use the commit's SHA-1 object ID. Entry links are pinned, author dates
become `published`, committer dates become `updated`, and all source messages
are XML text. Messages are bounded at 64 KiB with a truncation marker; illegal
XML characters are replaced. Encoded feed output is capped at 4 MiB.

Set a canonical origin for reliable absolute links behind a reverse proxy:

```sh
nakova -repo project=/srv/git/project.git -base-url https://git.example.com
```

The origin must be HTTP(S), without credentials, path prefix, query or fragment.
Without configuration, Nakova uses the request's TLS state and Host. Forwarded
host/protocol headers are not trusted. The Caddy module supports `base_url` and
the JSON `base_url` field. Feeds support HEAD and conditional ETags based on
actual encoded bytes. Empty repositories/search results return valid empty
feeds with a stable epoch timestamp; shallow results identify their boundary.

## Optional highlighting

The default build excludes the lexer implementation. To include it:

```sh
CGO_ENABLED=0 go build -tags=highlight -o bin/nakova ./cmd/nakova
./bin/nakova -repo project=/srv/git/project.git -highlight

# Caddy uses the same optional build tag.
cd caddy
CGO_ENABLED=0 go build -tags=highlight -o ../bin/caddy-nakova ./cmd/caddy
```

`-highlight` enables source/blame coloring at runtime. Each visitor can choose
Highlight or Plain text through `highlight=1`/`highlight=0` URLs; this choice is
retained between file/blame/original-line links. Enabling the runtime setting
in a minimal build fails at startup with the build instruction. In Caddyfile
configuration use `highlight true` or `highlight false`; JSON uses `highlight`.
Reloads can enable/disable coloring within a highlighting-enabled executable.

Chroma chooses a lexer by filename and tokenizes the whole display source so
multi-line comments/strings retain state. Nakova emits escaped token text and
fixed CSS classes, retaining line boundaries and source anchors. No inline
styles or scripts are added. Keyword/string/comment/number/function/operator
colors derive from existing theme variables, with optional `--syntax-*`
overrides. Every bundled palette and partial operator template remains usable.

Highlight input is capped at 128 KiB and 50,000 tokens. Unknown lexers, lexer
errors and token coverage mismatches fall back to escaped plain text. The
tokenizer's bounded regex matches and request-context checks apply; work is
not abandoned into background goroutines. Plain file/raw downloads remain
unchanged. Default binaries link neither Chroma nor its regex engine.

Build optional packages with:

```sh
NAKOVA_BUILD_TAGS=highlight sh tools/release.sh VERSION OUTPUT_DIRECTORY
```

## Validation

The pinned cgit fixture currently supplies 118 blame profiles / 29,181 lines:
all current text files plus historical samples. Seven Atom profiles compare
entry order, identities, dates, messages and filters with Git. The required
parity script includes both audits. Isolated tests cover edited renames, odd
paths, Unicode, symlinks, roots, shallow/empty repositories, boundaries,
canonical URLs, XML escaping, conditional requests, all palettes, highlighting
source fidelity, multiline tokens and concurrent visitors.

Linux checks exercise minimal and highlighting-enabled builds, including race
tests. The Caddy harness runs HTTP/HTTPS on normal/race binaries for both build
profiles, including blame/feeds and reloads that change highlighting settings.
