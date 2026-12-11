#!/bin/sh
# Builds single-file binaries with nothing to install.
set -e
VERSION=$(grep 'const version' main.go | cut -d'"' -f2)
rm -rf dist && mkdir -p dist
for target in windows/amd64 darwin/amd64 darwin/arm64 linux/amd64 linux/arm64; do
  os=${target%/*}; arch=${target#*/}
  name=codebase-report-$VERSION-$os-$arch
  [ "$os" = windows ] && name=$name.exe
  CGO_ENABLED=0 GOOS=$os GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.defaultUploadURL=${UPLOAD_URL:-https://forms.gle/2joMcpBhyKBZxfG48}" -o dist/$name .
done
cd dist && { sha256sum * 2>/dev/null || shasum -a 256 *; } > SHA256SUMS && ls -lh
