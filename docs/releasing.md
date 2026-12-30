# Publishing releases

Start the **Release** workflow from the default branch and supply the new Go
module version, for example `v0.1.1`. Leave **validate_only** unchecked:

```sh
gh workflow run release.yml --repo littleli/nakova --ref main -f version=v0.1.1
```

The workflow uses the repository's built-in `GITHUB_TOKEN`. No personal token,
manual tag creation or separate publish command is required. Only the tag and
publish jobs request `contents: write`; validation jobs remain read-only.

## Release sequence

1. Validate the version and resolve an immutable source commit. A new version
   must advance existing root tags. Stable versions and prereleases such as
   `v0.2.0-rc.1` are supported; v2+ requires migrating the Go module paths first.
2. Run ABI/backend/cache checks, Caddy reload/concurrency and race tests, and
   full cgit-history parity on native Linux amd64 and arm64. Any failure blocks
   both tagging and publication.
3. Create the annotated root tag `VERSION`. Update Caddy's core requirement to
   that published version, commit only `caddy/go.mod` and `caddy/go.sum`, and
   create `caddy/VERSION`. The two tags can point to different commits, but their
   application code must match. Fast-forward the default branch to the Caddy
   dependency commit when it has not advanced concurrently.
4. Build eight minimal/highlighting archives for Linux/macOS on amd64/arm64
   from the root tag and generate two SHA256 manifests.
5. On each native Linux architecture, install both Go modules at the exact
   version with fresh module caches and no replacements. Verify versions and
   module metadata, exercise the actual Linux archives, and run HTTP/HTTPS
   Caddy reload/ref-update/theme-isolation scenarios against the xcaddy builds.
6. Only after every source and tagged-install job succeeds, verify the tags and
   all ten assets again. Create or resume a draft release, upload missing assets,
   compare GitHub's uploaded SHA256 digests, then publish. Stable releases become
   latest; prereleases are marked prerelease and do not replace latest.

Actions artifacts stage the binaries for native validation; they are not public
GitHub Release assets until the gated publishing job runs. Binaries still need
libgit2 1.9.x separately. macOS packages are cross-built and unsigned; native
runtime coverage is Linux amd64/arm64.

## Validate an existing version

For a non-publishing rehearsal, use both existing module tags:

```sh
gh workflow run release.yml --repo littleli/nakova --ref main \
  -f version=v0.1.0 -f validate_only=true
```

This runs source/race/parity checks and the exact-tag installation/archive tests.
It verifies existing tag objects and snapshots release content and asset digests.
The tag step performs no writes; the publish job is skipped. The final job
checks that the existing release stayed unchanged. This mode requires both tags;
it cannot claim to validate unpublished tags for a new version.

## Failure recovery

Release runs share one concurrency group; a newer request does not cancel an
active release. Submit one version at a time. There are no force pushes, tag
rewrites or published-asset overwrites.

- Before tagging: fix the source failure and start a new run. If the default
  branch advanced during source checks, rerun from its new head.
- After the root tag, before Caddy's tag: retry the same version. The coordinator
  preserves the root tag and completes the dependency update. If the released
  application itself needs a fix, use a new version instead of moving a tag.
- If main advances while tags are being created, its work is preserved. The
  tagged dependency commit remains available; the step summary reports whether
  the branch update was applied. Merge/apply that commit if needed.
- If branch rules reject the bot's fast-forward, allow the dependency update or
  merge the tagged dependency commit, then rerun the failed job. Tag targets
  remain fixed.
- Upload/publish failure: rerun failed jobs in the **same Actions run** so the
  original validated artifacts are retained. Matching draft uploads are reused.
  Different or unexpected draft assets stop the run; they are never clobbered.
  A fresh build can have different archive bytes, so it is not substituted for
  the original artifacts during recovery.
- A published version cannot be republished. Use validation-only mode to recheck
  it. A retry of the original publishing job can recognize an already completed
  publication when every uploaded asset matches the original artifact bytes.

Workflow logs and artifacts are retained for 30 days. Step summaries record the
source commits and branch-update outcome. Versioned module tags are necessarily
visible before their public installation checks; a failure withholds the GitHub
Release, not those immutable Go module versions.

## Coordinator tests

```sh
python3 -m unittest discover -s tools -p 'release_manager_test.py' -v
```

The standard-library tests use temporary bare Git remotes and simulate Go/GitHub
operations where public versions would otherwise be needed. They exercise normal
tagging, partial-release recovery, concurrent main changes, immutable tag objects,
validation-only behavior, checksum failures and failed draft uploads. A workflow
contract test requires both native validation matrices and the publication
`needs` gates. `actionlint` checks workflow syntax and expressions.

## Automation validation

Automation commit `1c4ce6643b24b41604e1aaaf296a7f7743d30ea2` passed
[normal CI](https://github.com/littleli/nakova/actions/runs/52733422741), including
all 12 coordinator/contract tests and native backend/Caddy regression checks.

The [validation-only rehearsal](https://github.com/littleli/nakova/actions/runs/52733477427)
against the existing v0.1.0 tags also passed:

- Native amd64/arm64 source, cache/Caddy race and full-history parity gates.
- Read-only verification of the existing root and companion tag objects.
- Rebuilding all eight archives and verifying both checksum manifests.
- Exact tagged Go and xcaddy installations, both Linux archive profiles, and
  HTTP/HTTPS reload/ref-update/theme-isolation checks on each architecture.
- Final unchanged-release verification; the publish job was skipped.

Release ID `503386971`, both annotated tag objects, and all ten published asset
names, sizes and SHA256 digests remained unchanged. No new release was created.
Tag-creation and publication failure paths were exercised using temporary bare
Git remotes and mocked GitHub responses; this hosted rehearsal intentionally
used non-publishing mode.

The first live automated publication, [v0.1.1](releases/v0.1.1.md), subsequently
created both tags, pinned Caddy, validated on both native architectures and
published all ten assets. It also exercised failed-job recovery after a draft
visibility delay. A bounded read-after-create/publish visibility wait now handles
that delay in future runs, with 13 coordinator/contract regression tests.
