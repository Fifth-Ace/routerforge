"""Independent Beta component versions, preserved stable train and fail-closed inputs."""
import copy
import hashlib
import sys
import json
import os
import subprocess
import tempfile
from pathlib import Path
import runpy
import unittest

ROOT=Path(__file__).resolve().parents[1]
B=runpy.run_path(str(ROOT/'scripts/build_routerforge_channel.py'))

class BetaReleaseTests(unittest.TestCase):
    def setUp(self):
        self.cfg=json.loads((ROOT/'release/channels/beta.json').read_text(encoding='utf-8'))
    def validate(self,cfg):
        B['validate_release_train'](cfg,cfg['channel'],cfg['components'])
    def test_matrix(self):
        self.validate(self.cfg)
        self.assertEqual(len(self.cfg['components']),12)
        self.assertEqual(self.cfg['components'][-1]['package'],'routerforge-server-manager')
        stable=json.loads((ROOT/'release/channels/stable.json').read_text(encoding='utf-8'))
        self.assertEqual(len(stable['components']),11)
        self.assertNotIn('server-manager',{r['id'] for r in stable['components']})
    def test_independent_beta_versions(self):
        cfg=copy.deepcopy(self.cfg)
        cfg['release_version']='1.1.0-beta.3'
        for row in cfg['components']:
            row['version']='1.1.0~beta.1'
            if row['id']!='routerforge-core':row['min_core_version']='1.0.0'
        cfg['components'][1]['version']='1.0.1~beta.2'
        cfg['components'][2]['version']='1.1.0~beta.3'
        self.validate(cfg)
        self.assertNotEqual(cfg['components'][1]['version'],cfg['components'][0]['version'])
    def test_bad_release_or_package(self):
        for mode in ('release','version','min','missing','duplicate','package','order','core-min'):
            with self.subTest(mode=mode):
                bad=copy.deepcopy(self.cfg)
                if mode=='release':bad['release_version']='1.1.0-rc.1'
                elif mode=='version':bad['components'][1]['version']='1.0.1~beta.bad'
                elif mode=='min':bad['components'][1]['min_core_version']='999.0.0'
                elif mode=='missing':bad['components'].pop()
                elif mode=='duplicate':bad['components'][-1]=bad['components'][0]
                elif mode=='package':bad['components'][1]['package']='foreign-package'
                elif mode=='order':bad['components'][1],bad['components'][2]=bad['components'][2],bad['components'][1]
                elif mode=='core-min':bad['components'][0]['min_core_version']='1.0.0'
                with self.assertRaises(SystemExit):self.validate(bad)
    def test_opkg_semver_order(self):
        key=B['beta_version_key']
        self.assertLess(key('1.0.0'),key('1.0.1~beta.1'))
        self.assertLess(key('1.0.1~beta.1'),key('1.0.1~beta.2'))
        self.assertLess(key('1.1.0~beta.2'),key('1.1.0'))
        self.assertLess(key('1.0.1~beta.9'),key('1.1.0~beta.1'))
        for value in ('1.0.1~beta.bad','1.0.1~beta.0','01.1.0','1.0.1~dev.1','1.1.0-beta.1','1.1.0~beta.01'):
            with self.assertRaises(SystemExit):key(value)

