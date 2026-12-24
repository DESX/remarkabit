#!/usr/bin/env bash
# Build an AppLoad app: apps/<name>/ -> build/<name>/ (manifest.json, icon.png, resources.rcc[, backend/entry]).
# Every file under apps/<name>/ui/ is packed into resources.rcc as /ui/..., and lib/<x>/ as /ui/<x>/.
# If apps/<name>/backend/ holds a Go module it is cross-compiled for the rM2 (armv7) as backend/entry.
set -euo pipefail
name=${1:?usage: build-app.sh <app>}
root=$(cd "$(dirname "$0")/.." && pwd)
src=$root/apps/$name
out=$root/build/$name
rcc=$(find "$root/.tools/venv" -path '*PySide6/Qt/libexec/rcc' -type f | head -1)
[[ -x $rcc ]] || { echo "rcc not found: run 'make tools'" >&2; exit 1; }
[[ -f $src/manifest.json ]] || { echo "no app at $src" >&2; exit 1; }

rm -rf "$out"; mkdir -p "$out"
cp "$src/manifest.json" "$src/icon.png" "$out/"
# Build id: content hash of the sources + time. The app logs it at start
# ("[remarkabit] build <app> <id>") and shows it while debugging; deploy checks it.
id=$(date -u +%m%d%H%M%S)-$( (cd "$root" && find "apps/$name" lib -type f -print0 | sort -z | xargs -0 sha256sum) | sha256sum | cut -c1-6)
printf '.pragma library\nvar app = "%s";\nvar id = "%s";\n' "$name" "$id" > "$out/BuildInfo.js"
echo "$id" > "$out/build-id"
qrc=$out/application.qrc
{
  echo '<RCC><qresource prefix="/">'
  echo "  <file alias=\"ui/BuildInfo.js\">$out/BuildInfo.js</file>"
  (cd "$src" && find ui -type f | sort | while read -r f; do echo "  <file alias=\"$f\">$src/$f</file>"; done)
  # Shared components: lib/<name>/* is packed as ui/<name>/*, so an app imports it with: import "ink"
  (cd "$root/lib" && find . -type f \( -name '*.qml' -o -name '*.js' -o -name qmldir \) | sed 's|^\./||' | sort | while read -r f; do echo "  <file alias=\"ui/$f\">$root/lib/$f</file>"; done)
  echo '</qresource></RCC>'
} > "$qrc"
(cd "$src" && "$rcc" --binary --format-version 3 -o "$out/resources.rcc" "$qrc")
rm "$qrc" "$out/BuildInfo.js"

if [[ -f $src/backend/go.mod ]]; then
  mkdir -p "$out/backend"
  (cd "$src/backend" && CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags='-s -w' -o "$out/backend/entry" .)
fi
echo "built $out (build $id)"
