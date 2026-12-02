"""Protect the narrow Dev fast path and preserve full release validation."""
import importlib.util
from pathlib import Path
import unittest
ROOT = Path(__file__).resolve().parents[1]
SPEC = importlib.util.spec_from_file_location('ci_dev_scope', ROOT/'scripts/ci-dev-scope.py')
S = importlib.util.module_from_spec(SPEC)
SPEC.loader.exec_module(S)

class DevScopeTests(unittest.TestCase):
    def test_server_paths(self):
        for path in ('modules/server-manager/runtime/ssh.go','components/core/frontend/src/routes/server-hub/+page.svelte','scripts/verify-server-manager-browser.py'):
            self.assertTrue(S.server_only([path,'docs/ecosystem/W45C-local-access.md'],dev_push=True),path)
    def test_mixed_and_shared_are_broad(self):
        for path in ('components/core/module_proxy.go','components/core/auth.go','components/core/web.go','components/core/server_manager_local_access.go','components/core/server_manager_local_access_test.go','internal/safety/x.go','go.mod','scripts/build-module-opkg.sh','.github/workflows/ci.yml','modules/dns-router-lite/x.go','modules/port-access-manager/x.go','components/core/frontend/src/lib/stores/auth.js','unknown','"modules/server-manager/foo"'):
            self.assertFalse(S.server_only(['modules/server-manager/runtime/ssh.go',path],dev_push=True),path)
    def test_empty_docs_and_non_dev(self):
        self.assertFalse(S.server_only([],dev_push=True))
        self.assertFalse(S.server_only(['docs/ecosystem/W45C-local-access.md'],dev_push=True))
        self.assertFalse(S.server_only(['modules/server-manager/runtime/ssh.go']))
        self.assertFalse(S.server_only(['modules/server-manager/runtime/ssh.go'],full=True,dev_push=True))
    def test_publication_requires_test_and_real_opkg(self):
        text=(ROOT/'.github/workflows/ci.yml').read_text(encoding='utf-8')
        dev=text.split('\n  publish_dev:\n',1)[1].split('\n  publish_stable:\n',1)[0]
        self.assertIn('needs: [test, changes, execution_acceptance]',dev)
        self.assertIn("needs.test.result == 'success'",dev)
        self.assertIn("needs.execution_acceptance.result == 'success'",dev)
        self.assertIn("!contains(github.event.head_commit.message, '[rf-ci-only]')",dev)
        opkg=text.split('\n  execution_acceptance:\n',1)[1].split('\n  publish_dev:\n',1)[0]
        self.assertIn("github.event_name == 'push' && github.ref == 'refs/heads/dev'",opkg)
        self.assertIn("!startsWith(github.event.head_commit.message, 'docs:')",opkg)
    def test_full_release_not_narrowed(self):
        text=(ROOT/'.github/workflows/ci.yml').read_text(encoding='utf-8')
        for n in ('Verify planned MIPS build targets','Verify MIPS runtime under QEMU','Build Entware package set'):
            section=text.split('      - name: '+n+'\n',1)[1].split('\n      - name:',1)[0]
            self.assertIn("if: steps.scope.outputs.full_release == 'true'",section)
        self.assertIn("github.event_name == 'workflow_dispatch' && inputs.full_release == true",text)
if __name__=='__main__':unittest.main()
