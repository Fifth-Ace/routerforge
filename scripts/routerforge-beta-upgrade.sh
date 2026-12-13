#!/bin/sh
# One-time in-place Core upgrade for the broken Beta 1 App Center.
set -eu

case "${1:-2}" in
    2) release=1.1.0-beta.2 ;;
    3) release=1.1.0-beta.3 ;;
    *) echo "Usage: sh $0 [2|3]" >&2; exit 1 ;;
esac

fail() { printf 'ERROR: %s\n' "$*" >&2; exit 1; }
OPKG=$(command -v opkg || true)
[ -n "$OPKG" ] || OPKG=/opt/bin/opkg
[ -x "$OPKG" ] || fail 'Entware opkg not found.'

core_version() {
    installed=$("$OPKG" list-installed) || return 1
    printf '%s\n' "$installed" | awk '$1 == "routerforge-core" {print $3; exit}'
}

before=$(core_version)
[ "$before" = '1.1.0~beta.1' ] || fail "This patch is for Beta 1 Core only. Installed: ${before:-none}. Use App Center for subsequent updates."

# Use the official immutable release's existing Core-only bootstrap. It detects
# Entware architecture and verifies the child and IPK digests before installing.
url="https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-v${release}/routerforge-beta-bootstrap.sh"
tmpbase=${TMPDIR:-/opt/tmp}
mkdir -p "$tmpbase"
tmp=$(mktemp -d "$tmpbase/routerforge-beta-upgrade.XXXXXX")
trap 'rm -rf "$tmp"' 0
trap 'exit 1' HUP INT TERM

printf '=== RouterForge Beta 1 -> %s / Core update ===\n' "$release"
if command -v curl >/dev/null 2>&1; then
    curl -q -fL --proto '=https' --proto-redir '=https' --connect-timeout 10 --max-time 120 -o "$tmp/bootstrap.sh" "$url"
elif [ -x /opt/bin/curl ]; then
    /opt/bin/curl -q -fL --proto '=https' --proto-redir '=https' --connect-timeout 10 --max-time 120 -o "$tmp/bootstrap.sh" "$url"
else
    fail 'curl not found.'
fi
ROUTERFORGE_OPKG="$OPKG" sh "$tmp/bootstrap.sh"
after=$(core_version)
[ -n "$after" ] && "$OPKG" compare-versions "$before" '<<' "$after" || fail "Core was not upgraded (installed: ${after:-none})."
printf '=== PASS / Core: %s -> %s ===\n' "$before" "$after"
printf '%s\n' 'Refresh the RouterForge web UI (Ctrl+F5), select Beta, check updates and update the remaining installed packages in App Center.'
