#!/usr/bin/env python3
"""Verify the regular IPK and the Dev/Beta channel/registry contract."""
import hashlib,importlib.util,io,json,struct,sys,tarfile
from pathlib import Path
ROOT=Path(__file__).resolve().parents[1]
PACKAGE='routerforge-server-manager'
sys.path.insert(0,str(ROOT/'scripts'))
_standalone_path=ROOT/'scripts'/'verify-standalone-svelte-ui.py'
_standalone_spec=importlib.util.spec_from_file_location('routerforge_standalone_svelte_ui',_standalone_path)
if _standalone_spec is None or _standalone_spec.loader is None:
    raise RuntimeError('standalone UI verifier unavailable')
standalone_ui=importlib.util.module_from_spec(_standalone_spec)
_standalone_spec.loader.exec_module(standalone_ui)

def require(ok,msg):
    if not ok:raise RuntimeError(msg)

def members(raw):
    with tarfile.open(fileobj=io.BytesIO(raw),mode='r:gz') as t:
        out={}
        for m in t:
            if m.isdir():continue
            n=m.name.removeprefix('./')
            require(m.isfile() and n not in out and '..' not in Path(n).parts,'unexpected archive member '+n)
            out[n]=(t.extractfile(m).read(),m.mode)
        return out

def verify(path,target,version,mode="plain"):
    require(mode in ("plain","packed"),"invalid compression mode")
    outer=members(Path(path).read_bytes());require(set(outer)=={'debian-binary','data.tar.gz','control.tar.gz'},'outer scope')
    data=members(outer['data.tar.gz'][0]);control=members(outer['control.tar.gz'][0]);require(set(control)=={'control','preinst','postinst','prerm'},'control scope')
    fields=dict(line.split(': ',1) for line in control['control'][0].decode().splitlines());require(all(fields.get(k)==v for k,v in {'Package':PACKAGE,'Version':version,'Architecture':target,'Depends':'routerforge-core','Maintainer':'Fifth-Ace'}.items()),'control identity')
    binary='opt/bin/'+PACKAGE;init='opt/etc/init.d/S99'+PACKAGE;manifest='opt/share/routerforge/modules/server-manager/manifest.json';license='opt/share/licenses/'+PACKAGE+'/LICENSE'
    crypto_license='opt/share/licenses/'+PACKAGE+'/X-CRYPTO-LICENSE'
    sys_license='opt/share/licenses/'+PACKAGE+'/X-SYS-LICENSE'
    sftp_license='opt/share/licenses/'+PACKAGE+'/PKG-SFTP-LICENSE'
    fs_license='opt/share/licenses/'+PACKAGE+'/KR-FS-LICENSE'
    required={binary,init,manifest,license,crypto_license,sys_license,sftp_license,fs_license}
    require(required.issubset(data),'payload scope or implicit activation marker')
    ui_prefix='opt/share/routerforge/modules/server-manager/ui/'
    ui_files={name[len(ui_prefix):]:raw[0] for name,raw in data.items() if name.startswith(ui_prefix)}
    require(ui_files,'server manager UI bundle missing')
    standalone_ui.verify_bundle(ui_files,'server-manager')
    require(data[sftp_license][0]==(ROOT/'modules/server-manager/packaging/PKG-SFTP-LICENSE').read_bytes(),'pkg/sftp license')
    require(data[fs_license][0]==(ROOT/'modules/server-manager/packaging/KR-FS-LICENSE').read_bytes(),'kr/fs license')
    require(data[sys_license][0]==(ROOT/'modules/server-manager/packaging/X-SYS-LICENSE').read_bytes(),'x/sys license')
    require(data[crypto_license][0]==(ROOT/'modules/server-manager/packaging/X-CRYPTO-LICENSE').read_bytes(),'x/crypto license')
    for f in ['preinst','postinst','prerm']:
        require(control[f][0]==(ROOT/'modules/server-manager/packaging'/f).read_bytes() and control[f][1]&0o111,'control script '+f)
    require(data[init][0]==(ROOT/'modules/server-manager/packaging'/('S99'+PACKAGE)).read_bytes() and data[init][1]&0o111,'init script')
    require(data[license][0]==(ROOT/'LICENSE').read_bytes(),'license')
    m=json.loads(data[manifest][0]);require(m['id']=='server-manager' and m['version']==version and m['api_version']==1 and m['ui_entry']=='/api/modules/server-manager/ui/index.html' and m['lifecycle_version']==2,'module manifest')
    raw=data[binary][0];cls,end,machine={'aarch64-3.10':(2,1,183),'mips-3.4':(1,2,8),'mipsel-3.4':(1,1,8)}[target]
    require(raw[:4]==b'\x7fELF' and raw[4]==cls and raw[5]==end and struct.unpack_from('<H' if end==1 else '>H',raw,18)[0]==machine and (b'UPX!' in raw)==(mode=='packed'),'ELF target/compression')
    print('SERVER_MANAGER_IPK: PASS / '+target+' / '+hashlib.sha256(Path(path).read_bytes()).hexdigest())

def contract():
    docs={c:json.loads((ROOT/'release/channels'/f'{c}.json').read_text()) for c in ('dev','beta','stable')}
    sets={c:{x['package'] for x in d['components']} for c,d in docs.items()}
    require(len(docs['dev']['components'])==len(sets['dev'])==12 and len(docs['beta']['components'])==len(sets['beta'])==12 and len(docs['stable']['components'])==len(sets['stable'])==11 and sets['dev']==sets['beta'] and sets['beta']==sets['stable']|{PACKAGE},'channel topology')
    registry=json.loads((ROOT/'marketplace/registry/index.json').read_text());row=[e for e in registry['entries'] if e['id']=='server-manager'];require(len(row)==1 and row[0]['trust']['status']=='official' and row[0]['detection']['packages']==[PACKAGE] and row[0]['package_authoritative'],'registry entry')
    print('SERVER_MANAGER_CHANNEL_CONTRACT: PASS / DEV BETA 12 / STABLE 11')

if __name__=='__main__':
    if sys.argv[1:]==['--contract']:contract()
    else:verify(*sys.argv[1:])
