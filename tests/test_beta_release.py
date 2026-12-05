"""Independent Beta component versions, preserved stable train and fail-closed inputs."""
import copy
import json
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

if __name__=='__main__':unittest.main()
