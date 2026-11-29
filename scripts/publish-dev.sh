#!/bin/sh
set -eu

ROOT="$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)"
cd "$ROOT"

TAG=routerforge-dev
TARGET=aarch64-3.10
BASE_CONFIG=release/channels/dev.json
BUILD_CONFIG=dist/routerforge-dev-build-config.json
CANDIDATE=dist/routerforge-dev-candidate-index.json
FINAL=dist/routerforge-dev-index.json
SUMS=dist/routerforge-dev-SHA256SUMS
BOOTSTRAP=dist/routerforge-dev-bootstrap.sh
CURRENT=/tmp/routerforge-dev-current-assets.txt

: "${GITHUB_SHA:?GITHUB_SHA is required}"
: "${GITHUB_REPOSITORY:?GITHUB_REPOSITORY is required}"
: "${GITHUB_RUN_NUMBER:?GITHUB_RUN_NUMBER is required}"
: "${ROUTERFORGE_UPX:=0}"

case "$GITHUB_RUN_NUMBER" in
    ''|*[!0-9]*)
        echo "GITHUB_RUN_NUMBER must be a positive integer." >&2
        exit 1
        ;;
esac

[ "$ROUTERFORGE_UPX" = "0" ] || {
    echo "Dev channel must use plain binaries (ROUTERFORGE_UPX=0)." >&2
    exit 1
}

SHORT_SHA="$(printf '%.12s' "$GITHUB_SHA")"
# Independent DEV build train. The leading 1 is a fixed opkg ordering anchor,
# NOT a RouterForge release number. CI build number is monotonic; SHA is identity.
VERSION="1~dev.r${GITHUB_RUN_NUMBER}.${SHORT_SHA}"
ASSET_VERSION="$(printf '%s' "$VERSION" | tr '~' '-')"

mkdir -p dist
rm -f "$BUILD_CONFIG" "$CANDIDATE" "$FINAL" "$SUMS" "$BOOTSTRAP" "$CURRENT"

python3 - "$BASE_CONFIG" "$BUILD_CONFIG" "$VERSION" <<'PY'
import json
import sys

source, output, version = sys.argv[1:4]

with open(source, "r", encoding="utf-8") as fh:
    doc = json.load(fh)

if doc.get("channel") != "dev":
    raise SystemExit("dev source config has wrong channel")

doc["release_version"] = version

for item in doc.get("components", []):
    item["version"] = version
    if item.get("id") != "routerforge-core":
        item["min_core_version"] = version

with open(output, "w", encoding="utf-8") as fh:
    json.dump(doc, fh, ensure_ascii=False, indent=2)
    fh.write("\n")
PY

echo "DEV_SOURCE_SHA=$GITHUB_SHA"
echo "DEV_VERSION=$VERSION"
echo "DEV_TARGET=$TARGET"
echo "DEV_COMPRESSION=none"

ROUTERFORGE_UPX=0 \
ROUTERFORGE_TARGET="$TARGET" \
python3 scripts/build_routerforge_channel.py \
    --config "$BUILD_CONFIG" \
    --dist dist \
    --target "$TARGET"

test -s "$CANDIDATE"
# W4.2D: older deployed workers admit only the original exact 11-set.
# Build and verify all 12, but keep the published index/bootstrap/assets on 11
# until the bridge Core and an offline-client recovery route are accepted.
python3 scripts/project-dev-bridge.py "$CANDIDATE" "$FINAL" "$GITHUB_SHA" "$VERSION"

python3 scripts/render_bootstrap.py \
    --channel dev \
    --final "$FINAL" \
    --output "$BOOTSTRAP"

sh -n "$BOOTSTRAP"

python3 - "$FINAL" "$SUMS" "$CURRENT" <<'PY'
import json
import sys

index_path, sums_path, current_path = sys.argv[1:4]

with open(index_path, "r", encoding="utf-8") as fh:
    doc = json.load(fh)

if doc.get("channel") != "dev":
    raise SystemExit("generated index is not dev")

if doc.get("target") != "aarch64-3.10":
    raise SystemExit("generated dev index is not ARM64")

components = doc.get("components", [])
if not components:
    raise SystemExit("generated dev index is empty")

with open(sums_path, "w", encoding="utf-8") as sums, \
     open(current_path, "w", encoding="utf-8") as current:
    for item in components:
        asset = item["asset"]
        digest = item["sha256"]
        sums.write(f"{digest}  {asset}\n")
        current.write(asset + "\n")
PY

verify_plain() {
    package="$1"
    binary="$2"
    output="/tmp/routerforge-dev-plain-$binary"

    tar -xzOf "$package" ./data.tar.gz |
        tar -xzOf - "./opt/bin/$binary" > "$output"

    test -s "$output"
    readelf -S "$output" | grep -Fq '.text'

    if grep -a -q 'UPX!' "$output"; then
        echo "$package: UPX marker detected in Dev binary $binary" >&2
        exit 1
    fi

    rm -f "$output"
}

