#!/bin/sh
# SwiftTerm 1.99.5 requires tayloraswift/swift-png at resolve time but links
# it only on Linux/Windows/WASM. Its full-history clone (>100 MB) stalled on
# this machine, so the spike resolves it to an empty local stub instead.
set -eu
here=$(cd "$(dirname "$0")/.." && pwd)
stub="$here/.build/stubs/swift-png"
if [ ! -d "$stub/.git" ]; then
  mkdir -p "$stub/Sources/PNG" "$stub/Sources/LZ77"
  cat > "$stub/Package.swift" <<'PKG'
// swift-tools-version:5.8
import PackageDescription
let package = Package(
    name: "swift-png",
    products: [
        .library(name: "LZ77", targets: ["LZ77"]),
        .library(name: "PNG", targets: ["PNG"]),
    ],
    targets: [.target(name: "LZ77"), .target(name: "PNG")]
)
PKG
  echo "// stub" > "$stub/Sources/PNG/PNG.swift"
  echo "// stub" > "$stub/Sources/LZ77/LZ77.swift"
  git -C "$stub" -c init.defaultBranch=main init -q
  git -C "$stub" add -A
  # Fixed dates and identity make the commit hash, and so Package.resolved,
  # the same on every machine.
  GIT_AUTHOR_DATE="2026-01-01T00:00:00Z" GIT_COMMITTER_DATE="2026-01-01T00:00:00Z" \
    git -C "$stub" -c user.name=spike -c user.email=spike@localhost -c init.defaultBranch=main \
    commit -qm stub
  # 4.99.1: 4.99.0 was first published from a non-deterministic stub, and
  # SwiftPM keeps that fingerprint per version.
  git -C "$stub" tag 4.99.1
fi
cd "$here"
swift package config set-mirror --original https://github.com/tayloraswift/swift-png --mirror "file://$stub"
