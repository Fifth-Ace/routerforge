#!/bin/sh
# One-time in-place Core upgrade for the broken Beta 1 App Center.
set -eu
umask 077

case "${1:-latest}" in
    latest) release=routerforge-beta; catalog=1 ;;
    2) release=routerforge-v1.1.0-beta.2; catalog=0 ;;
    3) release=routerforge-v1.1.0-beta.3; catalog=0 ;;
    *) echo "Usage: sh $0 [latest|2|3]" >&2; exit 1 ;;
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

# Use the release's official architecture dispatcher and SHA-verified Core IPK.
# The catalogue action selects the same rolling Beta release as App Center.
url="https://github.com/Fifth-Ace/routerforge/releases/download/${release}/routerforge-beta-bootstrap.sh"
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
elif command -v wget >/dev/null 2>&1; then
    wget -T 30 -O "$tmp/bootstrap.sh" "$url"
else
    fail 'curl/wget not found.'
fi

if [ "$catalog" = 1 ]; then
    # The old Core holds the normal package mutation lease while this action
    # runs. Its postinst restarts Core: never keep writing to the old Go pipe
    # during installation. Keep the output on disk and let OPKG finish normally.
    state=${ROUTERFORGE_UPGRADE_STATE_DIR:-/opt/var/lib/routerforge/beta-upgrade}
    mkdir -p "$state"
    rm -f "$state/completed"
    printf '%s\n' 'Core will restart. Refresh the browser after the update.'
    printf 'Log: %s/upgrade.log\n' "$state"
    exec >"$state/upgrade.log" 2>&1
    # The catalogue description discloses degraded MIPS operation before the
    # user confirms. The existing bootstrap still rejects blocked hardware.
    export ROUTERFORGE_MIPS_ALLOW_DEGRADED=1
fi

ROUTERFORGE_OPKG="$OPKG" sh "$tmp/bootstrap.sh"
after=$(core_version)
[ -n "$after" ] && "$OPKG" compare-versions "$before" '<<' "$after" || fail "Core was not upgraded (installed: ${after:-none})."
if [ "$catalog" = 1 ]; then
    # The bootstrap checks health; also make sure the running Core is the
    # newly installed version before advertising the repair as completed.
    health_url=http://127.0.0.1:2233/api/health
    if command -v curl >/dev/null 2>&1; then
        health=$(curl -q --noproxy '*' -fsS --max-time 5 "$health_url")
    elif [ -x /opt/bin/curl ]; then
        health=$(/opt/bin/curl -q --noproxy '*' -fsS --max-time 5 "$health_url")
    else
        health=$(wget -q -T 5 -O - "$health_url")
    fi
    printf '%s\n' "$health" | grep -Fq "\"version\":\"$after\"" || fail "Core has not restarted into $after."
    printf '%s\n' "$after" > "$state/completed"
fi
printf '=== PASS / Core: %s -> %s ===\n' "$before" "$after"
printf '%s\n' 'Refresh the RouterForge web UI (Ctrl+F5), select Beta, check updates and update the remaining installed packages in App Center.'
