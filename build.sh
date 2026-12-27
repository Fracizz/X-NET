#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")"
dest="${1:-dist}"
mkdir -p "$dest"
export CGO_ENABLED=0 GOARCH=amd64
# Generate the icon, manifest and version resource from the tracked sources.
"${WINDRES:-x86_64-w64-mingw32-windres}" resources/app.rc -O coff -o app_windows_amd64.syso
# Windows allocates a console before main for console-subsystem executables.
# Keep a console build for shells that don't wait for GUI processes.
winflags="-s -w -X github.com/egoist/mygo.production=1"
GOOS=windows go build -trimpath -ldflags="-H=windowsgui $winflags" -o "$dest/x-net.exe" .
GOOS=windows go build -trimpath -ldflags="$winflags -X main.defaultCommand=help" -o "$dest/x-net-cli.exe" .
GOOS=linux go build -trimpath -ldflags="-s -w" -o "$dest/x-net" .
GOOS=linux go build -trimpath -ldflags="-s -w" -o "$dest/x-net-stun" ./cmd/x-net-stun
GOOS=linux go build -trimpath -ldflags="-s -w" -o "$dest/x-net-relay" ./cmd/x-net-relay
cp README.md MESH.md SKILL.md SERVICE.md THIRD_PARTY.txt "$dest/"
(cd "$dest"; sha256sum x-net.exe x-net-cli.exe x-net x-net-stun x-net-relay >SHA256SUMS)
