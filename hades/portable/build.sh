#!/bin/bash
set -euo pipefail
# Build Hades 1.0 portable installer for macOS (.dmg) or Steam Deck (.tar.gz).
# Usage: ./build.sh mac|deck <hades_v1_zip> <output_dir>

PLATFORM="${1:-}"
SRC_ZIP="${2:?Usage: $0 mac|deck <hades_v1_zip> <output_dir>}"
OUT_DIR="${3:?Usage: $0 mac|deck <hades_v1_zip> <output_dir>}"

if [ "$PLATFORM" != "mac" ] && [ "$PLATFORM" != "deck" ]; then
    echo "Usage: $0 mac|deck <hades_v1_zip> <output_dir>" >&2
    exit 2
fi

HERE="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$HERE/../../../.." && pwd)"
AVATAR="$REPO_ROOT/games/disco-elysium/installer/assets/voxy_avatar.png"
PY="${PYTHON:-python3}"

WORK="$(mktemp -d /tmp/hades-portable-build.XXXXXXXX)"
trap 'rm -rf "$WORK"' EXIT

echo "==> Extracting verified Hades v1.0 manifest and patches..."
mkdir -p "$WORK/payload"
unzip -q "$SRC_ZIP" installer_manifest.json LICENSE_FAN_DUB.txt "patches/*" -d "$WORK/payload"

GOROOT="$(go env GOROOT)"
GO_LIC="$GOROOT/LICENSE"
if [ ! -f "$GO_LIC" ]; then GO_LIC="$(dirname "$GOROOT")/LICENSE"; fi
if [ ! -f "$GO_LIC" ]; then GO_LIC="/usr/share/doc/golang-$(basename "$GOROOT" | sed 's/^go-//')-src/copyright"; fi

if [ "$PLATFORM" = "mac" ]; then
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

    STAGE="$WORK/stage"
    APP="$STAGE/Hades — DUBBVOICE.app"
    MACOS="$APP/Contents/MacOS"
    RES="$APP/Contents/Resources"
    mkdir -p "$MACOS" "$RES"

    cp "$WORK/DUBBVOICE" "$MACOS/DUBBVOICE"
    cp "$WORK/dub-core" "$MACOS/dub-core"
    cp "$WORK/payload/installer_manifest.json" "$RES/"
    cp "$WORK/payload/LICENSE_FAN_DUB.txt" "$RES/"
    cp -R "$WORK/payload/patches" "$RES/patches"
    cp "$AVATAR" "$RES/voxy_avatar.png"
    cp "$GO_LIC" "$RES/LICENSE_GO.txt"

    "$PY" - "$APP/Contents/Info.plist" <<'PY'
import plistlib, sys
with open(sys.argv[1], "wb") as f:
    plistlib.dump(dict(
        CFBundleExecutable="DUBBVOICE",
        CFBundleName="Hades — DUBBVOICE",
        CFBundleDisplayName="Hades — DUBBVOICE",
        CFBundleIdentifier="ru.dubbvoice.hades.installer",
        CFBundlePackageType="APPL",
        CFBundleVersion="1.0",
        CFBundleShortVersionString="1.0",
        LSMinimumSystemVersion="13.0",
        NSHighResolutionCapable=True,
    ), f)
PY

    cat > "$STAGE/README.txt" <<'EOF'
Hades — Русская озвучка DUBBVOICE 1.0 для macOS

Как установить:
1. Закройте Hades и дождитесь завершения обновлений в Steam.
2. Откройте «Hades — DUBBVOICE.app».
   Если macOS блокирует запуск неподписанного приложения:
   нажмите правой кнопкой по приложению -> «Открыть», либо в
   «Системные настройки» -> «Конфиденциальность и безопасность» -> «Всё равно открыть».
3. Установщик автоматически найдёт папку Hades в Steam. При необходимости укажите папку игры или Hades.app вручную.
4. Нажмите «Установить озвучку». Оригинальные файлы сохранятся в _RuDubBackup.

Как вернуть оригинал:
Откройте «Hades — DUBBVOICE.app» и нажмите «Вернуть оригинал».

https://dubbvoice.ru/projects/hades/
EOF

    codesign -f -s - --identifier ru.dubbvoice.hades.installer.core "$MACOS/dub-core"
    codesign -f -s - --identifier ru.dubbvoice.hades.installer "$APP"
    codesign --verify --deep --strict "$APP"

    OUT_DMG="$OUT_DIR/Hades_RuDub_macOS_DUBBVOICE_v1.0.dmg"
    TMP_DMG="$WORK/Hades_macOS.dmg"
    hdiutil create -volname "Hades — DUBBVOICE" -srcfolder "$STAGE" -ov -format UDZO "$TMP_DMG" >/dev/null
    hdiutil verify "$TMP_DMG" >/dev/null
    if [ -e "$OUT_DMG" ]; then /usr/bin/trash "$OUT_DMG"; fi
    mv "$TMP_DMG" "$OUT_DMG"
    echo "OK: $(basename "$OUT_DMG") | $(stat -f '%z' "$OUT_DMG") bytes | sha256=$(shasum -a 256 "$OUT_DMG" | awk '{print $1}')"
else
    echo "==> Compiling Linux x86_64 dub-core + GTK3 UI..."
    FOLDER="Hades_RuDub_SteamDeck_DUBBVOICE_v1.0"
    STAGE="$WORK/$FOLDER"
    mkdir -p "$STAGE"
    (cd "$HERE" && GOOS=linux GOARCH=amd64 CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags="-s -w" -o "$STAGE/dub-core" .)
    gcc -O2 -Wall -Werror -o "$STAGE/Hades-RuDub" "$HERE/ui/deck.c" $(pkg-config --cflags --libs gtk+-3.0)
    chmod 755 "$STAGE/dub-core" "$STAGE/Hades-RuDub"
    cp "$WORK/payload/installer_manifest.json" "$STAGE/"
    cp "$WORK/payload/LICENSE_FAN_DUB.txt" "$STAGE/"
    cp -R "$WORK/payload/patches" "$STAGE/patches"
    cp "$AVATAR" "$STAGE/voxy_avatar.png"
    cp "$GO_LIC" "$STAGE/LICENSE_GO.txt"

    cat > "$STAGE/README.txt" <<'EOF'
Hades — Русская озвучка DUBBVOICE 1.0 для Steam Deck

Как установить:
1. Закройте Hades и дождитесь завершения обновлений в Steam.
2. В режиме рабочего стола распакуйте весь архив в «Загрузки».
3. Откройте папку и запустите «Hades-RuDub» (или в консоли: ./dub-core install "/путь/к/Hades").
4. Нажмите «Установить озвучку». Оригинальные файлы сохранятся в _RuDubBackup.

Как вернуть оригинал:
Запустите «Hades-RuDub» и нажмите «Вернуть оригинал».

https://dubbvoice.ru/projects/hades/
EOF

    OUT_TGZ="$OUT_DIR/${FOLDER}.tar.gz"
    TMP_TGZ="$WORK/${FOLDER}.tar.gz"
    # Patches are already VCDIFF-compressed (~876 MB VO.fsb.vcdiff), so gzip -1 is fast and clean.
    tar -C "$WORK" -cf - "$FOLDER" | gzip -1 > "$TMP_TGZ"
    mv "$TMP_TGZ" "$OUT_TGZ"
    echo "OK: $(basename "$OUT_TGZ") | $(stat -c '%s' "$OUT_TGZ") bytes | sha256=$(sha256sum "$OUT_TGZ" | awk '{print $1}')"
fi
