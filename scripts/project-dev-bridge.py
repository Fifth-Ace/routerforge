#!/usr/bin/env python3
"""Permanent compatibility projection: expose the legacy 11-set alongside the full 12-set.
Never derive the package set from the live remote index. No network or publish.
"""
import hashlib
import json
from pathlib import Path
import re
import sys

LEGACY = frozenset('routerforge-' + n for n in (
    'core', 'dns', 'admin', 'monitoring', 'network-tools', 'nfqws-manager',
    'antiscan-manager', 'port-access-manager', 'crowdsec-manager', 'dns-router', 'profiling'))
SERVER = 'routerforge-server-manager'


def require(ok, reason):
    if not ok:
        raise ValueError(reason)


def project(candidate, dist, commit, version):
    require(re.fullmatch(r'[0-9a-f]{40}', commit), 'commit identity')
    require(re.fullmatch(r'1~dev\.r[0-9]+\.' + commit[:12], version), 'version identity')
    require(candidate['schema_version'] == 1 and candidate['channel'] == 'dev' and
            candidate['target'] == 'aarch64-3.10' and candidate['commit'] == commit, 'index identity')
    rows = candidate['components']
    require(len(rows) == 12 and {r['package'] for r in rows} == LEGACY | {SERVER}, 'exact 12-set required')
    for row in rows:
        name = row['package']
        asset = name + '_' + version.replace('~', '-') + '_aarch64-3.10.ipk'
        require(row['asset'] == asset and row['version'] == version and row['architecture'] == 'aarch64-3.10', 'asset identity ' + name)
        canonical = 'https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-dev/' + asset
        legacy = 'https://github.com/Fifth-Ace/dns-monitor/releases/download/routerforge-dev/' + asset
        require(row['canonical_url'] == canonical and row['url'] in (legacy, canonical), 'provenance ' + name)
        path = dist / asset
        require(path.is_file() and type(row['size_bytes']) is int and 0 < row['size_bytes'] <= 64 * 1024 * 1024 and path.stat().st_size == row['size_bytes'], 'asset size ' + name)
        with path.open('rb') as f:
            h = hashlib.sha256()
            for chunk in iter(lambda: f.read(1024 * 1024), b''):
                h.update(chunk)
        require(h.hexdigest() == row['sha256'], 'asset SHA256 ' + name)
    bridge = dict(candidate, components=[r for r in rows if r['package'] != SERVER])
    require(len(bridge['components']) == 11 and {r['package'] for r in bridge['components']} == LEGACY, 'exact bridge set')
    return bridge


def main():
    src, out, commit, version = sys.argv[1:]
    src, out = Path(src), Path(out)
    require(src.resolve() != out.resolve() and src.parent.resolve() == out.parent.resolve(), 'separate sibling indexes required')
    candidate = json.loads(src.read_text(encoding='utf-8'))
    bridge = project(candidate, src.parent, commit, version)
    out.write_text(json.dumps(bridge, ensure_ascii=False, indent=2) + '\n', encoding='utf-8')
    print('W4_DEV_BRIDGE_PROJECTION: PASS / 12 verified assets / exact 11 legacy entries / Server Module omitted from legacy', flush=True)


if __name__ == '__main__':
    main()
