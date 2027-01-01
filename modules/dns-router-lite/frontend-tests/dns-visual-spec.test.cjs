'use strict';
const test=require('node:test');
const assert=require('node:assert/strict');
const fs=require('node:fs');
const path=require('node:path');
const {fixture,until}=require('./fixture.cjs');

test('MP11 DNS visual specification owns one compact heading, metrics row and LAN card',async()=>{
  const f=fixture(),d=f.w.document;
  try {
    await until(()=>d.getElementById('serverCount').textContent.includes('2 DNS'));
    assert.equal(d.querySelectorAll('.module-heading').length,1);
    assert.equal(d.querySelectorAll('#serviceBadge').length,1);
    assert.equal(d.querySelector('#rf-dns-lite-svelte-mode').closest('.module-heading-actions')!==null,true);
    assert.equal(d.querySelector('.dns-nav-actions #rf-lite-reload-slot')!==null,true);
    assert.equal(d.querySelectorAll('.top-actions').length,0,'mode and refresh must not render as separate cards');
    assert.equal(d.querySelectorAll('.health-metrics > div').length,4);
    assert.match(d.querySelectorAll('.health-metrics > div')[1].textContent,/Доступность DNS/);
    assert.match(fs.readFileSync(path.join(__dirname,'..','frontend','module.css'),'utf8'),/font-size: clamp\(25px, 2\.1vw, 32px\)/);
    assert.equal(d.querySelectorAll('#systemGatePanel').length,1);
    assert.equal(d.querySelectorAll('#systemGatePanel > .gate-heading').length,1);
    assert.equal(d.querySelectorAll('#systemGatePanel .gate-protocol').length,1);
    assert.equal(d.querySelectorAll('#systemGatePanel > details.technical-details').length,1);
    assert.equal(d.querySelectorAll('.gate-shell > summary').length,0,'LAN management card must remain open');
    assert.ok(d.querySelector('#defaultDNS'),'default DNS selector remains in the primary card');
    assert.ok(d.querySelector('#gateEnable'),'LAN action remains in the primary card');
    assert.equal(d.querySelectorAll('.gate-native-advanced').length,1,'Keenetic alternative is secondary, not a second primary card');
    assert.equal(d.querySelector('.gate-native-advanced').closest('#technicalDetails')!==null,true);
    assert.equal(d.querySelector('#nativeDNSHealth').closest('#technicalDetails')!==null,true);
    assert.equal(d.querySelectorAll('#nativeDNSLink').length,1);
  } finally {f.w.close();}
});

test('MP11 Keenetic alternative is retained only because the persisted native lifecycle depends on it',()=>{
  const root=path.resolve(__dirname,'..');
  const controller=fs.readFileSync(path.join(root,'controller.go'),'utf8');
  const lifecycle=fs.readFileSync(path.join(root,'lifecycle.go'),'utf8');
  const mode=fs.readFileSync(path.join(root,'native_mode.go'),'utf8');
  assert.match(controller,/reconcileNative/);
  assert.match(lifecycle,/native-enable/);
  assert.match(lifecycle,/native-disable/);
  assert.match(mode,/native-mode\.json/);
});

test('MP11 Gate states keep distinct visual recovery and conflict presentation',async()=>{
  const f=fixture({active:true}),d=f.w.document;
  try {
    await until(()=>d.getElementById('serviceBadge').textContent==='DNS работает');
    f.setGate({state:'DEGRADED',active:false,desired:true,last_error:'temporary upstream'});
    d.getElementById('refreshLogs').click();
    await until(()=>d.getElementById('systemGatePanel').dataset.state==='degraded');
    assert.match(d.getElementById('gateAdvice').textContent,/temporary upstream/);
    f.setGate({state:'CONFLICT',active:false,desired:true,last_error:'foreign rule'});
    d.getElementById('refreshLogs').click();
    await until(()=>d.getElementById('systemGatePanel').dataset.state==='conflict');
    assert.match(d.getElementById('gateBadge').textContent,/Конфликт/);
  } finally {f.w.close();}
});
