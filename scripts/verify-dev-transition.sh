#!/bin/sh
# Exact pinned old sources + actual current Dev build. No host package mutation.
set -eu
cd "$(dirname "$0")/.."
ROOT="$PWD"
OLD=3fdfe53771c05fcfc2391f5b9fd2d5b3d78324ca
[ "${GITHUB_ACTIONS:-}" = true ] && [ "${RUNNER_OS:-}" = Linux ] && [ "${GITHUB_REF:-}" = refs/heads/dev ] && [ "$(git rev-parse HEAD)" = "${GITHUB_SHA:?}" ]
WORK="$(mktemp -d "${RUNNER_TEMP:?}/rf-dev-transition.XXXXXXXX")"
trap 'rm -rf -- "$WORK"' EXIT
mkdir "$WORK/old"
[ "$(git rev-parse "$OLD^{commit}")" = "$OLD" ]
git archive "$OLD" | tar -x -C "$WORK/old"
cp components/core/dev_transition_linux_test.go "$WORK/old/components/core/"
export RF_TRANSITION_REGISTRY="$ROOT/marketplace/registry/index.json"
export RF_TRANSITION_BRIDGE="$ROOT/dist/routerforge-dev-index.json"
export RF_TRANSITION_FULL="$ROOT/dist/routerforge-dev-candidate-index.json"
for side in old new; do
    echo "=== W4 DEV TRANSITION / $side ==="
    if [ "$side" = old ]; then dir="$WORK/old"; else dir="$ROOT"; fi
    (cd "$dir" && RF_TRANSITION_SIDE="$side" go test -count=1 -run '^TestW4DevTransition$' -v ./components/core)
done
echo 'W4_DEV_TRANSITION_GATE: PASS / R1486 BRIDGE REQUIRED / OLD AND NEW CORE PLANNERS / NO INSTALL'
