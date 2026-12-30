#!/bin/sh
set -eu
scratch=$(mktemp -d)
server_pid=
cleanup() {
    if [ -n "$server_pid" ]; then
        kill -TERM "$server_pid" 2>/dev/null || true
        wait "$server_pid" 2>/dev/null || true
    fi
    rm -rf "$scratch"
}
trap cleanup EXIT HUP INT TERM


uname -sm
go version
pkg-config --modversion libgit2
CGO_ENABLED=0 NAKOVA_CHECK_ABI=1 go test -count=1 -v ./...
if ! CGO_ENABLED=1 go test -race -v -count=1 ./... > "$scratch/race.log" 2>&1; then
    cat "$scratch/race.log"
    exit 1
fi
cat "$scratch/race.log"
if grep -Eq 'WARNING: DATA RACE|SanitizerTool: CHECK failed|FATAL: ThreadSanitizer' "$scratch/race.log"; then
    printf 'Backend race suite emitted sanitizer diagnostics.\n' >&2
    exit 1
fi
for race_test in TestEssentialOperations TestConcurrency TestCancellationAndCallbackCleanup TestHistoryPagination TestHTTPConcurrencyAndDeadlines TestCommitAndDiff TestReferenceMetadata TestRepositoryOverviewAndThemes TestTagViews TestReferencePagination TestAboutCommittedMarkdown TestAboutFallbackAndLimits TestEmptyRepositoryOverview TestFilteredHistory TestHistoryMergesAndEditedRenames TestHistoryCopyFollowing TestHistoryConcurrentQueries TestHistoryFiltersAndPagination TestHistoryNavigationAndThemes TestRawDiffAndEmailPatch TestExportTypeChangesAndEmptyCommits TestDiffOptionsAndViews TestDiffDownloadsAndMergeControls TestBlame TestBlameViewsAndThemes TestAtomFeeds TestEmptyAndShallowFeedsBlame TestCacheBoundsAndOwnership TestCacheConcurrentLoadsAndCancellation TestCachePanicCleanup TestCachedRoutesTrackRefUpdates TestCachedAncestryTracksUnshallow TestCacheThemeAndGenerationIsolation TestHistoryStateReadsContent TestAdminReloadRetries TestReloadClientRetries; do
    if ! grep -q "^--- PASS: $race_test " "$scratch/race.log"; then
        printf '%s did not execute and pass under the race detector.\n' "$race_test" >&2
        exit 1
    fi
done
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go test -tags=highlight ./internal/web -run '^TestSyntaxHighlighting$' -v -count=1
if ! CGO_ENABLED=1 go test -tags=highlight -race ./internal/web -run '^TestSyntaxHighlighting$' -v -count=1 > "$scratch/highlight-race.log" 2>&1; then
    cat "$scratch/highlight-race.log"
    exit 1
fi
cat "$scratch/highlight-race.log"
if ! grep -q '^--- PASS: TestSyntaxHighlighting ' "$scratch/highlight-race.log" || grep -Eq 'WARNING: DATA RACE|SanitizerTool: CHECK failed|FATAL: ThreadSanitizer' "$scratch/highlight-race.log"; then
    printf 'Highlight race test did not execute and pass.\n' >&2
    exit 1
fi

# Exercise the compiled self-hosted server over TCP as well as httptest.
mkdir "$scratch/repo"
git -C "$scratch/repo" init -q --template= --initial-branch=main --object-format=sha1
git -C "$scratch/repo" config user.name 'Linux smoke test'
git -C "$scratch/repo" config user.email 'smoke@example.invalid'
printf 'hello <source>\n' > "$scratch/repo/README.txt"
git -C "$scratch/repo" add README.txt
git -C "$scratch/repo" -c commit.gpgsign=false commit -qm Initial
git -C "$scratch/repo" -c tag.gpgsign=false tag -a v1 -m Release
CGO_ENABLED=0 go build -o "$scratch/nakova" ./cmd/nakova
"$scratch/nakova" -repo "smoke=$scratch/repo" -theme examples/theme \
    -listen 127.0.0.1:18080 > "$scratch/server.log" 2>&1 &
