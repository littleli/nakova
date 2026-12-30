# Full cgit history audit

The opt-in integration audit reads the local cgit checkout without fetching or
modifying it. It compares all history pages and commit metadata against Git,
then checks first-parent diffs and every additional merge-parent comparison.

Dataset: HEAD `156e859aad4c98a169ce4c49e839cae41a28f432`, 1,664 commits,
141 merge commits, 34 history pages and 1,805 parent comparisons. The audit
verified 11,933 hunks and 204,128 rendered diff rows across those comparisons.
It checks complete page order and previous/next boundaries; full commit messages,
parents, identities and timestamps; changed-file statuses and added/deleted
line totals; HTTP responses; and merge-parent navigation. It also compares full
hunk headers, ranges, context/addition/deletion contents and derived old/new line
numbers against Git, including every extra merge parent. Rendered HTML headers,
line contents, prefixes and both line-number gutters are checked independently.

The reference profile is Git's Myers diff with the indentation heuristic, three
context lines, zero inter-hunk context and exact-content rename detection.
External diff commands and text conversion are disabled. This makes the audit
reproducible rather than dependent on an operator's preferred diff algorithm.
Missing-final-newline annotations are checked as markers with blank gutters;
they do not consume source line numbers.

Two comparison-state problems were fixed: the Diff tab reset the selected merge
parent, and the revision form dropped an explicit comparison base. Diff-tab
links now preserve comparison bases and path filters, and revision forms retain
the explicit resolved base. Isolated fixture regression tests cover these
controls, so ordinary CI does not depend on the cgit checkout.

The hunk audit additionally found and fixed disabled indentation-aware hunk
shifting, trailing whitespace in truncated function-context headers, and source
line numbers incorrectly displayed on missing-final-newline markers. An isolated
fixture covers these cases without requiring the full source history.

Run the real-repository audit from the Nakova source root:

```sh
NAKOVA_CGIT_REPO=/path/to/full/cgit CGO_ENABLED=0 \
  go test ./internal/web -run TestFullCgitHistory -v -count=1
```

The direct Go test is intentionally opt-in. The audit requires a full cgit
checkout with at least 1,000 commits. Standard test runs skip it and use the
isolated fixtures instead. The unchanged standalone integration, regression
and race suites remain independently runnable.

## Required CI gate

Both native Linux CI jobs (`ubuntu-24.04` amd64 and `ubuntu-24.04-arm` arm64)
run `sh tools/check-git-parity.sh` as a required job step, in addition to the
ordinary test suite. A failing audit fails the job; it is not allowed to skip.
The same step now also requires the full-history [snapshot audit](snapshot-audit.md)
to pass against `git archive` in both tar.gz and ZIP formats.
It also requires the [diff options and export audit](diffs.md), covering all
whitespace modes at context boundaries, independent numstat counts and raw patch
tree round trips for every comparison, plus overview and filtered-history audits.
The script clones the official HTTPS repository as a bare repository, without
checking out files or recursing into submodules. It selects the commit recorded
in `tools/cgit-audit-revision`, verifies that the fixture is not shallow and has
the expected 1,664 commits, and runs the audit with `-count=1`.

```sh
# Fetch the pinned fixture into a disposable temporary directory and audit it.
make git-parity

# Reuse a full local checkout at the pinned HEAD without modifying it.
NAKOVA_CGIT_REPO=/path/to/full/cgit sh tools/check-git-parity.sh
```

Updating the pin should be an explicit change: update the revision, expected
history size, and documented audit totals together after reviewing the new
fixture. A missing fixture, wrong revision, shallow clone or upstream clone
failure fails the gate before Go runs, rather than producing a skipped test.
The wrapper requires explicit passing results for `TestFullCgitHistory` and
`TestFullCgitSnapshots`;
a successful command with no matching tests, a skipped audit, or a failing
command does not satisfy the gate.

## Linux validation results

Both Linux architectures passed the same complete audit with Go 1.27.3,
Git 2.47.3 and libgit2 1.9.0: 1,664 commits, 141 merges, 1,805 comparisons,
11,933 hunks and 204,128 rendered rows. No Linux-specific parity fixes were
needed.

- **arm64:** executed natively in the existing Linux VM. This run also tested
  the fresh HTTPS bare-clone and pinned-HEAD setup used by CI. The audit itself
  took about 18 seconds.
- **amd64:** executed with QEMU user-mode emulation on that VM. This establishes
  amd64 Linux runtime coverage, not validation on native amd64 hardware.
  The CI amd64 job is configured to run natively on `ubuntu-24.04`.

The final wrapper was additionally exercised locally, including guard checks
for missing/shallow fixtures, skipped/missing tests and failed Go commands.
These are local validation results; no remote GitHub Actions run was triggered.
