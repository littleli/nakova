#!/bin/sh
set -eu
build_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
scratch=$(mktemp -d)
trap 'rm -rf "$scratch"' EXIT HUP INT TERM
(
    cd "$scratch"
    GOWORK=off go work init "$build_root" "$build_root/caddy"
)
cd "$build_root/caddy"
GOWORK="$scratch/go.work" CGO_ENABLED=0 go build -o "$build_root/bin/caddy-nakova" ./cmd/caddy
