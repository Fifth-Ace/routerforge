import test from 'node:test';
import assert from 'node:assert/strict';
import { nativeKey,nativePin,savePolicyCatalogue } from '../src/lib/policy-objects.mjs';
const sha='a'.repeat(64), ref='dns.example';
const response={schemaVersion:1,ref,sha256:sha,pin:`${ref}@${sha}`,status:'unpinned',count:3};
test('native list choice pins the exact selected reference',()=>{
 assert.equal(nativePin(ref,response),response.pin);
 assert.equal(nativeKey(response.pin),ref);
 assert.equal(nativePin(`${ref}@${'b'.repeat(64)}`,{...response,status:'stale'}),response.pin);
});
test('reject mismatched references, hashes and malformed replies',()=>{
 for(const r of [{...response,ref:'dns.other'},{...response,pin:'dns.other@'+sha},{...response,sha256:'bad'},{...response,count:-1},{...response,status:'unknown'}])assert.throws(()=>nativePin(ref,r));
});
test('one save intent previews then submits the identical body and revision',async()=>{
 const calls=[],headers={'If-Match':'"revision"','X-RF-Foundation':'1'},body='{"test":true}';let shown;
 const result=await savePolicyCatalogue({headers,body,onPreview:x=>shown=x,request:async(path,opts)=>{calls.push([path,opts]);return path==='/preview'?{candidate:{etag:'candidate'}}:{current:{etag:'saved'}};}});
 assert.deepEqual(result,{current:{etag:'saved'}});assert.equal(shown.candidate.etag,'candidate');
 assert.deepEqual(calls,[['/preview',{method:'POST',headers,body}],['/save',{method:'POST',headers:{...headers,'X-RF-Confirm':'SAVE_DRAFT','X-RF-Preview':'candidate'},body}]]);
});
test('invalid or rejected preview cannot submit a save',async()=>{
 for(const response of [null,{}, {candidate:{etag:''}},new Error('REVISION_CONFLICT')]){
  const calls=[];
  await assert.rejects(savePolicyCatalogue({headers:{},body:'{}',onPreview:()=>assert.fail(),request:async path=>{calls.push(path);if(response instanceof Error)throw response;return response;}}));
  assert.deepEqual(calls,['/preview']);
 }
});
test('failed save is not retried automatically',async()=>{
 const calls=[];
 await assert.rejects(savePolicyCatalogue({headers:{},body:'{}',onPreview:()=>{},request:async path=>{calls.push(path);if(path==='/preview')return {candidate:{etag:'candidate'}};throw Error('connection lost');}}));
 assert.deepEqual(calls,['/preview','/save']);
});
