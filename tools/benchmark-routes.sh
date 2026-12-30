#!/bin/sh
set -eu
benchmark_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$benchmark_root"
benchmark_repo=${NAKOVA_BENCH_REPO:-../cgit}
benchmark_repo=$(CDPATH= cd -- "$benchmark_repo" && pwd)
if [ "$(git -C "$benchmark_repo" rev-parse HEAD)" != "$(cat tools/cgit-audit-revision)" ] || [ "$(git -C "$benchmark_repo" rev-parse --is-shallow-repository)" != false ]; then
    printf 'Requires the pinned full-history cgit fixture.\n' >&2
    exit 1
fi
uname -sm
go version
pkg-config --modversion libgit2
git -C "$benchmark_repo" rev-parse HEAD
printf 'Application-cache uncached/cold/warm; OS and library caches are not reset.\n'
NAKOVA_BENCH_REPO="$benchmark_repo" CGO_ENABLED=0 go test ./internal/web \
    -run '^$' -bench '^BenchmarkMainRoutes$' -benchmem \
    -benchtime="${NAKOVA_BENCH_TIME:-250ms}" -count="${NAKOVA_BENCH_COUNT:-3}" -timeout=15m
