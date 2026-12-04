// Portable metadata only. Never read or serialize the SSH/RFS credential vault.
export const MAX_TRANSFER_BYTES=1024*1024;
export const CATALOG_FORMAT='routerforge-server-catalog';
export const PROXY_FORMAT='routerforge-proxy-profile';
const ID=/^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/;
const own=(o,k)=>Object.prototype.hasOwnProperty.call(o,k);
const fail=c=>{throw Error(c);};
const need=(v,c)=>{if(!v)fail(c);};
const plain=o=>o!==null&&typeof o==='object'&&!Array.isArray(o)&&Object.getPrototypeOf(o)===Object.prototype;
const copy=o=>JSON.parse(JSON.stringify(o));
const canon=o=>Array.isArray(o)?'['+o.map(canon).join(',')+']':plain(o)?'{'+Object.keys(o).sort().map(k=>JSON.stringify(k)+':'+canon(o[k])).join(',')+'}':JSON.stringify(o);
const equal=(a,b)=>canon(a)===canon(b);
const keys=(o,required,optional=[])=>{need(plain(o)&&required.every(k=>own(o,k))&&Object.keys(o).every(k=>required.includes(k)||optional.includes(k)),'TRANSFER_FIELDS');};
const text=(v,max=160)=>{need(typeof v==='string'&&v.length>0&&[...v].length<=max&&!/[\x00-\x1f\x7f]/.test(v),'TRANSFER_TEXT');return v;};
const uuid=v=>{need(typeof v==='string'&&ID.test(v),'TRANSFER_ID');return v;};
const int=(v,min,max)=>{need(Number.isSafeInteger(v)&&v>=min&&v<=max,'TRANSFER_NUMBER');return v;};
const flag=v=>{need(typeof v==='boolean','TRANSFER_BOOL');return v;};
const one=(v,values)=>{need(values.includes(v),'TRANSFER_ENUM');return v;};
const arr=(v,max,min=0)=>{need(Array.isArray(v)&&v.length>=min&&v.length<=max,'TRANSFER_ARRAY');return v;};
const unique=(v,key)=>{need(new Set(v.map(x=>x[key])).size===v.length,'TRANSFER_DUPLICATE_ID');return v;};
const host=v=>{text(v,253);need(!/[\s\/@?#\\%]/.test(v),'TRANSFER_HOST');return v;};
const safePath=v=>{text(v,1024);need(/^\/(?:[A-Za-z0-9._~-]+\/)*[A-Za-z0-9._~-]*$/.test(v)&&!v.split('/').some(x=>x==='.'||x==='..'),'TRANSFER_PATH');return v;};
const pathRef=v=>{if(v===null)return null;text(v,1024);need(/^\/(?:[A-Za-z0-9._-]+\/)*[A-Za-z0-9._-]+$/.test(v)&&!v.split('/').some(x=>x==='.'||x==='..'),'TRANSFER_FILE_PATH');return v;};
const byteLength=s=>new TextEncoder().encode(s).length;
export function parseTransfer(raw){
  need(typeof raw==='string'&&byteLength(raw)<=MAX_TRANSFER_BYTES,'TRANSFER_SIZE_LIMIT');
  // JSON.parse alone silently accepts duplicate keys. Scan the same JSON grammar
  // before parsing, rejecting duplicates and excessive nesting without eval.
  let i=0;const ws=()=>{while(i<raw.length&&/[ \t\r\n]/.test(raw[i]))i++;};
  function string(){ws();need(raw[i]==='"','TRANSFER_JSON');const start=i++;while(i<raw.length){const c=raw[i++];if(c==='\\'){i++;continue;}if(c==='"'){try{return JSON.parse(raw.slice(start,i));}catch{fail('TRANSFER_JSON');}}}fail('TRANSFER_JSON');}
  function value(depth){need(depth<=24,'TRANSFER_DEPTH');ws();const c=raw[i];if(c==='{'){i++;ws();const seen=new Set();if(raw[i]==='}'){i++;return;}while(true){const k=string();need(!seen.has(k),'TRANSFER_DUPLICATE_KEY');seen.add(k);ws();need(raw[i++]===':','TRANSFER_JSON');value(depth+1);ws();const d=raw[i++];if(d==='}')return;need(d===',','TRANSFER_JSON');}}
    if(c==='['){i++;ws();if(raw[i]===']'){i++;return;}while(true){value(depth+1);ws();const d=raw[i++];if(d===']')return;need(d===',','TRANSFER_JSON');}}
    if(c==='"'){string();return;}const m=/^(?:true|false|null|-?(?:0|[1-9]\d*)(?:\.\d+)?(?:[eE][+-]?\d+)?)/.exec(raw.slice(i));need(m,'TRANSFER_JSON');i+=m[0].length;}
  value(0);ws();need(i===raw.length,'TRANSFER_JSON');try{return JSON.parse(raw);}catch{fail('TRANSFER_JSON');}
}
const D=['id','name','kind','tags','enabled','revision'];
const C=['id','deviceId','protocol','adapterId','transport','endpoints','credentialRef','enabled','purpose','timeoutMs'];
const E=['id','scope','scheme','host','priority','trustProfileRef'];
const P=['connectionId','intervalSec','timeoutMs','maxRetries','backoffSec','enabled'];
const pick=(o,fields)=>Object.fromEntries(fields.filter(k=>own(o,k)).map(k=>[k,copy(o[k])]));
function device(d){keys(d,D);return {id:uuid(d.id),name:text(d.name),kind:one(d.kind,['router','linux','nas','web','other']),tags:arr(d.tags,32).map(t=>text(t,48)),enabled:flag(d.enabled),revision:int(d.revision,1,Number.MAX_SAFE_INTEGER)};}
function endpoint(e){keys(e,E,['port','publicPath']);need(e.trustProfileRef===null,'TRANSFER_TRUST_REFERENCE');const out={id:uuid(e.id),scope:one(e.scope,['local','external']),scheme:one(e.scheme,['http','https','tcp','icmp','ssh']),host:host(e.host),priority:int(e.priority,0,100),trustProfileRef:null};if(own(e,'port'))out.port=int(e.port,1,65535);if(own(e,'publicPath')){need(['','/','/api','/api/'].includes(e.publicPath),'TRANSFER_CUSTOM_PATH');out.publicPath=e.publicPath;}return out;}
function connection(c){keys(c,C);need(c.credentialRef===null,'TRANSFER_CREDENTIAL_REFERENCE');return {id:uuid(c.id),deviceId:uuid(c.deviceId),protocol:one(c.protocol,['http','https','tcp','icmp','ssh','sftp']),adapterId:one(c.adapterId,['http','https','tcp','icmp','3xui','lucx','routerforge','rfs-api','ssh-linux','sftp']),transport:one(c.transport,['direct','vpn','reverse-proxy']),endpoints:unique(arr(c.endpoints,8,1).map(endpoint),'id'),credentialRef:null,enabled:flag(c.enabled),purpose:one(c.purpose,['monitor','terminal','files','panel']),timeoutMs:int(c.timeoutMs,100,60000)};}
function policy(p){keys(p,P);return {connectionId:uuid(p.connectionId),intervalSec:int(p.intervalSec,30,3600),timeoutMs:int(p.timeoutMs,100,60000),maxRetries:int(p.maxRetries,0,5),backoffSec:int(p.backoffSec,1,3600),enabled:flag(p.enabled)};}
function projectConnection(c){const out=pick(c,C);out.credentialRef=null;out.endpoints=c.endpoints.map(e=>({...pick(e,[...E,'port','publicPath']),trustProfileRef:null}));return connection(out);}
function catalogArrays(c){need(plain(c)&&c.schemaVersion===1&&['devices','connections','checkPolicies','policyObjects'].every(k=>Array.isArray(c[k])),'CATALOG_CONTRACT');}
export function exportCatalog(current,ids=null){
  const c=current.catalog;catalogArrays(c);const chosen=ids===null?null:new Set(ids);const devices=c.devices.filter(d=>!chosen||chosen.has(d.id)).map(d=>device(pick(d,D)));const did=new Set(devices.map(d=>d.id));const connections=[];let omitted=0;
  for(const c1 of c.connections.filter(x=>did.has(x.deviceId))){if(c1.endpoints.some(e=>own(e,'publicPath')&&!['','/','/api','/api/'].includes(e.publicPath))){omitted++;continue;}connections.push(projectConnection(c1));}
  const cid=new Set(connections.map(c=>c.id));const checkPolicies=c.checkPolicies.filter(p=>cid.has(p.connectionId)).map(p=>policy(pick(p,P)));
  return validateCatalogSnapshot({format:CATALOG_FORMAT,schemaVersion:1,source:{generation:current.generation,etag:current.etag},omittedCustomPaths:omitted,devices,connections,checkPolicies});
}
export function validateCatalogSnapshot(s){
  keys(s,['format','schemaVersion','source','omittedCustomPaths','devices','connections','checkPolicies']);need(s.format===CATALOG_FORMAT&&s.schemaVersion===1,'TRANSFER_SCHEMA');keys(s.source,['generation','etag']);const source={generation:int(s.source.generation,0,Number.MAX_SAFE_INTEGER),etag:text(s.source.etag,128)};
  const devices=unique(arr(s.devices,100).map(device),'id'),connections=unique(arr(s.connections,500).map(connection),'id'),checkPolicies=unique(arr(s.checkPolicies,500).map(policy),'connectionId');unique(connections.flatMap(c=>c.endpoints),'id');
  const d=new Set(devices.map(x=>x.id)),c=new Map(connections.map(x=>[x.id,x]));need(connections.every(x=>d.has(x.deviceId))&&checkPolicies.every(x=>c.has(x.connectionId)&&c.get(x.connectionId).purpose==='monitor'),'TRANSFER_ORPHAN');
  return {format:CATALOG_FORMAT,schemaVersion:1,source,omittedCustomPaths:int(s.omittedCustomPaths,0,500),devices,connections,checkPolicies};
}
const meta=d=>({name:d.name,kind:d.kind,tags:d.tags});
const binding=c=>{const x=projectConnection(c);delete x.timeoutMs;delete x.enabled;return x;};
const policyData=p=>{const x=pick(p,P);delete x.enabled;return x;};
const bindingSummary=c=>({deviceId:c.deviceId,protocol:c.protocol,adapterId:c.adapterId,transport:c.transport,purpose:c.purpose,endpoints:c.endpoints.map(e=>({id:e.id,scheme:e.scheme,scope:e.scope,host:e.host,port:e.port??null,priority:e.priority}))});
const record=(kind,id,label,status,local=null,incoming=null,canUseSource=false)=>({key:kind+':'+id,kind,id,label,status,local,incoming,canUseSource});
// Add-only on new IDs; no deletion, never alter an existing binding, trust ref,
// credential ref, active flag or unrelated policy group. Explicit source choice
// can update metadata/timeout/monitoring schedule only. File sync is not an API.
export function mergeCatalog(current,snapshot,choices={}){
  const s=validateCatalogSnapshot(snapshot),base=current.catalog;catalogArrays(base);const draft=copy(base),rows=[];
  const devices=new Map(draft.devices.map(x=>[x.id,x])),connections=new Map(draft.connections.map(x=>[x.id,x])),policies=new Map(draft.checkPolicies.map(x=>[x.connectionId,x]));const blockedDevices=new Set(),blockedConnections=new Set();const endpointIDs=new Set(draft.connections.flatMap(c=>c.endpoints.map(e=>e.id)));
  let changed=0;
  function conflict(row,apply){rows.push(row);if(row.canUseSource&&choices[row.key]==='source'){apply();changed++;row.resolution='source';}else row.resolution='local';}
  for(const d of s.devices){const old=devices.get(d.id);if(!old){const n={...d,enabled:false,revision:1};draft.devices.push(n);devices.set(n.id,n);rows.push(record('device',d.id,d.name,'add',null,{...meta(d),enabled:false,revision:1}));changed++;continue;}
    if(old.kind!==d.kind){blockedDevices.add(d.id);conflict(record('device',d.id,d.name,'binding-conflict',meta(old),meta(d)),()=>{});continue;}
    if(equal(meta(old),meta(d)))rows.push(record('device',d.id,d.name,'same'));else conflict(record('device',d.id,d.name,'conflict',meta(old),meta(d),old.revision<Number.MAX_SAFE_INTEGER),()=>{Object.assign(old,{name:d.name,tags:copy(d.tags),revision:old.revision+1});});}
  for(const c of s.connections){const old=connections.get(c.id),label=c.adapterId+' · '+c.endpoints.map(e=>e.host+(e.port?':'+e.port:'')).join(', ');if(blockedDevices.has(c.deviceId)){blockedConnections.add(c.id);rows.push(record('connection',c.id,label,'binding-conflict',old?bindingSummary(old):null,bindingSummary(c)));continue;}
    if(!old){if(c.endpoints.some(e=>endpointIDs.has(e.id))){blockedConnections.add(c.id);rows.push(record('connection',c.id,label,'binding-conflict',null,bindingSummary(c)));continue;}const n={...copy(c),enabled:false};draft.connections.push(n);connections.set(n.id,n);n.endpoints.forEach(e=>endpointIDs.add(e.id));rows.push(record('connection',c.id,label,'add',null,{...bindingSummary(c),timeoutMs:c.timeoutMs,enabled:false}));changed++;continue;}
    let match=false;try{match=equal(binding(old),binding(c));}catch{/* unsupported local path: never change it */}
    if(!match){blockedConnections.add(c.id);rows.push(record('connection',c.id,label,'binding-conflict',bindingSummary(old),bindingSummary(c)));continue;}
    if(old.timeoutMs===c.timeoutMs)rows.push(record('connection',c.id,label,'same'));else conflict(record('connection',c.id,label,'conflict',{timeoutMs:old.timeoutMs},{timeoutMs:c.timeoutMs},true),()=>{old.timeoutMs=c.timeoutMs;});}
  for(const p of s.checkPolicies){const old=policies.get(p.connectionId),label=p.connectionId;if(blockedConnections.has(p.connectionId)){rows.push(record('policy',p.connectionId,label,'binding-conflict'));continue;}
    if(!old){draft.checkPolicies.push({...copy(p),enabled:false});rows.push(record('policy',p.connectionId,label,'add',null,{...policyData(p),enabled:false}));changed++;continue;}
    if(equal(policyData(old),policyData(p)))rows.push(record('policy',p.connectionId,label,'same'));else conflict(record('policy',p.connectionId,label,'conflict',policyData(old),policyData(p),true),()=>{const enabled=old.enabled;Object.assign(old,copy(p),{enabled});});}
  need(draft.devices.length<=100&&draft.connections.length<=500&&draft.checkPolicies.length<=500,'CATALOG_SIZE_LIMIT');
  const localOnly=base.devices.filter(d=>!s.devices.some(x=>x.id===d.id)).length+base.connections.filter(c=>!s.connections.some(x=>x.id===c.id)).length+base.checkPolicies.filter(p=>!s.checkPolicies.some(x=>x.connectionId===p.connectionId)).length;
  return {draft,rows,changed,localOnly};
}
export function serializeTransfer(s){const out=JSON.stringify(s,null,2)+'\n';need(byteLength(out)<=MAX_TRANSFER_BYTES,'TRANSFER_SIZE_LIMIT');return out;}
export function downloadTransfer(s,name){const url=URL.createObjectURL(new Blob([serializeTransfer(s)],{type:'application/json'}));const a=document.createElement('a');a.href=url;a.download=name;document.body.appendChild(a);try{a.click();}finally{a.remove();setTimeout(()=>URL.revokeObjectURL(url),1000);}}
export async function readTransferFile(file){need(file&&Number.isFinite(file.size)&&file.size<=MAX_TRANSFER_BYTES,'TRANSFER_SIZE_LIMIT');return parseTransfer(new TextDecoder('utf-8',{fatal:true}).decode(await file.arrayBuffer()));}
const RF=['path','upstreamHost','upstreamPort','scheme','upstreamCA','upstreamName','websocket','connectTimeout','readTimeout','healthPath','expectedStatus'];
function proxyRoute(r){keys(r,RF);const scheme=one(r.scheme,['http','https']);const out={path:safePath(r.path),upstreamHost:host(r.upstreamHost),upstreamPort:int(r.upstreamPort,1,65535),scheme,upstreamCA:pathRef(r.upstreamCA),upstreamName:r.upstreamName===null?null:host(r.upstreamName),websocket:flag(r.websocket),connectTimeout:int(r.connectTimeout,1,10),readTimeout:int(r.readTimeout,1,60),healthPath:safePath(r.healthPath),expectedStatus:int(r.expectedStatus,200,399)};need(out.path.endsWith('/')&&out.healthPath.startsWith(out.path),'TRANSFER_PROXY_ROUTE');need(scheme==='https'?(out.upstreamCA&&out.upstreamName):(!out.upstreamCA&&!out.upstreamName),'TRANSFER_PROXY_TLS');return out;}
export function portableProxy(p){keys(p,['name','bind','listen','redirectPort','hosts']);need(typeof p.name==='string'&&/^[a-z][a-z0-9_-]{0,39}$/.test(p.name),'TRANSFER_PROXY_NAME');const hosts=arr(p.hosts,4,1).map(h=>{keys(h,['domain','certificate','key','routes']);const x={domain:host(h.domain),certificate:pathRef(h.certificate),key:pathRef(h.key),routes:arr(h.routes,8,1).map(proxyRoute)};need(!!x.certificate===!!x.key,'TRANSFER_PROXY_TLS');return x;});need(hosts.reduce((n,h)=>n+h.routes.length,0)<=8&&new Set(hosts.map(h=>h.domain.toLowerCase())).size===hosts.length&&hosts.every(h=>!!h.certificate===!!hosts[0].certificate),'TRANSFER_PROXY_HOSTS');return {name:p.name,bind:host(p.bind),listen:int(p.listen,1,65535),redirectPort:p.redirectPort===null?null:int(p.redirectPort,1,65535),hosts};}
export function exportProxyProfile(p){return {format:PROXY_FORMAT,schemaVersion:1,profile:portableProxy(p)};}
export function importProxyProfile(s){keys(s,['format','schemaVersion','profile']);need(s.format===PROXY_FORMAT&&s.schemaVersion===1,'TRANSFER_SCHEMA');return portableProxy(s.profile);}
export function certificateDays(value,now=Date.now()){if(typeof value!=='string')return null;const t=Date.parse(value);return Number.isFinite(t)?Math.floor((t-now)/86400000):null;}
export function listenerRows(rows){return (Array.isArray(rows)?rows:[]).map(raw=>{const value=String(raw),split=value.lastIndexOf(':');return {address:split<0?value:value.slice(0,split),port:split<0?'—':value.slice(split+1)};}).sort((a,b)=>Number(a.port)-Number(b.port)||a.address.localeCompare(b.address));}
