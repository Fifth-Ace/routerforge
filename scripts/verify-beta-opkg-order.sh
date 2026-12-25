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
beta2 = {
    'routerforge-core': '1.1.0~beta.2',
    'dns': '1.1.0~beta.1',
    'admin': '1.2.0~beta.1',
    'monitoring': '1.2.0~beta.1',
    'network-tools': '1.2.0~beta.1',
    'nfqws-manager': '1.1.1~beta.1',
    'antiscan-manager': '1.0.2~beta.1',
    'port-access-manager': '1.0.2~beta.1',
    'crowdsec-manager': '1.0.2~beta.1',
    'dns-router': '1.2.0~beta.1',
    'profiling': '1.0.2~beta.1',
    'server-manager': '1.2.0~beta.1',
}
for item in cfg['components']:
    for old in ('1.0.0','1~dev.r1551.66e6c2f3d506'):
        if item['id']=='server-manager' and old=='1.0.0':continue
        rows.append((old,item['version']))
    rows.append((beta2[item['id']], item['version']))
Path(sys.argv[1]).write_text(''.join(a+' '+b+'\n' for a,b in rows),encoding='ascii')
PY
cat > "$WORK/check.sh" <<'LAB'
#!/bin/sh
set -eu
# Same disposable layout as the already accepted real OPKG lab.
umask 077
mkdir -p /opt/bin /opt/etc/init.d /opt/etc/routerforge /opt/var/lock /opt/var/run /opt/lib/opkg/info /opt/var/opkg-lists /opt/tmp
for d in /opt/tmp /opt/var/lock /opt/lib/opkg /opt/var/opkg-lists; do
    test -d "$d" && test -w "$d"
done
printf '%s\n' 'OPKG_LAB_LAYOUT: PASS'
printf 'dest root /\nlists_dir ext /opt/var/opkg-lists\narch all 1\narch aarch64-3.10 100\n' >/opt/etc/opkg.conf
/lab/opkg --version
compare_expect() {
    expected="$1"; shift
    rc=0
    /lab/opkg compare-versions "$@" || rc=$?
    if [ "$rc" -ne "$expected" ]; then
        printf 'OPKG_COMPARE_FAIL: %s %s %s / expected=%s actual=%s\n' "$1" "$2" "$3" "$expected" "$rc" >&2
        exit 1
    fi
}
# Prove the comparator's true/false status contract, including equality.
compare_expect 0 1.0.0 = 1.0.0
compare_expect 0 1.0.0 '<<' 1.0.1
compare_expect 1 1.0.1 '<<' 1.0.0
compare_expect 1 1.0.0 '<<' 1.0.0
n=0
while read -r old new; do
    if [ "$old" = "$new" ]; then
        compare_expect 0 "$old" = "$new"
    else
        compare_expect 0 "$old" '<<' "$new"
        compare_expect 1 "$new" '<<' "$old"
    fi
    n=$((n+1))
    printf 'OPKG_VERSION_ORDER: PASS / %s -> %s\n' "$old" "$new"
done </lab/order.tsv
[ "$n" -eq 35 ]
echo 'BETA_REAL_OPKG_VERSION_ORDER: PASS / 35 version pairs, including 12 published Beta 2 packages'
LAB
# The container runs without DAC override capabilities; allow traversal of
# this disposable fixture directory and reading of the two public fixtures.
chmod 0755 "$WORK"
chmod 0644 "$WORK/check.sh" "$WORK/order.tsv"
docker pull ubuntu:24.04
docker run --rm --init --pull never --network none --read-only --cap-drop ALL --security-opt no-new-privileges --pids-limit 64 --memory 128m --cpus 1 --tmpfs /opt:rw,exec,nosuid,nodev,size=16m,mode=0755 --tmpfs /tmp:rw,nosuid,nodev,size=16m,mode=1777 --mount "type=bind,src=$WORK,dst=/lab,readonly" ubuntu:24.04 /bin/sh /lab/check.sh
