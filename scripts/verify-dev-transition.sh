#!/bin/sh
# Exact pinned old sources + actual current Dev build. No host package mutation.
set -eu
cd "$(dirname "$0")/.."
ROOT="$PWD"
OLD=3fdfe53771c05fcfc2391f5b9fd2d5b3d78324ca
BRIDGE=7ec42590797cf0edc4abc2b1a1ac9e0119d0b0ce
[ "${GITHUB_ACTIONS:-}" = true ] && [ "${RUNNER_OS:-}" = Linux ] && [ "${GITHUB_REF:-}" = refs/heads/dev ] && [ "$(git rev-parse HEAD)" = "${GITHUB_SHA:?}" ]
WORK="$(mktemp -d "${RUNNER_TEMP:?}/rf-dev-transition.XXXXXXXX")"
trap 'rm -rf -- "$WORK"' EXIT
mkdir "$WORK/old" "$WORK/bridge"
[ "$(git rev-parse "$OLD^{commit}")" = "$OLD" ]
git archive "$OLD" | tar -x -C "$WORK/old"
[ "$(git rev-parse "$BRIDGE^{commit}")" = "$BRIDGE" ]
git archive "$BRIDGE" | tar -x -C "$WORK/bridge"
cp components/core/dev_transition_linux_test.go "$WORK/old/components/core/"
cp components/core/dev_transition_linux_test.go "$WORK/bridge/components/core/"
export RF_TRANSITION_REGISTRY="$ROOT/marketplace/registry/index.json"
export RF_TRANSITION_BRIDGE="$ROOT/dist/routerforge-dev-index.json"
export RF_TRANSITION_FULL="$ROOT/dist/routerforge-dev-full-index.json"
python3 tests/test_dev_dual_index.py
python3 scripts/verify-dev-dual-index.py verify dist/routerforge-dev-candidate-index.json dist/routerforge-dev-index.json dist/routerforge-dev-full-index.json dist/routerforge-dev-SHA256SUMS dist/routerforge-dev-full-SHA256SUMS /tmp/routerforge-dev-current-assets.txt
for side in old bridge new; do
    echo "=== W4 DEV TRANSITION / $side ==="
    if [ "$side" = new ]; then dir="$ROOT"; else dir="$WORK/$side"; fi
    (cd "$dir" && RF_TRANSITION_SIDE="$side" go test -count=1 -run '^TestW4Dev(Transition|FullTransport)$' -v ./components/core)
done
echo 'W4_DEV_TRANSITION_GATE: PASS / R1486 + R1490 LEGACY / NEW FULL / NO INSTALL'
