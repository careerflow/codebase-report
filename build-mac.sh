#!/bin/sh
# Builds the Mac program. Run this on a Mac:  sh build-mac.sh
# Needs Go (https://go.dev/dl/). Writes dist-mac/ with an Apple Silicon file,
# an Intel file and a zip of both, ready to send.
set -e
cd "$(dirname "$0")"
command -v go >/dev/null || { echo "Go is not installed. Get it from https://go.dev/dl/ then run this again."; exit 1; }
VERSION=$(grep 'const version' main.go | cut -d'"' -f2)
rm -rf dist-mac && mkdir -p dist-mac
for arch in arm64 amd64; do
  name=codebase-report-$VERSION-mac-$arch
  echo "Building $name ..."
  CGO_ENABLED=0 GOOS=darwin GOARCH=$arch go build -trimpath -ldflags "-s -w -X main.defaultUploadURL=${UPLOAD_URL:-https://forms.gle/2joMcpBhyKBZxfG48}" -o dist-mac/$name .
  # Basic local signature; a real Developer ID signature is still needed to share widely.
  command -v codesign >/dev/null && codesign --force --sign - dist-mac/$name 2>/dev/null || true
  chmod +x dist-mac/$name
done
cd dist-mac
shasum -a 256 codebase-report-* > SHA256SUMS
zip -q codebase-report-$VERSION-mac.zip codebase-report-* SHA256SUMS
ls -lh
echo
echo "Done. Send dist-mac/codebase-report-$VERSION-mac.zip"
echo "Test it with:  ./dist-mac/codebase-report-$VERSION-mac-$(uname -m | sed 's/x86_64/amd64/') version"