@unittest.skipUnless(os.name == 'posix', 'router migration script requires POSIX sh')
class BetaUpgradeBridgeTests(unittest.TestCase):
    def run_bridge(self, destination, initial='1.1.0~beta.1', download_ok=True):
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)
            (root/'version').write_text(initial, encoding='utf-8')
            (root/'opkg').write_text("""#!/bin/sh
case "$1" in
 list-installed) printf 'routerforge-core - %s\n' "$(cat "$BRIDGE_TMP/version")" ;;
 compare-versions) [ "$2" = '1.1.0~beta.1' ] && [ "$3" = '<<' ] && [ "$4" = "$BRIDGE_NEXT" ] ;;
 *) exit 99 ;;
esac
""", encoding='utf-8')
            (root/'curl').write_text("""#!/bin/sh
set -eu
[ "$BRIDGE_DOWNLOAD_OK" = 1 ] || exit 22
while [ "$1" != -o ]; do shift; done
out=$2; url=$3
printf '%s\n' "$url" > "$BRIDGE_TMP/url"
cat > "$out" <<'BOOT'
#!/bin/sh
printf '%s\n' "$BRIDGE_NEXT" > "$BRIDGE_TMP/version"
BOOT
""", encoding='utf-8')
            for f in ('opkg','curl'):(root/f).chmod(0o755)
            env=dict(os.environ,PATH=str(root)+os.pathsep+os.environ.get('PATH',''),TMPDIR=d,
                BRIDGE_TMP=d,BRIDGE_NEXT='1.1.0~beta.'+str(destination),
                BRIDGE_DOWNLOAD_OK='1' if download_ok else '0')
            result=subprocess.run(['sh',str(ROOT/'scripts/routerforge-beta-upgrade.sh'),str(destination)],
                env=env,capture_output=True,text=True)
            url=(root/'url').read_text().strip() if (root/'url').exists() else ''
            return result,(root/'version').read_text().strip(),url

    def test_beta1_bridge_targets_and_failed_download(self):
        for destination in (2,3):
            with self.subTest(destination=destination):
                result,version,url=self.run_bridge(destination)
                self.assertEqual(result.returncode,0,result.stderr)
                self.assertEqual(version,'1.1.0~beta.'+str(destination))
                self.assertEqual(url,'https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-v1.1.0-beta.'+str(destination)+'/routerforge-beta-bootstrap.sh')
        result,version,url=self.run_bridge(2,download_ok=False)
        self.assertNotEqual(result.returncode,0)
        self.assertEqual(version,'1.1.0~beta.1')
        self.assertEqual(url,'')
        result,version,url=self.run_bridge(3,initial='1.1.0~beta.2')
        self.assertNotEqual(result.returncode,0)
        self.assertEqual(version,'1.1.0~beta.2')
        self.assertEqual(url,'')

class BetaRecoveryCatalogTests(unittest.TestCase):
    def test_published_recovery_entry(self):
        remote=json.loads((ROOT/'marketplace/registry/index.json').read_text(encoding='utf-8'))
        bundled=json.loads((ROOT/'components/core/embedded/marketplace-index.json').read_text(encoding='utf-8'))
        self.assertEqual(remote,bundled)
        card=next(e for e in remote['entries'] if e['id']=='routerforge-beta-update-repair')
        self.assertEqual(card['kind'],'integration')
        self.assertEqual(card['trust']['status'],'official')
        self.assertEqual(card['install']['method'],'official-script')
        self.assertEqual(card['install']['expected_sha256'],hashlib.sha256((ROOT/'scripts/routerforge-beta-upgrade.sh').read_bytes()).hexdigest())
        self.assertEqual(set(card['compatibility']['targets']),{'aarch64-3.10','mips-3.4','mipsel-3.4'})
        self.assertFalse(card['install'].get('packages'))
        self.assertNotIn('update',card)
        self.assertNotIn('remove',card)

