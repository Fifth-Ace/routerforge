#!/bin/sh
set -eu

ID="${1:?module id required}"
VERSION="${2:?version required}"
ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
TARGET="${ROUTERFORGE_TARGET:-aarch64-3.10}"
. "$ROOT/scripts/target-env.sh"
routerforge_target_init "$TARGET"

DIST="$ROOT/dist"
ARCH="$RF_OPKG_ARCH"

mkdir -p "$DIST"

build_dns() {
    PACKAGE="routerforge-dns"
    WORK="$DIST/${PACKAGE}-channel-work"
    PKGFILE="${PACKAGE}_${VERSION}_${ARCH}.ipk"
    UI_BUILD="$ROOT/modules/dns/frontend/build"
    [ -f "$UI_BUILD/index.html" ] || sh "$ROOT/scripts/build-dns-frontend.sh"

    rm -rf "$WORK"
    mkdir -p "$WORK/data/opt/bin" "$WORK/data/opt/etc/init.d" \
        "$WORK/data/opt/etc/routerforge" "$WORK/data/opt/share/routerforge/modules/dns/ui" \
        "$WORK/data/opt/share/licenses/$PACKAGE" "$WORK/control"

    DNS_SOURCES="
    dns_module_main.go
    dns_boot_readiness.go
    dns_boot_state.go
    dns_module_server.go
    dns_control.go
    dns_mutation_safety.go
    dns_presets.go
    dns_rci.go
    dns_policy.go
    dns_policy_store.go
    dns_policy_activation.go
    dns_policy_adapter.go
    dns_policy_runtime_keenetic.go
    dns_policy_egress.go
    dns_policy_egress_linux.go
    dns_policy_egress_smoke_linux.go
    dns_policy_shadow.go
    dns_policy_shadow_linux.go
    dns_policy_shadow_smoke_linux.go
    dns_policy_shadow_persisted.go
    dns_policy_shadow_persisted_linux.go
    dns_policy_takeover.go
    dns_policy_takeover_linux.go
    dns_policy_activation_acceptance_linux.go
    dns_policy_ingress.go
    dns_policy_ingress_linux.go
    dns_policy_ingress_smoke_linux.go
    capture_linux.go
    client_capture_linux.go
    packet_filter.go
    packet_filter_linux.go
    client_registry.go
    clients_stats.go
    compact_events.go
    diagnostics.go
    benchmark.go
    discovery.go
    dns.go
    dns_info.go
    dns_ndmc_exec.go
    health.go
    logger.go
    model.go
    plain_dns.go
    plain_dns_nameserver.go
    routing_discovery.go
    stats.go
    system_info.go
    "
    (
      cd "$ROOT/modules/dns/runtime"
      # Explicit source list is the DNS side of Module ABI v1.
      # shellcheck disable=SC2086
      routerforge_go build -trimpath \
          -tags routerforge_dns_module \
          -ldflags="-s -w -X main.version=$VERSION" \
          -o "$WORK/data/opt/bin/routerforge-dns" $DNS_SOURCES
    )
    chmod 0755 "$WORK/data/opt/bin/routerforge-dns"
    sh "$ROOT/scripts/upx-pack.sh" "$TARGET" "$WORK/data/opt/bin/routerforge-dns"
    cp "$ROOT/modules/dns/packaging/S91routerforge-dns" "$WORK/data/opt/etc/init.d/S91routerforge-dns"
    chmod 0755 "$WORK/data/opt/etc/init.d/S91routerforge-dns"
    cp -R "$UI_BUILD"/. "$WORK/data/opt/share/routerforge/modules/dns/ui/"
    : > "$WORK/data/opt/etc/routerforge/dns.enabled"
    cat > "$WORK/data/opt/share/routerforge/modules/dns/manifest.json" <<MANIFEST
{
  "schema_version": 1,
  "id": "dns",
  "version": "$VERSION",
  "api_version": 1,
  "socket": "/opt/var/run/routerforge-dns.sock",
  "api_base": "/api/modules/dns",
  "ui_entry": "/api/modules/dns/ui/index.html"
}
MANIFEST
    cp "$ROOT/LICENSE" "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"
    chmod 0644 "$WORK/data/opt/etc/routerforge/dns.enabled" \
        "$WORK/data/opt/share/routerforge/modules/dns/manifest.json" \
        "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"

    cat > "$WORK/control/control" <<CONTROL
Package: $PACKAGE
Version: $VERSION
Section: net
Priority: optional
Architecture: $ARCH
Depends: routerforge-core
Maintainer: Fifth-Ace
Source: https://github.com/Fifth-Ace/routerforge
Homepage: https://github.com/Fifth-Ace/routerforge
License: MIT
Description: RouterForge DNS runtime: observability, resolver control, native multi-domain rules and transactional RCI rollback.
CONTROL
    cp "$ROOT/modules/dns/packaging/postinst" "$WORK/control/postinst"
    cp "$ROOT/modules/dns/packaging/prerm" "$WORK/control/prerm"
    chmod 0755 "$WORK/control/postinst" "$WORK/control/prerm"
    pack_ipk "$WORK" "$DIST/$PKGFILE"
}


