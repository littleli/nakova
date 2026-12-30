# Theme contract

Pass `-theme /path/to/theme` to load trusted operator-provided overrides.
Start with `examples/theme`; the default theme is in `internal/web/templates`
and `internal/web/assets/style.css`. The Go view types are in
`internal/web/server.go`.
Binary packages include an editable copy of the complete defaults in
`theme-default/`.

Five CSS-only themes are supplied in `themes/`: `neon-retro-noir`,
`cyberpunk-2077`, `catppuccin-dark` (Mocha), `catppuccin-light` (Latte), and
`mint-tea`. Select one with, for example,
`-theme themes/catppuccin-dark`. See [the theme catalog](../themes/README.md).

The default header also contains a `theme-selector` form. It offers server
default, system default and the five embedded palettes. Selection uses a
same-site browser cookie and a POST/303 redirect back to the current view;
no JavaScript, database, or restart is required. Visitor palettes replace
operator CSS but retain operator templates. Selecting server default restores
the configured CSS. The HTML and visitor CSS responses vary by Cookie and are
private to prevent one visitor's palette from being cached for another.

The live Caddy integration tests exercise separate cookie jars selecting all
palettes during configuration reloads, including verified HTTPS and secure
cookie handling. See [Linux theme validation](theme-linux-validation.md).

## Loading and blocks

Nakova parses the embedded defaults first, then top-level `*.html` files in
the theme directory in lexical filename order. Files override named templates
with Go's `{{define "name"}}...{{end}}` syntax. Unchanged blocks fall back to
the defaults. An optional `style.css` is served after the default stylesheet.
It can change CSS variables or override selectors. Other files are not served.

| Block | Purpose |
| --- | --- |
| `layout` | Complete HTML document and page dispatch |
| `header` | Site branding/navigation |
| `theme-selector` | Visitor palette form; include it in custom header overrides |
| `footer` | Site footer |
| `repository` | Repository heading, revision form and breadcrumbs |
| `index` | Repository list |
| `summary` | Recent branches, tags and commits |
| `refs` | Paginated local branch/tag inventory |
| `reference-table` | Shared reference rows; receives a slice, not the full view |
| `tag` | Lightweight/annotated tag metadata and message |
| `about` | Committed README preview |
| `history-table` | Shared history rows without pagination |
| `history-filters` | Revision, range, path, search and follow controls |
| `tree` | Directory entries |
| `file` | File metadata, preview and download link |
| `blame` | Attribution table with commit/original-file links |
| `source-controls` | Highlight/plain presentation links |
| `source-text` | Escaped text or validated highlighted spans |
| `error` | Error status and public message |
| `log` | Paginated commit history |
| `commit` | Commit metadata and parent comparison |
| `diff` | Arbitrary revision comparison form |
| `changes` | Shared unified diff list and hunks |
| `diff-controls` | Context/whitespace/view form and lossless download links |
| `diff-unified` | Unified hunk table |
| `diff-side`, `diff-side-cell` | Side-by-side rows and individual cells |
| `diff-stat` | Stat-only file table |

For example, `branding.html` can contain only:

```html
{{define "header"}}
<header class="site-header">
  <a class="site-title" href="/">{{.SiteTitle}}</a>
  <span class="site-caption">My source archive</span>
  {{template "theme-selector" .}}
</header>
{{end}}
```

The `layout` block must retain its page dispatch if you replace it. The default
layout loads `/assets/style.css` and, when `.ThemeCSS` is true,
`/assets/theme.css`. A CSS-only theme requires no HTML overrides.

Main CSS variables: `--background`, `--foreground`, `--muted`, `--border`,
`--surface`, `--link`, `--accent`, `--font` and `--mono`. The default stylesheet
supports the browser's light/dark preference. The example theme explicitly
sets its own light palette.

Diff variables are `--added`, `--removed`, `--addition-background`,
`--addition-foreground`, `--deletion-background` and `--deletion-foreground`.
Override all of them for a theme with a fixed light/dark palette, so system dark
mode cannot leave mismatched status or diff colors.

Templates use Go's `html/template` contextual escaping. Treat repository names,
paths, descriptions and file lines as plain text; generated URLs are supplied
in the model. The response policy permits same-origin styles and images, and
blocks scripts and inline styles. Use the stylesheet for presentation.
Templates are read once and checked at startup; restart to load edits. Parse
errors and detected template-contract errors prevent startup. Errors that only
arise for particular populated data produce a generic HTTP 500 and a server log.

## View model

Every block receives a `web.View` value. No template can access repository
handles, Git methods, or local filesystem paths through this value.

