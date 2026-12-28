#!/bin/sh
set -eu

VERSION="${1:-0.1.0}"
RELEASE="${2:-}"
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
TARGET="${ROUTERFORGE_TARGET:-aarch64-3.10}"
. "$ROOT/scripts/target-env.sh"
routerforge_target_init "$TARGET"

DIST="$ROOT/dist"
WORK="$DIST/opkg-work"
ARCH="$RF_OPKG_ARCH"
CHANNEL="${ROUTERFORGE_CHANNEL:-beta}"

PKG_VERSION="$VERSION"
if [ -n "$RELEASE" ]; then
    PKG_VERSION="${VERSION}-${RELEASE}"
fi
PKGFILE="routerforge-core_${PKG_VERSION}_${ARCH}.ipk"

if [ ! -f "$ROOT/components/core/frontend/build/index.html" ]; then
    sh "$ROOT/scripts/build-frontend.sh"
fi
# Core is the single owner of the versioned UI design system.
test -s "$ROOT/components/core/frontend/build/design-system/routerforge-v1.css" || { echo "CORE_DESIGN_SYSTEM_V1_MISSING" >&2; exit 1; }

rm -rf "$WORK"
mkdir -p "$DIST" "$WORK/data/opt/bin" "$WORK/data/opt/etc/init.d" \
    "$WORK/data/opt/etc/routerforge" "$WORK/data/opt/share/licenses/routerforge-core" "$WORK/control"

# Module ABI v1 boundary: Core is built from an explicit platform source list.
# DNS capture/discovery/control sources are intentionally absent, so changing
# routerforge-dns cannot silently change the Core binary.
CORE_SOURCES="
main.go
core_log.go
core_keenetic_settings.go
native_gateway.go
core_logging_settings.go
core_logging_linux.go
web.go
dashboard_settings.go
web_probe.go
web_discovery.go
web_discovery_probe.go
web_discovery_catalog.go
admin_proxy.go
module_proxy.go
network_tools_module.go
network_devices.go
auth.go
auth_crypt.go
catalog.go
dns_router_catalog_runtime.go
dns_router_upgrade_args.go
port_access_catalog.go
crowdsec_catalog.go
module_lifecycle.go
official_script.go
local_script.go
catalog_ecosystem.go
catalog_official_script_overrides.go
marketplace_install.go
server_manager_runtime_cleanup_linux.go
marketplace_install_http.go
app_center_entware.go
app_center_jobs.go
app_transactions_linux.go
user_app_sources.go
unmanaged_github_release.go
core_platform.go
core_telemetry.go
telemetry_api.go
platform_events.go
platform_event_producers.go
alert_delivery.go
dns_alert_source.go
incident_history.go
legacy_alert_rules.go
managed_alerts.go
automation.go
automation_recovery.go
tls_monitor.go
dns_tls_preview.go
doctor_alerts.go
doctor_local.go
foundation.go
foundation_binding_native.go
foundation_bindings.go
foundation_consumers.go
foundation_metrics.go
foundation_native.go
foundation_observer.go
device_events.go
core_platform_storage_linux.go
profiling.go
routerforge_registry.go
routerforge_release.go
server_manager_catalog.go
server_manager_local_access.go
release_notes_remote.go
live_service.go
frontend_assets_embed.go
"

(
    cd "$ROOT/components/core"
    # Keep the explicit ABI boundary, but reject drift against Go's actual
    # target-specific production file set (excluding tests and inactive tags).
    selected="$(routerforge_go list -tags embed_frontend -f '{{range .GoFiles}}{{println .}}{{end}}' .)"
    selected="$(printf '%s\n' "$selected" | LC_ALL=C sort)"
    declared="$(printf '%s\n' "$CORE_SOURCES" | sed '/^$/d' | LC_ALL=C sort)"
    if [ "$selected" != "$declared" ]; then
        printf '%s\n' 'CORE_SOURCE_MANIFEST_MISMATCH' 'Declared:' "$declared" 'Go selected:' "$selected" >&2
        exit 1
    fi
    echo 'CORE_SOURCE_MANIFEST_GATE=PASS'
    # shellcheck disable=SC2086
    routerforge_go build \
        -tags embed_frontend \
        -trimpath \
        -ldflags="-s -w -X main.version=$PKG_VERSION -X main.releaseChannel=$CHANNEL -X main.releaseTarget=$TARGET" \
        -o "$WORK/data/opt/bin/routerforge" $CORE_SOURCES
)

