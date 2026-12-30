#!/bin/sh
set -eu
native_root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
cd "$native_root"

# uname can be rewritten by user-mode emulation. Also inspect the kernel's
# CPU inventory and Go toolchain; this is a sanity check, not attestation.
if [ "$(uname -s)" != Linux ] || [ "$(uname -m)" != x86_64 ] || \
   ! grep -q '^vendor_id[[:space:]]*:' /proc/cpuinfo || \
   [ "$(go env GOHOSTARCH)" != amd64 ]; then
    printf 'Requires a native Linux x86_64 runner and amd64 Go toolchain; user-mode emulation is not accepted.\n' >&2
    exit 1
fi
uname -sm
go version
sh tools/check-linux.sh
sh tools/check-caddy.sh
