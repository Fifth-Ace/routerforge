#!/usr/bin/env python3
"""Validate candidate assets and metadata without publishing or touching /opt."""
import argparse
import gzip
import hashlib
import io
import json
from pathlib import Path
import runpy
import subprocess
import sys
import tarfile
import tempfile

ROOT=Path(__file__).resolve().parents[1]
TARGETS=('aarch64-3.10','mips-3.4','mipsel-3.4')
MACHINES={'aarch64-3.10':(2,1,183),'mips-3.4':(1,2,8),'mipsel-3.4':(1,1,8)}


def need(ok,msg):
    if not ok: raise RuntimeError(msg)


def load(p): return json.loads(p.read_text(encoding='utf-8'))


def command(*args):
    subprocess.run([str(x) for x in args],cwd=ROOT,check=True)


def member(data,name):
    with tarfile.open(fileobj=io.BytesIO(data),mode='r:gz') as t:
        m=[m for m in t if m.name.removeprefix('./')==name and m.isfile()]
        need(len(m)==1,'missing or duplicate member '+name)
        return t.extractfile(m[0]).read()


def packed_elf(raw,target,label):
    cls,end,machine=MACHINES[target]
    need(len(raw)>52 and raw[:4]==b'\x7fELF' and raw[4]==cls and raw[5]==end and int.from_bytes(raw[18:20],'little' if end==1 else 'big')==machine and b'UPX!' in raw,'packed ELF target mismatch '+label)


def candidate(dist,target,cfg,builder,commit):
    path=dist/builder['candidate_index_name']('beta',target)
    idx=load(path)
    need(idx.get('schema_version')==1 and idx.get('channel')=='beta' and idx.get('target')==target and idx.get('commit')==commit,'candidate identity '+target)
    rows=idx['components']; expected=cfg['components']
    need(len(rows)==len(expected)==12 and [x['id'] for x in rows]==[x['id'] for x in expected],'component topology '+target)
    seen=set()
    for r,c in zip(rows,expected):
        pkg=c['package']; v=c['version']; asset=pkg+'_'+builder['release_asset_version'](v)+'_'+target+'.ipk'
        need(r['package']==pkg and r['version']==v and r['asset']==asset and r['architecture']==target and r.get('min_core_version','')==c.get('min_core_version',''),'version/architecture '+pkg+'/'+target)
        need(r['url']=='https://github.com/Fifth-Ace/dns-monitor/releases/download/routerforge-beta/'+asset and r['canonical_url']=='https://github.com/Fifth-Ace/routerforge/releases/download/routerforge-beta/'+asset,'release origin '+pkg)
        p=dist/asset;need(p.is_file() and not p.is_symlink(),'missing package '+asset)
        need(p.stat().st_size==r['size_bytes'] and builder['sha256'](p)==r['sha256'],'size/hash mismatch '+asset)
        m=builder['read_ipk_metadata'](p)
        need(m['package']==pkg and m['version']==v and m['architecture']==target,'control identity '+asset)
        for k in ('installed_size_bytes','depends','conflicts'):
            need(m[k]==r[k],'control/index mismatch '+k+' '+asset)
        need(asset not in seen,'duplicate asset');seen.add(asset)
    actual={p.name for p in dist.glob('routerforge-*_'+target+'.ipk')}
    need(actual==seen,'unexpected or missing IPKs '+target)
    print('BETA_CANDIDATE_INDEX: PASS / '+target+' / 12 IPK / '+commit,flush=True)
    return path,idx


def runtime(dist,target,idx,check_qemu):
    rows={r['package']:r for r in idx['components']}
    dns=rows['routerforge-dns-router']
    command(sys.executable,ROOT/'scripts/verify-beta-dns-router-package.py',dist/dns['asset'],target,dns['version'],*(['--qemu'] if check_qemu else []))
    admin=rows['routerforge-admin']; admin_data=member((dist/admin['asset']).read_bytes(),'data.tar.gz')
    worker=member(admin_data,'opt/bin/routerforge-current-restore-worker')
    packed_elf(worker,target,'routerforge-current-restore-worker')
    if check_qemu:
        emulator={'mips-3.4':'qemu-mips','mipsel-3.4':'qemu-mipsel'}[target]
        with tempfile.TemporaryDirectory(prefix='rf-beta-restore-worker-') as folder:
            exe=Path(folder)/'routerforge-current-restore-worker'
            exe.write_bytes(worker);exe.chmod(0o700)
            subprocess.run([emulator,str(exe),'--self-check'],cwd=folder,check=True,timeout=90)
            sample=b'RouterForge packed recovery worker gzip smoke\n'*128
            output=subprocess.run([emulator,'-0','gzip',str(exe),'-dc'],cwd=folder,input=gzip.compress(sample),stdout=subprocess.PIPE,check=True,timeout=90)
            need(output.stdout==sample,'packed recovery worker gzip mismatch '+target)
        print('BETA_RESTORE_WORKER_QEMU: PASS / '+target+' / self-check and gzip',flush=True)
        return
    print('BETA_RESTORE_WORKER_PACKED: PASS / '+target,flush=True)
    server=rows['routerforge-server-manager']
    command(sys.executable,ROOT/'scripts/verify-server-manager-ipk.py',dist/server['asset'],target,server['version'],'packed')
    core=rows['routerforge-core']; outer=(dist/core['asset']).read_bytes(); data=member(outer,'data.tar.gz')
    for name in ('routerforge','rf-app-worker'):
        packed_elf(member(data,'opt/bin/'+name),target,name)
    print('BETA_CORE_WORKER_AND_SERVER: PASS / '+target+' / packed payload',flush=True)


