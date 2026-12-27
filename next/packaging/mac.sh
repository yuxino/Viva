#!/bin/bash
# Build a side-by-side, ad-hoc signed preview. No installer, identity or updater.
set -euo pipefail
cd "$(dirname "$0")/.."
dest="${1:?supply an absolute path to a new, empty output directory}"
[[ "$dest" = /* ]] || exit 2
mkdir "$dest"
content="$dest/Viva Preview.app/Contents"
resources="$content/Resources"
icons="$dest/Viva.iconset"
mkdir -p "$content/MacOS" "$resources" "$icons"
go build -tags mygo_noinspector -trimpath -ldflags="-s -w" -o "$content/MacOS/VivaPreview" .
if go version -m "$content/MacOS/VivaPreview" | grep -q 'viva_qa'; then exit 1; fi
cp packaging/Info.plist "$content/Info.plist"
for scale in 1 2; do
  for n in 16 32 128 256 512; do
    suffix=""
    if (( scale == 2 )); then suffix="@2x"; fi
    sips -z "$((n*scale))" "$((n*scale))" art/icon.png --out "$icons/icon_${n}x${n}$suffix.png" >/dev/null
  done
done
iconutil -c icns "$icons" -o "$resources/Viva.icns"
cp ../LICENSE "$resources/LICENSE.txt"
bash packaging/notices.sh > "$resources/ThirdParty.txt"
plutil -lint "$content/Info.plist"
codesign --force --sign - --timestamp=none "$dest/Viva Preview.app"
codesign --verify --strict --deep --verbose=2 "$dest/Viva Preview.app"
