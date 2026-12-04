import {test} from 'node:test';
import assert from 'node:assert/strict';
import {parseTransfer,exportCatalog,validateCatalogSnapshot,mergeCatalog,serializeTransfer,exportProxyProfile,importProxyProfile,certificateDays,listenerRows,MAX_TRANSFER_BYTES} from '../src/lib/server-transfer.js';
const uid=n=>`${String(n).padStart(8,'0')}-1111-4111-8111-111111111111`;
const D=uid(1),C=uid(2),E=uid(3),D2=uid(4),C2=uid(5),E2=uid(6);
const d=(extra={})=>({id:D,name:'Master',kind:'linux',tags:['vps'],enabled:true,revision:8,...extra});
const e=(extra={})=>({id:E,scope:'external',scheme:'https',host:'example.org',port:2233,priority:0,trustProfileRef:null,...extra});
const c=(extra={})=>({id:C,deviceId:D,protocol:'https',adapterId:'rfs-api',transport:'direct',endpoints:[e()],credentialRef:null,enabled:true,purpose:'monitor',timeoutMs:5000,...extra});
const p=(extra={})=>({connectionId:C,intervalSec:60,timeoutMs:3000,maxRetries:0,backoffSec:30,enabled:true,...extra});
const current=(extra={})=>({generation:11,etag:'exact-revision',catalog:{schemaVersion:1,devices:[d()],connections:[c()],checkPolicies:[p()],policyObjects:[],...extra}});
const empty=()=>current({devices:[],connections:[],checkPolicies:[]});
const clone=x=>JSON.parse(JSON.stringify(x));
const profile=()=>({name:'demo_1',bind:'127.0.0.1',listen:443,redirectPort:80,hosts:[{domain:'example.org',certificate:'/root/cert/example.org/fullchain.pem',key:'/root/cert/example.org/privkey.pem',routes:[{path:'/',upstreamHost:'127.0.0.1',upstreamPort:8080,scheme:'http',upstreamCA:null,upstreamName:null,websocket:true,connectTimeout:3,readTimeout:10,healthPath:'/',expectedStatus:200}]}]});

