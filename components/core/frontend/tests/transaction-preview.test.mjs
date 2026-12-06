import test from 'node:test';
import assert from 'node:assert/strict';
import { previewSelection, selectionKey, previewMatches, transactionProgress, executionRequest, updateRows, updateRunning } from '../src/lib/transaction-preview.js';
const commit = 'a'.repeat(40);
const row = { package: 'routerforge-core', installed_version: 'old', target_version: 'new' };
test('only server supplied exact release selection', () => {
  assert.deepEqual(previewSelection({release_commit:commit,eligible_packages:[row,row,{package:'foreign'}]}),[row]);
  assert.deepEqual(previewSelection({release_commit:'wrong',eligible_packages:[row]}),[]);
  assert.notEqual(selectionKey({release_commit:commit,eligible_packages:[row]}),selectionKey({release_commit:commit,eligible_packages:[{...row,installed_version:'changed'}]}));
});
test('preview is tied to selection and release; admission is checked separately', () => {
  const p={execution_available:false,plan:{commit,channel:'dev',target:'aarch64-3.10',packages:[{name:row.package}]},plan_sha256:'b'.repeat(64)};
  assert.equal(previewMatches(p,commit,[row.package]),true);
  assert.equal(previewMatches(p,'c'.repeat(40),[row.package]),false);
  assert.equal(previewMatches({...p,plan:{...p.plan,target:'mips-3.4'}},commit,[row.package]),false);
  assert.equal(previewMatches({...p,plan:{...p.plan,packages:{}}},commit,[row.package]),false);
  assert.equal(previewMatches(p,commit,[]),false);
  assert.equal(previewMatches({...p,execution_available:true},commit,[row.package]),true);
});
test('journal progress is verified packages, not speculative percent', () => {
  assert.deepEqual(transactionProgress({plan:{packages:[1,2]},journal:{next:1}}),{verified:1,total:2});
  assert.equal(transactionProgress({plan:{packages:[1]},journal:{next:2}}),null);
  assert.equal(transactionProgress({}),null);
});

test('execution requires current admitted plan and exact confirmation', () => {
  const snapshot={release_commit:commit,eligible_packages:[row],execution_available:true,slot:{state:'idle'}};
  const preview={execution_available:true,plan:{id:'1'.repeat(32),commit,channel:'dev',target:'aarch64-3.10',packages:[{name:row.package,version:row.target_version}]},plan_sha256:'b'.repeat(64),management:[{package:row.package,state:'management_ready'}]};
  assert.deepEqual(executionRequest(snapshot,preview,[row.package]),{id:preview.plan.id,expected_commit:commit,packages:[row.package],plan_sha256:preview.plan_sha256,confirm:'EXECUTE:'+preview.plan_sha256});
  for(const s of [{...snapshot,execution_available:false},{...snapshot,slot:{state:'applying'}},{...snapshot,slot:{state:'completed',busy:true}},{...snapshot,release_commit:'c'.repeat(40)},{...snapshot,eligible_packages:[]}]) assert.equal(executionRequest(s,preview,[row.package]),null);
  for(const p of [{...preview,execution_available:false},{...preview,plan:{...preview.plan,id:'bad'}}]) assert.equal(executionRequest(snapshot,p,[row.package]),null);
});

test('manual new plan after failure does not require management health',()=>{
 const snapshot={release_commit:commit,eligible_packages:[row],execution_available:true,slot:{state:'recovery_required'}};
 const preview={execution_available:true,plan:{id:'1'.repeat(32),commit,channel:'dev',target:'aarch64-3.10',packages:[{name:row.package,version:row.target_version}]},plan_sha256:'b'.repeat(64)};
 assert.ok(executionRequest(snapshot,preview,[row.package]));
 const slot={state:'preparing',plan:{packages:[{name:'a'},{name:'b'}]},journal:{downloaded:1,next:0}};
 assert.deepEqual(updateRows(slot).map(p=>p.state),['downloaded','downloading']);assert.ok(updateRunning(slot));
 assert.deepEqual(updateRows({...slot,state:'verifying',journal:{next:1}}).map(p=>p.state),['completed','verifying']);
 assert.equal(updateRunning({...slot,state:'recovery_required'}),false);
});

test('parallel download progress counts real bytes not queue positions',async()=>{
 const {downloadStats,progressRows}=await import('../src/lib/transaction-preview.js');
 const slot={state:'preparing',plan:{id:'job',packages:[{name:'a',size:100},{name:'b',size:200},{name:'c',size:100}]},journal:{next:0,downloaded:0}};
 const reports=[{id:'job',name:'b',bytes:200,state:'downloaded'},{id:'job',name:'c',bytes:50,state:'downloading',rate:20},{id:'old',name:'a',bytes:100,state:'downloaded'}];
 const s=downloadStats(slot,reports);
 assert.equal(s.bytes,250);assert.equal(s.percent,62);assert.equal(s.rate,20);
 assert.deepEqual(progressRows(slot,reports).map(x=>x.state),['queued','downloaded','downloading']);
 assert.equal(downloadStats({...slot,state:'applying'},reports).percent,100);
});

