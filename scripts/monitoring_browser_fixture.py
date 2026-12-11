"""Socket-free static fixture transport. All bytes come from the actual build directory."""
import mimetypes
import pathlib
import re
import urllib.parse

BASE_URL = 'https://routerforge-fixture.invalid'
TYPES = {'.html':'text/html; charset=utf-8','.js':'application/javascript; charset=utf-8','.mjs':'application/javascript; charset=utf-8','.css':'text/css; charset=utf-8','.json':'application/json','.svg':'image/svg+xml','.woff':'font/woff','.woff2':'font/woff2','.wasm':'application/wasm','.ico':'image/x-icon'}

def fulfill_static(route, root, served, *, origin=BASE_URL):
    req=route.request
    if req.method != 'GET' or not req.url.startswith(origin+'/'):
        raise RuntimeError('STATIC_REQUEST_REJECTED '+req.method+' '+req.url)
    path=urllib.parse.unquote(urllib.parse.urlsplit(req.url).path,errors='strict')
    parts=path[1:].split('/')
    if not parts or any(not re.fullmatch(r'[A-Za-z0-9_@.+-]+', part) or part.endswith('.') or part.split('.')[0].upper() in {'CON','PRN','AUX','NUL',*(f'COM{i}' for i in range(1,10)),*(f'LPT{i}' for i in range(1,10))} for part in parts):
        raise RuntimeError('STATIC_PATH_REJECTED '+path)
    root=pathlib.Path(root).absolute()
    f=root.joinpath(*parts)
    for p in (f,*f.parents):
        if p.exists():
            st=p.lstat()
            if p.is_symlink() or getattr(st,'st_file_attributes',0)&0x400:
                raise RuntimeError('STATIC_REPARSE_POINT '+str(p))
    if not f.is_file():
        # Chromium may request an implicit icon even if the bundle contains none.
        if parts==['favicon.ico']:
            route.fulfill(status=404,content_type='text/plain',body='No implicit favicon')
            return
        raise RuntimeError('STATIC_FILE_MISSING '+path)
    mime=TYPES.get(f.suffix.lower()) or mimetypes.guess_type(str(f))[0] or 'application/octet-stream'
    route.fulfill(status=200,content_type=mime,path=str(f))
    served.append('/'.join(parts))
