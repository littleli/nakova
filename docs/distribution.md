# Build and distribution

## Standalone build

Install the published standalone command with Go 1.25+:

```sh
go install github.com/littleli/nakova/cmd/nakova@v0.1.0
```

For syntax highlighting, add `-tags=highlight` to `go install` and enable
`-highlight` at runtime. See the [Caddy guide](../caddy/README.md) for installation
through xcaddy. Both installation methods require libgit2 1.9.x at runtime.

To build a source checkout:

```sh
make build
./bin/nakova -version
./bin/nakova -repo project=/srv/git/project.git
```

The browser uses purego and needs a standard thread-enabled libgit2 1.9.x
shared library. Linux packages target glibc systems. Native libraries are not
bundled; `NAKOVA_LIBGIT2` can select an explicit path. Debian trixie provides
the required runtime package as `libgit2-1.9`. Development packages, C compilers
and Git are needed for validation, not for running the browser.

For Linux service installation, copy the binary to `/usr/local/bin/nakova` and
adapt `packaging/nakova.service` to the repository paths you intend to publish.
Its dynamic service user must be able to read those repositories. Snapshots use
temporary files; the example service provides a private temporary directory.
The example binds to loopback for use with a reverse proxy.

## Release packages

[v0.1.0 downloads](https://github.com/littleli/nakova/releases/tag/v0.1.0)
include both profiles for all four targets. See the
[release validation report](releases/v0.1.0.md) for module tags, native tagged
installation checks and asset provenance.

```sh
sh tools/release.sh v0.1.0
# or: make release VERSION=v0.1.0
```

This builds stripped executables for Linux and macOS on amd64 and arm64,
packaged as `dist/nakova_VERSION_OS_ARCH.tar.gz`. Every archive includes the
binary, README, documentation, example theme, editable default theme, service
example and native-dependency note. It also writes a SHA256 checksum manifest.
The version appears in `nakova -version` without loading libgit2.

Default executables omit the optional lexer engine. Use
`NAKOVA_BUILD_TAGS=highlight NAKOVA_PACKAGE_SUFFIX=-highlight sh tools/release.sh VERSION OUTPUT_DIRECTORY`
for highlighting-enabled packages, then enable `-highlight` at runtime. The
package suffix distinguishes the archives while both profiles report the same
software version. Both build
profiles keep the same native libgit2 requirement and template/theme contract.

Packages are built locally. The script does not sign executables, publish a
release or install anything. macOS binaries are not notarized. The optional
Caddy command is built separately because it has a different dependency graph.

## Continuous integration

`.github/workflows/ci.yml` defines native Linux amd64 and arm64 jobs using
Debian containers. Each runs the independent C ABI diagnostic, backend and HTTP
tests, race detection, vet and a real TCP server smoke test. It also validates
the optional Caddy module, including concurrent reads across real reloads,
invalid-load rollback, module removal/restoration and a race-instrumented live
server. A separate
job cross-builds all four standalone packages and verifies their checksums.
Both native Linux jobs also run the pinned full-cgit-history hunk parity gate
through `tools/check-git-parity.sh`; skips and missing tests fail that step.

On pushes and manual dispatch, additional native amd64/arm64 jobs run
`tools/check-install.sh` from outside the checkout with a fresh module cache and
no workspace. They install the published standalone command and build Caddy with
xcaddy at the exact pushed revision, for minimal and highlighting profiles.
Installed binaries serve actual HTTP requests; xcaddy builds also run the
HTTP/HTTPS reload, ref-update and theme-isolation scenarios. Installation logs
are retained as workflow artifacts. Fork PRs use the checkout-based tests;
public installation jobs run after source is published to this repository.
See the [public installation validation report](install-validation.md) for
tested revisions, commands and native runner results.

The validation workflow runs on branch pushes, pull requests and manual
dispatch. `.github/workflows/release.yml` accepts an existing version tag such
as `v0.1.0` on manual dispatch. The root tag must be `v0.1.0` and the nested
module tag `caddy/v0.1.0`; Caddy pins the released root version in its `go.mod`.
The workflow builds both archive profiles from the root tag, verifies checksums,
and installs both modules by version on native Linux amd64 and arm64. It also
runs the released Linux archives, checking their version, source commit, HTTP
responses, themes and highlighting. These checks use fresh module caches and
no local replacements. The workflow retains binaries and logs as artifacts;
publishing a GitHub Release is a separate step after validation.

Workflow runs and downloadable artifacts are available under
[GitHub Actions](https://github.com/littleli/nakova/actions).

## Clone transport decision

Nakova remains a browser. Configure external clone addresses with:

```sh
./bin/nakova -repo project=/srv/git/project.git \
  -clone-url project=https://example.com/project.git
```

The address is displayed as text for copying. Nakova does not claim that URL
as an endpoint and does not implement upload-pack, receive-pack or SSH. Hosting
clone/push transport stays with an existing Git service. This keeps the core
read-only and avoids spawning Git or adding a second network protocol stack.

Snapshots provide a separate way to download a commit without Git. They are
tar.gz or ZIP archives of the committed tree, preserving executable files and
symlink targets. Submodules become empty directories; uncommitted changes,
submodule contents, `export-ignore` and `export-subst` processing are not included.
Paths unsafe for portable extraction (such as a backslash in a tree entry) are
rejected. Symlink targets remain the repository's original text.

Permissions follow Git's default archive profile: tar uses `tar.umask=0002`
(ordinary files 0664, executable files/directories 0775, symlinks 0777). ZIP
uses Git-style DOS attributes for ordinary files/directories and explicit Unix
attributes for executables and symlinks. Extraction tools can apply their own
umask to implicit ZIP permissions. The browser does not adopt per-repository
archive configuration. HTTP ETags hash the generated bytes so changes to archive
metadata or serialization invalidate previously cached downloads.

Snapshots are capped at 10,000 entries, depth 64, 16 MiB per blob and 128 MiB of
uncompressed content. HTTP generation spools to disk with an additional output
cap before sending success headers, then deletes the temporary file. Native
work remains cooperatively cancellable. Diffs cap text blobs at 16 MiB, use
exact-content rename detection, and retain the existing file/line/output bounds.
