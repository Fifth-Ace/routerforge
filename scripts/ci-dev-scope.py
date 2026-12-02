#!/usr/bin/env python3
"""Conservative Server Manager-only fast path. Unknown/shared changes stay broad."""
import argparse
from pathlib import Path

SERVER_PREFIXES = ('modules/server-manager/', 'components/core/frontend/src/routes/server-hub/')
SERVER_FILES = {
    'components/core/frontend/src/lib/components/SSHHostTrust.svelte',
    'components/core/frontend/src/lib/components/SSHCredential.svelte',
    'components/core/frontend/src/lib/components/ServerResourceChart.svelte',
    'components/core/frontend/src/lib/server-dashboard.js',
    'components/core/server_manager_proxy_test.go',
    'components/core/server_manager_ssh_trust_proxy_test.go',
    'components/core/server_manager_ssh_credential_proxy_test.go',
    'scripts/verify-server-manager-browser.py',
    'scripts/verify-server-manager-go.sh',
    'scripts/verify-server-manager-ipk.py',
}


def server_only(paths, full=False, dev_push=False):
    if full or not dev_push or not paths:
        return False
    # Do not infer safety from a filename substring. Unknown/quoted paths,
    # mixed modules, shared builders and workflow changes retain broad scope.
    specific = False
    for p in paths:
        if not p or p != p.strip() or '\\' in p or '"' in p or p.startswith('/') or '..' in p.split('/'):
            return False
        if p in SERVER_FILES or p.startswith(SERVER_PREFIXES):
            specific = True
        elif p.startswith('docs/ecosystem/W45') and p.endswith('.md'):
            continue
        else:
            return False
    return specific


def main():
    p = argparse.ArgumentParser(description=__doc__)
    p.add_argument('--changed-files', type=Path, required=True)
    p.add_argument('--github-output', type=Path, required=True)
    p.add_argument('--full-release', choices=('true','false'), required=True)
    p.add_argument('--dev-push', choices=('true','false'), required=True)
    a = p.parse_args()
    paths = a.changed_files.read_text(encoding='utf-8').splitlines() if a.changed_files.is_file() else []
    result = server_only(paths, a.full_release == 'true', a.dev_push == 'true')
    line = 'server_only=' + str(result).lower()
    with a.github_output.open('a', encoding='utf-8', newline='\n') as f:
        f.write(line+'\n')
    print('RF_DEV_SCOPE: PASS / '+line)


if __name__ == '__main__':
    main()
