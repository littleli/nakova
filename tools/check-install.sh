#!/bin/sh
set -eu
check_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
install_ref=${NAKOVA_INSTALL_REF:-latest}
expected_version=${NAKOVA_EXPECT_VERSION:-}
scratch=$(mktemp -d)
server_pid=
cleanup() {
    if [ -n "$server_pid" ]; then
        kill -TERM "$server_pid" 2>/dev/null || true
        wait "$server_pid" 2>/dev/null || true
        cat "$scratch/server.log"
    fi
    rm -rf "$scratch"
}
trap cleanup EXIT HUP INT TERM

# Resolve public modules outside the checkout with no workspace, local module
# cache, private-module configuration or checkout credential helper.
export GOWORK=off GOMODCACHE="$scratch/mod" GOBIN="$scratch/bin"
export GOPROXY=https://proxy.golang.org,direct GOSUMDB=sum.golang.org
export GOPRIVATE= GONOPROXY= GONOSUMDB=
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null GIT_TERMINAL_PROMPT=0
mkdir -p "$scratch/public" "$scratch/bin" "$scratch/repo"
cd "$scratch/public"
test "$(go env GOMOD)" = /dev/null
uname -sm
go version
printf 'Public installation revision: %s\n' "$install_ref"

git -C "$scratch/repo" init -q --template= --initial-branch=main --object-format=sha1
git -C "$scratch/repo" config user.name 'Installation test'
git -C "$scratch/repo" config user.email 'install@example.invalid'
printf 'package demo\n\nconst Version = "published"\n' > "$scratch/repo/sample.go"
git -C "$scratch/repo" add sample.go
git -C "$scratch/repo" -c commit.gpgsign=false commit -qm 'Public installation fixture'

metadata() {
    go version -m "$1" > "$scratch/metadata"
    cat "$scratch/metadata"
    if grep -q '=>' "$scratch/metadata"; then
        printf 'Installed binary contains a replacement dependency.\n' >&2
        exit 1
    fi
}

smoke_standalone() {
    smoke_binary=$1
    smoke_profile=$2
    if [ "$smoke_profile" = highlight ]; then
        "$smoke_binary" -repo "demo=$scratch/repo" -listen 127.0.0.1:18081 -highlight > "$scratch/server.log" 2>&1 &
    else
        "$smoke_binary" -repo "demo=$scratch/repo" -listen 127.0.0.1:18081 > "$scratch/server.log" 2>&1 &
    fi
    server_pid=$!
    ready=false
    attempt=0
    while [ "$attempt" -lt 100 ]; do
        if curl --silent --fail --max-time 1 http://127.0.0.1:18081/ -o "$scratch/index"; then
            ready=true
            break
        fi
        attempt=$((attempt + 1))
        sleep 0.1
    done
    if [ "$ready" != true ]; then exit 1; fi
    for repeat in 1 2; do
        curl --silent --show-error --fail --max-time 15 \
            -H 'Cookie: nakova_theme=catppuccin-light' \
            'http://127.0.0.1:18081/r/demo/file?path=sample.go' -o "$scratch/file"
        grep -q 'published' "$scratch/file"
        grep -q 'value="catppuccin-light" selected' "$scratch/file"
        if [ "$smoke_profile" = highlight ]; then
            grep -q 'class="syn-keyword"' "$scratch/file"
        elif grep -q 'class="syn-keyword"' "$scratch/file"; then
            printf 'Minimal installation unexpectedly highlighted source.\n' >&2
            exit 1
        fi
    done
    kill -TERM "$server_pid"
    wait "$server_pid"
    server_pid=
}

for profile in minimal highlight; do
    tags=
    if [ "$profile" = highlight ]; then tags=highlight; fi
    CGO_ENABLED=0 go install -tags="$tags" "github.com/littleli/nakova/cmd/nakova@$install_ref"
    metadata "$GOBIN/nakova"
    awk '$1 == "mod" && $2 == "github.com/littleli/nakova" { found = 1 } END { exit !found }' "$scratch/metadata"
    installed_version=$(awk '$1 == "mod" && $2 == "github.com/littleli/nakova" { print $3 }' "$scratch/metadata")
    test "$("$GOBIN/nakova" -version)" = "$installed_version"
    if [ -n "$expected_version" ]; then test "$installed_version" = "$expected_version"; fi
    smoke_standalone "$GOBIN/nakova" "$profile"
    printf 'PASS: public go install %s, HTTP source and theme checks\n' "$profile"
    if [ -n "${NAKOVA_PACKAGE_DIR:-}" ]; then
        test -n "$expected_version"
        suffix=
        if [ "$profile" = highlight ]; then suffix=-highlight; fi
        package="nakova_${expected_version}${suffix}_$(go env GOHOSTOS)_$(go env GOHOSTARCH)"
        mkdir "$scratch/package-$profile"
        tar -xzf "$NAKOVA_PACKAGE_DIR/$package.tar.gz" -C "$scratch/package-$profile"
        packaged_binary="$scratch/package-$profile/$package/nakova"
        metadata "$packaged_binary"
        test "$("$packaged_binary" -version)" = "$expected_version"
        if [ -n "${NAKOVA_EXPECT_COMMIT:-}" ]; then
            awk -v revision="vcs.revision=$NAKOVA_EXPECT_COMMIT" '$1 == "build" && $2 == revision { found = 1 } END { exit !found }' "$scratch/metadata"
            grep -q 'vcs.modified=false' "$scratch/metadata"
        fi
        smoke_standalone "$packaged_binary" "$profile"
        printf 'PASS: released archive %s, version, provenance, HTTP and theme checks\n' "$package"
    fi
done

CGO_ENABLED=0 go install github.com/caddyserver/xcaddy/cmd/xcaddy@v0.4.7
for profile in minimal highlight; do
    export XCADDY_GO_BUILD_FLAGS=
    highlight=0
    if [ "$profile" = highlight ]; then
        XCADDY_GO_BUILD_FLAGS=-tags=highlight
        highlight=1
    fi
    CGO_ENABLED=0 "$GOBIN/xcaddy" build v2.11.9 \
        --with "github.com/littleli/nakova/caddy@$install_ref" \
        --output "$scratch/caddy-$profile"
    metadata "$scratch/caddy-$profile"
    for module in github.com/littleli/nakova github.com/littleli/nakova/caddy; do
        awk -v module="$module" -v expected="$expected_version" '$1 == "dep" && $2 == module && (expected == "" || $3 == expected) { found = 1 } END { exit !found }' "$scratch/metadata"
    done
    "$scratch/caddy-$profile" list-modules > "$scratch/modules"
    grep -qx 'http.handlers.nakova' "$scratch/modules"
    for tls in 0 1; do
        # Only the stdlib-only integration harness comes from the checkout;
        # the executable under test was built entirely from public modules.
        (
            cd "$check_root"
            NAKOVA_CADDY_BIN="$scratch/caddy-$profile" NAKOVA_CADDY_TLS="$tls" \
                NAKOVA_CADDY_HIGHLIGHT="$highlight" CGO_ENABLED=0 \
                go test -buildvcs=false ./internal/caddytest -run '^TestLiveReloadConcurrency$' -v -count=1 -timeout=10m
        ) > "$scratch/live.log" 2>&1 || { cat "$scratch/live.log"; exit 1; }
        cat "$scratch/live.log"
        grep -q '^--- PASS: TestLiveReloadConcurrency ' "$scratch/live.log"
        printf 'PASS: public xcaddy %s TLS=%s, ref updates, reloads and theme isolation\n' "$profile" "$tls"
    done
done
