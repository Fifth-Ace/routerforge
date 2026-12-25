import { test } from 'node:test';
import assert from 'node:assert/strict';
import { backupProgress as p, progressBytes, progressETA, isRecoveryResult, shouldOpenRecovery } from './backup-progress.mjs';
const restore=(o={})=>p({mode:'restore',...o});
const capture=(o={})=>p({mode:'capture',...o,job:{kind:'full-capture',...o.job}});
const states=x=>x.steps.map(s=>s.status);
test('compressed upload: measured percent and ETA for this stage only',()=>{
  const r=restore({uploading:true,uploadLoaded:250,uploadTotal:1000,uploadRate:50});
  assert.equal(r.percent,25);assert.equal(r.eta,15);assert.equal(r.total,1000);assert.equal(r.entries,null);assert.deepEqual(states(r),['active','pending','pending','pending','pending']);
});
test('upload complete is server verification, not recovery complete',()=>{
  const r=restore({uploading:true,uploadLoaded:1000,uploadTotal:1000,uploadRate:50});assert.equal(r.percent,null);assert.equal(r.terminal,false);assert.equal(r.rate,null);assert.match(r.hint,/проверяет архив/);
});
test('NAS receive phase has no reported total or estimated progress',()=>{
  const r=restore({busy:true,job:{phase:'receive',bytes:0,entries:0}});assert.equal(r.percent,null);assert.equal(r.eta,null);assert.equal(r.steps[0].status,'active');
});
test('initial prepare job is not proof of completed archive verification',()=>{
  const r=restore({busy:true,job:{phase:'prepare',bytes:0,entries:0}});assert.equal(r.steps[0].status,'active');assert.equal(r.steps[1].status,'pending');
});
test('archive verification phase does not use compressed archive size',()=>{
  const r=restore({busy:true,job:{phase:'verify',bytes:1800,entries:22,bytes_per_second:500,full:{archive:{size:1000}}}});assert.equal(r.percent,null);assert.equal(r.eta,null);assert.equal(r.bytes,1800);assert.equal(r.rate,500);
});
test('actual preparation counts and stage progression',()=>{
  const r=restore({busy:true,job:{phase:'prepare',bytes:1800,entries:22,bytes_per_second:500,full:{archive:{size:1000}}}});assert.equal(r.percent,null);assert.deepEqual(states(r),['done','active','pending','pending','pending']);assert.equal(r.entries,22);
});
test('ready is not running or restored',()=>{
  const r=restore({restoreState:'prepared'});assert.equal(r.showBar,false);assert.equal(r.terminal,false);assert.deepEqual(states(r),['done','done','ready','pending','pending']);
});
test('activation is indeterminate and hides stale bytes',()=>{
  for(const restoreState of ['activation_pending','switching']){const r=restore({restoreState,job:{bytes:999,phase:'prepare',bytes_per_second:400}});assert.equal(r.showBar,true);assert.equal(r.percent,null);assert.equal(r.bytes,null);assert.equal(r.showMetrics,false);assert.equal(r.steps[3].status,'active');}
});
test('connection loss does not pretend that activation completed',()=>{
  const r=restore({restoreState:'switching',statusKnown:false});assert.equal(r.tone,'waiting');assert.equal(r.terminal,false);assert.equal(r.steps[3].status,'waiting');
});
test('stale busy progress is not displayed while status is unknown',()=>{
  const r=restore({busy:true,statusKnown:false,job:{phase:'prepare',bytes:25,bytes_per_second:10}});assert.equal(r.showMetrics,false);assert.equal(r.steps[1].status,'waiting');
});
test('restored is terminal only after confirmed status',()=>{
  const r=restore({restoreState:'restored'});assert.equal(r.tone,'success');assert.equal(r.showBar,false);assert.deepEqual(states(r),Array(5).fill('done'));assert.equal(restore({restoreState:'restored',statusKnown:false}).terminal,false);
});
test('restored_unverified never promises service health or full success',()=>{
  const r=restore({restoreState:'restored_unverified'});assert.equal(r.tone,'warning');assert.equal(r.terminal,true);assert.equal(r.steps[3].status,'warning');assert.equal(r.steps[4].status,'warning');assert.match(r.hint,/не подтверждена/);
  assert.equal(r.title,'Данные восстановлены, службы требуют проверки');
  assert.equal(restore({restoreState:'restored_unverified',locale:'en'}).title,'Data restored, services need verification');
});
test('rollback is not displayed as successful restoration',()=>{
  for(const restoreState of ['rolled_back','rolled_back_unverified']){const r=restore({restoreState});assert.equal(r.tone,'warning');assert.match(r.title,/Прежняя/);assert.notEqual(r.steps[3].status,'done');}
});
test('capture stage shows actual bytes and no fabricated total',()=>{
  const r=capture({busy:true,job:{phase:'capture',bytes:500,entries:10,bytes_per_second:100}});assert.equal(r.percent,null);assert.equal(r.eta,null);assert.deepEqual(states(r),['done','active','pending']);
});
test('verify stage completes only previous capture stages',()=>{
  const r=capture({busy:true,job:{phase:'verify',bytes:500}});assert.deepEqual(states(r),['done','done','active']);assert.equal(r.terminal,false);
});
test('external transfer uses transfer_total, only during transfer',()=>{
  const r=capture({busy:true,job:{phase:'transfer',bytes:400,transfer_total:1000,bytes_per_second:200}});assert.equal(r.percent,40);assert.equal(r.eta,3);assert.deepEqual(states(r),['done','done','done','active','pending']);
  const checked=capture({busy:true,job:{phase:'remote-verify',bytes:400,transfer_total:1000,bytes_per_second:200}});assert.equal(checked.percent,null);assert.equal(checked.eta,null);assert.equal(checked.steps[4].status,'active');
});
test('a contradictory count is unknown, not clamped to 100%',()=>{
  const r=capture({busy:true,job:{phase:'transfer',bytes:1001,transfer_total:1000,bytes_per_second:50}});assert.equal(r.percent,null);assert.equal(r.eta,null);assert.equal(r.total,null);
});
test('backup success local or external',()=>{
  for(const ext of [false,true]){const r=capture({job:{phase:'complete',state:'full_verified',external_copied:ext}});assert.equal(r.tone,'success');assert.equal(r.terminal,true);assert.deepEqual(states(r),Array(ext?5:3).fill('done'));}
});
test('cancel stays waiting and is never a terminal success',()=>{
  const r=capture({busy:true,job:{phase:'capture',state:'cancelling'}});assert.equal(r.tone,'waiting');assert.equal(r.terminal,false);assert.match(r.hint,/Отмена/);
});
test('generic import switches from upload to verification',()=>{
  assert.equal(p({uploading:true,uploadLoaded:500,uploadTotal:1000}).percent,50);
  const r=p({uploading:true,uploadLoaded:1000,uploadTotal:1000});assert.equal(r.percent,null);assert.deepEqual(states(r),['done','active']);
});
test('selective capture can show bytes without fictional phases',()=>{
  const r=p({busy:true,job:{kind:'capture',bytes:200,entries:4}});assert.equal(r.steps.length,1);assert.equal(r.bytes,200);assert.equal(r.percent,null);
});
test('formatting and English localization',()=>{
  assert.equal(progressBytes(1572864),'1.5 MiB');assert.equal(progressETA(65,'en'),'1 min 5 s');assert.equal(progressETA(null),'—');assert.equal(restore({locale:'en',restoreState:'restored'}).title,'System restored');
});