verify_plain "dist/routerforge-core_${ASSET_VERSION}_${TARGET}.ipk" routerforge
verify_plain "dist/routerforge-admin_${ASSET_VERSION}_${TARGET}.ipk" routerforge-admin
verify_plain "dist/routerforge-dns_${ASSET_VERSION}_${TARGET}.ipk" routerforge-dns
verify_plain "dist/routerforge-dns-router_${ASSET_VERSION}_${TARGET}.ipk" routerforge-dns-router
verify_plain "dist/routerforge-monitoring_${ASSET_VERSION}_${TARGET}.ipk" routerforge-monitoring
verify_plain "dist/routerforge-network-tools_${ASSET_VERSION}_${TARGET}.ipk" routerforge-network-tools
verify_plain "dist/routerforge-nfqws-manager_${ASSET_VERSION}_${TARGET}.ipk" routerforge-nfqws-manager
verify_plain "dist/routerforge-antiscan-manager_${ASSET_VERSION}_${TARGET}.ipk" routerforge-antiscan-manager
verify_plain "dist/routerforge-crowdsec-manager_${ASSET_VERSION}_${TARGET}.ipk" routerforge-crowdsec-manager

verify_plain "dist/routerforge-server-manager_${ASSET_VERSION}_${TARGET}.ipk" routerforge-server-manager

echo "DEV_PLAIN_BINARY_GATE=PASS"

if [ "${1:-}" = "--validate-only" ]; then
    [ "$#" -eq 1 ]
    [ "${GITHUB_ACTIONS:-}" = true ]
    [ "${GITHUB_EVENT_NAME:-}" = push ]
    [ "${GITHUB_REF:-}" = refs/heads/dev ]
    python3 scripts/verify-server-manager-ipk.py --contract
    [ "$(wc -l < "$SUMS")" -eq 11 ]
    (cd dist && sha256sum -c routerforge-dev-SHA256SUMS)
    echo 'W4_DEV_RELEASE_BUILD: PASS / 12 BUILT / 11 BRIDGE / NO PUBLISH'
    exit 0
fi
[ "$#" -eq 0 ]
# Actual publication must pass the same transition checks on its own artifacts.
[ "$(wc -l < "$SUMS")" -eq 11 ]
(cd dist && sha256sum -c routerforge-dev-SHA256SUMS)
sh scripts/verify-dev-transition.sh

upload_release_asset() {
    path="$1"
    asset="$(basename "$path")"
    attempt=1

    while [ "$attempt" -le 5 ]; do
        if gh release upload "$TAG" --repo "$GITHUB_REPOSITORY" --clobber "$path"; then
            if [ "$attempt" -gt 1 ]; then
                echo "DEV_ASSET_UPLOAD_RECOVERED=$asset attempt=$attempt"
            fi
            return 0
        fi

        if [ "$attempt" -ge 5 ]; then
            echo "$asset: release upload failed after $attempt attempts" >&2
            return 1
        fi

        delay=$((attempt * 2))
        echo "$asset: release upload attempt $attempt/5 failed; retrying in ${delay}s" >&2
        sleep "$delay"
        attempt=$((attempt + 1))
    done
}

release_asset_exists() {
    asset="$1"
    gh release view "$TAG" --repo "$GITHUB_REPOSITORY" --json assets --jq '.assets[].name' 2>/dev/null |
        grep -Fxq "$asset"
}

delete_release_asset() {
    asset="$1"
    attempt=1

    while [ "$attempt" -le 5 ]; do
        if gh release delete-asset "$TAG" "$asset" --repo "$GITHUB_REPOSITORY" --yes; then
            if [ "$attempt" -gt 1 ]; then
                echo "DEV_ASSET_DELETE_RECOVERED=$asset attempt=$attempt"
            fi
            return 0
        fi

        # GitHub may return a transient 5xx after the delete was already
        # committed. In that case the retry sees "asset not found". Treat
        # confirmed absence as successful idempotent cleanup.
        if ! release_asset_exists "$asset"; then
            echo "DEV_ASSET_DELETE_CONFIRMED_ABSENT=$asset attempt=$attempt"
            return 0
        fi

        if [ "$attempt" -ge 5 ]; then
            echo "$asset: release asset delete failed after $attempt attempts" >&2
            return 1
        fi

        delay=$((attempt * 2))
        echo "$asset: release asset delete attempt $attempt/5 failed; asset still present; retrying in ${delay}s" >&2
        sleep "$delay"
        attempt=$((attempt + 1))
    done
}

