#!/usr/bin/env python3
"""Nonpublishing regression tests for the permanent dual Dev endpoint."""
import copy
import importlib.util
import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

ROOT = Path(__file__).resolve().parents[1]
spec = importlib.util.spec_from_file_location('dual', ROOT / 'scripts/verify-dev-dual-index.py')
dual = importlib.util.module_from_spec(spec)
spec.loader.exec_module(dual)


def fixture():
    rows = [{'package': name, 'asset': name + '_1-dev.r1500.abcdefabcdef_aarch64-3.10.ipk', 'sha256': 'a' * 64} for name in sorted(dual.LEGACY | {dual.SERVER})]
    full = dict(schema_version=1, channel='dev', target='aarch64-3.10', commit='a' * 40, components=rows)
    legacy = dict(full, components=[r for r in rows if r['package'] != dual.SERVER])
    return copy.deepcopy(full), copy.deepcopy(legacy), copy.deepcopy(full)


class DualIndexTests(unittest.TestCase):
    def test_exact_projection(self):
        old, new, assets = dual.metadata(*fixture())
        self.assertEqual(len(old.splitlines()), 11)
        self.assertEqual(len(new.splitlines()), 12)
        self.assertEqual(len(assets.splitlines()), 12)
        self.assertNotIn(dual.SERVER, old)
        self.assertIn(dual.SERVER, new)
        self.assertTrue(set(old.splitlines()) < set(new.splitlines()))

    def test_changed_full(self):
        a, b, c = fixture()
        c['commit'] = 'b' * 40
        with self.assertRaises(ValueError): dual.metadata(a, b, c)

    def test_changed_legacy_digest(self):
        a, b, c = fixture()
        b['components'][0]['sha256'] = 'b' * 64
        with self.assertRaises(ValueError): dual.metadata(a, b, c)

    def test_server_in_legacy(self):
        a, b, c = fixture()
        b['components'].append(next(x for x in c['components'] if x['package'] == dual.SERVER))
        with self.assertRaises(ValueError): dual.metadata(a, b, c)

    def test_duplicate_full_package(self):
        a, b, c = fixture()
        for d in (a, c): d['components'][-1] = d['components'][0]
        with self.assertRaises(ValueError): dual.metadata(a, b, c)

    def test_unknown_full_package(self):
        a, b, c = fixture()
        for d in (a, c): d['components'][-1]['package'] = 'routerforge-unknown'
        with self.assertRaises(ValueError): dual.metadata(a, b, c)

    def test_unsafe_asset(self):
        a, b, c = fixture()
        for d in (a, b, c): d['components'][0]['asset'] = '../bad.ipk'
        with self.assertRaises(ValueError): dual.metadata(a, b, c)

    def test_corrupted_metadata(self):
        with tempfile.TemporaryDirectory() as td:
            paths = [Path(td) / str(i) for i in range(6)]
            for p, d in zip(paths, fixture()): p.write_text(json.dumps(d), encoding='utf-8')
            with patch('sys.argv', ['test', 'prepare', *map(str, paths)]): dual.main()
            with patch('sys.argv', ['test', 'verify', *map(str, paths)]): dual.main()
            paths[4].write_text('wrong', encoding='utf-8')
            with patch('sys.argv', ['test', 'verify', *map(str, paths)]):
                with self.assertRaises(ValueError): dual.main()

    def test_full_before_bootstrap_and_legacy(self):
        script = (ROOT / 'scripts/publish-dev.sh').read_text(encoding='utf-8')
        sequence = ['done < "$CURRENT"\necho "DEV_PACKAGE_REMOTE_DIGESTS=PASS"', 'upload_release_asset "$FULL_SUMS"', 'upload_release_asset "$FULL"', 'verify_remote_digest "$(basename "$FULL")" "$FULL"', 'upload_release_asset "$BOOTSTRAP"', 'upload_release_asset "$FINAL"', 'verify_remote_digest "$(basename "$FINAL")" "$FINAL"', '# Remove stale package assets']
        positions = [script.index(s) for s in sequence]
        self.assertEqual(positions, sorted(positions))


if __name__ == '__main__':
    unittest.main()
