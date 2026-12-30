# Nakova

Nakova is a small, self-hosted Git web browser written in Go. Browse repositories,
files, history, commits, diffs and blame, or download snapshots from your browser.
It includes customizable templates and themes, Atom feeds and optional syntax
highlighting. The interface works without JavaScript.

## Requirements

- Go 1.25 or newer to build the standalone server.
- A standard, thread-enabled **libgit2 1.9.x** shared library at runtime.
- Read access to the Git repositories you want to serve.

Linux and macOS are supported on amd64 and arm64. Linux builds require glibc.
Working repositories, bare repositories and linked worktrees are supported.

## Download

Download [binaries and checksums](https://github.com/littleli/nakova/releases/latest)
for Linux or macOS on amd64 or arm64. Extract the archive for your platform and
run its `nakova` executable. For example, on Linux amd64, replace `VERSION`
with the downloaded release label:

```sh
tar -xzf nakova_VERSION_linux_amd64.tar.gz
cd nakova_VERSION_linux_amd64
./nakova -repo project=/path/to/project
```

Archives with `-highlight` in the name include syntax highlighting; enable it
with `-highlight`. All binaries require libgit2 1.9.x to be installed separately.

## Build and run

Clone the project, then build and start the server:

```sh
git clone https://github.com/littleli/nakova.git
cd nakova
CGO_ENABLED=0 go build -o bin/nakova ./cmd/nakova
./bin/nakova -repo project=/path/to/project
```

Replace `/path/to/project` with an existing local Git repository, then open
[localhost:8080](http://127.0.0.1:8080).

Only repositories supplied with `-repo` are served. Nakova displays committed
content; uncommitted changes are not shown. Clone and push operations need an
existing Git hosting service.

If libgit2 cannot be found, set `NAKOVA_LIBGIT2` to the shared library's full path.
On macOS, standard Homebrew library locations are checked automatically.

Stop the server with Ctrl+C or SIGTERM.

## Install with Go

With Go and libgit2 installed:

```sh
go install github.com/littleli/nakova/cmd/nakova@latest
nakova -repo project=/path/to/project
```

Ensure `$(go env GOPATH)/bin` is on your `PATH`, or use your configured `GOBIN`.

## Configuration

Repeat `-repo` to serve multiple repositories:

```sh
./bin/nakova \
  -repo project=/srv/git/project.git \
  -repo tools=/srv/git/tools.git \
  -description 'project=A small project' \
  -clone-url project=https://example.com/project.git \
  -title 'Source archive' \
  -listen 127.0.0.1:8080
```

Repository names appear in URLs, such as `/r/project/`. Use letters, digits,
dots, dashes or underscores, start with a letter or digit, and keep the name to
64 characters or fewer. You can also use `-repo /path/to/project.git` to derive
the name `project`, or `-repo .` for the current directory.

| Option | Purpose | Default |
| --- | --- | --- |
| `-repo [name=]path` | Repository to serve; repeat for multiple repositories | Required |
| `-listen address` | HTTP listen address | `127.0.0.1:8080` |
| `-title text` | Site title | `nakova` |
| `-description name=text` | Repository description; repeat per repository | Empty |
| `-clone-url name=url` | Display an existing clone URL; repeat per repository | Empty |
| `-theme directory` | Custom templates and optional CSS | Built-in theme |
| `-base-url origin` | Canonical origin for Atom feed links | Unset |
| `-highlight` | Enable syntax highlighting in a highlighting-enabled build | Off |
| `-max-concurrent number` | Maximum active requests | `8` |
| `-request-timeout duration` | Request timeout, such as `10s` | `10s` |
| `-cache-bytes number` | Cache size in bytes; `0` disables caching | `16777216` (16 MiB) |
| `-cache-entries number` | Maximum cached entries; `0` disables caching | `256` |

Use `./bin/nakova -help` for all options and `./bin/nakova -version` for the
build version. Descriptions and clone URLs must reference configured repository
names.

For HTTPS and authentication, run behind a reverse proxy or use the
[Caddy integration](caddy/README.md). When serving behind a proxy, set
`-base-url https://git.example.com` so Atom feeds link to the public address.
A [systemd service example](packaging/nakova.service) is included for Linux.

## Browsing

Open a repository to see its summary, branches, tags and recent commits. Use the
navigation links to browse files, read its README on the About page, or review
history and changes.

- Filter history by file or directory, search messages/authors/committers,
  compare revision ranges and follow file renames.
- View diffs with adjustable context and whitespace handling, side-by-side
  lines or file statistics. Download raw diffs and commit patches.
- Use blame to inspect line attribution and open the associated commits.
- Download files or complete repository snapshots as tar.gz or ZIP archives.
- Subscribe to Atom feeds for repository or filtered history.

Revision fields accept branch names, tags and commit IDs. File views include
stable line links such as `#L12`. Binary and oversized files show a download
notice instead of a text preview.

For detailed usage, see [history](docs/history.md), [diffs and patch downloads](docs/diffs.md),
and [blame, feeds and highlighting](docs/blame-feeds-highlighting.md).

## Themes

Choose a theme from the header's **Theme** selector and press **Apply**. The
selection persists in your browser and does not require a server restart.
Available themes include Neon Retro Noir, Cyberpunk 2077-inspired, Catppuccin
Mocha, Catppuccin Latte and Mint Tea.

To set the server's default theme:

```sh
./bin/nakova -repo project=/path/to/project -theme themes/catppuccin-dark
```

To customize templates and CSS, start with the [example theme](examples/theme):

```sh
./bin/nakova -repo project=/path/to/project -theme examples/theme
```

Restart the server after editing theme files. See the [theme guide](docs/themes.md)
and [included palettes](themes/README.md) for customization instructions.

## Syntax highlighting

Build with highlighting support, then enable it when starting the server:

```sh
CGO_ENABLED=0 go build -tags=highlight -o bin/nakova ./cmd/nakova
./bin/nakova -repo project=/path/to/project -highlight
```

Visitors can switch between highlighted and plain text in file and blame views.
For a Go installation, use
`go install -tags=highlight github.com/littleli/nakova/cmd/nakova@latest`, then
start `nakova` with `-highlight`.

## Caddy

Use Go 1.27 or newer and libgit2 1.9.x. Install xcaddy, then build Caddy with
Nakova:

```sh
go install github.com/caddyserver/xcaddy/cmd/xcaddy@v0.4.7
xcaddy build v2.11.9 --with github.com/littleli/nakova/caddy@latest
```

Edit the repository paths in the [example Caddyfile](caddy/Caddyfile.example),
then run:

```sh
./caddy run --config /path/to/Caddyfile --adapter caddyfile
```

From a source checkout, `make caddy` builds `bin/caddy-nakova` instead. See the
[Caddy setup guide](caddy/README.md) for configuration and highlighting options.

## Development

Install Git and libgit2 in addition to Go. Race tests also require a C compiler;
ABI checks require libgit2 development headers and `pkg-config`.

```sh
make build
make test
make race
make check
```

Run `sh tools/check-caddy.sh` to test the optional Caddy module. It requires
Go 1.27 or newer.

To build distribution archives for Linux and macOS on amd64 and arm64:

```sh
make release VERSION=0.1.0
```

Packages and checksums are written to `dist/`. See the
[build and installation guide](docs/distribution.md) for package contents and
service setup.

To publish a release, follow the [release guide](docs/releasing.md).