@unittest.skipUnless(os.name == 'posix', 'router migration script requires POSIX sh')
class BetaRecoveryCatalogExecutionTests(unittest.TestCase):
    def run_catalog(self, target, destination, initial='1.1.0~beta.1', download_ok=True, stale_health=False, close_pipe=False):
        with tempfile.TemporaryDirectory() as d:
            root=Path(d)
            (root/'version').write_text(initial,encoding='utf-8')
            (root/'opkg').write_text('''#!/bin/sh
case "$1" in
 list-installed) printf 'routerforge-core - %s\n' "$(cat "$BRIDGE_TMP/version")" ;;
 print-architecture) printf 'arch all 1\narch %s 10\n' "$BRIDGE_ARCH" ;;
 compare-versions) [ "$2" = '1.1.0~beta.1' ] && [ "$3" = '<<' ] && [ "$4" = "$BRIDGE_NEXT" ] ;;
 *) exit 99 ;;
esac
''',encoding='utf-8')
            (root/'curl').write_text('''#!/bin/sh
set -eu
case "$*" in
 *127.0.0.1:2233/api/health*) printf '{"ok":true,"version":"%s"}\n' "$BRIDGE_HEALTH"; exit 0 ;;
esac
[ "$BRIDGE_DOWNLOAD_OK" = 1 ] || exit 22
while [ "$1" != -o ]; do shift; done
out=$2; url=$3
printf '%s\n' "$url" >> "$BRIDGE_TMP/urls"
cp "$BRIDGE_TMP/assets/${url##*/}" "$out"
''',encoding='utf-8')
            for f in ('opkg','curl'):(root/f).chmod(0o755)
            assets=root/'assets';assets.mkdir()
            targets=('aarch64-3.10','mips-3.4','mipsel-3.4')
            for arch in targets:
                (assets/f'routerforge-beta-bootstrap-{arch}.sh').write_text(
                    '#!/bin/sh\nset -eu\n[ "$BRIDGE_ARCH" = '+arch+' ]\n'
                    '[ "$ROUTERFORGE_MIPS_ALLOW_DEGRADED" = 1 ]\n'
                    'sleep 0.1\nprintf "installed %s\\n" "$BRIDGE_NEXT"\n'
                    'printf "%s\\n" "$BRIDGE_NEXT" > "$BRIDGE_TMP/version"\n',encoding='utf-8')
            args=[sys.executable,str(ROOT/'scripts/render_universal_bootstrap.py'),'--channel','beta','--output',str(assets/'routerforge-beta-bootstrap.sh')]
            for arch in targets:args+=['--target',arch]
            subprocess.run(args,check=True,capture_output=True)
            next_version='1.1.0~beta.'+str(destination)
            env=dict(os.environ,PATH=str(root)+os.pathsep+os.environ.get('PATH',''),TMPDIR=d,
                BRIDGE_TMP=d,BRIDGE_ARCH=target,BRIDGE_NEXT=next_version,
                BRIDGE_HEALTH=initial if stale_health else next_version,
                BRIDGE_DOWNLOAD_OK='1' if download_ok else '0',
                ROUTERFORGE_TMP=str(root/'dispatcher'),ROUTERFORGE_UPGRADE_STATE_DIR=str(root/'state'))
            cmd=['sh',str(ROOT/'scripts/routerforge-beta-upgrade.sh')]
            if close_pipe:
                # Simulate the old Core's streaming pipe disappearing during replacement.
                with subprocess.Popen(cmd,env=env,stdout=subprocess.PIPE,stderr=subprocess.STDOUT,text=True) as proc:
                    for line in proc.stdout:
                        if line.startswith('Log: '):break
                    proc.stdout.close()
                    rc=proc.wait(timeout=15)
            else:
                rc=subprocess.run(cmd,env=env,capture_output=True,text=True,timeout=15).returncode
            urls=(root/'urls').read_text().splitlines() if (root/'urls').exists() else []
            marker=(root/'state/completed').read_text().strip() if (root/'state/completed').exists() else ''
            log=(root/'state/upgrade.log').read_text() if (root/'state/upgrade.log').exists() else ''
            return rc,(root/'version').read_text().strip(),urls,marker,log

    def test_latest_all_architectures_and_versions(self):
        for target in ('aarch64-3.10','mips-3.4','mipsel-3.4'):
            for dest in (2,3):
                with self.subTest(target=target,dest=dest):
                    rc,installed,urls,marker,log=self.run_catalog(target,dest,close_pipe=True)
                    self.assertEqual(rc,0,log)
                    self.assertEqual(installed,'1.1.0~beta.'+str(dest))
                    self.assertEqual(marker,installed)
                    self.assertEqual(urls,[
                        'https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-beta/routerforge-beta-bootstrap.sh',
                        'https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-beta/routerforge-beta-bootstrap-'+target+'.sh'])
                    self.assertIn('PASS / Core:',log)

    def test_refuses_other_versions_and_unhealthy_replacement(self):
        rc,installed,urls,marker,log=self.run_catalog('mipsel-3.4',3,initial='1.1.0~beta.2')
        self.assertNotEqual(rc,0)
        self.assertEqual(installed,'1.1.0~beta.2')
        self.assertEqual(urls,[])
        self.assertEqual(marker,'')
        rc,installed,urls,marker,log=self.run_catalog('mipsel-3.4',3,download_ok=False)
        self.assertNotEqual(rc,0)
        self.assertEqual(installed,'1.1.0~beta.1')
        self.assertEqual(marker,'')
        rc,installed,urls,marker,log=self.run_catalog('mipsel-3.4',3,stale_health=True)
        self.assertNotEqual(rc,0)
        self.assertEqual(marker,'')
        self.assertIn('Core has not restarted',log)

if __name__=='__main__':unittest.main()
