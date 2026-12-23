#!/bin/bash

# Build script for Octo CLI

set -e

VERSION=${VERSION:-"$(git describe --tags --exact-match 2>/dev/null || true)"}
LDFLAGS="-s -w"
if [ -n "$VERSION" ]; then
  echo "Building Octo CLI ${VERSION}..."
  LDFLAGS="${LDFLAGS} -X main.version=${VERSION#v}"
else
  echo "Building Octo CLI (version from Go build info)..."
fi

# Build for current platform (CGO_ENABLED=0 avoids cgo macOS Seatbelt crashes)
CGO_ENABLED=0 go build -ldflags "${LDFLAGS}" \
    -o bin/octo ./cmd/octo

echo "Build complete: bin/octo"