# The independent executor is Dev ARM64 and Beta multiarch. A separate process name keeps
# Core's existing init stop action from targeting its own package worker.
if { [ "$CHANNEL" = beta ] && printf '%s\n' "$PKG_VERSION" | grep -Eq '^[1-9][0-9]*\.[0-9]+\.[0-9]+~beta\.[1-9][0-9]*$'; } || { [ "$CHANNEL" = dev ] && [ "$TARGET" = aarch64-3.10 ]; }; then
    (cd "$ROOT" && routerforge_go build -trimpath \
        -ldflags="-s -w -X main.version=$PKG_VERSION" \
        -o "$WORK/data/opt/bin/rf-app-worker" ./components/app-worker)
    chmod 0755 "$WORK/data/opt/bin/rf-app-worker"
    sh "$ROOT/scripts/upx-pack.sh" "$TARGET" "$WORK/data/opt/bin/rf-app-worker"
fi
chmod 0755 "$WORK/data/opt/bin/routerforge"
sh "$ROOT/scripts/upx-pack.sh" "$TARGET" "$WORK/data/opt/bin/routerforge"
cp "$ROOT/components/core/packaging/S90routerforge" "$WORK/data/opt/etc/init.d/S90routerforge"
chmod 0755 "$WORK/data/opt/etc/init.d/S90routerforge"
: > "$WORK/data/opt/etc/routerforge/package-management.enabled"
: > "$WORK/data/opt/etc/routerforge/module-abi-v1"
chmod 0644 "$WORK/data/opt/etc/routerforge/package-management.enabled" \
    "$WORK/data/opt/etc/routerforge/module-abi-v1"
cp "$ROOT/LICENSE" "$WORK/data/opt/share/licenses/routerforge-core/LICENSE"
cp "$ROOT/THIRD_PARTY_NOTICES.md" "$WORK/data/opt/share/licenses/routerforge-core/THIRD_PARTY_NOTICES.md"
chmod 0644 "$WORK/data/opt/share/licenses/routerforge-core/LICENSE" \
    "$WORK/data/opt/share/licenses/routerforge-core/THIRD_PARTY_NOTICES.md"

sed -e "s/@VERSION@/$PKG_VERSION/g" \
    -e "s/@ARCH@/$ARCH/g" \
    "$ROOT/components/core/packaging/control.template" > "$WORK/control/control"
cp "$ROOT/components/core/packaging/postinst" "$WORK/control/postinst"
cp "$ROOT/components/core/packaging/prerm" "$WORK/control/prerm"
cp "$ROOT/components/core/packaging/conffiles" "$WORK/control/conffiles"
chmod 0755 "$WORK/control/postinst" "$WORK/control/prerm"

printf '2.0\n' > "$WORK/debian-binary"
(cd "$WORK/data" && tar --owner=0 --group=0 --numeric-owner -czf "$WORK/data.tar.gz" .)
(cd "$WORK/control" && tar --owner=0 --group=0 --numeric-owner -czf "$WORK/control.tar.gz" .)

rm -f "$DIST/$PKGFILE"
(cd "$WORK" && tar --owner=0 --group=0 --numeric-owner -czf "$DIST/$PKGFILE" \
    ./debian-binary ./control.tar.gz ./data.tar.gz)

printf '%s\n' "$DIST/$PKGFILE"
