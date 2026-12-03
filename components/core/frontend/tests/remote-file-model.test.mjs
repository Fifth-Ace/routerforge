import { test } from 'node:test';
import assert from 'node:assert/strict';
import {normalize,nameOK,joinPath,sortRows,selection,makeTransfer,uploadJobs,MAX} from '../src/lib/files/remote-file-model.js';
const file={name:'a.txt',kind:'file',size:3,path:'/one/a.txt'};
test('absolute canonical paths, bounded byte length and control characters',()=>{
  assert.equal(normalize('/a/../b//'),'/b');assert.equal(normalize('relative'),'');assert.equal(normalize('/a\u0080'),'');assert.equal(normalize('/'+'x'.repeat(4096)),'');assert.equal(joinPath('/','a'),'/a');assert.equal(joinPath('/x','../evil'),'');assert.equal(nameOK('..'),false);assert.equal(nameOK('é'.repeat(513)),false);
});
test('sort directories first; shift and ctrl multi-select',()=>{
  const rows=[file,{name:'b',kind:'file',size:4},{name:'z',kind:'directory',size:0}];assert.deepEqual(sortRows(rows,'name',1).map(x=>x.name),['z','a.txt','b']);
  let p={selected:[],anchor:''};p=selection(p,rows,'a.txt',false,false);p=selection(p,rows,'z',false,true);assert.deepEqual(p.selected,['a.txt','b','z']);p=selection(p,rows,'b',true,false);assert.deepEqual(p.selected,['a.txt','z']);
});
test('copy, move and no self/descendant/duplicate destinations',()=>{
  assert.deepEqual(makeTransfer([file],'/two',false),[{op:'copy',path:'/one/a.txt',extra:{dest:'/two/a.txt'}}]);assert.equal(makeTransfer([file],'/two',true)[0].op,'rename');
  assert.throws(()=>makeTransfer([file],'/one',false),/PATH/);assert.throws(()=>makeTransfer([file,file],'/two',false),/PATH/);
  const dir={name:'d',path:'/one/d',kind:'directory',size:0};assert.throws(()=>makeTransfer([dir],'/two',false),/DIRECTORY/);assert.throws(()=>makeTransfer([dir],'/one/d/child',true),/PATH/);assert.throws(()=>makeTransfer([{...file,size:MAX+1}],'/two',false),/LARGE/);
});
test('upload queue preflights every file; zero-length valid; no duplicate, traversal, or excess count',()=>{
  assert.equal(uploadJobs([{name:'empty',size:0}],'/')[0].extra.size,0);assert.throws(()=>uploadJobs([{name:'../bad',size:1}],'/'),/PATH/);assert.throws(()=>uploadJobs([{name:'a',size:MAX+1}],'/'),/LARGE/);assert.throws(()=>uploadJobs([{name:'a',size:1},{name:'a',size:0}],'/'),/PATH/);assert.throws(()=>uploadJobs(Array.from({length:65},(_,i)=>({name:`f${i}`,size:0})),'/'),/QUEUE/);
});