import { displayVersion, updateIndicatorState, integrationDescription } from '../src/lib/app-center-ux.js';
test('header indicator expires successful operation and retains dismissible failure', () => {
  const slot={state:'completed',plan:{id:'job1'},journal:{finished_at:100}};
  assert.equal(updateIndicatorState({slot,now:102000}),'success');
  assert.equal(updateIndicatorState({slot,now:105000}),'');
  assert.equal(updateIndicatorState({slot,now:200000,running:true}),'active');
  assert.equal(updateIndicatorState({slot,now:200000,launching:true,dismissed:'job1'}),'active');
  assert.equal(updateIndicatorState({slot:{...slot,state:'recovery_required'},now:200000}),'error');
  assert.equal(updateIndicatorState({slot:{...slot,state:'recovery_required'},dismissed:'job1'}),'');
  assert.equal(updateIndicatorState({slot:{...slot,state:'failed',plan:{id:'job2'}},dismissed:'job1'}),'error');
  assert.equal(updateIndicatorState({}),'');
});
test('versions are formatted once and unknown descriptions are not invented', () => {
  assert.equal(displayVersion('vv0.107.79-1'),'v0.107.79-1');
  assert.equal(displayVersion('1~dev.r1475.117c414afe57'),'v1~dev.r1475.117c414afe57');
  assert.equal(displayVersion(''),'—');
  const item={id:'kvas',kind:'integration',description:'Domain-selective routing/VPN toolkit using ipset with dnsmasq/dnscrypt or AdGuard Home.'};
  assert.match(integrationDescription(item,'ru'),/маршрутизация/i);
  assert.equal(integrationDescription(item,'en'),item.description);
  assert.equal(integrationDescription({...item,id:'unknown'},'ru'),item.description);
  assert.equal(integrationDescription({...item,source:'user-source'},'ru'),item.description);
  assert.equal(integrationDescription({...item,id:'constructor'},'ru'),item.description);
  assert.equal(integrationDescription({...item,description:'Собственное описание'},'ru'),'Собственное описание');
});

import { mergeOperationHistory, transactionHistoryDetail } from '../src/lib/unified-history.js';
test('unified history preserves legacy entries and deduplicates the terminal active transaction',()=>{
  const legacy=[{id:'legacy-1',target:'AWG',state:'succeeded',started_at:'2026-11-27T00:00:00Z'}];
  const history=[{id:'a',state:'completed',package_count:2,started_at:100,finished_at:110},{id:'b',state:'failed',package_count:1,started_at:50}];
  const slot={state:'completed',plan:{id:'a',commit:'c',packages:[{name:'routerforge-core',version:'r1477'}]},journal:{next:1,started_at:100,finished_at:115}};
  const result=mergeOperationHistory(legacy,{history,slot});
  assert.equal(result.length,3);assert.equal(result[0],legacy[0]);
  const a=result.find(x=>x.transaction_id==='a');assert.equal(a.state,'succeeded');assert.equal(a.target_version,'r1477');assert.equal(a.verified_count,1);
  assert.equal(result.find(x=>x.transaction_id==='b').state,'failed');
  assert.equal(mergeOperationHistory([],{slot:{...slot,state:'applying',busy:true}}).length,0);
  assert.equal(mergeOperationHistory([],{slot:{...slot,state:'cancelled'}})[0].state,'cancelled');
});
test('archived history details preserve real log and refuse mismatched identity',()=>{
  const job={transaction_id:'a',state:'succeeded'};
  const detail={slot:{plan:{id:'a',packages:[{name:'routerforge-core'}]}},log:'one\ntwo',log_available:true,log_truncated:true};
  const result=transactionHistoryDetail(job,detail);assert.deepEqual(result.lines,['one','two']);assert.deepEqual(result.packages,['routerforge-core']);assert.ok(result.log_truncated);
  assert.throws(()=>transactionHistoryDetail(job,{slot:{plan:{id:'b'}}}));
  assert.equal(transactionHistoryDetail(job,{...detail,log_available:false}).log_available,false);
});

test('full byte count is finalizing, not completed or still downloading',async()=>{
  const {downloadStats,progressRows}=await import('../src/lib/transaction-preview.js');
  const slot={state:'preparing',plan:{id:'q',packages:[{name:'routerforge-dns',size:100}]},journal:{downloaded:0,next:0}};
  const entry={id:'q',name:'routerforge-dns',bytes:100,rate:500,source:'GitHub'};
  for(const state of ['downloading','finalizing','checking','staging']){
    const d=[{...entry,state}]; const stats=downloadStats(slot,d);
    assert.equal(stats.percent,100);assert.equal(stats.finished,0);assert.equal(stats.rate,0);
    assert.equal(progressRows(slot,d)[0].state,state==='downloading'?'finalizing':state);
  }
  const done=[{...entry,state:'downloaded'}];
  assert.equal(downloadStats(slot,done).finished,1);
  assert.equal(progressRows(slot,done)[0].state,'downloaded');
  const partial=[{...entry,state:'downloading',bytes:50}];
  assert.equal(downloadStats(slot,partial).rate,500);
  assert.equal(progressRows(slot,partial)[0].state,'downloading');
});