test('terminal recovery results stay in overview on refresh, including stale direct jobs',()=>{
  for(const state of ['restored','restored_unverified','rolled_back','rolled_back_unverified']) {
    assert.equal(isRecoveryResult(state),true);
    assert.equal(shouldOpenRecovery(state,true),false);
    assert.equal(shouldOpenRecovery(state,true,{kind:'full-current-prepare-direct',state:'current_prepared'}),false);
    assert.equal(shouldOpenRecovery(state,true,{kind:'full-current-prepare-direct',state:'failed'}),false);
    assert.equal(shouldOpenRecovery(state,true,{kind:'full-capture',state:'running'},true),false);
  }
});
test('unfinished and interrupted recovery still automatically opens the wizard',()=>{
  for(const state of ['prepared','activation_pending','switching','recovery_required','incomplete','activation_failed']) {
    assert.equal(isRecoveryResult(state),false);
    assert.equal(shouldOpenRecovery(state,true),true);
  }
});
test('direct preparation while idle is active only with a running job; stale completion stays closed',()=>{
  const kind='full-current-prepare-direct';
  assert.equal(shouldOpenRecovery('idle',true,{kind,state:'running'},true),true);
  assert.equal(shouldOpenRecovery('idle',true,{kind,state:'current_prepared'}),false);
  assert.equal(shouldOpenRecovery('idle',true,{kind,state:'failed'}),true);
  assert.equal(shouldOpenRecovery('idle',true,{kind:'full-capture',state:'running'},true),false);
  assert.equal(shouldOpenRecovery('idle',true),false);
});
test('unknown status does not hide a direct preparation in progress or awaiting confirmation',()=>{
  const kind='full-current-prepare-direct';
  assert.equal(shouldOpenRecovery('',false,{kind,state:'running'},true),true);
  assert.equal(shouldOpenRecovery('',false,{kind,state:'current_prepared'}),true);
  assert.equal(shouldOpenRecovery('',false,{kind,state:'failed'}),true);
  assert.equal(shouldOpenRecovery('',false),false);
});
