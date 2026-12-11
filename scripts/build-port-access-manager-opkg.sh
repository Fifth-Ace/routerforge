#!/bin/sh
set -eu
VERSION="${1:?version required}"
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
TARGET="${ROUTERFORGE_TARGET:-aarch64-3.10}"
. "$ROOT/scripts/target-env.sh"
routerforge_target_init "$TARGET"
DIST="$ROOT/dist"
ARCH="$RF_OPKG_ARCH"
PACKAGE=routerforge-port-access-manager
WORK="$DIST/${PACKAGE}-work"
OUTPUT="$DIST/${PACKAGE}_${VERSION}_${ARCH}.ipk"
mkdir -p "$DIST"
rm -rf "$WORK"
mkdir -p "$WORK/data/opt/bin" "$WORK/data/opt/etc/init.d" \
  "$WORK/data/opt/share/routerforge/modules/port-access-manager/ui" \
  "$WORK/data/opt/share/routerforge/modules/port-access-manager" \
  "$WORK/data/opt/share/licenses/$PACKAGE" "$WORK/control"
(
  cd "$ROOT"
  routerforge_go build -trimpath -ldflags="-s -w -X main.version=$VERSION" \
    -o "$WORK/data/opt/bin/$PACKAGE" ./modules/port-access-manager/runtime
)
chmod 0755 "$WORK/data/opt/bin/$PACKAGE"
# K3H: ship the watchdog binary, but do not start or arm it.
(
  cd "$ROOT"
  routerforge_go build -trimpath -ldflags="-s -w" \
    -o "$WORK/data/opt/bin/routerforge-port-access-watchdog" ./modules/port-access-manager/watchdog
)
chmod 0755 "$WORK/data/opt/bin/routerforge-port-access-watchdog"
sh "$ROOT/scripts/upx-pack.sh" "$TARGET" "$WORK/data/opt/bin/routerforge-port-access-watchdog"
test -x "$WORK/data/opt/bin/routerforge-port-access-watchdog"
sh "$ROOT/scripts/upx-pack.sh" "$TARGET" "$WORK/data/opt/bin/$PACKAGE"
cp "$ROOT/modules/port-access-manager/packaging/S95routerforge-port-access-manager" "$WORK/data/opt/etc/init.d/S95routerforge-port-access-manager"
chmod 0755 "$WORK/data/opt/etc/init.d/S95routerforge-port-access-manager"
# Svelte 5 compilation is CI/build-time only, never installed on the operator workstation.
FRONTEND="$ROOT/modules/port-access-manager/frontend"
command -v npm >/dev/null 2>&1 || { echo 'PORT_ACCESS_SVELTE_NPM_REQUIRED' >&2; exit 1; }
if [ ! -d "$FRONTEND/node_modules" ]; then
  (cd "$FRONTEND" && npm install --no-save --package-lock=false --ignore-scripts --no-audit --no-fund)
fi
(cd "$FRONTEND" && npm run build)
test -s "$FRONTEND/build/svelte-status.js"
for file in index.html module.css ui-rebuild.css compact-layout.css interaction.css workspace-layout.css antiscan-layout.css; do
  cp "$ROOT/modules/port-access-manager/frontend/$file" "$WORK/data/opt/share/routerforge/modules/port-access-manager/ui/$file"
done
# P7: complete native Port Access UI; no legacy DOM controllers may ship.
for legacy in app.js odin-ui.js operation-log.js engine-wizard.js config-editor.js ui-rebuild.js p39-compact.js p53-ux.js p54-workspace.js p55-antiscan.js; do
  test ! -e "$WORK/data/opt/share/routerforge/modules/port-access-manager/ui/$legacy"
done
cp "$FRONTEND/build/svelte-status.js" "$WORK/data/opt/share/routerforge/modules/port-access-manager/ui/svelte-status.js"
test -s "$WORK/data/opt/share/routerforge/modules/port-access-manager/ui/svelte-status.js"
# Operation log now belongs to the compiled Svelte bundle; fail if legacy controller ships.
test ! -e "$WORK/data/opt/share/routerforge/modules/port-access-manager/ui/operation-log.js"
# P4: the native Svelte bundle owns odin controls.
test ! -e "$WORK/data/opt/share/routerforge/modules/port-access-manager/ui/odin-ui.js"
# P5: engineering tabs, diagnostics, draft staging and access list are Svelte-owned.
test ! -e "$WORK/data/opt/share/routerforge/modules/port-access-manager/ui/app.js"
# P6: navigation and hero/status are compiled Svelte 5, never legacy controllers.
for legacy in p54-workspace.js p55-antiscan.js; do
  test ! -e "$WORK/data/opt/share/routerforge/modules/port-access-manager/ui/$legacy"
done
cp "$ROOT/modules/port-access-manager/packaging/odin-engine.sh" "$WORK/data/opt/share/routerforge/modules/port-access-manager/odin-engine.sh"
chmod 0755 "$WORK/data/opt/share/routerforge/modules/port-access-manager/odin-engine.sh"
cp "$ROOT/modules/port-access-manager/packaging/engine-gate.sh" "$WORK/data/opt/share/routerforge/modules/port-access-manager/engine-gate.sh"
chmod 0755 "$WORK/data/opt/share/routerforge/modules/port-access-manager/engine-gate.sh"
cat > "$WORK/data/opt/share/routerforge/modules/port-access-manager/manifest.json" <<MANIFEST
{
  "schema_version": 1,
  "id": "port-access-manager",
  "version": "$VERSION",
  "api_version": 1,
  "socket": "/opt/var/run/routerforge-port-access-manager.sock",
  "api_base": "/api/modules/port-access-manager",
  "ui_entry": "/api/modules/port-access-manager/ui/index.html",
  "mode": "managed-engine-control"
}
MANIFEST
cp "$ROOT/LICENSE" "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"
chmod 0644 "$WORK/data/opt/share/routerforge/modules/port-access-manager/manifest.json" "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"
cat > "$WORK/control/control" <<CONTROL
Package: $PACKAGE
Version: $VERSION
Section: admin
Priority: optional
Architecture: $ARCH
Depends: routerforge-core
Maintainer: Fifth-Ace
Source: https://github.com/Fifth-Ace/routerforge
Homepage: https://github.com/Fifth-Ace/routerforge
License: MIT
Description: RouterForge Port Access Manager with opt-in knockd/fwknopd deployment, odin and read-only diagnostics.
CONTROL
cp "$ROOT/modules/port-access-manager/packaging/postinst" "$WORK/control/postinst"
cp "$ROOT/modules/port-access-manager/packaging/prerm" "$WORK/control/prerm"
chmod 0755 "$WORK/control/postinst" "$WORK/control/prerm"
printf '2.0\n' > "$WORK/debian-binary"
(cd "$WORK/data" && tar --owner=0 --group=0 --numeric-owner -czf "$WORK/data.tar.gz" .)
(cd "$WORK/control" && tar --owner=0 --group=0 --numeric-owner -czf "$WORK/control.tar.gz" .)
rm -f "$OUTPUT"
(cd "$WORK" && tar --owner=0 --group=0 --numeric-owner -czf "$OUTPUT" ./debian-binary ./control.tar.gz ./data.tar.gz)
printf '%s\n' "$OUTPUT"
