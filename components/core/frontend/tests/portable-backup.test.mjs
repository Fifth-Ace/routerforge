import {test} from 'node:test';
import assert from 'node:assert/strict';
import {createHash,randomBytes} from 'node:crypto';
import {mkdtemp,open,rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {portableTransfer} from '../src/lib/files/portable-backup.js';

const chunk=16384,windowSize=1048576;
function fixture(source){
  return class Socket {
    readyState=1;position=0;mode='';acks=0;
    constructor(){queueMicrotask(()=>this.message({state:'connected'}));}
    message(value){this.onmessage({data:JSON.stringify(value)});}
    send(v){
      if(v==='ping')return;
      if(v==='ack'){this.acks++;if(this.position===source.length)this.message({state:'closed',error:''});else this.window();return;}
      if(typeof v==='string'){this.mode=JSON.parse(v).action;if(this.mode==='portable-download'){this.message({state:'meta',size:source.length});this.window();}else this.message({state:'ready',size:source.length});return;}
      const p=Buffer.from(v);assert.deepEqual(p,source.subarray(this.position,this.position+p.length));this.position+=p.length;
      if(this.position%windowSize===0||this.position===source.length){const n=this.position;queueMicrotask(()=>{this.message({state:'ack',size:n});if(n===source.length)this.message({state:'closed',error:''});});}
    }
    window(){const end=Math.min(this.position+windowSize,source.length);for(let i=this.position;i<end;i+=chunk){const bytes=Uint8Array.from(source.subarray(i,Math.min(i+chunk,end)));this.onmessage({data:bytes.buffer});}this.position=end;}
    close(){this.readyState=3;}
  };
}

test('40 MiB plus partial block, real disk sink, upload slices, matching SHA256',async()=>{
  const source=randomBytes(40*1024*1024+123);const dir=await mkdtemp(join(tmpdir(),'rf-portable-'));const path=join(dir,'archive.rff');const f=await open(path,'w');
  try{
    const digest=createHash('sha256');let n=0;
    await portableTransfer({url:'fixture',request:{action:'portable-download'},signal:new AbortController().signal,Socket:fixture(source),sink:{async write(data){const b=Buffer.from(data);assert.equal((await f.write(b)).bytesWritten,b.length);digest.update(b);n+=b.length;}}});
    assert.equal(n,source.length);assert.equal(digest.digest('hex'),createHash('sha256').update(source).digest('hex'));
    const file=new File([source],'archive.rff');await portableTransfer({url:'fixture',request:{action:'portable-import',size:file.size},signal:new AbortController().signal,Socket:fixture(source),file});
  }finally{await f.close();await rm(dir,{recursive:true,force:true});}
});
test('abort and truncated download cannot report success',async()=>{
  class Socket{readyState=1;constructor(){queueMicrotask(()=>this.onmessage({data:'{"state":"connected"}'}));}send(){this.onmessage({data:'{"state":"meta","size":100}'});this.onmessage({data:'{"state":"closed","error":""}'});}close(){this.readyState=3;}}
  await assert.rejects(portableTransfer({url:'fixture',request:{action:'portable-download'},signal:new AbortController().signal,Socket,sink:{write(){throw Error('not called');}}}),/RFF_PROTOCOL_INVALID/);
  const c=new AbortController();c.abort();await assert.rejects(portableTransfer({url:'fixture',request:{action:'portable-download'},signal:c.signal,Socket}),/RFF_CANCELLED/);
});
