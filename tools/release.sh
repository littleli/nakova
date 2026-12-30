#!/bin/sh
set -eu

version=${1:-}
case "$version" in
    ''|*[!A-Za-z0-9._+-]*) printf 'Usage: sh tools/release.sh VERSION [OUTPUT_DIRECTORY]\n' >&2; exit 1 ;;
esac
release_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$release_root"
release_out=${2:-dist}
release_tags=${NAKOVA_BUILD_TAGS:-}
release_suffix=${NAKOVA_PACKAGE_SUFFIX:-}
case "$release_suffix" in
    ''|-highlight) ;;
    *) printf 'NAKOVA_PACKAGE_SUFFIX must be empty or -highlight.\n' >&2; exit 1 ;;
esac
package_prefix="nakova_${version}${release_suffix}"
mkdir -p "$release_out"
release_out=$(CDPATH= cd -- "$release_out" && pwd)
release_stage=$(mktemp -d)
trap 'rm -rf "$release_stage"' EXIT HUP INT TERM

for target in linux/amd64 linux/arm64 darwin/amd64 darwin/arm64; do
    target_os=${target%/*}
    target_arch=${target#*/}
    package="${package_prefix}_${target_os}_${target_arch}"
    mkdir -p "$release_stage/$package/examples" "$release_stage/$package/theme-default" "$release_stage/$package/caddy"
    CGO_ENABLED=0 GOOS="$target_os" GOARCH="$target_arch" go build -tags "$release_tags" -trimpath \
        -ldflags "-s -w -X main.version=$version" -o "$release_stage/$package/nakova" ./cmd/nakova
    cp README.md "$release_stage/$package/"
    cp -R licenses "$release_stage/$package/"
    cp -R docs "$release_stage/$package/"
    cp -R examples/theme "$release_stage/$package/examples/"
    cp -R themes "$release_stage/$package/"
    cp internal/web/templates/*.html "$release_stage/$package/theme-default/"
    cp internal/web/assets/style.css "$release_stage/$package/theme-default/"
    cp -R packaging "$release_stage/$package/"
    cp caddy/README.md caddy/Caddyfile.example "$release_stage/$package/caddy/"
    cat > "$release_stage/$package/DEPENDENCIES.txt" <<'EOF'
This package contains a standalone Nakova executable and example configuration.
Runtime requirement: a standard, thread-enabled libgit2 1.9.x shared library.
Native libraries are not bundled. Linux packages target glibc-based systems.
Set NAKOVA_LIBGIT2 to select an explicit library path.
See docs/distribution.md for installation and optional Caddy integration.
EOF
    COPYFILE_DISABLE=1 tar --no-xattrs --no-acls -C "$release_stage" -czf "$release_out/$package.tar.gz" "$package"
done
(
    cd "$release_out"
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "${package_prefix}"_*.tar.gz > "${package_prefix}_checksums.txt"
    else
        shasum -a 256 "${package_prefix}"_*.tar.gz > "${package_prefix}_checksums.txt"
    fi
)
printf 'Built release packages in %s\n' "$release_out"
