import { writable, get } from 'svelte/store';
import { getAppTransactionStatus, previewAppTransaction, startAppTransaction } from '$lib/api.js';
import { previewSelection, executionRequest, updateRunning } from '$lib/transaction-preview.js';
import { officialDowngradeRows } from '$lib/app-center-ux.js';
import { refreshCatalog } from '$lib/stores/catalog.js';

// snapshot is the actual server state (including history). attemptId is the
// operation this modal was opened for; a rejected start has no transaction ID.
export const appUpdates = writable({snapshot:null,capability:null,attemptId:null,running:false,launching:false,open:false,stale:false,error:'',pending:[]});
let sequence = 0;
export function openUpdateProgress(){appUpdates.update(s=>({...s,open:true}));}
export function closeUpdateProgress(){appUpdates.update(s=>({...s,open:false}));}
export async function refreshUpdateProgress(signal){
 if(get(appUpdates).launching) return null;
 const ticket=++sequence;
 try {
  const next=await getAppTransactionStatus(signal,true);
  if(signal?.aborted)return null;
  if(ticket!==sequence || get(appUpdates).launching)return next;
  const previous=get(appUpdates);
  const running=updateRunning(next?.slot), id=next?.slot?.plan?.id;
  appUpdates.update(s=>{
   let attemptId=s.attemptId, error=s.error;
   if(attemptId && id===attemptId && error==='START_UNCONFIRMED')error='';
   // If the acknowledged start is not yet visible, never substitute a
   // completed historical operation or silently assume success.
   if(attemptId && id!==attemptId && s.snapshot?.slot?.plan?.id===attemptId && s.snapshot.slot.state==='queued' && !error)error='START_UNCONFIRMED';
   // Another active operation (for example another browser) is observable.
   if(running && id && attemptId!==null && id!==attemptId && !s.running){attemptId=null;error='';}
   return {...s,capability:next,snapshot:next,attemptId,error,running,stale:false,open:s.open || (!s.snapshot && running)};
  });
  if(previous.running && !running) void refreshCatalog();
  return next;
 }catch(error){
  if(signal?.aborted)return null;
  const legacy=error?.status===501 && error?.payload?.execution_available===false;
  if(ticket===sequence && !get(appUpdates).launching)appUpdates.update(s=>({...s,capability:legacy?{legacy:true}:null,stale:!legacy}));
  return legacy?{legacy:true}:null;
 }
}
export async function startOfficialUpdates(names, reviewDowngrades){
 const current=get(appUpdates);
 if(current.launching || current.running) throw new Error('UPDATE_IN_PROGRESS');
 if(!names.length || names.some(n=>typeof n!=='string') || new Set(names).size!==names.length)throw new Error('INVALID_SELECTION');
 ++sequence;
 appUpdates.update(s=>({...s,launching:true,open:true,attemptId:'',error:'',stale:false,pending:[...names]}));
 let submitted=false;
 try {
  const snap=await getAppTransactionStatus();
  if(snap.execution_available!==true)throw new Error('UPDATE_UNAVAILABLE');
  if(!names.every(n=>previewSelection(snap).some(row=>row.package===n)))throw new Error('RELEASE_CHANGED');
  const preview=await previewAppTransaction(snap.release_commit,names);
  const body=executionRequest(snap,preview,names);
  if(!body)throw new Error('RELEASE_CHANGED');
  const downgrades=officialDowngradeRows(preview.plan);
  if(downgrades.length && (typeof reviewDowngrades!=='function' || !(await reviewDowngrades(downgrades)))) {
   appUpdates.update(s=>({...s,open:false,attemptId:null,error:''}));
   return false;
  }
  appUpdates.update(s=>({...s,attemptId:body.id}));
  submitted=true;
  const result=await startAppTransaction(body);
  if(result?.id!==body.id)throw new Error('START_UNCONFIRMED');
  appUpdates.update(s=>({...s,snapshot:{...snap,slot:{state:'queued',plan:preview.plan}},running:true,stale:false}));
  return true;
 }catch(error){
  appUpdates.update(s=>({...s,error:submitted && !error?.status?'START_UNCONFIRMED':String(error?.payload?.error || error?.message || 'UPDATE_UNAVAILABLE')}));
  throw error;
 }finally{
  appUpdates.update(s=>({...s,launching:false,pending:[]}));
  await refreshUpdateProgress();
 }
}
