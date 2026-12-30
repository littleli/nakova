#!/bin/sh
set -eu
check_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT HUP INT TERM

# Exercise this checkout's core with its Caddy module. Published installs use
# the versioned core dependency in caddy/go.mod, without a local replacement.
(
    cd "$scratch"
    GOWORK=off go work init "$check_root" "$check_root/caddy"
)
export GOWORK="$scratch/go.work"

module_tests() {
    test_label=$1
    cgo_setting=$2
    shift 2
    if ! CGO_ENABLED="$cgo_setting" go test "$@" -v -count=1 ./... > "$scratch/$test_label.log" 2>&1; then
        cat "$scratch/$test_label.log"
        exit 1
    fi
    cat "$scratch/$test_label.log"
    if grep -Eq 'WARNING: DATA RACE|SanitizerTool: CHECK failed|FATAL: ThreadSanitizer' "$scratch/$test_label.log"; then
        printf 'Sanitizer failure in %s.\n' "$test_label" >&2
        exit 1
    fi
    for test_name in TestCaddyfile TestOverlappingConfigurations; do
        if ! grep -q "^--- PASS: $test_name " "$scratch/$test_label.log"; then
            printf '%s did not execute and pass in %s.\n' "$test_name" "$test_label" >&2
            exit 1
        fi
    done
}

live_tests() {
    live_binary=$1
    live_label=$2
    live_tls=$3
    live_highlight=${4:-0}
    if ! NAKOVA_CADDY_BIN="$live_binary" NAKOVA_CADDY_TLS="$live_tls" NAKOVA_CADDY_HIGHLIGHT="$live_highlight" CGO_ENABLED=0 \
        go test ./internal/caddytest -run '^TestLiveReloadConcurrency$' -v -count=1 -timeout=10m \
        > "$scratch/$live_label.log" 2>&1; then
        cat "$scratch/$live_label.log"
        exit 1
    fi
    cat "$scratch/$live_label.log"
    if ! grep -q '^--- PASS: TestLiveReloadConcurrency ' "$scratch/$live_label.log"; then
        printf 'Live Caddy test did not execute and pass in %s.\n' "$live_label" >&2
        exit 1
    fi
}

cd "$check_root/caddy"
module_tests module-normal 0
module_tests module-race 1 -race
CGO_ENABLED=0 go vet ./...
CGO_ENABLED=0 go build -o "$scratch/caddy" ./cmd/caddy
cd "$check_root"
live_tests "$scratch/caddy" live-normal-http 0
live_tests "$scratch/caddy" live-normal-https 1
cd "$check_root/caddy"
CGO_ENABLED=1 go build -race -o "$scratch/caddy-race" ./cmd/caddy
cd "$check_root"
live_tests "$scratch/caddy-race" live-race-http 0
live_tests "$scratch/caddy-race" live-race-https 1
cd "$check_root/caddy"
CGO_ENABLED=0 go build -tags=highlight -o "$scratch/caddy-highlight" ./cmd/caddy
cd "$check_root"
live_tests "$scratch/caddy-highlight" live-highlight-http 0 1
live_tests "$scratch/caddy-highlight" live-highlight-https 1 1
cd "$check_root/caddy"
CGO_ENABLED=1 go build -tags=highlight -race -o "$scratch/caddy-highlight-race" ./cmd/caddy
cd "$check_root"
live_tests "$scratch/caddy-highlight-race" live-highlight-race-http 0 1
live_tests "$scratch/caddy-highlight-race" live-highlight-race-https 1 1
