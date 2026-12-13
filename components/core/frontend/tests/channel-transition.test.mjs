import test from 'node:test';
import assert from 'node:assert/strict';
import { workerTargetSupported,officialUpdateMode,visibleUpdateSnapshot,transactionErrorText,previewMatches,executionRequest } from '../src/lib/transaction-preview.js';

test('running Core capability, including Beta and channel transition, chooses the executor',()=>{
  for(const [ch,target] of [['dev','aarch64-3.10'],['beta','aarch64-3.10'],['beta','mips-3.4'],['beta','mipsel-3.4']]){
    assert.ok(workerTargetSupported(ch,target));
    const cap={release_channel:ch,release_target:target,execution_policy_active:true,execution_available:false};
    assert.equal(officialUpdateMode(cap,ch,target),'worker');
    assert.equal(officialUpdateMode(cap,'stable',target),'unknown');
  }
  assert.equal(workerTargetSupported('dev','mips-3.4'),false);
  assert.equal(officialUpdateMode({release_channel:'stable',release_target:'aarch64-3.10',execution_policy_active:false},'stable','aarch64-3.10'),'legacy');
  assert.equal(officialUpdateMode({legacy:true},'beta','aarch64-3.10'),'legacy');
  assert.equal(officialUpdateMode(null,'dev','aarch64-3.10'),'unknown');
});
test('rejected update cannot display the old completed transaction or its log',()=>{
  const old={slot:{state:'completed',plan:{id:'old'}},log:'old log',history:[{id:'old'}]};
  const actual={slot:{state:'applying',plan:{id:'new'}},log:'new log'};
  assert.equal(visibleUpdateSnapshot({snapshot:old,attemptId:null}),old);
  assert.equal(visibleUpdateSnapshot({snapshot:old,attemptId:'',error:'RELEASE_CHANGED'}),null);
  assert.equal(visibleUpdateSnapshot({snapshot:old,attemptId:'new',error:'START_UNCONFIRMED'}),null);
  assert.equal(visibleUpdateSnapshot({snapshot:actual,attemptId:'new'}),actual);
  assert.equal(visibleUpdateSnapshot({snapshot:old,launching:true}),null);
  assert.notEqual(transactionErrorText('RELEASE_CHANGED','ru'),'RELEASE_CHANGED');
});
test('Beta preview and cross-channel source version are bound to confirmed plan',()=>{
  const commit='a'.repeat(40), id='b'.repeat(32), digest='c'.repeat(64), name='routerforge-core';
  const dev='1~dev.r1560.4188c19c0a6e',beta='1.1.0~beta.1';
  const snap={release_commit:commit,release_channel:'dev',release_target:'aarch64-3.10',execution_available:true,slot:{state:'completed'},eligible_packages:[{package:name,installed_version:beta,target_version:dev}]};
  const preview={execution_available:true,plan_sha256:digest,plan:{id,commit,channel:'dev',target:'aarch64-3.10',packages:[{name,version:dev}],downgrade_from:{[name]:beta}}};
  assert.ok(executionRequest(snap,preview,[name]));
  assert.equal(executionRequest({...snap,eligible_packages:[{...snap.eligible_packages[0],installed_version:'1.1.0~beta.2'}]},preview,[name]),null);
  assert.equal(executionRequest({...snap,release_channel:'beta'},preview,[name]),null);
  for(const target of ['aarch64-3.10','mips-3.4','mipsel-3.4'])assert.ok(previewMatches({...preview,plan:{...preview.plan,channel:'beta',target}},commit,[name]));
});

// After the one-time Core upgrade, modules left on Beta 1 must still be
// eligible for the regular worker route on every Beta architecture.
test('Beta 1 modules can update after Core migration to Beta 2 or Beta 3',()=>{
  const commit='a'.repeat(40), id='b'.repeat(32), digest='c'.repeat(64);
  for(const target of ['aarch64-3.10','mips-3.4','mipsel-3.4']){
    for(const next of ['1.2.0~beta.1','1.2.0~beta.2']){
      const rows=[{package:'routerforge-admin',installed_version:'1.1.0~beta.1',target_version:next},
        {package:'routerforge-monitoring',installed_version:'1.1.0~beta.1',target_version:next}];
      const names=rows.map(r=>r.package);
      const snap={release_commit:commit,release_channel:'beta',release_target:target,
        execution_policy_active:true,execution_available:true,slot:{state:'idle'},eligible_packages:rows};
      const preview={execution_available:true,plan_sha256:digest,plan:{id,commit,channel:'beta',target,
        packages:rows.map(r=>({name:r.package,version:r.target_version}))}};
      assert.equal(officialUpdateMode(snap,'beta',target),'worker');
      assert.deepEqual(executionRequest(snap,preview,names)?.packages,names);
    }
  }
});
