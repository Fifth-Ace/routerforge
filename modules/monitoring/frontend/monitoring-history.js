// View-owned, bounded history. No persistence, extra polling loop or synthetic values.
export const HISTORY_MINUTES = [1, 5, 15];
const MAX_ROWS = 320;
const PALETTE = ['var(--rf-accent, #39d353)', '#a795eb', '#42b7dc', '#e6a14b', '#f87171', '#78a8f3'];
const number = v => typeof v === 'number' && Number.isFinite(v) && v >= 0 ? v : null;
const items = v => Array.isArray(v) ? v : [];
const time = (v, now) => { const t = Date.parse(v); return Number.isFinite(t) && t > 0 && t <= now + 5000 && t >= now - 900000 ? t : null; };
const series = (key, label, index = 0) => ({ key, label, color: PALETTE[index % PALETTE.length] });
const sum = (rows, getter) => rows.length && rows.every(r => number(getter(r)) !== null) ? rows.reduce((a, r) => a + getter(r), 0) : null;
const group = (series, values, now, stamp, gap = 20000, identity = '') => ({ series, values, at: stamp === undefined ? now : time(stamp, now), gap, identity });

export function monitoringSamples(tab, data, now = Date.now()) {
  const out = {};
  if (tab === 'system' || tab === 'processes') {
    const cpu = data.cpu;
    const cores = items(cpu?.cpus).filter(c => typeof c.name === 'string').slice(0, 64);
    const cpuSeries = cores.map((c, i) => series('core'+i, c.name, i));
    const cpuValues = Object.fromEntries(cores.map((c,i) => ['core'+i, cpu?.ready === true && number(c.usage_pct) <= 100 ? number(c.usage_pct) : null]));
    const vals = Object.values(cpuValues);
    const avg = vals.length && vals.every(v => v !== null) ? vals.reduce((a,b)=>a+b,0)/vals.length : null;
    out.cpu = group(cpuSeries.length ? cpuSeries : [series('core0','CPU')], {...cpuValues, average:avg}, now, cpu?.sampled_at, 20000, cores.map(c=>c.name).join('|'));
    const used = number(data.memory?.used_pct);
    out.memory = group([series('used','RAM')], {used:used !== null && used <= 100 ? used : null}, now);
  }
  if (tab === 'system' || tab === 'thermal') {
    const sensors = items(data.thermal?.sensors).filter(s=>s.category !== 'storage' && typeof s.id === 'string').slice(0,16);
    const defs = sensors.map((s,i)=>series('sensor'+i,s.name || s.id,i));
    out.thermal = group(defs.length ? defs : [series('sensor0','°C')], Object.fromEntries(sensors.map((s,i)=>['sensor'+i,number(s.temp_c)])), now, data.thermal?.scanned_at, 65000, sensors.map(s=>s.id).join('|'));
  }
  if (tab === 'system' || tab === 'network') {
    // Only default-route interfaces, never sum LAN bridge and physical ports.
    const all = items(data.interfaces?.interfaces);
    const wan = all.filter(i => i.default_route_f12 === true);
    const rx = sum(wan, i=>i.rate?.rx_bps), tx = sum(wan,i=>i.rate?.tx_bps);
    out.wan = group([series('rx','RX'),series('tx','TX',1)], {rx,tx}, now,data.interfaces?.sampled_at,20000,wan.map(i=>i.name).sort().join('|'));
    if (tab === 'network') out.conntrack = group([series('count','Conntrack')], {count:number(data.summary?.conntrack_count)},now,data.summary?.sampled_at);
  }
  if (tab === 'system' || tab === 'storage') {
    const disks = items(data.storage?.disks);
    out.disk = group([series('read','Read'),series('write','Write',1)], {read:sum(disks,d=>d.rate?.read_bps),write:sum(disks,d=>d.rate?.write_bps)}, now,data.storage?.sampled_at,20000,disks.map(d=>`${d.name}:${d.size_bytes}:${d.model || ''}`).sort().join('|'));
    const opt = items(data.storage?.mounts).find(m=>m.mount === '/opt');
    out.capacity = group([series('used','/opt')], {used:number(opt?.used_pct)},now,undefined,20000,opt?.device || '');
  }
  return out;
}

export function recordMonitoring(previous, samples, now = Date.now()) {
  const cutoff = now - 900000;
  const result = Object.fromEntries(Object.entries(previous).map(([key, old])=>[key,{...old,rows:old.rows.filter(r=>Date.parse(r.at)>=cutoff)}]));
  for (const [key, s] of Object.entries(samples)) {
    const old = result[key];
    // A disconnected or unavailable source is a gap, not a zero or an identity change.
    const known = Object.values(s.values).some(v=>v !== null);
    const identity = known ? s.identity : old?.identity || s.identity;
    const defs = known || !old ? s.series : old.series;
    const rows = [...(old?.identity === identity ? old.rows : [])];
    const at = known ? s.at : now;
    const last = Date.parse(rows.at(-1)?.at);
    if (at !== null && (!Number.isFinite(last) || at > last)) {
      if (Number.isFinite(last) && at-last > s.gap) rows.push({at:new Date(last+1).toISOString()});
      rows.push({at:new Date(at).toISOString(), ...(known ? s.values : {})});
    }
    result[key] = {identity, series:defs, rows:rows.slice(-MAX_ROWS), current:known && s.at !== null ? s.values : {}};
  }
  return result;
}

export function visibleRows(history, minutes, now = Date.now()) {
  return (history?.rows || []).filter(r=>Date.parse(r.at) >= now-minutes*60000);
}
export function chartCeilingFor(rows, series) {
  let max = 0;
  for (const row of rows) for (const s of series) if (number(row[s.key]) !== null) max = Math.max(max, row[s.key]);
  const step = max ? 10 ** Math.floor(Math.log10(max/4)) : 256;
  return Math.max(4 * step, Math.ceil(max / (4 * step)) * 4 * step);
}