test('export projects only schema metadata, redacts references, excludes custom URLs and policy groups',()=>{
 const src=current({devices:[d(),d({id:D2,name:'Other'})],connections:[c({credentialRef:uid(8),token:'SECRET',endpoints:[e({trustProfileRef:uid(9),privateKey:'SECRET'})]}),c({id:C2,deviceId:D2,endpoints:[e({id:E2,publicPath:'/sensitive-token'})]})],checkPolicies:[p(),p({connectionId:C2})],policyObjects:[{secret:'SECRET'}]});
 const out=exportCatalog(src);assert.equal(out.omittedCustomPaths,1);assert.equal(out.connections.length,1);assert.equal(out.checkPolicies.length,1);assert.equal(out.connections[0].credentialRef,null);assert.equal(out.connections[0].endpoints[0].trustProfileRef,null);assert.doesNotMatch(serializeTransfer(out),/SECRET|sensitive-token|policyObjects|privateKey/);assert.equal(src.catalog.connections[0].credentialRef,uid(8));assert.deepEqual(exportCatalog(src,[D2]).devices.map(x=>x.id),[D2]);assert.equal(out.source.generation,11);
});
test('strict JSON rejects duplicate keys, trailing input, depth, bad UTF8-equivalent escape syntax and size',()=>{
 assert.throws(()=>parseTransfer('{"x":1,"\\u0078":2}'),/DUPLICATE_KEY/);assert.throws(()=>parseTransfer('{}{}'),/JSON/);assert.throws(()=>parseTransfer('['.repeat(26)+'0'+']'.repeat(26)),/DEPTH/);assert.throws(()=>parseTransfer('"\\q"'),/JSON/);assert.throws(()=>parseTransfer(' '.repeat(MAX_TRANSFER_BYTES+1)),/SIZE/);assert.deepEqual(parseTransfer('{"a":[1,true,null,"x"]}'),{a:[1,true,null,'x']});
});
test('snapshot validation rejects unknown secret fields, refs, duplicate IDs, orphan policies, malformed path',()=>{
 const base=exportCatalog(current());for(const mutate of [s=>s.devices[0].password='x',s=>s.connections[0].credentialRef=uid(8),s=>s.connections[0].endpoints[0].trustProfileRef=uid(9),s=>s.devices.push(clone(s.devices[0])),s=>s.checkPolicies[0].connectionId=C2,s=>s.connections[0].endpoints[0].publicPath='/sensitive',s=>s.connections[0].endpoints[0].host='user:pass@example.org']){const x=clone(base);mutate(x);assert.throws(()=>validateCatalogSnapshot(x));}
});
test('new IDs imported disabled, idempotent round trip without deletion or credential changes',()=>{
 const snapshot=exportCatalog(current());const base=empty();base.catalog.policyObjects=[{id:'unchanged'}];const original=clone(base);const a=mergeCatalog(base,snapshot);assert.equal(a.changed,3);assert.equal(a.draft.devices[0].enabled,false);assert.equal(a.draft.devices[0].revision,1);assert.equal(a.draft.connections[0].enabled,false);assert.equal(a.draft.checkPolicies[0].enabled,false);assert.deepEqual(a.draft.policyObjects,original.catalog.policyObjects);assert.deepEqual(base,original);const b=mergeCatalog({generation:12,etag:'new',catalog:a.draft},snapshot);assert.equal(b.changed,0);assert.equal(b.rows.filter(x=>x.status==='same').length,3);assert.deepEqual(b.draft,a.draft);
});
test('metadata conflict keep local by default, explicit source update preserves local enable, local refs and revision',()=>{
 const local=current({connections:[c({credentialRef:uid(8),endpoints:[e({trustProfileRef:uid(9)})]})],policyObjects:[{id:'p',members:[{kind:'device',value:D}]}]});const snapshot=exportCatalog(current({devices:[d({name:'Changed',tags:['new'],enabled:false,revision:25})],connections:[c({timeoutMs:6000,enabled:false})],checkPolicies:[p({intervalSec:120,enabled:false})]}));
 const keep=mergeCatalog(local,snapshot);assert.equal(keep.changed,0);assert.equal(keep.rows.filter(r=>r.status==='conflict').length,3);assert.deepEqual(keep.draft,local.catalog);
 const source=Object.fromEntries(keep.rows.map(r=>[r.key,'source']));const use=mergeCatalog(local,snapshot,source);assert.equal(use.changed,3);assert.equal(use.draft.devices[0].name,'Changed');assert.equal(use.draft.devices[0].revision,9);assert.equal(use.draft.devices[0].enabled,true);assert.equal(use.draft.connections[0].timeoutMs,6000);assert.equal(use.draft.connections[0].enabled,true);assert.equal(use.draft.connections[0].credentialRef,uid(8));assert.equal(use.draft.connections[0].endpoints[0].trustProfileRef,uid(9));assert.equal(use.draft.checkPolicies[0].intervalSec,120);assert.equal(use.draft.checkPolicies[0].enabled,true);assert.deepEqual(use.draft.policyObjects,local.catalog.policyObjects);
});
test('endpoint drift and reused endpoint ID cannot rebind existing credentials or create dangling policy',()=>{
 const local=current();const snapshot=exportCatalog(current({connections:[c({endpoints:[e({host:'changed.example.org'})]})],checkPolicies:[p({intervalSec:120})]}));const merge=mergeCatalog(local,snapshot,{['connection:'+C]:'source',['policy:'+C]:'source'});assert.equal(merge.changed,0);assert.equal(merge.rows.filter(r=>r.status==='binding-conflict').length,2);assert.deepEqual(merge.draft,local.catalog);
 const second=exportCatalog(current({devices:[d({id:D2})],connections:[c({id:C2,deviceId:D2})],checkPolicies:[p({connectionId:C2})]}));const add=mergeCatalog(local,second);assert.equal(add.changed,1);assert.equal(add.draft.connections.length,1);assert.equal(add.draft.checkPolicies.length,1);assert.equal(add.rows.filter(r=>r.status==='binding-conflict').length,2);
});
test('local-only rows preserved; distinct IDs never deduplicated by IP',()=>{
 const local=current({devices:[d({id:D2})],connections:[c({id:C2,deviceId:D2,endpoints:[e({id:E2})]})],checkPolicies:[p({connectionId:C2})]});const out=mergeCatalog(local,exportCatalog(current()));assert.equal(out.localOnly,3);assert.equal(out.changed,3);assert.equal(out.draft.devices.length,2);assert.equal(out.draft.connections.length,2);
});
test('device type conflict blocks dependent new connection',()=>{
 const a=current({devices:[d({kind:'nas'})]});const s=exportCatalog(current({connections:[c({id:C2,endpoints:[e({id:E2})]})],checkPolicies:[p({connectionId:C2})]}));const r=mergeCatalog(a,s,{['device:'+D]:'source'});assert.equal(r.changed,0);assert.equal(r.rows.filter(x=>x.status==='binding-conflict').length,3);assert.deepEqual(r.draft,a.catalog);
});
test('proxy profile round trip preserves certificate path only and supports public ports',()=>{
 const src=profile(),wire=exportProxyProfile(src);assert.deepEqual(importProxyProfile(parseTransfer(serializeTransfer(wire))),src);assert.equal(wire.profile.listen,443);assert.throws(()=>exportProxyProfile({...src,privateKey:'secret'}));assert.throws(()=>importProxyProfile({...wire,profile:{...src,hosts:[{...src.hosts[0],key:'-----BEGIN PRIVATE KEY-----'}]}}));assert.throws(()=>importProxyProfile({...wire,profile:{...src,hosts:[{...src.hosts[0],routes:[{...src.hosts[0].routes[0],unexpected:'secret'}]}]}}));
});
test('inventory formatting handles IPv6 and invalid date',()=>{
 assert.deepEqual(listenerRows(['[::]:443','*:2202','127.0.0.1:80','127.0.0.53%lo:53']),[{address:'127.0.0.53%lo',port:'53'},{address:'127.0.0.1',port:'80'},{address:'[::]',port:'443'},{address:'*',port:'2202'}]);assert.equal(certificateDays('Feb 22 10:22:53 2027 GMT',Date.parse('Dec 4 00:00:00 2026 GMT')),80);assert.equal(certificateDays('invalid'),null);assert.equal(certificateDays('2020-01-01T00:00:00Z',Date.parse('2020-01-02T00:00:00Z')),-1);
});