def bootstrap(dist,docs,cfg,commit):
    out=dist/'beta-validation';out.mkdir(exist_ok=True)
    sums=[]
    for target,(path,idx) in docs.items():
        dest=out/('routerforge-beta-bootstrap-'+target+'.sh')
        command(sys.executable,ROOT/'scripts/render_bootstrap.py','--channel','beta','--final',path,'--output',dest)
        command('sh','-n',dest)
        core=next(r for r in idx['components'] if r['package']=='routerforge-core')
        text=dest.read_text(encoding='utf-8')
        need(core['sha256'] in text and core['canonical_url'] in text and ('https://git.fifthace.ru/FifthAce/routerforge/releases/download/routerforge-beta/'+core['asset']) in text,'bootstrap identity '+target)
        # Bootstrap installs only Core; every other module remains opt-in.
        for r in idx['components']:
            if r['package']!='routerforge-core':need(r['asset'] not in text,'bootstrap installs optional module')
            sums.append(r['sha256']+'  '+r['asset'])
    dest=out/'routerforge-beta-bootstrap.sh'
    command(sys.executable,ROOT/'scripts/render_universal_bootstrap.py','--channel','beta',*sum((['--target',t] for t in TARGETS),[]),'--output',dest)
    command('sh','-n',dest)
    for target in TARGETS:
        digest=hashlib.sha256((out/('routerforge-beta-bootstrap-'+target+'.sh')).read_bytes()).hexdigest()
        need(digest in dest.read_text(encoding='utf-8'),'universal dispatcher child digest '+target)
    (out/'routerforge-beta-SHA256SUMS').write_text('\n'.join(sorted(sums,key=lambda l:l.split()[-1]))+'\n',encoding='ascii')
    notes=out/'routerforge-beta-release-notes.md'
    command(sys.executable,ROOT/'scripts/render_release_notes.py','--channel','beta','--config',ROOT/'release/channels/beta.json','--final',docs[TARGETS[0]][0],'--output',notes,'--commit',commit)
    need(notes.read_bytes()==(ROOT/'docs'/('RELEASE_NOTES_'+cfg['release_version']+'.md')).read_bytes(),'canonical release notes mismatch')
    print('BETA_BOOTSTRAP_AND_NOTES: PASS / 3 child digests / core only / no install',flush=True)


def main():
    p=argparse.ArgumentParser();g=p.add_mutually_exclusive_group(required=True);g.add_argument('--target',choices=TARGETS);g.add_argument('--all',action='store_true')
    p.add_argument('--dist',type=Path,required=True);p.add_argument('--runtime',action='store_true');p.add_argument('--qemu',action='store_true');p.add_argument('--bootstrap',action='store_true');args=p.parse_args()
    import os,re
    commit=os.environ.get('GITHUB_SHA','');need(re.fullmatch('[a-f0-9]{40}',commit),'missing exact CI SHA')
    cfg=load(ROOT/'release/channels/beta.json');builder=runpy.run_path(str(ROOT/'scripts/build_routerforge_channel.py'))
    builder['validate_release_train'](cfg,'beta',cfg['components'])
    docs={t:candidate(args.dist,t,cfg,builder,commit) for t in (TARGETS if args.all else (args.target,))}
    if args.target:runtime(args.dist,args.target,docs[args.target][1],args.qemu) if args.runtime or args.qemu else command(sys.executable,ROOT/'scripts/verify-beta-dns-router-package.py',args.dist/next(r['asset'] for r in docs[args.target][1]['components'] if r['package']=='routerforge-dns-router'),args.target,next(r['version'] for r in docs[args.target][1]['components'] if r['package']=='routerforge-dns-router'))
    if args.all:
        all_assets={r['asset'] for _,idx in docs.values() for r in idx['components']}
        need(len(all_assets)==36 and {p.name for p in args.dist.glob('routerforge-*.ipk')}==all_assets,'multiarch IPK topology')
        print('MULTIARCH_BETA_CANDIDATE=PASS / 36 IPK / 12 per target',flush=True)
    if args.bootstrap:
        need(args.all,'bootstrap requires all targets');bootstrap(args.dist,docs,cfg,commit)


if __name__=='__main__':main()
