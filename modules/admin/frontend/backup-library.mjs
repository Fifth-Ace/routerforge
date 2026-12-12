// A catalogue row identifies an archive *and* its location. External SMB
// listings contain metadata only, not the encryption flag from the RFF header.
const namePattern = /^(?:full-[a-f0-9]{32}\.rff|backup-[a-f0-9]{32}\.(?:rfub|tar\.gz))$/;
export function libraryRows(full, partial, sources = []) {
  const rows = [];
  const append = (a, isFull, source, location) => {
    if (!a || typeof a.name !== 'string') return;
    if (source !== 'local' && (!namePattern.test(a.name) || !Number.isSafeInteger(a.size) || a.size <= 0)) return;
    rows.push({a, full: isFull, source, location, id: `${source}:${a.name}`});
  };
  for (const a of full || []) append(a, true, 'local', '');
  for (const a of partial || []) append(a, false, 'local', '');
  for (const s of sources || []) {
    for (const a of s.archives || []) append(a, typeof a?.name === 'string' && a.name.endsWith('.rff'), s.source, s.name);
  }
  const unique = [...new Map(rows.map(r => [r.id, r])).values()];
  return unique.sort((a,b) => (Date.parse(b.a.created_at)||0)-(Date.parse(a.a.created_at)||0) || a.id.localeCompare(b.id));
}
export function libraryEncryption(row) {
  if (typeof row.a.format?.encrypted === 'boolean') return row.a.format.encrypted ? 'encrypted' : 'plain';
  if (row.a.name.endsWith('.rfub')) return 'encrypted';
  if (row.a.name.endsWith('.rff')) return 'unknown';
  return 'plain';
}
export function libraryActions(row) {
  return row.source === 'local' ? {restore:true,download:true,localMenu:true,import:false} : {restore:row.full,download:false,localMenu:false,import:true};
}
export function filterLibrary(rows, type, source, query, dateText = () => '') {
  const needle=String(query||'').trim().toLowerCase();
  return rows.filter(r => (type==='all'||(type==='full'&&r.full)||(type==='files'&&!r.full)) && (source==='all'||r.source===source) && (!needle||`${r.a.name} ${r.location} ${dateText(r.a.created_at)}`.toLowerCase().includes(needle)));
}
export function archiveSourceResults(profiles, results) {
  return profiles.map((p,i) => {
    const result=results[i];
    const ok=result?.status==='fulfilled' && Array.isArray(result.value);
    return {source:'nas:'+p.id,name:p.name,archives:ok?result.value:[],failed:!ok};
  });
}
