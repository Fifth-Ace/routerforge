// Migration V1 checkpoints survive errors. Only worker evidence can advance the UI.
export const platformError = code => code === 'Ubuntu 24.04 x86_64 required' || code === 'MIGRATION_PLATFORM';

export function outcomeOf(row) {
  if (!row) return 'loading';
  const task = row.task || {};
  if (row.active) return 'running';
  if (platformError(task.error)) return 'failed';
  if (task.error === 'MIGRATION_INTERRUPTED' || (row.reboot && (!task.error || task.error === 'MIGRATION_NOT_READY'))) return 'paused';
  if (task.cleanup) return 'partial';
  if (task.error) return row.outcome === 'partial' || ['done','publish','start','retry'].includes(row.phase) ? 'partial' : 'failed';
  if (row.phase === 'done' && !(row.summary?.accepted && row.summary?.reportReady && row.sourceState === 'restored' && row.destinationState === 'verified')) return 'partial';
  if (row.outcome) return row.outcome;
  if (task.connected) return 'connected';
  return ({idle:'idle',ready:'ready',cancelled:'cancelled',returned:'returned'})[row.phase] || 'paused';
}

export function actionsFor(row, outcome, blocked, edited) {
  if (!row) return [];
  const allowed = row.actions;
  if (row.active) return allowed.filter(a=>a==='stop');
  if (blocked && !edited) return allowed.filter(a=>a==='check'||a==='cancel');
  if (edited || ['idle','cancelled'].includes(row.phase)) {
    if (!edited && outcome==='connected') return allowed.filter(a=>a==='prepare'||a==='check').sort(a=>a==='prepare'?-1:1);
    return allowed.filter(a=>a==='check');
  }
  return allowed.filter(a=>{
    if (a==='start') return row.phase==='ready' && row.summary?.prepared!==false && !row.reboot;
    if (a==='source') return row.sourceState!=='restored';
    if (a==='check') return !allowed.includes('resume');
    if (a==='cancel' && row.phase==='done') return false;
    return ['retry','return','resume','cancel'].includes(a);
  });
}

export function duration(seconds) {
  if (!Number.isFinite(seconds)) return '—';
  const n=Math.max(0,Math.floor(seconds));
  return [Math.floor(n/3600), Math.floor(n/60)%60,n%60].map(x=>String(x).padStart(2,'0')).join(':');
}

export function bytes(value,locale) {
  if (!Number.isFinite(value)||value<0) return '—';
  const i=Math.min(4,Math.floor(Math.log2(Math.max(1,value))/10));
  return (value/1024**i).toLocaleString(locale,{maximumFractionDigits:1})+' '+(locale==='ru'?['Б','КиБ','МиБ','ГиБ','ТиБ']:['B','KiB','MiB','GiB','TiB'])[i];
}
