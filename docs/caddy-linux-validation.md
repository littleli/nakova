# Caddy module Linux validation

## Hosted native validation

The [hosted validation run](github-validation.md) passed the module unit/race
tests and all eight HTTP/HTTPS Caddy suites on native Linux amd64 and arm64.
It includes cache ref updates, concurrent visitors, theme isolation, reloads,
module removal/restoration and graceful shutdown. The local emulation limitation
described below does not apply to these native hosted results.

## Earlier local validation

Tested Caddy 2.11.9 with Go 1.27.3, Debian libgit2 1.9.0 and Git 2.47.3.
Linux arm64 ran natively in the existing Linux VM. Linux amd64 used QEMU
user-mode emulation on that VM; these are not native amd64 hardware results.

| Check | Linux arm64 | Linux amd64 under QEMU |
| --- | --- | --- |
| Caddyfile parsing and invalid syntax | Passed | Passed |
| Overlapping module configurations | Passed | Passed |
| Actual Caddy with concurrent HTTP reads | Passed, 707 successful reads | Passed, 936 successful reads |
| Three reloads while readers are active | Passed | Passed |
| Switch repository behind the same URL | Passed, coherent generation/content | Passed, coherent generation/content |
| Reject invalid reload and retain working config | Passed, HTTP 400 from admin API | Passed, HTTP 400 from admin API |
| Remove module completely, then restore it | Passed | Passed |
| SIGTERM shutdown | Passed | Passed |
| Race-instrumented module unit tests | Passed | Sanitizer startup blocked by emulation |
| Race-instrumented live Caddy | Passed, 3,116 reads | Not validated after the unit-runtime startup failure |

Counts vary with scheduling: the test maintains eight readers while reloads
occur and requires at least 160 successful requests and observations of every
generation. They are coverage counts, not server-throughput benchmarks.
Each live run observes four configurations and performs five successful loads
(three while readers are active, then removal and restoration) plus one rejected
load. Requests cover tree, file, history, commit, diff, raw, ZIP snapshot and CSS
routes. For HTML/source responses, generation and repository payload must agree.

Normal Caddy executables were cross-built with `CGO_ENABLED=0` and executed on
the Linux targets. Race executables were built in an isolated native-arm64 Linux
builder, using the Debian amd64 cross-compiler for the amd64 race runtime. Cgo
is needed by Go's race detector; Git access still uses purego.

## Emulated amd64 sanitizer limitation

The amd64 race binary fails before its tests start with:

```text
SanitizerTool: CHECK failed: sanitizer_allocator_primary32.h:292
"((res)) < ((kNumPossibleRegions))"
```

A minimal race-enabled Go program with no Caddy, Nakova or libgit2 dependency
reproduced the same failure before reaching `main`. QEMU's process exit status
was zero despite the diagnostic, so relying only on `go test`'s exit status
could incorrectly report success. A container-local virtual-address reservation
experiment also failed at QEMU startup (`Cannot allocate vsyscall page`). No
VM-wide settings or race suppressions were applied.

Earlier emulated race results based only on a successful `go test` exit status
are insufficient evidence of execution and should be treated as unvalidated.
The named-test pass guards now make that distinction explicit.

This establishes an emulation/tooling blocker for race instrumentation in this
setup, not a Caddy module failure. No local amd64 race-coverage claim is made.
The configured native amd64 CI job still requires real unit and live-server
race passes; it must not skip or weaken instrumentation to accommodate QEMU.
No remote GitHub Actions run was triggered.

## Validation harness changes

No production module changes were needed for the functional Linux scenarios.
The test setup was strengthened:

- Replaced the fixed ports and one-second readiness window with dynamic ports
  and bounded readiness checks, with distinct HTTP/admin addresses.
- Isolated Caddy config/data via per-process XDG directories and disabled
  autosave persistence for the test. Temporary servers are stopped and files
  removed during cleanup.
- Added concurrent readers, repository replacement, failed-load rollback,
  module removal/restoration, and generation/content consistency assertions.
- Run the live scenario against normal and race-instrumented server binaries.
- Require explicit `PASS` lines for the named unit and live tests; skipped or
  non-executed tests cannot pass the CI script. Also reject sanitizer diagnostics
  in unit output and in the child Caddy server log even if the exit status is zero.

Reproduce on a native Linux target with development dependencies installed:

```sh
sh tools/check-caddy.sh
```

The test implementation is `internal/caddytest/live_test.go`. It can also use
an already-built target executable with `NAKOVA_CADDY_BIN` and an explicit
`go test ./internal/caddytest -run TestLiveReloadConcurrency -v -count=1`.
Without that variable, the standalone test suite skips the optional live test.
The dedicated Caddy script always supplies it and requires execution.

## Native amd64 rerun entry point

`sh tools/check-native-amd64.sh` runs the backend/HTTP checks and the complete
Caddy script on a native Linux x86_64 runner with Go 1.27+, Git, libgit2 1.9.x
development packages, pkg-config, curl and a C compiler installed. It checks
the kernel CPU inventory as well as `uname` and the Go host architecture to
reject accidental execution through arm64 user-mode emulation. This is an
environment sanity check, not hardware attestation.

The backend race suite also requires named passing results and rejects
sanitizer diagnostics even if the command returns zero. The hosted native
amd64 run has now passed these checks; see the report linked above.
