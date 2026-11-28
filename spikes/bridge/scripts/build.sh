#!/usr/bin/env bash
# Cross-compiles the extension, the client and the control server, and packs
# the addon.
source "$(dirname "$0")/env.sh"

mkdir -p "$BUILD_DIR"
cd "$SPIKE_ROOT"

export GOOS=windows GOARCH=amd64
CGO_ENABLED=1 CC=x86_64-w64-mingw32-gcc go build -buildmode=c-shared -o "$BUILD_DIR/aarma_spike_x64.dll" ./extension
CGO_ENABLED=0 go build -o "$BUILD_DIR/spike-client.exe" ./client
CGO_ENABLED=0 go build -o "$BUILD_DIR/pipeprobe.exe" ./pipeprobe

x86_64-w64-mingw32-objdump -p "$BUILD_DIR/aarma_spike_x64.dll" | grep -E 'RVExtension'

cd "$SPIKE_ROOT/mod"
hemtt build
