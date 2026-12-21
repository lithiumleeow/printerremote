#!/bin/sh
set -eu
cd "$(dirname "$0")"
export CGO_ENABLED=0
mkdir -p deploy/bin dist
build() {
    GOOS="$1" GOARCH="$2" go build -buildvcs=false -trimpath -ldflags="-s -w ${5:-}" -o "$3" "./cmd/$4"
}
for arch in amd64 arm64; do
    build linux "$arch" "deploy/bin/relay-$arch" relay
done
if [ "${1:-}" = relay ]; then exit 0; fi
for arch in amd64 arm64; do
    dest="dist/windows-$arch"
    mkdir -p "$dest"
    build windows "$arch" "$dest/PrintBridge.exe" client -H=windowsgui
    echo "$dest/PrintBridge.exe"
done
