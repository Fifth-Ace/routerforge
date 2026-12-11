import unittest, tempfile
from pathlib import Path
from types import SimpleNamespace
from monitoring_browser_fixture import BASE_URL, fulfill_static
class Route:
    def __init__(self, path, method='GET', origin=BASE_URL):
        self.request=SimpleNamespace(url=origin+path,method=method)
        self.response=None
    def fulfill(self, **kwargs):self.response=kwargs
class StaticFixtureTest(unittest.TestCase):
    def setUp(self):
        self.tmp=tempfile.TemporaryDirectory();self.root=Path(self.tmp.name);self.served=[]
        (self.root/'assets').mkdir();(self.root/'index.html').write_bytes(b'<html>actual build</html>');(self.root/'assets'/'index-abc.js').write_bytes(b'export const x=1');(self.root/'assets'/'font.woff2').write_bytes(b'font')
    def tearDown(self):self.tmp.cleanup()
    def test_document_exact_path(self):
        r=Route('/index.html?view=events&locale=ru');fulfill_static(r,self.root,self.served);self.assertEqual(r.response['status'],200);self.assertEqual(Path(r.response['path']).read_bytes(),b'<html>actual build</html>');self.assertEqual(self.served,['index.html'])
    def test_js_mime(self):
        r=Route('/assets/index-abc.js');fulfill_static(r,self.root,self.served);self.assertEqual(r.response['content_type'],'application/javascript; charset=utf-8')
    def test_font_mime(self):
        r=Route('/assets/font.woff2');fulfill_static(r,self.root,self.served);self.assertEqual(r.response['content_type'],'font/woff2')
    def test_missing_asset_fails(self):
        with self.assertRaisesRegex(RuntimeError,'STATIC_FILE_MISSING'):fulfill_static(Route('/assets/missing.js'),self.root,self.served)
    def test_optional_favicon(self):
        r=Route('/favicon.ico');fulfill_static(r,self.root,self.served);self.assertEqual(r.response['status'],404);self.assertFalse(self.served)
    def test_traversal_and_windows_alias(self):
        for path in ('/../index.html','/%2e%2e/index.html','/..%20/index.html','/assets%5cindex-abc.js','/C:/index.html','/NUL.js','/assets//index-abc.js'):
            with self.subTest(path=path),self.assertRaisesRegex(RuntimeError,'STATIC_PATH_REJECTED'):fulfill_static(Route(path),self.root,self.served)
    def test_origin_and_method(self):
        for r in (Route('/index.html',origin='https://example.org'),Route('/index.html',method='POST')):
            with self.assertRaisesRegex(RuntimeError,'STATIC_REQUEST_REJECTED'):fulfill_static(r,self.root,self.served)
    def test_symlink_rejected(self):
        (self.root/'link.js').symlink_to(self.root/'assets'/'index-abc.js')
        with self.assertRaisesRegex(RuntimeError,'STATIC_REPARSE_POINT'):fulfill_static(Route('/link.js'),self.root,self.served)
if __name__=='__main__':unittest.main()
