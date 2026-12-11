// Pure bounded display models; no probes, no background polling, no payload.
const number=v=>typeof v==='number'&&Number.isFinite(v)&&v>=0;
const mean=a=>a.length?a.reduce((s,v)=>s+v,0)/a.length:null;
export function probeGroups(rows,minutes,now=Date.now()){
 const groups=new Map();for(const row of (rows||[]).slice(-64)){
  const at=Date.parse(row.at),r=row.result;if(!r||!Number.isFinite(at)||at>now||at<now-minutes*60000)continue;
  const key=JSON.stringify([r.kind,r.target,r.port||0]);let g=groups.get(key);if(!g){g={key,kind:r.kind,target:r.target,port:r.port||0,total:0,ok:0,rtt:[],loss:[],durations:[],first:at,last:at};groups.set(key,g)}
  g.total++;if(r.ok)g.ok++;g.first=Math.min(g.first,at);g.last=Math.max(g.last,at);
  if(r.kind==='ping'){if(number(r.rtt_measured_ms))g.rtt.push(r.rtt_measured_ms);if(number(r.loss_measured_pct)&&r.loss_measured_pct<=100)g.loss.push(r.loss_measured_pct)}
  if(r.ok&&number(r.duration_ms))g.durations.push(r.duration_ms);
 }
 return [...groups.values()].map(g=>{const s=g.rtt.slice().sort((a,b)=>a-b);return {...g,rttMean:mean(s),rttP95:s.length?s[Math.ceil(s.length*.95)-1]:null,lossMean:mean(g.loss),durationMean:mean(g.durations)}}).sort((a,b)=>b.last-a.last);
}
export function flowGroups(rows,dimension){
 const allowed=['source','destination','route_interface','process','mark'];if(!allowed.includes(dimension))return [];
 const groups=new Map();for(const r of (rows||[]).slice(0,256)){const v=dimension==='process'?(r.pid&&r.process?`${r.process} · ${r.pid}`:''):r[dimension];const key=String(v||'').trim();let g=groups.get(key);if(!g){g={key,count:0,bytes:0,packets:0,missing:0};groups.set(key,g)}g.count++;if(number(r.bytes))g.bytes+=r.bytes;else g.missing++;if(number(r.packets))g.packets+=r.packets}
 return [...groups.values()].sort((a,b)=>b.count-a.count||a.key.localeCompare(b.key));
}
export function flowObservation(rows){
 const map=new Map();for(const r of (rows||[]).slice(0,256)){if(!r.source||!r.destination)continue;const key=JSON.stringify([r.source,r.destination,r.route_interface||'']);let v=map.get(key);if(!v){v={source:r.source,destination:r.destination,interface:r.route_interface||'',count:0};map.set(key,v)}v.count++}return [...map.values()].sort((a,b)=>b.count-a.count).slice(0,12);
}
