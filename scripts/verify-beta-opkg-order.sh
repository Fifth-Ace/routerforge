#!/bin/bash
# Candidate metadata version ordering against the real Entware OPKG executable.
# No package install, no network in execution container, no host /opt access.
set -euo pipefail
cd "$(dirname "$0")/.."
[ "${GITHUB_ACTIONS:-}" = true ] && [ "${RUNNER_OS:-}" = Linux ] && [ "$(git rev-parse HEAD)" = "${GITHUB_SHA:?}" ]
[ "$(uname -m)" = x86_64 ]
WORK=$(mktemp -d "${RUNNER_TEMP:?}/rf-beta-order.XXXXXXXX")
trap 'rm -rf -- "$WORK"' EXIT
curl --proto '=https' --tlsv1.2 --fail --silent --show-error --max-time 90 https://bin.entware.net/x64-k3.2/installer/opkg -o "$WORK/opkg"
[ "$(wc -c < "$WORK/opkg")" -eq 1147704 ]
readelf -h "$WORK/opkg" | grep -F 'Advanced Micro Devices X86-64'
if readelf -l "$WORK/opkg" | grep -q INTERP; then echo 'ENTWARE_OPKG_NOT_STATIC'; exit 1; fi
chmod 0755 "$WORK/opkg"
sha256sum "$WORK/opkg"
python3 - "$WORK/order.tsv" <<'PY'
import json,sys
from pathlib import Path
cfg=json.loads(Path('release/channels/beta.json').read_text())
rows=[]
for item in cfg['components']:
    for old in ('1.0.0','1~dev.r1551.66e6c2f3d506'):
        if item['id']=='server-manager' and old=='1.0.0':continue
        rows.append((old,item['version']))
Path(sys.argv[1]).write_text(''.join(a+' '+b+'\n' for a,b in rows),encoding='ascii')
PY
cat > "$WORK/check.sh" <<'LAB'
#!/bin/sh
set -eu
mkdir -p /opt/etc /opt/var/opkg-lists
printf 'dest root /\nlists_dir ext /opt/var/opkg-lists\narch all 1\narch aarch64-3.10 100\n' >/opt/etc/opkg.conf
n=0
while read -r old new; do
    /lab/opkg compare-versions "$old" '<' "$new"
    if /lab/opkg compare-versions "$new" '<' "$old"; then echo 'REVERSED_VERSION_ADMITTED'; exit 1; fi
    n=$((n+1))
    printf 'OPKG_VERSION_ORDER: PASS / %s -> %s\n' "$old" "$new"
done </lab/order.tsv
[ "$n" -eq 23 ]
echo 'BETA_REAL_OPKG_VERSION_ORDER: PASS / 23 forward comparisons / no install'
LAB
# The container runs without DAC override capabilities; allow traversal of
# this disposable fixture directory and reading of the two public fixtures.
chmod 0755 "$WORK"
chmod 0644 "$WORK/check.sh" "$WORK/order.tsv"
docker pull ubuntu:24.04
docker run --rm --init --pull never --network none --read-only --cap-drop ALL --security-opt no-new-privileges --pids-limit 64 --memory 128m --cpus 1 --tmpfs /opt:rw,exec,nosuid,nodev,size=16m,mode=0755 --tmpfs /tmp:rw,nosuid,nodev,size=16m,mode=1777 --mount "type=bind,src=$WORK,dst=/lab,readonly" ubuntu:24.04 /bin/sh /lab/check.sh
