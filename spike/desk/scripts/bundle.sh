#!/bin/sh
# Hand-assembles DeskSpike.app from the SwiftPM build: Info.plist with a fixed
# bundle id, the binary, SwiftPM resource bundles, ad-hoc signature.
# Usage: scripts/bundle.sh [debug|release]   → out/DeskSpike.app
set -eu
# Pin the Command Line Tools: a half-installed Xcode.app would otherwise win.
# Uses the selected developer dir (Xcode or CLT); set DEVELOPER_DIR to override.
here=$(cd "$(dirname "$0")/.." && pwd)
config=${1:-release}
cd "$here"
swift build -c "$config" -j 4 --product DeskSpike
bin=$(swift build -c "$config" --show-bin-path)
app="$here/out/DeskSpike.app"
rm -rf "$app"
mkdir -p "$app/Contents/MacOS" "$app/Contents/Resources"
cp "$bin/DeskSpike" "$app/Contents/MacOS/DeskSpike"
for b in "$bin"/*.bundle; do [ -e "$b" ] && cp -R "$b" "$app/Contents/Resources/"; done
cat > "$app/Contents/Info.plist" <<PLIST
<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
  <key>CFBundleIdentifier</key><string>dev.go-chamber.desk-spike</string>
  <key>CFBundleName</key><string>DeskSpike</string>
  <key>CFBundleDisplayName</key><string>DeskSpike</string>
  <key>CFBundleExecutable</key><string>DeskSpike</string>
  <key>CFBundlePackageType</key><string>APPL</string>
  <key>CFBundleShortVersionString</key><string>0.0.1</string>
  <key>CFBundleVersion</key><string>$(date +%s)</string>
  <key>LSMinimumSystemVersion</key><string>14.0</string>
  <key>NSPrincipalClass</key><string>NSApplication</string>
  <key>NSHighResolutionCapable</key><true/>
</dict>
</plist>
PLIST
codesign --force --deep -s - --identifier dev.go-chamber.desk-spike "$app"
codesign -dv "$app" 2>&1 | grep -E "Identifier|Signature|CDHash"
echo "$app"
