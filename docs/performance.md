# Route performance and bounded caching

Milestone 5 benchmarks twenty complete HTTP handler routes before selecting cache
coverage. The implementation uses one small, synchronous LRU per server, no new
module dependencies, database, watcher or background worker.

## Measurements

The fixture is the full cgit repository at
`156e859aad4c98a169ce4c49e839cae41a28f432` (1,664 commits, 141 merges).
The table reports median elapsed time from three 250 ms samples on native Linux
arm64 in the local Podman VM, Go 1.27.3 and Debian libgit2 1.9.0. Each operation
runs the whole handler and consumes its body through `httptest`; this measures
backend plus rendering/serialization, excluding network, TLS and client latency.
The VM shares the host's CPU, so these numbers are indicative, not a capacity SLA.

| Route | Disabled | Cold | Warm | Warm speedup |
| --- | ---: | ---: | ---: | ---: |
| summary | 15.206 ms | 15.611 ms | 1.800 ms | 8.4× |
| refs | 5.204 ms | 5.446 ms | 1.835 ms | 2.8× |
| history | 15.240 ms | 15.604 ms | 1.751 ms | 8.7× |
| file-history | 39.470 ms | 39.538 ms | 1.902 ms | 20.7× |
| follow-history | 39.752 ms | 40.726 ms | 1.479 ms | 26.9× |
| blame | 153.408 ms | 154.033 ms | 11.047 ms | 13.9× |
| atom | 10.290 ms | 10.494 ms | 0.373 ms | 27.6× |
| tar-gz | 7.952 ms | 8.106 ms | 0.198 ms | 40.1× |
| zip | 8.177 ms | 8.499 ms | 0.260 ms | 31.4× |
| tree | 1.117 ms | 1.162 ms | 1.117 ms | 1.0× |
| file | 4.392 ms | 4.421 ms | 4.409 ms | 1.0× |
| diff | 1.564 ms | 1.612 ms | 1.571 ms | 1.0× |

“Disabled” uses the normal backend without application caching. “Cold” clears the
application LRU before every timed request; “warm” preloads it. Neither flushes
filesystem, OS or libgit2 caches. Cold loading includes encoding/admission costs.
Tree/file/diff remain uncached; their small variations are measurement noise.
A separate original-code baseline also identified history, blame and archives as
the expensive routes. Mac arm64 results show the same benefit, with more shared
host load during collection. Full raw samples include allocations:

- [Linux arm64](benchmarks/routes-linux-arm64.txt)
- [macOS arm64](benchmarks/routes-darwin-arm64.txt)
- [Original code baseline on macOS arm64](benchmarks/routes-before-cache-darwin-arm64.txt)

Reproduce against the pinned full-history research checkout:

```sh
NAKOVA_BENCH_REPO=../cgit sh tools/benchmark-routes.sh
# Optional: NAKOVA_BENCH_TIME=1s NAKOVA_BENCH_COUNT=5
```

The benchmark fails on non-200 responses and checks the fixture revision and
shallow state. Direct `go test -bench BenchmarkMainRoutes` needs
`NAKOVA_BENCH_REPO`; normal tests skip the benchmark fixture dependency.

## Coverage and budgets

Cached values are reference descriptions, history pages (also used by summary
and Atom), blame results, and small completed tar.gz/ZIP archives. History
search/range/follow/page options form part of the key. Tag details, tree/blob
reads, diff/stat generation, raw/email patches, highlighting and rendered pages
remain uncached. Measurements did not justify their extra cache complexity.

Defaults are 16 MiB of accounted retained bytes and 256 entries, shared across
configured repositories in one handler. Each entry is limited to the smaller of
1 MiB or one quarter of the byte budget, including its key and 256 bytes of
accounting overhead. LRU eviction enforces both limits. Accounting covers owned
encoded data and keys with a fixed overhead allowance; it is not a bound on total
process RSS, native allocations, active requests or temporary encoding buffers.
Snapshots exceeding the entry limit retain the existing bounded disk-spooling
path. No file descriptors or native objects enter the cache.