patch_dev_tag() {
    attempt=1

    while [ "$attempt" -le 5 ]; do
        patched="$(
            gh api \
                --method PATCH \
                "repos/$GITHUB_REPOSITORY/git/refs/tags/$TAG" \
                -f sha="$GITHUB_SHA" \
                -F force=true \
                --jq '.object.sha' \
                2>/dev/null || true
        )"

        if [ "$patched" = "$GITHUB_SHA" ]; then
            if [ "$attempt" -gt 1 ]; then
                echo "DEV_TAG_WRITE_RECOVERED=attempt=$attempt" >&2
            fi
            printf '%s\n' "$patched"
            return 0
        fi

        if [ "$attempt" -ge 5 ]; then
            echo "Dev tag write failed after $attempt attempts: expected $GITHUB_SHA, got ${patched:-<empty>}" >&2
            return 1
        fi

        delay=$((attempt * 2))
        echo "Dev tag write attempt $attempt/5 failed; retrying in ${delay}s" >&2
        sleep "$delay"
        attempt=$((attempt + 1))
    done
}
verify_remote_digest() {
    asset="$1"
    path="$2"
    local_sha="$(sha256sum "$path" | awk '{print $1}')"
    remote="$(
        gh api "repos/$GITHUB_REPOSITORY/releases/tags/$TAG" \
            --jq ".assets[] | select(.name == \"$asset\") | .digest"
    )"

    [ "$remote" = "sha256:$local_sha" ] || {
        echo "$asset: remote digest mismatch: $remote" >&2
        exit 1
    }
}

if ! gh release view "$TAG" --repo "$GITHUB_REPOSITORY" >/dev/null 2>&1; then
    gh release create "$TAG" \
        --repo "$GITHUB_REPOSITORY" \
        --target "$GITHUB_SHA" \
        --prerelease \
        --title "RouterForge Dev" \
        --notes "Rolling ARM64 development channel. Plain binaries; test-router use only."
fi

while IFS= read -r asset; do
    [ -n "$asset" ] || continue
    upload_release_asset "dist/$asset"
done < "$CURRENT"

# Verify every package under its exact published filename before the App Center
# switch point is touched. This catches any release-host filename normalization.
while IFS= read -r asset; do
    [ -n "$asset" ] || continue
    verify_remote_digest "$asset" "dist/$asset"
done < "$CURRENT"
echo "DEV_PACKAGE_REMOTE_DIGESTS=PASS"

upload_release_asset "$SUMS"
upload_release_asset "$BOOTSTRAP"

verify_remote_digest "$(basename "$SUMS")" "$SUMS"
verify_remote_digest "$(basename "$BOOTSTRAP")" "$BOOTSTRAP"

# The index is the App Center switch point. Publish it only after every package
# and supporting metadata asset exists under the exact expected name and digest.
upload_release_asset "$FINAL"
verify_remote_digest "$(basename "$FINAL")" "$FINAL"
echo "DEV_METADATA_REMOTE_DIGESTS=PASS"

# Remove stale package assets only after the new index is live and verified.
gh release view "$TAG" --repo "$GITHUB_REPOSITORY" --json assets --jq '.assets[].name' |
while IFS= read -r asset; do
    case "$asset" in
        routerforge-*.ipk)
            if ! grep -Fxq "$asset" "$CURRENT"; then
                delete_release_asset "$asset"
            fi
            ;;
    esac
done

# The rolling Dev tag is the source identity. Move it only after all published assets
# and their remote digests have been verified successfully. GitHub can briefly serve
# the previous ref value immediately after a successful PATCH, so validate both the
# write response and eventual read visibility before declaring the channel published.
PATCHED_DEV_TAG_SHA="$(patch_dev_tag)"

[ "$PATCHED_DEV_TAG_SHA" = "$GITHUB_SHA" ] || {
    echo "Dev tag write mismatch: expected $GITHUB_SHA, got $PATCHED_DEV_TAG_SHA" >&2
    exit 1
}

echo "DEV_TAG_WRITE_SHA=$PATCHED_DEV_TAG_SHA"
echo "DEV_TAG_WRITE_GATE=PASS"

DEV_TAG_SHA=""
DEV_TAG_ATTEMPT=1
while [ "$DEV_TAG_ATTEMPT" -le 10 ]; do
    DEV_TAG_SHA="$(
        gh api \
            "repos/$GITHUB_REPOSITORY/git/ref/tags/$TAG" \
            --jq '.object.sha' \
            2>/dev/null || true
    )"

    if [ "$DEV_TAG_SHA" = "$GITHUB_SHA" ]; then
        break
    fi

    if [ "$DEV_TAG_ATTEMPT" -lt 10 ]; then
        echo "Dev tag visibility lag: expected $GITHUB_SHA, got ${DEV_TAG_SHA:-<empty>}; retry $DEV_TAG_ATTEMPT/10" >&2
        sleep 2
    fi

    DEV_TAG_ATTEMPT=$((DEV_TAG_ATTEMPT + 1))
done

[ "$DEV_TAG_SHA" = "$GITHUB_SHA" ] || {
    echo "Dev tag visibility mismatch after 10 attempts: expected $GITHUB_SHA, got ${DEV_TAG_SHA:-<empty>}" >&2
    exit 1
}

echo "DEV_TAG_SHA=$DEV_TAG_SHA"
echo "DEV_TAG_VISIBILITY_ATTEMPT=$DEV_TAG_ATTEMPT"
echo "DEV_TAG_GATE=PASS"

echo "DEV_RELEASE=$TAG"
echo "DEV_INDEX=$(basename "$FINAL")"
echo "DEV_VERSION=$VERSION"
echo "DEV_TARGET=$TARGET"
echo "DEV_COMPRESSION=none"
echo "DEV_REMOTE_DIGESTS=PASS"
