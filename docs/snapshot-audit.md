# Snapshot parity with git archive

The exhaustive audit compares tar.gz and ZIP snapshots for all 1,664 commits
reachable from cgit `156e859aad4c98a169ce4c49e839cae41a28f432`.

All 3,328 snapshots passed after correcting archive permission metadata. The
comparison checked 237,736 regular-file entries, including 54,132 executable
entries, and 17,982 directory/gitlink entries. The reference commands use
`git -c tar.umask=0002 -c core.attributesFile=/dev/null archive`, a common
`snapshot/` prefix, and the same commit for each format.

Decoded manifests compare paths, file types, complete permission bits,
timestamps, exact bytes and symlink targets. Duplicate entries fail the audit.
Gitlinks must match Git's empty directories, without fetching or expanding
submodule contents. Compression, ZIP creator metadata, tar ownership names,
global PAX commit comments and entry ordering are not byte-for-byte assertions.

There are no symlink entries in this cgit history. An ordinary regression
fixture therefore also compares both formats directly against Git using an
executable file, binary/empty files, unusual filenames, a normal symlink, a
long broken symlink target and a gitlink whose commit is absent locally.

Fixed issues:

- Tar modes now follow Git's default `tar.umask=0002` profile rather than 0022.
- ZIP regular files/directories now use Git-style DOS permissions; executable
  files and symlinks retain explicit Unix modes.
- Symlink permissions are 0777, rather than incorrectly inheriting zero
  permission bits from Git's `120000` tree mode.
- Download ETags now hash the actual archive bytes. Old commit-only ETags no
  longer produce incorrect HTTP 304 responses after metadata-generation fixes.

The default tar mask is documented in
[Git's archive documentation](https://git-scm.com/docs/git-archive#Documentation/git-archive.txt-tarumask).
Snapshots remain bounded and describe the committed tree. Export attributes
(`export-ignore`/`export-subst`) are outside the current implementation; the
audited cgit history has no committed `.gitattributes` files. This is semantic
parity for this dataset and the fixture, not a claim that every optional Git
archive feature is implemented.

Run only the exhaustive snapshot audit:

```sh
NAKOVA_CGIT_REPO=/path/to/full/cgit CGO_ENABLED=0 \
  go test ./internal/git -run '^TestFullCgitSnapshots$' -v -count=1 -timeout=30m
```

`make git-parity` and both native Linux CI jobs now run the hunk and snapshot
audits against the shared pinned fixture. The wrapper requires an explicit
passing result for each test, so missing or skipped audits cannot pass the gate.
The initial exhaustive run used macOS arm64, Go 1.25.13 and libgit2 1.9.8.

## Linux validation

The identical full-history audit and supplemental metadata fixture passed on
both Linux architectures using Go 1.27.3, Git 2.47.3 and libgit2 1.9.0.

| Target | Local execution | Full-history audit | Supplemental fixture |
| --- | --- | --- | --- |
| Linux arm64 | Native Linux VM | Passed, 83.15 seconds | Passed, both formats |
| Linux amd64 | QEMU user-mode emulation on that VM | Passed, 514.28 seconds | Passed, both formats |

Each architecture independently verified all 3,328 snapshots: 237,736 regular
files (54,132 executable), and 17,982 directory/gitlink entries. This history
has no symlinks, so the supplemental fixture checked normal and long broken
symlink targets plus a gitlink whose commit is absent from the object database.
Both runs used the pinned full checkout and `CGO_ENABLED=0`; timestamps, entry
types, permissions and exact contents matched Git. No platform-specific
production changes were required.

These are audit durations, not archive-server capacity measurements. In
particular, local amd64 results establish runtime coverage under emulation,
not execution on native amd64 hardware. CI is configured to run both target
architectures natively. The isolated test containers were removed after exit;
existing VM workloads and the original source checkout were not changed.
No remote GitHub Actions run was triggered by this validation.
