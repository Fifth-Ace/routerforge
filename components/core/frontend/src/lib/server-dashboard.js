// Presentation only: consume the bounded, ordered history from the existing API.
export function metricPercent(used, total) {
  return Number.isFinite(used) && Number.isFinite(total) && used >= 0 && total > 0
    ? Math.max(0, Math.min(100, 100 * used / total)) : null;
}
export function metricValues(m) {
  const disk = m?.filesystems?.find(f => f.mount === '/');
  return {cpu: metricPercent(m?.cpuPercent, 100), ram: metricPercent(m?.memory?.usedBytes, m?.memory?.totalBytes), disk: metricPercent(disk?.usedBytes, disk?.totalBytes), swap: metricPercent(m?.swap?.usedBytes, m?.swap?.totalBytes)};
}
export function latestMetrics(history = []) {
  const sample = [...history].reverse().find(s => s?.status === 'up' && s.metrics);
  return sample ? {sample, stale: history.at(-1) !== sample} : null;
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
export function deviceStatus(device, histories, polling, readFailed = false) {
  if (!device.enabled || !polling) return 'paused';
  const rows = device.connections.filter(c => c.enabled).map(c => histories[c.id]?.at(-1)?.status);
  if (readFailed) return 'unknown';
  const known = rows.filter(Boolean);
  if (!known.length) return 'unknown';
  if (known.every(s => s === 'up') && known.length === rows.length) return 'online';
  if (known.includes('up')) return 'mixed';
  if (known.some(s => ['auth-error','credentials-required','rate-limited','invalid-response','unsupported'].includes(s))) return 'attention';
  return 'offline';
}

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
  return segments.map(points=>{
    const first=points[0],last=points.at(-1);
    // Horizontal tangents at each sample avoid cubic overshoot and invented peaks.
    let line=`M${first.x},${first.y}`;
    for(let i=1;i<points.length;i++){const a=points[i-1],b=points[i],mid=(a.x+b.x)/2;line+=` C${mid},${a.y} ${mid},${b.y} ${b.x},${b.y}`;}
    return {points,line,area:points.length>1?`${line} L${last.x},${bottom} L${first.x},${bottom} Z`:null};
  });
}