| Field | Meaning |
| --- | --- |
| `SiteTitle`, `Title` | Configured site name and current page title |
| `Kind` | `index`, `summary`, `refs`, `tag`, `about`, `tree`, `file`, `blame`, `log`, `commit`, `diff` or `error` |
| `Repositories` | Index rows: `Name`, `Description`, `URL` |
| `Repository` | Current repository: `Name`, `Description`, `URL`, optional `CloneURL` |
| `Ref` | Requested revision, defaulting to `HEAD` |
| `Commit` | Resolved full commit ID for this response |
| `Refs` | Revision suggestions; includes `HEAD` and full ref names |
| `Path` | Repository-relative directory/file path; empty for the root |
| `TreeURL` | Current repository's root at the resolved commit |
| `ParentURL` | Parent directory at that commit, when applicable |
| `RawURL` | Current file's attachment URL at that commit |
| `Breadcrumbs` | Ordered `Name`, `URL` pairs; the current file has an empty URL |
| `Entries` | Directory rows: `Name`, `ID`, `Mode`, `Kind`, `URL`, `HistoryURL` |
| `File` | `ID`, `Size` in bytes, `Binary`, `TooLarge`, and `Lines` |
| `File.Lines` | `Number` and escaped-by-template `Text`; CRLF normalized for display |
| `File.Language`, `File.Highlighted` | Lexer label and whether token markup is active |
| `File.Lines[].HTML` | Optional escaped-token markup, generated only by the highlighter |
| `FeedURL` | Atom discovery/subscription URL for the current view/history filters |
| `BlameURL`, `FileURL` | File/blame navigation at resolved commits |
| `HighlightURL`, `PlainURL` | Optional source presentation links |
| `Blame` | Line rows: `Number`, `OriginalLine`, `Commit`, `CommitURL`, `OriginalURL`, `Author`, `Date`, `Summary`, `Boundary`, `ShowOrigin`, `Source` |
| `Status`, `Message` | Error HTTP status and public description |
| `ThemeCSS` | Whether the current visitor/server choice supplies palette CSS |
| `Themes` | Theme choices: `ID`, `Name`, `Selected` |
| `ThemeNext` | Validated local return URL preserving the current query |
| `Navigation` | Repository tabs: `Name`, `URL`, `Active` |
| `Snapshots` | tar.gz and ZIP links at the resolved commit |
| `History` | Commit rows: `ID`, `URL`, `Subject`, `Message`, `Author`, `Email`, `Date`, `Committer`, `CommitterEmail`, `CommitterDate`, `Shallow`, `Path`, `PathURL`, `Labels` |
| `HistoryURL` | Current path's history URL; active log filters are included on history pages |
| `SearchField`, `SearchQuery` | Selected history search field and literal text |
| `HistoryRange` | Resolved revision-range expression, empty when unset |
| `Follow`, `ExpandMessages` | History control flags |
| `PreviousURL`, `NextURL` | History/ref page links, empty when unavailable |
| `CommitInfo` | Current commit's full metadata, same shape as history rows |
| `ParentCommits` | Links to each parent commit |
| `Parents` | Links selecting the current commit's comparison parent |
| `Base` | Resolved comparison-base ID, empty for root commits |
| `CompareFrom` | Explicit comparison input; revision forms preserve its resolved `Base` |
| `Changes` | Changed-file metadata and unified hunks |
| `DiffMode`, `DiffWhitespace`, `DiffContext` | Current review settings |
| `ContextChoices` | Context choices, including custom accepted values |
| `SelectedParent` | One-based parent selection; zero for a root |
| `RawDiffURL`, `PatchURL` | Lossless export URLs; empty when unavailable |
| `Added`, `Removed` | Total added/removed text lines in displayed changes |
| `Branches`, `Tags` | Reference rows: `Name`, direct `ID`, peeled `TargetID`, `Type`, `Subject`, `Date`, `UnixSeconds`, `URL`, `CommitURL`, `Snapshots` |
| `Tag` | Reference row fields plus `Annotated`, `Message`, `Tagger`, `Email`, `TaggerDate` |
| `About` | `Path`, `SourceURL`, escaped `Text`, and safe rendered Markdown `HTML` |

Entry kinds are `directory`, `file`, `symlink` and `submodule`. A submodule's
URL is empty: its commit ID is displayed without trying to open another
repository. Raw downloads preserve the original bytes, including CRLF and
non-UTF-8 data.

Helpers: `short` abbreviates an object ID to 12 characters; `octal` formats a
tree mode. Standard Go template functions remain available. This is an initial
contract for the current prototype, not a separately versioned theme API.

Changed files contain `Anchor`, `Status`, `OldPath`, `NewPath`, `OldURL`,
`NewURL`, `OldID`, `NewID`, `OldMode`, `NewMode`, `Binary`, `Added`, `Removed`
and `Hunks`. Each hunk has a `Header` and `Lines`; a line has `OldLine`,
`NewLine`, `Prefix`, `Text` and `Class` (`context`, `addition`, `deletion` or
`marker`). All values are plain Go data and use normal template escaping.
Diff lines additionally expose `OldAnchor`, `NewAnchor` and `MarkerSide`.
Side-by-side hunks have `SideRows`, containing `Old`/`New` cells with `Number`,
`Anchor`, `Text`, `Class` and `Note`. Empty cells have no number. File anchors
are stable path/status/mode hashes; use the supplied value. Stat-only changes
retain counts and metadata while omitting hunks.

Full custom `layout` overrides should dispatch the new page kinds explicitly.
Custom `log` overrides can include `{{template "history-filters" .}}` before
their table. History labels are `Name`, `URL` pairs; `PathURL` uses the filename
at that commit and is empty for a deletion. A gitlink's `HistoryURL` stays in the
containing repository.
Existing header/footer, CSS-only and other partial overrides continue to fall
back to the embedded new blocks. `Commit` may be empty on an unborn HEAD or a
tag pointing to a non-commit object; templates should not construct commit URLs
from an empty ID. `About.HTML` comes from the restricted Markdown renderer;
`SourceLine.HTML` comes from escaped tokens with fixed syntax classes. Neither
value accepts repository-provided HTML. Optional token colors can override
`--syntax-keyword`, `--syntax-string`, `--syntax-comment`, `--syntax-number`,
`--syntax-function` and `--syntax-operator`; defaults use existing palette values.
