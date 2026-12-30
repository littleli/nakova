# Theme selector Linux validation

## Hosted native validation

The [hosted validation run](github-validation.md) passed the backend race suite
and all eight Caddy HTTP/HTTPS suites on native Linux amd64 and arm64, including
concurrent theme choices, cookie persistence, warm caches and configuration
reloads. The following sections preserve the earlier local results.

## Earlier local validation

The theme unit tests and actual Caddy HTTP/HTTPS integration scenarios passed
on Linux arm64 (native VM) and Linux amd64 (QEMU user-mode emulation).
The executables used Go 1.27.3, Caddy 2.11.9, libgit2 1.9.0 and Git 2.47.3.
This does not claim native amd64 hardware or local amd64 race coverage.

| Scenario | arm64 | amd64 under QEMU |
| --- | --- | --- |
| Theme unit tests, including malformed forms and browser origins | Passed | Passed |
| HTTP Caddy run | 118 choices / 566 CSS checks | 119 choices / 572 CSS checks |
| HTTPS Caddy run | 45 choices / 205 CSS checks | 114 choices / 544 CSS checks |
| Concurrent visitors with independent cookie jars | Passed | Passed |
| Three reloads while visitors change palettes | Passed | Passed |
| Rejected config retains working choices and source | Passed | Passed |
| Complete module removal and restoration | Cookies retained | Cookies retained |
| Native race-enabled HTTP Caddy | 605 choices / 2,999 CSS checks | Not claimed; existing QEMU sanitizer limitation |
| Native race-enabled HTTPS Caddy | 620 choices / 3,087 CSS checks | Not claimed; existing QEMU sanitizer limitation |

Counts vary with scheduling and are coverage counts, not throughput estimates.
Every run requires eight visitors, at least 160 ordinary successful reads,
all seven choices (five palettes, server default, system default), and every
reloaded configuration. Theme POST/redirect requests and stylesheet probes are
additional to the ordinary read count.

## Assertions

- Choice submission must return HTTP 303 with the exact current-view query.
- Each visitor's own persistent, host-only preference cookie and selected
  option must agree with the requested palette. A recreated browser cookie jar
  retains its selection without submitting again.
- Cookie Path, HttpOnly, SameSite, expiration and Max-Age are checked. Secure
  must be present for HTTPS and absent for plain HTTP.
- Simultaneous visitors receive their own CSS from the same asset URL. CSS
  responses must be private and vary by Cookie. Explicit system default omits
  palette CSS; server default follows operator CSS changes on reload.
- Explicit visitor palettes survive repository/configuration changes, a failed
  reload, and module removal/restoration. Generation and source content must
  stay consistent within each rendered page.
- A test-only certificate is verified using a dedicated root pool. Certificate
  verification remains enabled, no CA is installed, and Caddy config/data/key
  files remain inside temporary directories. Test listeners bind to loopback.

## Issue found and test-client correction

The fast native-arm64 HTTPS run exposed an idle TLS connection being closed
while a client submitted a theme POST during Caddy reload (`EOF`). This was
transport connection turnover, not a persisted-theme or visitor-isolation
mismatch. Theme selection only sets a response cookie and has no server-side
mutation, so replaying the same preference is safe.

The integration client now marks these POSTs with `Idempotency-Key` and uses a
replayable body, allowing Go's HTTP transport to reconnect on eligible reused
connection failures. It does not retry bad HTTP statuses, wrong cookies or
incorrect stylesheets. The application form and production endpoint were not
changed to accommodate the test. Five consecutive native-arm64 HTTPS runs
passed afterward. No production theme-state fixes were required.

`tools/check-caddy.sh` now runs the scenario over HTTP and HTTPS for both normal
and race-instrumented Caddy, with explicit pass and sanitizer guards. Both native
Linux CI jobs already invoke this script. The normal root suite also includes
the theme unit tests. Remote GitHub Actions was not triggered by these local
runs; the existing emulated-amd64 sanitizer limitation remains documented in
`caddy-linux-validation.md`.
