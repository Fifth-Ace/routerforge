import {rfUi} from './rf-localization.js';
const fail=()=>{throw Error(rfUi('F10: некорректная строка фильтра / времени UTC','F10: invalid filter row / UTC expiry'));};
export function parseF10Filter(text,lists){
 if(typeof text!=='string'||text.length>65536)fail();const out=[],seen=new Set(),bindings=new Set(),ids=new Set((lists||[]).map(x=>x.id));
 for(const row of text.split(/\r?\n/)){const s=row.trim();if(!s||s.startsWith('#'))continue;const [action,match,value,expires,...extra]=s.split(/\s+/);if(!['allow','block'].includes(action)||!value||extra.length)fail();let entry={action};
  if(match==='list'){if(!ids.has(value)||bindings.has(value))fail();bindings.add(value);entry.list_id=value;}else{const domain=value.toLowerCase().replace(/\.$/,'');if(!['exact','suffix','subdomains'].includes(match)||domain.length>253||!/^([a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(domain))fail();entry={...entry,domain,match};}
  if(expires){if(!/^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(?:Z|[+-]\d{2}:\d{2})$/.test(expires)||!Number.isFinite(Date.parse(expires)))fail();entry.expires_at=expires;}
  const key=JSON.stringify(entry);if(seen.has(key)||out.length>=128)fail();seen.add(key);out.push(entry);
 }return out;
}
export function formatF10Filter(rows){return (rows||[]).map(r=>[r.action,r.list_id?'list':r.match,r.list_id||r.domain,r.expires_at].filter(Boolean).join(' ')).join('\n');}
export function parseF10ECS(raw,address){if(raw==null||String(raw).trim()==='')return undefined;const text=String(raw).trim();const max=String(address).includes(':')?56:24;if(!/^\d{1,2}$/.test(text)||Number(text)>max)throw Error(rfUi('ECS: длина префикса вне допустимого диапазона','ECS: prefix length out of range'));return Number(text);}
export function parseF10ReverseScope(raw){const rows=String(raw||'').split(/[\s,;]+/).filter(Boolean);if(rows.length>16||new Set(rows).size!==rows.length||rows.some(r=>!/^[0-9a-fA-F:.]+\/\d{1,3}$/.test(r)))throw Error(rfUi('PTR: требуется до 16 приватных CIDR','PTR: up to 16 private CIDRs required'));return rows;}
