// The server owns eligibility, package identity and release commit.
export function previewSelection(snapshot) {
  const commit = snapshot?.release_commit;
  if (typeof commit !== 'string' || !/^[a-f0-9]{40}$/.test(commit)) return [];
  const rows = Array.isArray(snapshot?.eligible_packages) ? snapshot.eligible_packages : [];
  const seen = new Set();
  return rows.filter((row) => {
    if (typeof row?.package !== 'string' || !/^routerforge-[a-z0-9-]+$/.test(row.package) || seen.has(row.package)) return false;
    seen.add(row.package);
    return typeof row.installed_version === 'string' && typeof row.target_version === 'string';
  });
}
export function selectionKey(snapshot) {
  return JSON.stringify([snapshot?.release_commit || '', previewSelection(snapshot).map((row) => [row.package, row.installed_version, row.target_version])]);
}
export function previewMatches(preview, commit, selected) {
  if (typeof preview?.execution_available !== 'boolean' || preview?.plan?.commit !== commit || !workerTargetSupported(preview?.plan?.channel,preview?.plan?.target) || !/^[a-f0-9]{64}$/.test(preview?.plan_sha256 || '')) return false;
  if (!Array.isArray(preview?.plan?.packages)) return false;
  const names = preview.plan.packages.map((p) => p?.name);
  return Array.isArray(names) && names.length === selected.length && new Set(names).size === names.length && names.every((name) => selected.includes(name));
}
export function transactionProgress(slot) {
  const total = slot?.plan?.packages?.length;
  const verified = slot?.journal?.next;
  if (!Number.isInteger(total) || total < 1 || !Number.isInteger(verified) || verified < 0 || verified > total) return null;
  return { verified, total };
}

// Only an explicitly admitted preview may be submitted. The server rebuilds
// the exact plan under its lease; the client cannot supply executable metadata.
export function executionRequest(snapshot, preview, selected) {
  if (snapshot?.execution_available !== true || preview?.execution_available !== true || !previewMatches(preview,snapshot.release_commit,selected) || !/^[a-f0-9]{32}$/.test(preview.plan.id || '') || (snapshot?.slot?.busy || !['idle','completed','failed','cancelled','recovery_required'].includes(snapshot?.slot?.state))) return null;
  if (snapshot.release_channel && snapshot.release_channel!==preview.plan.channel) return null;
  if (snapshot.release_target && snapshot.release_target!==preview.plan.target) return null;
  if (selected.some((name) => !previewSelection(snapshot).some((row) => row.package === name && row.target_version === preview.plan.packages.find((p) => p.name === name)?.version))) return null;
  for(const [name,from] of Object.entries(preview.plan.downgrade_from || {})){
    if(!selected.includes(name) || !previewSelection(snapshot).some(row=>row.package===name&&row.installed_version===from)) return null;
  }
  return { id:preview.plan.id, expected_commit:preview.plan.commit, packages:[...selected], plan_sha256:preview.plan_sha256, confirm:'EXECUTE:'+preview.plan_sha256 };
}

export function updateRows(slot) {
  const packages=slot?.plan?.packages || []; const j=slot?.journal; const done=j?.next || 0; const downloaded=j?.downloaded || 0;
  const failed=['recovery_required','failed','cancelled'].includes(slot?.state);
  if(failed && j?.error_code==='package_precheck_failed') return packages.map((p,i)=>({...p,state:i<done?'completed':i<downloaded?'downloaded':'queued'}));
  const downloadFailure=j?.error_code==='prepare_failed'||(failed&&j?.phase==='preparing');
  return packages.map((p,i)=>({ ...p, state:i<done?'completed':failed?(downloadFailure?(i<downloaded?'downloaded':i===downloaded?'failed':'queued'):(i===done?'failed':'queued')):slot.state==='preparing'?(i<downloaded?'downloaded':i===downloaded?'downloading':'queued'):i===done&&slot.state==='applying'?'applying':i===done&&slot.state==='verifying'?'verifying':'queued' }));
}
export function updateRunning(slot){return !!slot && ['queued','preparing','prepared','applying','verifying'].includes(slot.state);}