build_monitoring() {
    PACKAGE="routerforge-monitoring"
    WORK="$DIST/${PACKAGE}-channel-work"
    PKGFILE="${PACKAGE}_${VERSION}_${ARCH}.ipk"
    UI_BUILD="$ROOT/modules/monitoring/frontend/build"
    [ -f "$UI_BUILD/index.html" ] || sh "$ROOT/scripts/build-monitoring-frontend.sh"

    rm -rf "$WORK"
    mkdir -p "$WORK/data/opt/bin" "$WORK/data/opt/etc/init.d" \
        "$WORK/data/opt/share/routerforge/modules/monitoring/ui" \
        "$WORK/data/opt/share/routerforge/modules/monitoring" \
        "$WORK/data/opt/share/licenses/$PACKAGE" "$WORK/control"

    (
      cd "$ROOT"
      routerforge_go build -trimpath \
          -ldflags="-s -w -X main.version=$VERSION" \
          -o "$WORK/data/opt/bin/routerforge-monitoring" ./modules/monitoring-runtime
    )
    chmod 0755 "$WORK/data/opt/bin/routerforge-monitoring"
    sh "$ROOT/scripts/upx-pack.sh" "$TARGET" "$WORK/data/opt/bin/routerforge-monitoring"
    cp "$ROOT/modules/monitoring-runtime/packaging/S92routerforge-monitoring" "$WORK/data/opt/etc/init.d/S92routerforge-monitoring"
    chmod 0755 "$WORK/data/opt/etc/init.d/S92routerforge-monitoring"
    cp -R "$UI_BUILD"/. "$WORK/data/opt/share/routerforge/modules/monitoring/ui/"

    cat > "$WORK/data/opt/share/routerforge/modules/monitoring/manifest.json" <<MANIFEST
{
  "schema_version": 1,
  "id": "monitoring",
  "version": "$VERSION",
  "api_version": 1,
  "socket": "/opt/var/run/routerforge-monitoring.sock",
  "api_base": "/api/modules/monitoring",
  "ui_entry": "/api/modules/monitoring/ui/index.html",
  "compatibility_api": ["system", "thermal", "storage", "network"]
}
MANIFEST

    cp "$ROOT/LICENSE" "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"
    chmod 0644 "$WORK/data/opt/share/routerforge/modules/monitoring/manifest.json" \
        "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"

    cat > "$WORK/control/control" <<CONTROL
Package: $PACKAGE
Version: $VERSION
Section: admin
Priority: optional
Architecture: $ARCH
Depends: routerforge-core
Provides: routerforge-system, routerforge-thermal, routerforge-storage, routerforge-network, dns-monitor-system, dns-monitor-thermal, dns-monitor-storage, dns-monitor-network
Conflicts: routerforge-system, routerforge-thermal, routerforge-storage, routerforge-network, dns-monitor-system, dns-monitor-thermal, dns-monitor-storage, dns-monitor-network
Replaces: routerforge-system, routerforge-thermal, routerforge-storage, routerforge-network, dns-monitor-system, dns-monitor-thermal, dns-monitor-storage, dns-monitor-network
Maintainer: Fifth-Ace
Source: https://github.com/Fifth-Ace/routerforge
Homepage: https://github.com/Fifth-Ace/routerforge
License: MIT
Description: RouterForge consolidated read-only system, thermal, storage and network monitoring runtime.
CONTROL
    cp "$ROOT/modules/monitoring-runtime/packaging/standalone-postinst" "$WORK/control/postinst"
    cp "$ROOT/modules/monitoring-runtime/packaging/standalone-prerm" "$WORK/control/prerm"
    chmod 0755 "$WORK/control/postinst" "$WORK/control/prerm"
    pack_ipk "$WORK" "$DIST/$PKGFILE"
}
build_nfqws_manager() {
    PACKAGE="routerforge-nfqws-manager"
    WORK="$DIST/${PACKAGE}-channel-work"
    PKGFILE="${PACKAGE}_${VERSION}_${ARCH}.ipk"
    UI="$ROOT/modules/nfqws-manager/frontend"

    rm -rf "$WORK"
    mkdir -p "$WORK/data/opt/bin" "$WORK/data/opt/etc/init.d" \
        "$WORK/data/opt/share/routerforge/modules/nfqws-manager/ui" \
        "$WORK/data/opt/share/routerforge/modules/nfqws-manager" \
        "$WORK/data/opt/share/licenses/$PACKAGE" "$WORK/control"

    (
      cd "$ROOT"
      routerforge_go build -trimpath \
          -ldflags="-s -w -X main.version=$VERSION" \
          -o "$WORK/data/opt/bin/routerforge-nfqws-manager" ./modules/nfqws-manager-runtime
    )
    chmod 0755 "$WORK/data/opt/bin/routerforge-nfqws-manager"
    sh "$ROOT/scripts/upx-pack.sh" "$TARGET" "$WORK/data/opt/bin/routerforge-nfqws-manager"
    cp "$ROOT/modules/nfqws-manager-runtime/packaging/S96routerforge-nfqws-manager" "$WORK/data/opt/etc/init.d/S96routerforge-nfqws-manager"
    chmod 0755 "$WORK/data/opt/etc/init.d/S96routerforge-nfqws-manager"
    # NFQWS source is Svelte 5. Dependencies and bundle are built locally in CI
    # and NEVER downloaded or installed on Keenetic.
    [ -s "$UI/package-lock.json" ] || { echo NFQWS_SVELTE_LOCKFILE_REQUIRED >&2; exit 1; }
    (cd "$UI" && npm ci --ignore-scripts --no-audit --no-fund && npm run build)
    test -s "$UI/build/svelte-mode.js"
    for file in index.html module.css; do
        cp "$UI/$file" "$WORK/data/opt/share/routerforge/modules/nfqws-manager/ui/$file"
    done
    cp "$UI/build/svelte-mode.js" "$WORK/data/opt/share/routerforge/modules/nfqws-manager/ui/svelte-mode.js"
    test -s "$WORK/data/opt/share/routerforge/modules/nfqws-manager/ui/svelte-mode.js"

    cat > "$WORK/data/opt/share/routerforge/modules/nfqws-manager/manifest.json" <<MANIFEST
{
  "schema_version": 1,
  "id": "nfqws-manager",
  "version": "$VERSION",
  "api_version": 1,
  "socket": "/opt/var/run/routerforge-nfqws-manager.sock",
  "api_base": "/api/modules/nfqws-manager",
  "ui_entry": "/api/modules/nfqws-manager/ui/index.html"
}
MANIFEST

    cp "$ROOT/LICENSE" "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"
    chmod 0644 "$WORK/data/opt/share/routerforge/modules/nfqws-manager/manifest.json" \
        "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"

    cat > "$WORK/control/control" <<CONTROL
Package: $PACKAGE
Version: $VERSION
Section: net
Priority: optional
Architecture: $ARCH
Depends: routerforge-core, tcpdump
Maintainer: Fifth-Ace
Source: https://github.com/Fifth-Ace/routerforge
Homepage: https://github.com/Fifth-Ace/routerforge
License: MIT
Description: Optional RouterForge integration manager for an existing nfqws2-keenetic runtime.
CONTROL
    cp "$ROOT/modules/nfqws-manager-runtime/packaging/postinst" "$WORK/control/postinst"
    cp "$ROOT/modules/nfqws-manager-runtime/packaging/prerm" "$WORK/control/prerm"
    chmod 0755 "$WORK/control/postinst" "$WORK/control/prerm"
    pack_ipk "$WORK" "$DIST/$PKGFILE"
}
build_antiscan_manager() {
    PACKAGE="routerforge-antiscan-manager"
    WORK="$DIST/${PACKAGE}-channel-work"
    PKGFILE="${PACKAGE}_${VERSION}_${ARCH}.ipk"
    UI="$ROOT/modules/antiscan-manager/frontend"

    rm -rf "$WORK"
    mkdir -p "$WORK/data/opt/bin" "$WORK/data/opt/etc/init.d" \
        "$WORK/data/opt/share/routerforge/modules/antiscan-manager/ui" \
        "$WORK/data/opt/share/routerforge/modules/antiscan-manager" \
        "$WORK/data/opt/share/licenses/$PACKAGE" "$WORK/control"

    (
      cd "$ROOT"
      routerforge_go build -trimpath \
          -ldflags="-s -w -X main.version=$VERSION" \
          -o "$WORK/data/opt/bin/routerforge-antiscan-manager" ./modules/antiscan-manager-runtime
    )
    chmod 0755 "$WORK/data/opt/bin/routerforge-antiscan-manager"
    sh "$ROOT/scripts/upx-pack.sh" "$TARGET" "$WORK/data/opt/bin/routerforge-antiscan-manager"
    cp "$ROOT/modules/antiscan-manager-runtime/packaging/S98routerforge-antiscan-manager" "$WORK/data/opt/etc/init.d/S98routerforge-antiscan-manager"
    chmod 0755 "$WORK/data/opt/etc/init.d/S98routerforge-antiscan-manager"

    sh "$ROOT/scripts/build-standalone-svelte-frontend.sh" antiscan-manager
    UI_BUILD="$UI/build"
    cp -R "$UI_BUILD"/. "$WORK/data/opt/share/routerforge/modules/antiscan-manager/ui/"
    python3 "$ROOT/scripts/verify-standalone-svelte-ui.py" --module antiscan-manager --dir "$WORK/data/opt/share/routerforge/modules/antiscan-manager/ui"

    cat > "$WORK/data/opt/share/routerforge/modules/antiscan-manager/manifest.json" <<MANIFEST
{
  "schema_version": 1,
  "id": "antiscan-manager",
  "version": "$VERSION",
  "api_version": 1,
  "socket": "/opt/var/run/routerforge-antiscan-manager.sock",
  "api_base": "/api/modules/antiscan-manager",
  "ui_entry": "/api/modules/antiscan-manager/ui/index.html",
  "mode": "guarded-control"
}
MANIFEST

    cp "$ROOT/LICENSE" "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"
    chmod 0644 "$WORK/data/opt/share/routerforge/modules/antiscan-manager/manifest.json" \
        "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"

    cat > "$WORK/control/control" <<CONTROL
Package: $PACKAGE
Version: $VERSION
Section: net
Priority: optional
Architecture: $ARCH
Depends: routerforge-core
Maintainer: Fifth-Ace
Source: https://github.com/Fifth-Ace/routerforge
Homepage: https://github.com/Fifth-Ace/routerforge
License: MIT
Description: RouterForge guarded management and diagnostic workspace for an existing dimon27254/antiscan installation.
CONTROL
    cp "$ROOT/modules/antiscan-manager-runtime/packaging/postinst" "$WORK/control/postinst"
    cp "$ROOT/modules/antiscan-manager-runtime/packaging/prerm" "$WORK/control/prerm"
    chmod 0755 "$WORK/control/postinst" "$WORK/control/prerm"
    pack_ipk "$WORK" "$DIST/$PKGFILE"
}
build_server_manager() {
    PACKAGE=routerforge-server-manager
    WORK="$DIST/${PACKAGE}-channel-work"
    PKGFILE="${PACKAGE}_${VERSION}_${ARCH}.ipk"
    rm -rf "$WORK"
    mkdir -p "$WORK/data/opt/bin" "$WORK/data/opt/etc/init.d" \
        "$WORK/data/opt/share/routerforge/modules/server-manager" \
        "$WORK/data/opt/share/licenses/$PACKAGE" "$WORK/control"
    (cd "$ROOT/modules/server-manager/runtime"
        unset GOROOT
        export GOTOOLCHAIN=go1.27.5 GOWORK=off GOENV=off
        SDK_ROOT="$(go env GOROOT)"
        test -x "$SDK_ROOT/bin/go"
        export GOROOT="$SDK_ROOT" PATH="$SDK_ROOT/bin:$PATH" GOTOOLCHAIN=local
        printf 'W45B_SEC_SDK: %s\n' "$SDK_ROOT"
        test "$(command -v go)" = "$SDK_ROOT/bin/go"
        test "$(go env GOVERSION)" = go1.27.5
        before="$(sha256sum go.mod go.sum)"
        printf '%s\n' 'SERVER_MANAGER_BUILD: DOWNLOAD PINNED LICENSE SOURCES'
        go mod download golang.org/x/crypto golang.org/x/sys github.com/pkg/sftp github.com/kr/fs
        test "$before" = "$(sha256sum go.mod go.sum)" || { echo 'SERVER_MANAGER_LOCKFILE_CHANGED' >&2; exit 1; }
        printf 'SERVER_MANAGER_BUILD: COMPILE / %s\n' "$RF_TARGET"
        routerforge_go build -mod=readonly -trimpath \
            -ldflags="-s -w -X main.version=$VERSION" \
            -o "$WORK/data/opt/bin/$PACKAGE" .
        info="$(go version -m "$WORK/data/opt/bin/$PACKAGE")"
        printf '%s\n' "$info"
        printf '%s\n' "$info" | awk 'NR==1 && $NF=="go1.27.5" {ok=1} END {exit !ok}' || { echo 'SERVER_MANAGER_BINARY_GO_MISMATCH' >&2; exit 1; }
        printf '%s\n' "$info" | awk '$1=="dep" && $2=="golang.org/x/crypto" && $3=="v0.60.0" {ok=1} END {exit !ok}' || { echo 'SERVER_MANAGER_BINARY_CRYPTO_MISMATCH' >&2; exit 1; }
        printf '%s\n' "$info" | awk '$1=="dep" && $2=="github.com/pkg/sftp" && $3=="v1.13.13" {ok=1} END {exit !ok}' || { echo 'SERVER_MANAGER_BINARY_SFTP_MISMATCH' >&2; exit 1; }
        for dep in github.com/pkg/sftp github.com/kr/fs; do
            dir="$(go list -mod=readonly -m -f '{{.Dir}}' "$dep")"
            case "$dep" in github.com/pkg/sftp) license=PKG-SFTP-LICENSE;; github.com/kr/fs) license=KR-FS-LICENSE;; esac
            test -n "$dir" && test -f "$dir/LICENSE" || { echo "SERVER_MANAGER_LICENSE_MISSING: $dep" >&2; exit 1; }
            cmp "$dir/LICENSE" "$ROOT/modules/server-manager/packaging/$license" || { echo "SERVER_MANAGER_LICENSE_MISMATCH: $dep" >&2; exit 1; }
        done
        for dep in crypto sys; do
            dir="$(go list -mod=readonly -m -f '{{.Dir}}' "golang.org/x/$dep")"
            printf 'SERVER_MANAGER_BUILD: LICENSE / %s / %s\n' "$dep" "$dir"
            test -n "$dir" && test -f "$dir/LICENSE" || { echo "SERVER_MANAGER_LICENSE_MISSING: $dep" >&2; exit 1; }
            case "$dep" in crypto) license=X-CRYPTO-LICENSE;; sys) license=X-SYS-LICENSE;; esac
            cmp "$dir/LICENSE" "$ROOT/modules/server-manager/packaging/$license" || { echo "SERVER_MANAGER_LICENSE_MISMATCH: $dep" >&2; exit 1; }
        done
        test "$before" = "$(sha256sum go.mod go.sum)" || { echo 'SERVER_MANAGER_LOCKFILE_CHANGED' >&2; exit 1; }
        printf '%s\n' 'SERVER_MANAGER_BUILD: TOOLCHAIN / DEPENDENCIES / LICENSES PASS')
    chmod 0755 "$WORK/data/opt/bin/$PACKAGE"
    sh "$ROOT/scripts/upx-pack.sh" "$TARGET" "$WORK/data/opt/bin/$PACKAGE"
    cp "$ROOT/modules/server-manager/packaging/S99routerforge-server-manager" "$WORK/data/opt/etc/init.d/"
    chmod 0755 "$WORK/data/opt/etc/init.d/S99routerforge-server-manager"
    mkdir -p "$WORK/data/opt/share/routerforge/modules/server-manager/ui"
    sh "$ROOT/scripts/build-standalone-svelte-frontend.sh" server-manager
    UI_BUILD="$ROOT/modules/server-manager/frontend/build"
    cp -R "$UI_BUILD"/. "$WORK/data/opt/share/routerforge/modules/server-manager/ui/"
    python3 "$ROOT/scripts/verify-standalone-svelte-ui.py" --module server-manager --dir "$WORK/data/opt/share/routerforge/modules/server-manager/ui"
    cat > "$WORK/data/opt/share/routerforge/modules/server-manager/manifest.json" <<MANIFEST
{"schema_version":1,"id":"server-manager","version":"$VERSION","api_version":1,"socket":"/opt/var/run/routerforge-server-manager.sock","api_base":"/api/modules/server-manager","ui_entry":"/api/modules/server-manager/ui/index.html","mode":"catalog-read-only","lifecycle_version":2}
MANIFEST
    cp "$ROOT/LICENSE" "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"
    cp "$ROOT/modules/server-manager/packaging/X-CRYPTO-LICENSE" "$WORK/data/opt/share/licenses/$PACKAGE/X-CRYPTO-LICENSE"
    cp "$ROOT/modules/server-manager/packaging/X-SYS-LICENSE" "$WORK/data/opt/share/licenses/$PACKAGE/X-SYS-LICENSE"
    cp "$ROOT/modules/server-manager/packaging/PKG-SFTP-LICENSE" "$WORK/data/opt/share/licenses/$PACKAGE/PKG-SFTP-LICENSE"
    cp "$ROOT/modules/server-manager/packaging/KR-FS-LICENSE" "$WORK/data/opt/share/licenses/$PACKAGE/KR-FS-LICENSE"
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
Description: Optional RouterForge infrastructure catalogue and opt-in availability monitoring.
CONTROL
    cp "$ROOT/modules/server-manager/packaging/preinst" "$WORK/control/preinst"
    cp "$ROOT/modules/server-manager/packaging/postinst" "$WORK/control/postinst"
    cp "$ROOT/modules/server-manager/packaging/prerm" "$WORK/control/prerm"
    chmod 0755 "$WORK/control/preinst" "$WORK/control/postinst" "$WORK/control/prerm"
    pack_ipk "$WORK" "$DIST/$PKGFILE"
}

