#!/bin/sh
set -eu

parity_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$parity_root"
revision=$(cat tools/cgit-audit-revision)
parity_temp=$(mktemp -d)
cleanup() { if [ -n "$parity_temp" ]; then rm -rf "$parity_temp"; fi; }
trap cleanup EXIT HUP INT TERM

if [ -n "${NAKOVA_CGIT_REPO:-}" ]; then
    parity_repo=$(CDPATH= cd -- "$NAKOVA_CGIT_REPO" && pwd)
else
    parity_repo="$parity_temp/cgit.git"
    # Read objects only: do not checkout files, execute filters, or recurse into
    # submodules (some historical .gitmodules entries are malformed).
    GIT_TERMINAL_PROMPT=0 git -c fetch.recurseSubmodules=false clone --bare \
        https://git.zx2c4.com/cgit "$parity_repo"
    git -C "$parity_repo" update-ref --no-deref HEAD "$revision"
fi

if [ "$(git -C "$parity_repo" rev-parse HEAD)" != "$revision" ]; then
    printf 'Parity fixture must have HEAD at %s\n' "$revision" >&2
    exit 1
fi
if [ "$(git -C "$parity_repo" rev-parse --is-shallow-repository)" != false ]; then
    printf 'Parity fixture must contain full history, not a shallow clone.\n' >&2
    exit 1
fi
if [ "$(git -C "$parity_repo" rev-list --count HEAD)" != 1664 ]; then
    printf 'Unexpected pinned history size.\n' >&2
    exit 1
fi

uname -sm
go version
git --version
pkg-config --modversion libgit2
printf 'Full-history hunk and snapshot parity: %s\n' "$revision"
if ! NAKOVA_CGIT_REPO="$parity_repo" CGO_ENABLED=0 \
    go test ./internal/web ./internal/git -run '^TestFullCgit(History|Snapshots|Overview|FilteredHistory|DiffOptions|Blame|Atom|Cache)$' -v -count=1 -timeout=20m \
    > "$parity_temp/audit.log" 2>&1; then
    cat "$parity_temp/audit.log"
    exit 1
fi
cat "$parity_temp/audit.log"
for parity_test in TestFullCgitHistory TestFullCgitSnapshots TestFullCgitOverview TestFullCgitFilteredHistory TestFullCgitDiffOptions TestFullCgitBlame TestFullCgitAtom TestFullCgitCache; do
    if ! grep -q "^--- PASS: $parity_test " "$parity_temp/audit.log"; then
        printf '%s did not execute and pass (skipped or missing test).\n' "$parity_test" >&2
        exit 1
    fi
done
