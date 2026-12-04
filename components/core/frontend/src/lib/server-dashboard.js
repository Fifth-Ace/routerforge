import { curveSegment } from './chart-primitives.js';

// Presentation only: consume the bounded, ordered history from the existing API.
export function metricPercent(used, total) {
  return Number.isFinite(used) && Number.isFinite(total) && used >= 0 && total > 0
    ? Math.max(0, Math.min(100, 100 * used / total)) : null;
}
export function metricValues(m) {
  const disk = m?.filesystems?.find(f => f.mount === '/');
  return {cpu: metricPercent(m?.cpuPercent, 100), ram: metricPercent(m?.memory?.usedBytes, m?.memory?.totalBytes), disk: metricPercent(disk?.usedBytes, disk?.totalBytes), swap: metricPercent(m?.swap?.usedBytes, m?.swap?.totalBytes)};
}
export function latestMetrics(history = [], now=Date.now(), freshUntil=null) {
  const sample = [...history].reverse().find(s => s?.status === 'up' && s.metrics);
  return sample ? {sample, stale: history.at(-1) !== sample || (now!==null&&(!evidenceFresh(sample,now,freshUntil)||(sample.observedAt!=null&&(!Number.isFinite(Date.parse(sample.observedAt))||Date.parse(sample.observedAt)>now+60000||Date.parse(sample.observedAt)<evidenceAt(sample)-300000))))} : null;
}
export function preferredInterface(metrics, selected) {
  const rows = Array.isArray(metrics?.network) ? metrics.network : [];
  return rows.find(n => n.interface === selected) || rows.find(n => n.interface === 'eth0') || rows.find(n => /^(en|eth)/.test(n.interface)) || rows[0] || null;
}
export function historySeries(history = [], iface = '') {
  const value = n => Number.isFinite(n) && n >= 0 ? n : null;
  return history.slice(-60).map(s => {
    const m = s?.status === 'up' ? s.metrics : null;
    const n = m?.network?.find(n => n.interface === iface);
    return {at:s?.at, ...metricValues(m), rx:value(n?.rxBps), tx:value(n?.txBps)};
  });
}
export function deviceStatus(device,histories,polling,readFailed=false){return serverAvailability(device,histories,polling,readFailed);}

// Use actual timestamps and split gaps. A failed poll never becomes a zero.
export function chartWindow(rows, minutes) {
  const valid=rows.filter(r=>Number.isFinite(Date.parse(r.at)));
  if (!valid.length || !minutes) return valid;
  const end=Date.parse(valid.at(-1).at);
  return valid.filter(r=>Date.parse(r.at)>=end-minutes*60000);
}
export function chartStats(rows,key) {
  const v=rows.map(r=>r[key]).filter(n=>Number.isFinite(n)&&n>=0);
  return {avg:v.length?v.reduce((a,b)=>a+b,0)/v.length:null,peak:v.length?Math.max(...v):null,count:v.length};
}
export function chartCeiling(rows,keys,percent=false) {
  const peak=Math.max(0,...keys.flatMap(k=>rows.map(r=>r[k]).filter(n=>Number.isFinite(n)&&n>=0)));
  if(percent)return Math.min(100,Math.max(10,Math.ceil(peak/10)*10));
  if(peak===0)return 1024;
  const step=Math.pow(10,Math.floor(Math.log10(peak)));
  return Math.max(1,Math.ceil(peak/step)*step);
}
export function chartGeometry(rows,key,max,width=400,height=128) {
  const right=width-8, bottom=height-24, top=16;
  const segments=[];let segment=[];
  const start=Date.parse(rows[0]?.at),end=Date.parse(rows.at(-1)?.at);
  for(const row of rows){
    const v=row[key],at=Date.parse(row.at);
    if(!Number.isFinite(v)||v<0||!Number.isFinite(at)) {if(segment.length)segments.push(segment);segment=[];continue;}
    segment.push({x:end>start?54+(right-54)*(at-start)/(end-start):right,y:bottom-(bottom-top)*Math.max(0,Math.min(1,v/max)),at:row.at,value:v});
  }
  if(segment.length)segments.push(segment);
  return segments.map(points=>curveSegment(points,bottom));
}

// Availability is an observation, not a persistent assertion of reachability.
const FALLBACK_FRESH_MS=300000, MANUAL_FRESH_MS=120000, FUTURE_SKEW_MS=60000;
export function evidenceAt(row){
  return typeof row?.at==='string' ? Date.parse(row.at) : NaN;
}
export function evidenceFresh(row,now=Date.now(),freshUntil=null,manual=false){
  const at=evidenceAt(row);
  if(!Number.isFinite(at)||!Number.isFinite(now)||at>now+FUTURE_SKEW_MS)return false;
  const until=typeof freshUntil==='string'?Date.parse(freshUntil):NaN;
  const deadline=manual?at+MANUAL_FRESH_MS:Number.isFinite(until)&&until>=at&&until-at<=86400000?until:at+FALLBACK_FRESH_MS;
  return now<=deadline;
}
export function chooseEvidence(manual,automatic,now=Date.now(),freshUntil=null,polling=true,readFailed=false){
  // Newest timestamp wins even when the observation has expired. Never let an
  // older manual success mask a later failure. Ignore malformed timestamps.
  const mt=evidenceAt(manual),at=evidenceAt(automatic);
  const m=Number.isFinite(mt)&&mt<=now+FUTURE_SKEW_MS;
  const a=polling&&Number.isFinite(at)&&at<=now+FUTURE_SKEW_MS;
  if(!m&&!a)return null;
  const isManual=m&&(!a||mt>at),row=isManual?manual:automatic;
  return {row,manual:isManual,fresh:(!readFailed||isManual)&&evidenceFresh(row,now,freshUntil,isManual)};
}
export function serverAvailability(device,histories,polling,readFailed,manual={},freshness={},now=Date.now()){
  if(!device.enabled)return 'paused';
  const connections=device.connections.filter(c=>c.enabled&&(!['terminal','files'].includes(c.purpose)||manual[c.id]));
  const values=connections.map(c=>{const e=chooseEvidence(manual[c.id],histories[c.id]?.at(-1),now,freshness[c.id],polling,readFailed);return e?.fresh?e.row.status:null;});
  const known=values.filter(Boolean);
  if(!known.length)return polling?'unknown':(connections.some(c=>manual[c.id])?'unknown':'paused');
  if(known.every(s=>s==='up')&&known.length===values.length)return 'online';
  if(known.includes('up'))return 'mixed';
  if(known.some(s=>s!=='down'))return 'attention';
  return known.length===values.length?'offline':'unknown';
}