CLI flags are `-cache-bytes` (default 16777216) and `-cache-entries` (default 256).
Either zero disables caching. Byte budgets accept decimal integers up to 1 GiB;
entry counts up to 65,536. The handler API uses `Config.CacheBytes` and
`Config.CacheEntries`, where zero means default; set `DisableCache` to disable.

```sh
./bin/nakova -repo cgit=../cgit -cache-bytes 8388608 -cache-entries 128
./bin/nakova -repo cgit=../cgit -cache-bytes 0
```

Concurrent misses for an admitted key coalesce into synchronous request-owned
work. In-flight records are bounded by the request admission limit. A cancelled
waiter does not cancel its producer; a live waiter can retry after producer
cancellation. Failures, cancelled results and oversized values are not retained.
Oversized followers fall back to the regular path, still under existing request
admission and native operation limits. Hits decode into fresh request-owned
values, so mutations cannot poison another response.

## Correctness and reload ownership

HEAD, branch/tag lookup and ref inventories are read live. Cache keys use the
resolved object IDs, never a branch name alone. Force updates and deletions are
visible on the next request; already pinned pagination remains pinned. Cached
reference descriptions include both name and captured direct target ID.

History and blame additionally key on the live contents of the common Git
directory's `shallow` and `info/grafts` files. Contents rather than mtimes detect
same-size rewrites. The state is checked before and after a miss; an ancestry
change retries without admitting that result. This also handles unshallowing an
unchanged tip and shared ancestry state in linked worktrees. Reads have the same
point-in-time nature as uncached reads during concurrent repository updates.

Only immutable encoded Git data and archive bytes are shared. Templates, HTML,
feed origins/titles, palette choices, cookies and highlighted markup are produced
per request. HTTP validators and download bytes remain identical to uncached
responses. There is no error/404 cache or stale-response fallback.

Each Caddy configuration generation owns a fresh cache. Reloads can change
`cache_bytes` and `cache_entries`; JSON fields omitted mean defaults, explicit
zero disables caching. Old requests retain their generation until completion;
its Go-owned data becomes collectible after draining. Overlapping generations
can temporarily retain the sum of their budgets. The native runtime stays
process-resident as before, and caches never retain native handles.

## Verification

New tests cover byte/entry limits, eviction, ownership, oversized bypass,
coalesced misses, cancellation, panic cleanup, ref movement/deletion, tag force
updates, unshallowing, same-mtime ancestry changes, theme isolation and independent
server generations. The full-cgit cache audit compares 18 routes byte for byte
(including validators) with caching disabled, cold and warm across three palettes.
That working set retained about 560 KiB in 54 entries; it is not a general size
estimate for other repositories.

`tools/check-linux.sh` requires explicit passing cache/race tests, and
`tools/check-git-parity.sh` requires the full-cgit cache audit. Existing native
Linux amd64/arm64 CI definitions run these plus Caddy reload/concurrency tests.
Local native macOS arm64 and Linux arm64 checks passed. The
[hosted native validation](github-validation.md) also passed the backend/cache
race suite and all eight Caddy suites on Linux amd64 and arm64. These are native
runner results, separate from the earlier local amd64 emulation experiments.

Both local platforms also passed all eight Caddy suites: HTTP/HTTPS, minimal
and highlighting-enabled binaries, each with normal and race instrumentation.
They cover warm-cache ref changes, concurrent visitors, varying cache budgets,
rejected reloads, removal/restoration and graceful shutdown. One initial macOS
stress run hit a client timeout during other validation work; the complete
rerun and native Linux suites passed without reproducing it. No specific cause
or cache defect was established for that timeout.

The existing Git comparison on macOS also passed all 34 history pages and all
1,805 parent comparisons across the pinned 1,664 commits, including 141 merges.
Minimal and highlighting-enabled packages cross-build for Linux/macOS on
amd64/arm64, with verified checksums. Packages are local, unpublished artifacts.
