# Hosted native Linux validation

For subsequent canonical module-path and public `go install`/xcaddy checks,
see the [installation validation report](install-validation.md).

The [Validate workflow](https://github.com/littleli/nakova/actions/runs/52664601890)
completed successfully on 2026-12-30 for source commit
[`7126148b06356082313831ad54ea0874c5b24548`](https://github.com/littleli/nakova/commit/7126148b06356082313831ad54ea0874c5b24548).
The source is hosted publicly at [littleli/nakova](https://github.com/littleli/nakova).

| Job | Runner | Result |
| --- | --- | --- |
| [Linux amd64](https://github.com/littleli/nakova/actions/runs/52664601890/job/162981047139) | Native GitHub-hosted `ubuntu-24.04`, Linux x86_64 | Passed |
| [Linux arm64](https://github.com/littleli/nakova/actions/runs/52664601890/job/162981046627) | Native GitHub-hosted `ubuntu-24.04-arm`, Linux aarch64 | Passed |
| [Packages](https://github.com/littleli/nakova/actions/runs/52664601890/job/162981047166) | `ubuntu-24.04` | Passed, including checksum verification |

Both native jobs used Go 1.27.3, Debian libgit2 1.9.0, Git 2.47.3 and Caddy
2.11.9. The workflow checked the kernel architecture and Go host architecture;
amd64 also checked the kernel CPU vendor inventory. No user-mode emulation was
used. The old local QEMU race-runtime limitation remains a historical result,
not a limitation of these hosted native runs.

## Cache and backend checks

Both jobs passed the ordinary and race-instrumented backend/HTTP suites, the
independent C ABI check, vet, highlighting checks, TCP smoke test and graceful
shutdown. Required named passes include:

- Cache byte/entry bounds, eviction, ownership and oversized-result bypass.
- Concurrent miss coalescing, waiter/owner cancellation and panic cleanup.
- Live branch/tag updates and deletion after warming caches.
- Unshallowing an unchanged tip and same-mtime ancestry-state changes.
- Visitor theme isolation and independent server/configuration generations.

The full-cgit cache audit compared 18 routes byte for byte with caching disabled,
cold and warm across three palettes. Its retained working set in these hosted
runs was 592,464 accounted bytes in 71 entries. This is a fixture measurement,
not a general memory estimate.

## Caddy reload and concurrency checks

Each architecture passed module unit/race tests and eight independent live
Caddy scenarios. Four scenarios used race-instrumented Caddy servers. Each
maintained eight concurrent visitors through three reloads, a rejected load,
module removal/restoration and graceful shutdown. Assertions covered warm-cache
ref updates, changing/disabling cache budgets, repository replacement, template
and palette isolation, cookie persistence, source highlighting and HTTPS cookie
behavior. Race and sanitizer diagnostics were absent.

| Caddy scenario | amd64 successful reads | arm64 successful reads |
| --- | ---: | ---: |
| Minimal HTTP | 195 | 475 |
| Minimal HTTPS | 217 | 282 |
| Minimal race HTTP | 827 | 1650 |
| Minimal race HTTPS | 817 | 1541 |
| Highlighting HTTP | 234 | 440 |
| Highlighting HTTPS | 194 | 419 |
| Highlighting race HTTP | 810 | 1646 |
| Highlighting race HTTPS | 791 | 1616 |

Counts vary with scheduling and are coverage observations, not throughput
benchmarks. Every scenario must pass the same assertions and minimum-read gate.

## Git parity and packages

Both native jobs also passed all eight full-history audit tests against the
pinned cgit fixture at `156e859aad4c98a169ce4c49e839cae41a28f432`, including:

- 1,664 commits, 141 merges and 1,805 parent comparisons.
- All 34 history pages, 11,933 hunks and 204,128 rendered diff rows.
- 21,660 Git hunk profiles, 7,220 stat profiles and 1,805 patch tree round trips.
- 3,328 snapshots covering both formats at every commit, including 237,736 files
  and 54,132 executable entries; supplemental fixtures test symlinks/submodules.
- 224 filtered-history profiles, 118 blame profiles, seven Atom profiles and
  all 45 tags, plus cached-response parity.

The package job cross-built standalone Linux/macOS amd64/arm64 archives and
verified their checksums. Packages are workflow artifacts; no release was
published or tagged.

## CI setup correction and reproduction

The initial hosted package build failed while Go read VCS metadata because the
container did not trust the checked-out workspace ownership. The CI and release
workflows now trust only the exact `$GITHUB_WORKSPACE` path using Git's
`safe.directory` setting. The corrected run passed. No production cache, theme
or Caddy fixes were necessary.

On a native Linux amd64 machine with Go 1.27.3 or compatible newer Go, Git,
libgit2 1.9.x development packages, pkg-config, curl and a C compiler:

```sh
sh tools/check-native-amd64.sh
sh tools/check-git-parity.sh
```

Pushes, pull requests and manual dispatch run the configured workflow. Native
jobs retain `validation-backend.log`, `validation-caddy.log` and
`validation-git-parity.log` in the `validation-linux-amd64` and
`validation-linux-arm64` artifacts for 14 days. The scripts require explicit
passing tests and reject sanitizer startup errors even if a process returns
zero. Future source changes need their own successful workflow run; this report
records the source revision linked above.