import { opkgLockWaiting } from '../src/lib/transaction-preview.js';
test('OPKG lock wait belongs to the current package and stops on retry or failure',()=>{
  const slot={state:'applying',plan:{packages:[{name:'routerforge-profiling'},{name:'routerforge-core'}]},journal:{next:1}};
  const log='INSTALL_DONE routerforge-profiling elapsed_ms=738 error=<nil>\nINSTALL routerforge-core\nOPKG_LOCK_WAIT routerforge-core retry=1/6\n';
  assert.equal(opkgLockWaiting(slot,log),'routerforge-core');
  assert.equal(opkgLockWaiting(slot,log+'OPKG_LOCK_RETRY routerforge-core retry=1/6\n'),'');
  assert.equal(opkgLockWaiting(slot,log+'INSTALL_DONE routerforge-core elapsed_ms=900 error=<nil>\n'),'');
  assert.equal(opkgLockWaiting({...slot,state:'recovery_required'},log),'');
  assert.equal(opkgLockWaiting({...slot,journal:{next:0}},log),'');
  assert.equal(opkgLockWaiting(slot,'prefix OPKG_LOCK_WAIT routerforge-core retry=1/6'),'');
});

import { reviewCatalogAction, officialDowngradeRows } from '../src/lib/app-center-ux.js';
const intentItem={id:'sample',name:'Sample',registry_source:'src-123',trust:{status:'unverified'}};
function intentFixture(overrides={}) {
  const log=[];
  return {log, args:{item:intentItem,action:'install',riskText:'SOURCE RISK',describe:p=>'PLAN '+p.packages.join(','),
    preflight:async r=>{log.push(['preview',r]);return {allowed:true,packages:['test'],method:'opkg',warnings:['warning']};},
    ask:message=>{log.push(['review',message]);return true;},...overrides}};
}
test('unverified install combines source and plan review once after preflight',async()=>{
  const {args,log}=intentFixture();const result=await reviewCatalogAction(args);
  assert.deepEqual(log,[['preview',{kind:'catalog',target:'sample',action:'install',confirm:'UNVERIFIED'}],['review','SOURCE RISK\n\nPLAN test']]);
  assert.equal(result.state,'approved');assert.equal(result.request.confirm,'UNVERIFIED');
});
test('cancelled and rejected previews cannot return an executable request',async()=>{
  const {args,log}=intentFixture({ask:()=>false});assert.deepEqual(await reviewCatalogAction(args),{state:'cancelled'});assert.equal(log.length,1);
  const b=intentFixture({preflight:async()=>({allowed:false,reason:'denied'}),ask:()=>assert.fail('rejected preview prompted')});
  assert.deepEqual(await reviewCatalogAction(b.args),{state:'rejected',reason:'denied'});
});
test('only an admitted ordinary official installation skips redundant review',async()=>{
  const plain={id:'monitoring',registry_source:'routerforge-official'};
  const ok={allowed:true,method:'routerforge-release',packages:['routerforge-monitoring']};
  const f=intentFixture({item:plain,officialInstall:true,preflight:async()=>ok,ask:()=>assert.fail('ordinary install prompted')});
  assert.equal((await reviewCatalogAction(f.args)).state,'approved');
  for(const delta of [{action:'update'},{action:'remove',typed:'Sample'},{officialInstall:false},{item:intentItem},{preflight:async()=>({...ok,warnings:['low space']})},{preflight:async()=>({...ok,method:'script'})}]){
    let count=0;const r=await reviewCatalogAction({...f.args,...delta,ask:()=>{count++;return false;}});assert.equal(count,1);assert.equal(r.state,'cancelled');
  }
});
test('typed removal remains exact; no unverified token is substituted',async()=>{
  const {args,log}=intentFixture({action:'remove',typed:'Sample'});const r=await reviewCatalogAction(args);
  assert.equal(log[0][1].confirm,'Sample');assert.equal(r.request.confirm,'Sample');assert.equal(log[1][1],'PLAN test');
});
test('downgrade disclosure uses only exact preview versions',()=>{
  assert.deepEqual(officialDowngradeRows({packages:[{name:'a',version:'1'}]}),[]);
  assert.deepEqual(officialDowngradeRows({packages:[{name:'a',version:'1'},{name:'b',version:'2'}],downgrade_from:{a:'3'}}),[{name:'a',from:'3',to:'1'}]);
});

test('pending OPKG preflight does not blame a download or a package that was not attempted', () => {
  const plan={packages:[{name:'routerforge-network-tools'},{name:'routerforge-core'}]};
  const slot={state:'failed',plan,journal:{phase:'failed',next:0,downloaded:0,error_code:'package_precheck_failed'}};
  assert.deepEqual(updateRows(slot).map(p=>p.state),['queued','queued']);
  assert.deepEqual(updateRows({...slot,journal:{...slot.journal,next:1,downloaded:2}}).map(p=>p.state),['completed','downloaded']);
});
