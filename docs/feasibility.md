# purego/libgit2 feasibility

For current native Linux amd64/arm64 backend and Caddy race results, see the
[hosted validation report](github-validation.md). The investigation below
preserves the original feasibility work and local experiments.

## Current implementation

The original feasibility investigation below has now been extended into a
working browser: repository/tree/file views, paginated history, commit and merge
parent views, unified diffs, bounded tar.gz/ZIP snapshots, external clone URLs,
custom themes, an optional Caddy HTTP module, release packages and CI definitions.
See README and docs/distribution.md for current usage.

## Decision

Keep purego for the next implementation step. There is no demonstrated FFI
blocker for the tested read-only operations on macOS arm64 with standard
libgit2 1.9.8 or Linux arm64 with Debian libgit2 1.9.0. A cgo implementation has
not been added: maintaining a second
backend would add work without resolving any limitation observed here.

This is a constrained feasibility result, not a claim of full Git compatibility
or production readiness on every target. The shared libgit2 library and its
native dependencies are still required at runtime, even with `CGO_ENABLED=0`.

## Tested operations

Integration tests create repositories from scratch and compare results with
Git's own commands. They do not modify the supplied cgit checkout.

| Area | Evidence |
| --- | --- |
| Repository access | Working repository, bare clone, linked worktree, missing repository, unborn HEAD |
| Revision resolution | HEAD, branches containing `/` and `+`, full/abbreviated IDs, lightweight/annotated tags, invalid revisions and wrong object types |
| Metadata | Full raw commit message, Unicode names/messages, author/committer identity, timestamp, timezone, root and merge parents |
| Refs | Names and target object IDs compared with `for-each-ref`; symbolic branch alias and packed refs |
| History | Limited and complete walks compared with `git log --date-order` |
| Trees | Exact modes, types, names and object IDs compared with NUL-delimited `ls-tree`; subtree, executable, symlink, gitlink, Unicode, tab/newline names |
| Blobs | Exact content and object IDs, including binary NUL/non-UTF8 bytes, empty files, symlink targets and unusual names |
| Diffs | Added/deleted/modified/renamed paths, binary changes, executable-mode and symlink changes, root and empty diffs; structured hunk/line data reconstructs Git's README unified-diff body, including a missing final newline |
| Native storage | Fixture runs `git gc` before normal reads, exercising packed objects and refs |
| Failure handling | Native error codes/classes/messages; missing objects; NUL and dot-segment input rejection; bounded output |
| Lifecycle | Reads after close rejected; close waits for readers; independently loaded library references remain usable; copied output survives shutdown and Go GC |