server_pid=$!
ready=false
for attempt in 1 2 3 4 5 6 7 8 9 10; do
    if curl --silent --fail http://127.0.0.1:18080/ -o "$scratch/index"; then
        ready=true
        break
    fi
    sleep 0.1
done
if [ "$ready" != true ]; then cat "$scratch/server.log"; exit 1; fi
grep -q 'smoke' "$scratch/index"
curl --silent --show-error --fail http://127.0.0.1:18080/r/smoke/summary -o "$scratch/summary"
grep -q 'Recent branches' "$scratch/summary"
curl --silent --show-error --fail http://127.0.0.1:18080/r/smoke/refs -o "$scratch/refs"
grep -q 'name=v1' "$scratch/refs"
curl --silent --show-error --fail 'http://127.0.0.1:18080/r/smoke/tag?name=v1' -o "$scratch/tag"
grep -q 'Annotated tag' "$scratch/tag"
curl --silent --show-error --fail http://127.0.0.1:18080/r/smoke/about -o "$scratch/about"
grep -q 'hello &lt;source&gt;' "$scratch/about"
curl --silent --show-error --fail http://127.0.0.1:18080/r/smoke/tree -o "$scratch/tree"
grep -q 'README.txt' "$scratch/tree"
grep -q 'A small source archive' "$scratch/tree"
curl --silent --show-error --fail 'http://127.0.0.1:18080/r/smoke/file?path=README.txt' -o "$scratch/file"
grep -q 'hello &lt;source&gt;' "$scratch/file"
curl --silent --show-error --fail 'http://127.0.0.1:18080/r/smoke/blame?path=README.txt' -o "$scratch/blame"
grep -q 'aria-label="Blame"' "$scratch/blame"
curl --silent --show-error --fail http://127.0.0.1:18080/r/smoke/atom -o "$scratch/atom"
grep -q 'http://www.w3.org/2005/Atom' "$scratch/atom"
curl --silent --show-error --fail 'http://127.0.0.1:18080/r/smoke/raw?path=README.txt' -o "$scratch/raw"
cmp "$scratch/raw" "$scratch/repo/README.txt"
curl --silent --show-error --fail http://127.0.0.1:18080/assets/theme.css -o "$scratch/theme.css"
cmp "$scratch/theme.css" examples/theme/style.css
curl --silent --show-error --fail http://127.0.0.1:18080/r/smoke/log -o "$scratch/history"
grep -q 'Initial' "$scratch/history"
curl --silent --show-error --fail http://127.0.0.1:18080/r/smoke/commit -o "$scratch/commit"
grep -q 'Root commit' "$scratch/commit"
curl --silent --show-error --fail http://127.0.0.1:18080/r/smoke/diff -o "$scratch/diff"
grep -q 'addition' "$scratch/diff"
curl --silent --show-error --fail 'http://127.0.0.1:18080/r/smoke/diff?context=0&space=all&view=side' -o "$scratch/side"
grep -q 'class="diff-side"' "$scratch/side"
curl --silent --show-error --fail 'http://127.0.0.1:18080/r/smoke/diff?view=stat' -o "$scratch/stat"
grep -q 'class="diff-stat"' "$scratch/stat"
curl --silent --show-error --fail http://127.0.0.1:18080/r/smoke/rawdiff -o "$scratch/raw.diff"
grep -q '^diff --git' "$scratch/raw.diff"
curl --silent --show-error --fail http://127.0.0.1:18080/r/smoke/patch -o "$scratch/commit.patch"
grep -q '^Subject: \[PATCH\] Initial' "$scratch/commit.patch"
curl --silent --show-error --fail http://127.0.0.1:18080/r/smoke/snapshot -o "$scratch/snapshot.tar.gz"
tar -tzf "$scratch/snapshot.tar.gz" | grep -q 'README.txt'
kill -TERM "$server_pid"
wait "$server_pid"
server_pid=
printf 'Linux HTTP smoke test and graceful shutdown passed.\n'
