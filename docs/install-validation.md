# Public module installation validation

For the released module versions and binary archives, see
[v0.1.0 validation](releases/v0.1.0.md). The results below record the original
public-module installation run before version tags were created.

The public modules are `github.com/littleli/nakova` and
`github.com/littleli/nakova/caddy`. Neither module has a local `replace`
directive. Caddy requires the published core revision
`v0.0.0-20261230025548-fc148a981fd5`; normal source builds and Caddy checks use a
temporary workspace to test the current checkout's core.

## Native GitHub Actions results

The [installation workflow](https://github.com/littleli/nakova/actions/runs/52667458871)
completed successfully for source revision
[`0c8a5425022b47b4c8b0b56ce2feaf82623a61dc`](https://github.com/littleli/nakova/commit/0c8a5425022b47b4c8b0b56ce2feaf82623a61dc)
on 2026-12-30 using Go 1.27.3 and Debian libgit2 1.9.0:

| Public installation job | Result |
| --- | --- |
| [Native Linux amd64](https://github.com/littleli/nakova/actions/runs/52667458871/job/162990351635) | Passed |
| [Native Linux arm64](https://github.com/littleli/nakova/actions/runs/52667458871/job/162990351756) | Passed |

Each job starts in a temporary directory outside the checkout, with a fresh
module cache, `GOWORK=off`, standard public Go proxy/checksum verification and
no persisted checkout credentials. It runs versioned `go install` and xcaddy
commands at the exact published commit, for minimal and highlighting builds.
No version or source replacement is supplied to xcaddy.

Both standalone installations must serve committed source over actual HTTP,
apply the visitor's theme, honor the selected highlighting build profile and
stop gracefully. Build metadata must identify the canonical root module and
contain no replacement dependencies.

The same workflow also passed the ordinary and race-instrumented backend/cache
suites, all eight checkout-based Caddy suites and all eight full-history audit
tests on both native architectures. The package job cross-built the four
standalone archives and verified their checksums. No application behavior was
changed by this module-path migration.

Both xcaddy installations must include `http.handlers.nakova`, identify the
published core/plugin dependencies in build metadata with no replacements, and
pass the live HTTP and HTTPS integration scenario. This includes warm-cache ref
updates, configuration reloads, concurrent visitors, theme/cookie isolation,
rejected loads, module removal/restoration and graceful shutdown.

| xcaddy profile | amd64 successful reads | arm64 successful reads |
| --- | ---: | ---: |
| Minimal HTTP | 251 | 257 |
| Minimal HTTPS | 260 | 275 |
| Highlighting HTTP | 243 | 274 |
| Highlighting HTTPS | 240 | 314 |

Read counts are coverage observations, not throughput measurements. Each
scenario requires the same assertions and minimum successful read count.

## User commands and local verification

The documented `@latest` commands also completed successfully on macOS arm64
outside the checkout with no workspace or replacements:

```sh
go install github.com/littleli/nakova/cmd/nakova@latest

go install github.com/caddyserver/xcaddy/cmd/xcaddy@v0.4.7
xcaddy build v2.11.9 --with github.com/littleli/nakova/caddy@latest
```

The xcaddy binary reported `http.handlers.nakova` in `list-modules`, using the
published plugin version `v0.0.0-20261230030101-0c8a5425022b` and its versioned
core dependency. The root module's `@latest` query resolved to the earlier
canonical-path publication at `fc148a981fd5`; CI installed the exact newer
`0c8a5425022b` source revision. Both public root revisions have the same Go
application code.

The source checkout also passed the root tests, the temporary-workspace Caddy
build, and all eight local Caddy HTTP/HTTPS scenarios including race builds.

## Reproduction and maintenance

On a native Linux runner with Go 1.27+, Git, libgit2 1.9.x, curl and a C compiler:

```sh
NAKOVA_INSTALL_REF=latest sh tools/check-install.sh
# To validate a specific published commit, set NAKOVA_INSTALL_REF to its SHA.
```

The script deletes its temporary module cache and binaries after execution.
The workflow retains its full installation log for 14 days in
`validation-install-amd64` and `validation-install-arm64` artifacts. Push and
manual-dispatch runs validate published revisions; PRs run checkout-based
backend and Caddy tests before publication.

When publishing changes that Caddy needs from the core, update its versioned
`github.com/littleli/nakova` requirement to a published core revision. Temporary
workspaces are only for source builds and tests; keep replacements out of the
published module files so versioned installation continues to work.
