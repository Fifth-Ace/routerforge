#!/usr/bin/env python3
"""Generate both telemetry allowlists from the existing official release manifests."""
import argparse
import json
from pathlib import Path
import re

ROOT=Path(__file__).resolve().parents[1]
BEGIN='BEGIN GENERATED OFFICIAL TELEMETRY MODULES'
END='END GENERATED OFFICIAL TELEMETRY MODULES'


def catalog(root):
    modules={}
    for channel in ('stable','beta','dev'):
        data=json.loads((root/'release/channels'/f'{channel}.json').read_text(encoding='utf-8'))
        for item in data['components']:
            ident,pkg=item['id'],item['package']
            if ident=='routerforge-core' and pkg=='routerforge-core': continue
            if not re.fullmatch(r'[a-z0-9][a-z0-9-]{0,47}',ident) or pkg!='routerforge-'+ident:
                raise ValueError(f'Unsupported official package mapping: {ident}')
            if ident in modules and modules[ident]!=pkg: raise ValueError('conflicting catalog entry')
            modules[ident]=pkg
    return dict(sorted(modules.items()))


def sync(root,check=False):
    modules=catalog(root)
    # Match gofmt's alignment for the generated map.
    width=max(len(json.dumps(k))+1 for k in modules)
    go=['var officialModules = map[string]string{']
    for ident,pkg in modules.items():
        key=json.dumps(ident)+':'
        go.append('\t'+key+' '*(width-len(key)+1)+json.dumps(pkg)+',')
    go.extend(['}', ''])
    py=['MODULES = frozenset((']+['    '+json.dumps(k)+',' for k in modules]+['))']
    for rel,comment,body in [('internal/telemetry/telemetry.go','//',go),('services/telemetry-collector/collector.py','#',py)]:
        p=root/rel; old=p.read_text(encoding='utf-8')
        start=comment+' '+BEGIN+'\n'; end='\n'+comment+' '+END
        if old.count(start)!=1 or old.count(end)!=1: raise ValueError(f'catalog markers missing: {rel}')
        a,rest=old.split(start,1); _,b=rest.split(end,1)
        new=a+start+'\n'.join(body)+end+b
        if check:
            # gofmt may represent the same aligned map with different whitespace.
            if rel.endswith('.go'):
                if re.sub(r'[\t ]+',' ',old)!=re.sub(r'[\t ]+',' ',new): raise ValueError(f'Catalog drift: {rel}; run scripts/sync-telemetry-modules.py')
            elif old!=new: raise ValueError(f'Catalog drift: {rel}; run scripts/sync-telemetry-modules.py')
        else: p.write_bytes(new.encode('utf-8'))
    print(f'TELEMETRY CATALOG: {len(modules)} official modules',flush=True)

if __name__=='__main__':
    p=argparse.ArgumentParser();p.add_argument('--check',action='store_true');args=p.parse_args();sync(ROOT,args.check)
