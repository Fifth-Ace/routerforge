import {test} from 'node:test';
import assert from 'node:assert/strict';
import {actionsFor,bytes} from '../src/routes/server-hub/migration-view.js';

test('accepted cleanup remains visible when an unrelated host warning blocks migration actions',()=>{
  const row={phase:'done',actions:['return','verify','cleanup'],summary:{accepted:true,reportReady:true},sourceState:'restored',destinationState:'verified'};
  assert.deepEqual(actionsFor(row,'success',true,false),['cleanup']);
});

test('disk values are rendered from the RFS summary without falling back to the old host snapshot',()=>{
  const disk={free:9251508224,reclaimable:25534828544};
  assert.equal(bytes(disk.free,'ru'),'8,6 ГиБ');
  assert.equal(bytes(disk.reclaimable,'ru'),'23,8 ГиБ');
});
