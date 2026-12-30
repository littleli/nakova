# Caddy integration

This separate Go module registers `http.handlers.nakova`. It embeds the same
HTTP browser as the standalone server, leaving routing, TLS, authentication and
socket lifecycle to Caddy. Caddy dependencies do not enter the standalone
Nakova module.

Build the included Caddy command from the source checkout with Go 1.27+ and
libgit2 1.9.x installed. Standalone binary bundles contain this guide and the
configuration example, not the Caddy build sources:

```sh
cd caddy
CGO_ENABLED=0 go build -o ../bin/caddy-nakova ./cmd/caddy
cd ..
./bin/caddy-nakova run --config caddy/Caddyfile.example --adapter caddyfile
```

Edit the repository path in the example first. A minimal configuration is:

```caddyfile
http://localhost:8098 {
    route {
        nakova {
            repo project /srv/git/project.git
            clone_url project https://example.com/project.git
            description project "A small project"
            title "Source archive"
            base_url https://git.example.com
            # highlight true  # requires a -tags=highlight executable
            # theme /srv/nakova-theme
            max_concurrent 8
            request_timeout 10s
            cache_bytes 16777216
            cache_entries 256
        }
    }
}
```

Use a `route` block: the terminal `nakova` handler has no implicit directive
order. Repeat `repo NAME PATH` for multiple repositories. `clone_url NAME URL`
and `description NAME TEXT` must follow the matching repository. All other
options above are optional.
Serve at a site's root; a URL prefix is not currently supported.

JSON configuration uses the handler name `nakova` with `repositories` entries
containing `name`, `path`, and optional `description` and `clone_url`. Other
fields are `title`, `theme`, `max_concurrent` and `request_timeout` (a Caddy
duration). Standard Caddy matchers and surrounding middleware still apply.
Optional JSON fields `base_url` and `highlight` configure canonical Atom links
and source coloring. Caddyfile uses `base_url ORIGIN` and `highlight true|false`.
Build with `go build -tags=highlight` to include the optional lexer engine.

Optional JSON/Caddyfile fields `cache_bytes` and `cache_entries` default to
16 MiB and 256 entries. Explicit zero for either disables caching. Each
configuration generation owns a fresh bounded cache; overlapping generations
can temporarily retain the sum of their budgets. Cache values contain Git data
and small completed archives, with live ref resolution and per-request template
and theme rendering. No native handles are retained. See
[measurements and ownership details](../docs/performance.md).

One initialized native library is retained for the process lifetime across
configuration reloads. Individual handlers retain only repository paths, so
overlapping configurations do not share native repository handles. Cleanup does
not unload native code underneath old requests. This also avoids the unloading
effect identified in the feasibility investigation.

The module path is currently local (`nakova/caddy`, replacing `nakova => ..`).
The included command builds directly from this checkout; a public `xcaddy
--with` install path needs a real repository module path when the project is
published.

Run the optional module's integration, race, Caddyfile, real HTTP, reload and
shutdown checks from the project root:

```sh
sh tools/check-caddy.sh
```

The live test keeps eight readers active across three reloads, switches the
repository behind the same URL, rejects an invalid configuration without losing
the working one, and removes/restores the module before graceful shutdown. It
checks summary/refs/tag/About and tree/file/history/commit/diff pages, raw files,
ZIP snapshots and CSS.
Diff controls, side-by-side/stat views and raw/email patch downloads are also
exercised during overlapping reloads and concurrent visitor palette changes.
It runs against both normal and race-instrumented Caddy executables using
dynamic loopback ports and isolated temporary config/data storage.

Eight independent cookie jars also select and change palettes concurrently.
The test verifies browser-cookie persistence across reloads, server-default
palette updates, explicit system default, private/Vary-Cookie CSS responses,
and HTTPS Secure-cookie behavior. HTTPS uses a temporary certificate trusted
only by the test client; no host CA installation or disabled verification is
needed. Both HTTP and HTTPS run against normal and instrumented executables.
Both minimal and highlighting-enabled executables are tested. The latter also
reloads highlighting on/off while visitors browse colored/plain source. Blame
and Atom feeds are included in concurrent requests.
The test also warms history, blame and snapshots before a ref update, checks
fresh responses, and changes cache budgets (including disabling caching) across
reloads.

The script requires explicit passing test results and rejects sanitizer
diagnostics, including cases where an emulator incorrectly returns exit status
zero without running tests. Both native Linux CI jobs call this script.
See [Linux validation details](../docs/caddy-linux-validation.md) for the local
amd64 emulation limitation and measured results.