build_profiling() {
    PACKAGE="routerforge-profiling"; LEGACY="dns-monitor-profiling"
    WORK="$DIST/${PACKAGE}-channel-work"; PKGFILE="${PACKAGE}_${VERSION}_${ARCH}.ipk"
    rm -rf "$WORK"
    mkdir -p "$WORK/data/opt/etc/routerforge" "$WORK/data/opt/share/licenses/$PACKAGE" "$WORK/control"
    cp "$ROOT/modules/profiling/packaging/profiling.conf" "$WORK/data/opt/etc/routerforge/profiling.conf"
    : > "$WORK/data/opt/etc/routerforge/profiling.enabled"
    cp "$ROOT/LICENSE" "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"
    chmod 0644 "$WORK/data/opt/etc/routerforge/profiling.conf" "$WORK/data/opt/etc/routerforge/profiling.enabled" "$WORK/data/opt/share/licenses/$PACKAGE/LICENSE"
    cat > "$WORK/control/control" <<CONTROL
Package: $PACKAGE
Version: $VERSION
Section: admin
Priority: optional
Architecture: $ARCH
Depends: routerforge-core
Provides: $LEGACY
Conflicts: $LEGACY
Replaces: $LEGACY
Maintainer: Fifth-Ace
Source: https://github.com/Fifth-Ace/routerforge
Homepage: https://github.com/Fifth-Ace/routerforge
License: MIT
Description: Optional loopback-only pprof and slow-request logging for RouterForge Core.
CONTROL
    cp "$ROOT/modules/profiling/packaging/postinst" "$WORK/control/postinst"
    cp "$ROOT/modules/profiling/packaging/prerm" "$WORK/control/prerm"
    printf '/opt/etc/routerforge/profiling.conf\n' > "$WORK/control/conffiles"
    chmod 0755 "$WORK/control/postinst" "$WORK/control/prerm"
    pack_ipk "$WORK" "$DIST/$PKGFILE"
}

pack_ipk() {
    WORK="$1"; OUTPUT="$2"
    printf '2.0\n' > "$WORK/debian-binary"
    (cd "$WORK/data" && tar --owner=0 --group=0 --numeric-owner -czf "$WORK/data.tar.gz" .)
    (cd "$WORK/control" && tar --owner=0 --group=0 --numeric-owner -czf "$WORK/control.tar.gz" .)
    rm -f "$OUTPUT"
    (cd "$WORK" && tar --owner=0 --group=0 --numeric-owner -czf "$OUTPUT" ./debian-binary ./control.tar.gz ./data.tar.gz)
    printf '%s\n' "$OUTPUT"
}

case "$ID" in
    dns) build_dns ;;
    monitoring) build_monitoring ;;
    nfqws-manager) build_nfqws_manager ;;
    antiscan-manager) build_antiscan_manager ;;
    server-manager) build_server_manager ;;
    profiling) build_profiling ;;
    *) echo "unsupported RouterForge module id: $ID" >&2; exit 2 ;;
esac