// Server-reported bytes, never synthetic package percentages. Old journal rows
// remain readable during the rolling upgrade of Core and Worker.
export function downloadStats(slot, downloads = []) {
  const packages=slot?.plan?.packages || [];
  const map=new Map((downloads || []).filter(r=>r.id===slot?.plan?.id).map(r=>[r.name,r]));
  const allDownloaded=['prepared','applying','verifying','completed'].includes(slot?.state) || (slot?.journal?.downloaded===packages.length && packages.length>0);
  const rows=packages.map((p,i)=>{
    const size=Number(p.size)||0;
    const d=map.get(p.name);
    const done=allDownloaded || d?.state==='downloaded' || (!map.size && i<(slot?.journal?.downloaded||0));
    const received=done?size:Math.max(0,Math.min(size,Number(d?.bytes)||0));
    // Older workers report downloading at full size until their file is published.
    const state=done?'downloaded':d?.state==='downloading' && size>0 && received===size?'finalizing':d?.state||'queued';
    return {...p,bytes:received,downloadState:state,source:d?.source||'',rate:state==='downloading'?Math.max(0,Number(d?.rate)||0):0};
  });
  const bytes=rows.reduce((n,p)=>n+p.bytes,0), total=rows.reduce((n,p)=>n+(Number(p.size)||0),0);
  return {rows,bytes,total,rate:rows.reduce((n,p)=>n+p.rate,0),percent:total?Math.floor(100*bytes/total):0,finished:rows.filter(p=>p.downloadState==='downloaded').length};
}
export function progressRows(slot,downloads) {
  const stats=downloadStats(slot,downloads);
  const base=updateRows(slot);
  if (!downloads?.length) return base;
  return base.map((p,i)=>{
    const d=stats.rows[i];
    let state=p.state;
    if(slot?.state==='preparing' || slot?.journal?.error_code==='prepare_failed') state=d.downloadState;
    return {...p,...d,state};
  });
}

// The worker log is bounded and scoped to the current plan. A completed or
// superseded marker must never keep the UI in a lock-wait state.
export function opkgLockWaiting(slot, log) {
  if(slot?.state!=='applying' || !Number.isInteger(slot?.journal?.next)) return '';
  const name=slot?.plan?.packages?.[slot.journal.next]?.name;
  if(typeof name!=='string' || !/^routerforge-[a-z0-9-]+$/.test(name)) return '';
  const lines=String(log||'').slice(-16384).split(/\r?\n/);
  for(let i=lines.length-1;i>=0;i--){
    const m=/^(OPKG_LOCK_WAIT|OPKG_LOCK_RETRY|INSTALL_DONE|INSTALL|VERIFY) (routerforge-[a-z0-9-]+)(?:\s|$)/.exec(lines[i]);
    if(!m)continue;
    return m[1]==='OPKG_LOCK_WAIT' && m[2]===name ? name : '';
  }
  return '';
}

// Capability is reported by the running Core, not inferred from a channel dropdown.
export function workerTargetSupported(channel,target){
  return channel==='dev'?target==='aarch64-3.10':channel==='beta'&&['aarch64-3.10','mips-3.4','mipsel-3.4'].includes(target);
}
export function officialUpdateMode(snapshot,channel,target){
  if(snapshot?.legacy===true)return 'legacy'; // explicit HTTP 501, never transport failure
  if(!snapshot || snapshot.release_channel!==channel || snapshot.release_target!==target)return 'unknown';
  if(snapshot.execution_policy_active===true)return 'worker';
  return snapshot.execution_policy_active===false?'legacy':'unknown';
}
// The snapshot remains available to unified history. Only the presentation
// of the attempted update is filtered by its new transaction identity.
export function visibleUpdateSnapshot(state){
  if(state?.launching)return null;
  if(state?.attemptId!=null && (!state.attemptId || state.snapshot?.slot?.plan?.id!==state.attemptId))return null;
  return state?.snapshot || null;
}
export function transactionErrorText(code,locale='ru'){
  const key=String(code||'');
  const aliases={'Release changed; check updates again':'RELEASE_CHANGED','Update unavailable; refresh catalog and try again':'UPDATE_UNAVAILABLE','Update already in progress':'UPDATE_IN_PROGRESS','Update start was not confirmed':'START_UNCONFIRMED','confirmed plan changed':'RELEASE_CHANGED','release selection changed':'RELEASE_CHANGED','update worker unavailable':'UPDATE_UNAVAILABLE'};
  const labels={
    ru:{RELEASE_CHANGED:'Список обновлений изменился. Обновите список и повторите выбор.',UPDATE_UNAVAILABLE:'Обновление сейчас недоступно. Проверьте состояние Центра приложений.',UPDATE_IN_PROGRESS:'Обновление уже выполняется.',INVALID_SELECTION:'Не удалось определить выбранные пакеты.',START_UNCONFIRMED:'Запуск не подтверждён. Проверьте состояние; автоматически не повторяем.'},
    en:{RELEASE_CHANGED:'Available updates have changed. Refresh the list and select again.',UPDATE_UNAVAILABLE:'Updates are currently unavailable. Check App Center status.',UPDATE_IN_PROGRESS:'An update is already running.',INVALID_SELECTION:'The selected packages could not be identified.',START_UNCONFIRMED:'Start not confirmed. Check status; no automatic retry.'}
  };
  return (labels[locale]||labels.en)[aliases[key]||key]||key;
}
