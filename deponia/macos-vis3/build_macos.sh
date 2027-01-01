#!/bin/bash
set -euo pipefail
# Build universal (arm64 + x86_64) macOS .dmg installer(s) for Deponia 1-4 from verified Steam Deck tarballs.
# Usage: ./build_macos.sh <releases_dir> [slug...]
# Example: ./build_macos.sh ./releases

RELEASES_DIR="${1:?Usage: $0 <releases_dir> [slug...]}"
shift || true

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$HERE/../.." && pwd)"
AVATAR="$REPO_ROOT/games/disco-elysium/installer/assets/voxy_avatar.png"
PY="${PYTHON:-python3}"

WORK="$(mktemp -d /tmp/deponia-macos-build.XXXXXXXX)"
trap 'rm -rf "$WORK"' EXIT

echo "==> Compiling universal dub-core (arm64 + x86_64)..."
for arch in arm64 amd64; do
    (cd "$HERE" && GOOS=darwin GOARCH="$arch" CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$WORK/core-$arch" .)
done
lipo -create "$WORK/core-arm64" "$WORK/core-amd64" -output "$WORK/dub-core"
chmod 755 "$WORK/dub-core"

echo "==> Compiling universal Swift AppKit UI (arm64 + x86_64)..."
swiftc -O -target arm64-apple-macosx13.0 "$HERE/ui/main.swift" -o "$WORK/ui-arm64"
swiftc -O -target x86_64-apple-macosx13.0 "$HERE/ui/main.swift" -o "$WORK/ui-x86_64"
lipo -create "$WORK/ui-arm64" "$WORK/ui-x86_64" -output "$WORK/DUBBVOICE"
chmod 755 "$WORK/DUBBVOICE"

GOROOT="$(go env GOROOT)"
GO_LIC="$GOROOT/LICENSE"
if [ ! -f "$GO_LIC" ]; then GO_LIC="$(dirname "$GOROOT")/LICENSE"; fi

build_one() {
    local slug="$1" title="$2" prefix="$3" appname="$4" bundle_id="$5"
    local src_tar="$RELEASES_DIR/${prefix}_RuDub_SteamDeck_DUBBVOICE_v1.0.tar.gz"
    local out_dmg="$RELEASES_DIR/${prefix}_RuDub_macOS_DUBBVOICE_v1.0.dmg"

    echo "==> Packaging $title -> $(basename "$out_dmg")..."
    local stage="$WORK/stage-$slug"
    local ext="$WORK/ext-$slug"
    mkdir -p "$stage" "$ext"
    tar -xzf "$src_tar" -C "$ext"
    local inner
    inner="$(find "$ext" -mindepth 1 -maxdepth 1 -type d | head -n 1)"

    local app="$stage/${appname}.app"
    local macos="$app/Contents/MacOS"
    local res="$app/Contents/Resources"
    mkdir -p "$macos" "$res"

    cp "$WORK/DUBBVOICE" "$macos/DUBBVOICE"
    cp "$WORK/dub-core" "$macos/dub-core"

    # Copy verified payload files (exclude Linux ELF binary & Linux README)
    cp "$inner/installer_manifest.json" "$res/"
    cp "$inner/originals.json" "$res/"
    cp "$inner"/*_rudub_entries.json "$res/"
    cp "$inner"/*_rudub_pack.bin "$res/"
    if [ -d "$inner/videos" ]; then
        cp -R "$inner/videos" "$res/videos"
    fi
    if [ -f "$inner/LICENSE_FAN_DUB.txt" ]; then
        cp "$inner/LICENSE_FAN_DUB.txt" "$res/"
    fi
    cp "$AVATAR" "$res/voxy_avatar.png"
    cp "$GO_LIC" "$res/LICENSE_GO.txt"

    "$PY" - "$app/Contents/Info.plist" "$appname" "$bundle_id" <<'PY'
import plistlib, sys
with open(sys.argv[1], "wb") as f:
    plistlib.dump(dict(
        CFBundleExecutable="DUBBVOICE",
        CFBundleName=sys.argv[2],
        CFBundleDisplayName=sys.argv[2],
        CFBundleIdentifier=sys.argv[3],
        CFBundlePackageType="APPL",
        CFBundleVersion="1.0",
        CFBundleShortVersionString="1.0",
        LSMinimumSystemVersion="13.0",
        NSHighResolutionCapable=True,
    ), f)
PY

    cat > "$stage/README.txt" <<EOF
${title} — Русская озвучка DUBBVOICE 1.0 для macOS

Как установить:
1. Закройте игру и дождитесь завершения обновлений в Steam.
2. Откройте «${appname}.app».
   Если macOS блокирует запуск неподписанного приложения:
   нажмите правой кнопкой по приложению -> «Открыть», либо в
   «Системные настройки» -> «Конфиденциальность и безопасность» -> «Всё равно открыть».
3. Установщик автоматически найдёт папку игры в Steam. При необходимости выберите папку игры или .app вручную.
4. Нажмите «Установить озвучку». Оригинальные файлы сохранятся в _RuDubBackup.

Как вернуть оригинал:
Откройте «${appname}.app» и нажмите «Вернуть оригинал».

https://dubbvoice.ru/projects/${slug}/
EOF

    codesign -f -s - --identifier "${bundle_id}.core" "$macos/dub-core"
    codesign -f -s - --identifier "${bundle_id}" "$app"
    codesign --verify --deep --strict "$app"

    local tmp_dmg="$WORK/${prefix}.dmg"
    hdiutil create -volname "${title} — DUBBVOICE" -srcfolder "$stage" -ov -format UDZO "$tmp_dmg" >/dev/null
    hdiutil verify "$tmp_dmg" >/dev/null

    if [ -e "$out_dmg" ]; then
        /usr/bin/trash "$out_dmg"
    fi
    mv "$tmp_dmg" "$out_dmg"
    local sz sum
    sz="$(stat -f '%z' "$out_dmg")"
    sum="$(shasum -a 256 "$out_dmg" | awk '{print $1}')"
    echo "    OK: $(basename "$out_dmg") | $sz bytes | sha256=$sum"
}

TARGETS=("$@")
if [ "${#TARGETS[@]}" -eq 0 ]; then
    TARGETS=(deponia chaos-on-deponia goodbye-deponia deponia-doomsday)
fi

for t in "${TARGETS[@]}"; do
    case "$t" in
        deponia)          build_one deponia          "Deponia"          Deponia          "Deponia — DUBBVOICE"          ru.dubbvoice.deponia.installer ;;
        chaos-on-deponia) build_one chaos-on-deponia "Chaos on Deponia" ChaosOnDeponia   "Chaos on Deponia — DUBBVOICE" ru.dubbvoice.chaosondeponia.installer ;;
        goodbye-deponia)  build_one goodbye-deponia  "Goodbye Deponia"  GoodbyeDeponia   "Goodbye Deponia — DUBBVOICE"  ru.dubbvoice.goodbyedeponia.installer ;;
        deponia-doomsday) build_one deponia-doomsday "Deponia Doomsday" DeponiaDoomsday  "Deponia Doomsday — DUBBVOICE" ru.dubbvoice.deponiadoomsday.installer ;;
        *) echo "Unknown slug: $t" >&2; exit 2 ;;
    esac
done