The history test initially used `--topo-order` as its oracle and correctly failed
on a merge. Libgit2's `GIT_SORT_TOPOLOGICAL | GIT_SORT_TIME` is documented as
`--date-order`. The API contract and comparison were corrected accordingly.
See the [libgit2 sorting documentation](https://libgit2.org/docs/reference/v1.9.0/revwalk/git_sort_t.html).

## Concurrency and callback boundary

Sixteen readers share Go repository descriptors for a working repository and
its bare clone. Each performs 20 rounds of resolve, refs, history, tree, blob,
diff and a uniquely named intentional error: 2,240 API operations. Successful
results and native error messages are checked in every round. The race-enabled
suite passes. This tests concurrent readers, not concurrent push/repack/GC.

Each operation owns a separate native repository handle, revision walker and
object set. There is no global operation mutex. A goroutine locks its OS thread
for the operation so libgit2's thread-local error is captured immediately after
a failed call. Native handles and borrowed pointers do not escape the operation.

Diff traversal originally used four process-wide callback trampolines. It now
uses seven, adding tree-comparison progress, file-count and patch-output callbacks; all are
registered once. Native payloads are integer IDs in a Go registry, not retained Go heap
pointers. Cleanup removes registry state on success, cancellation and limit
errors. The suite also performs 2,100 consecutive diffs to catch accidental
per-operation callback allocation. This matters because purego cannot reclaim
callback trampolines; see its [API documentation](https://pkg.go.dev/github.com/ebitengine/purego#NewCallback).

## Local results

Host: Apple M2, macOS arm64. Go 1.25.13, purego 0.11.1, Homebrew libgit2 1.9.8.

| Check | Result |
| --- | --- |
| `CGO_ENABLED=0 NAKOVA_CHECK_ABI=1 go test -v ./...` | Passed; independent C-header size and field-offset checks included |
| `CGO_ENABLED=1 go test -race -count=1 ./...` | Passed; purego remains the FFI implementation |
| `CGO_ENABLED=0 go vet ./...` | Passed |
| Linux amd64/arm64 and macOS amd64 CLI cross-builds | Passed with `CGO_ENABLED=0`; executables not run on those targets |
| Local cgit checkout, 16 readers × 50 groups | 800 completed groups / 4,000 read operations, about 3.09 seconds after initial inspection, no reported errors |
| Small-fixture parallel benchmark | About 403 microseconds per four-operation group, 20,321 Go bytes and 729 Go allocations per group |

The cgit snapshot was commit `156e859aad4c98a169ce4c49e839cae41a28f432`, with
70 root entries and 104 changed files in its first-parent diff. Its Git submodule
does not need to be populated for these object-database reads. Timing is local,
uncached at the application layer, and affected by OS caches and the tiny
benchmark fixture. It is not a server-capacity estimate or a cgo/CLI comparison.
Go allocation figures exclude native memory.

## Linux runtime and HTTP validation

The complete backend suite was executed in a Debian trixie container on the
existing Linux arm64 VM (not emulation), using Go 1.27.3 and Debian
`libgit2-1.9` / `libgit2-dev` version `1.9.0+ds-2+deb13u1`.
The initial backend run passed before HTTP implementation began. The final
combined suite also passed after adding header-first blob size checks and HTTP.

| Check | Linux arm64 result |
| --- | --- |
| `CGO_ENABLED=0 NAKOVA_CHECK_ABI=1 go test -count=1 -v ./...` | Passed; C layout verification, Git comparison fixtures, concurrency, callback reuse and HTTP integration |
| `CGO_ENABLED=1 go test -race -count=1 ./...` | Passed; all calls remain through purego |
| `CGO_ENABLED=0 go vet ./...` | Passed |
| Compiled server over real loopback TCP | Passed: repository list, tree, escaped file view, exact raw bytes, custom header/CSS |
| SIGTERM shutdown | Passed with exit status 0 |

`tools/linux.Containerfile` and `tools/check-linux.sh` reproduce this validation.
The container uses a pinned Go image tag, with Debian package updates resolved
at image-build time. No existing VM workloads or VM-installed libraries were
changed. Test containers were automatically removed. Linux amd64 was subsequently
executed under architecture emulation on this VM, including C ABI checks,
functional tests, vet and real HTTP/shutdown smoke tests. Earlier emulated race
commands reported success by exit status, but later Caddy validation showed
QEMU/sanitizer startup can return zero without executing tests. Those local
amd64 race results are therefore unvalidated; see
[the Caddy validation correction](caddy-linux-validation.md). This
does not establish testing on native amd64 hardware; CI defines native amd64
and arm64 jobs when the repository is hosted.

The HTTP integration suite covers commit-pinned navigation after a branch
advances, special-character paths and refs, text escaping, binary/empty/large
files, symlink/gitlink handling, raw attachment headers, HEAD, conditional/range
requests, wrong methods and malformed inputs, private theme-file exclusion,
partial overrides, concurrency, overload responses and deadlines. The default
UI was also checked in a browser against the supplied cgit repository.

## Native-memory investigation

macOS `leaks` at exit was not clean after unloading libgit2. Follow-up controls
separated operation cleanup from dynamic-library lifetime. The optional
`tools/lifetime.c` calls libgit2 directly through `dlopen`/`dlsym`, with no Go or
purego involved.

| Process | Finding at exit |
| --- | --- |
| Native C, open/free repository once, shutdown, then `dlclose` | 583,056 bytes reported leaked |
| Same native C control, shutdown without `dlclose` | 0 leaked bytes |
| Go probe, 1 reader × 1 group, normal close/unload | 580,080 bytes reported leaked |
| Go probe, 16 readers × 100 groups, normal close/unload | 584,032 bytes reported leaked |
| Go probe, 1 reader × 1 group, `-retain-library` | One 48-byte `xpc_date_t` finding |
| Go probe, 16 readers × 100 groups, `-retain-library` | Same one 48-byte `xpc_date_t` finding |

The available allocation stack for `xpc_date_t` went through Go's
`runtime.osinit_hack_trampoline`, before the application FFI. The tool also
warned that process-content visibility was restricted. These are bounded
experiments, not proof of leak freedom. The matched C control and retained-library
results indicate a native-library unloading effect rather than per-operation
Go binding leaks. A cgo switch would not by itself address the reproduced C case.

For a long-running server, load the library once and keep it until shutdown.
Before a Caddy adapter, settle process-wide native-runtime ownership across
configuration reloads; repeatedly loading and unloading it is not an appropriate
reload strategy for the tested native build. No system libraries were changed.

Reproduce on macOS (requires permission to inspect child processes):

```sh
CGO_ENABLED=0 go build -o /tmp/nakova-gitprobe ./cmd/gitprobe
leaks -quiet --nostacks --groupByType --atExit -- /tmp/nakova-gitprobe \
  -repo ../cgit -file README -workers 16 -iterations 100 -retain-library
# Remove -retain-library to compare shutdown/unload.

cc -g tools/lifetime.c -o /tmp/nakova-lifetime
leaks -quiet --nostacks --groupByType --atExit -- /tmp/nakova-lifetime \
  /opt/homebrew/opt/libgit2/lib/libgit2.1.9.dylib ../cgit 1 1
# Change the final 1 to 0 to retain the library after native shutdown.
```

## Limits and next decisions

- The binding supports the standard libgit2 1.9.x ABI only, on 64-bit macOS and
  Linux. It rejects experimental SHA256 library builds. SHA256 repositories,
  newer ABIs, Windows and other architectures are outside the current contract.
  The ABI diagnostic checks local headers; runtime version/features checks do
  not replace executing that diagnostic in each target's CI environment.
- Context cancellation works before operations, between calls, in iteration
  loops, and in diff output and tree-comparison callbacks. Tests force
  cancellation during native callback traversal. Decompression and other native
  work between callbacks cannot be forcibly interrupted with this design. Cgo would retain that
  libgit2 constraint. Strict hard deadlines would require process isolation.
- Output limits: 16 MiB per copied blob; 10,000 entries/refs; 1,000 commits per
  history call; 1,000 files, 100,000 callback lines and 16 MiB of line content per
  diff. Blob and all three diff limits are exercised by tests. These bound Go
  output, not peak native allocation or CPU. The backend now checks the blob
  header before blob lookup, and HTTP bounds concurrent requests. Packed-delta
  header reads can still require native work. Diff construction now uses
  independently ABI-checked native options, caps text blobs at 16 MiB, stops
  oversized delta lists through a callback, and restricts rename detection to
  exact-content matches with an explicit candidate limit.
- Renames are now exact-content only. Exact Git parity for all diff heuristics,
  history orderings, attributes, encodings, partial clones and unusual repository
  extensions has not been established. Shallow boundaries now preserve actual
  parent IDs, show history truncation and decline unavailable parent comparisons.
- Opening a repository per operation is intentionally simple. Measure real
  workloads before considering handle pools. Any pool must preserve exclusive
  handle/walker ownership and orderly shutdown.
- Planned browsing, snapshots, packaging and Caddy integration are implemented.
  The Caddy module passed independent tests, race detection, vet and a real
  HTTP/reload/shutdown smoke test on macOS arm64 with Caddy 2.11.9. Its native
  runtime stays resident across overlapping configurations. Standalone packages
  are built for four targets. The project is now hosted at
  [littleli/nakova](https://github.com/littleli/nakova), with native Linux CI
  results recorded in the hosted validation report linked above.
