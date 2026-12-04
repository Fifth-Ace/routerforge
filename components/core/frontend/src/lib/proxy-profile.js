export const MAX_REQUEST=32*1024, MAX_RESPONSE=256*1024;
export const clone=x=>JSON.parse(JSON.stringify(x));
export const freshRoute=(path='/')=>({path,upstreamHost:'127.0.0.1',upstreamPort:8080,scheme:'http',upstreamCA:null,upstreamName:null,websocket:true,connectTimeout:3,readTimeout:10,healthPath:path,expectedStatus:200});
export const freshHost=()=>({domain:'',certificate:null,key:null,routes:[freshRoute()]});
export const freshProfile=()=>({name:'',bind:'127.0.0.1',listen:18081,redirectPort:null,hosts:[freshHost()]});
export function profileFromDraft(d,tls){
  const out=clone(d);out.redirectPort=tls&&Number(out.redirectPort)>0?Number(out.redirectPort):null;
  for(const h of out.hosts){h.certificate=tls?(h.certificate||''):null;h.key=tls?(h.key||''):null;
    for(const r of h.routes){if(r.scheme!=='https'){r.upstreamCA=null;r.upstreamName=null;}}}
  return out;
}
export function planRequest(action,name,profile){const r={op:'plan',action,name};if(action==='upsert')r.profile=clone(profile);return r;}
export function applyRequest(request,plan,ackReload,ackPublic){
  if(!plan||!/^[a-f0-9]{64}$/.test(plan.token)||!ackReload||(plan.publicListener&&!ackPublic))throw Error('EXPLICIT_CONFIRMATION_REQUIRED');
  return {...clone(request),op:'apply',token:plan.token,confirm:true,ackFullReload:true,ackPublicListener:!!ackPublic};
}
export function parseReply(text){
  const r=JSON.parse(text);
  if(!r||r.schemaVersion!==1||typeof r.ok!=='boolean'||(r.ok?(!r.data||typeof r.data!=='object'||Array.isArray(r.data)):typeof r.error!=='string'))throw Error('PROXY_RPC_CONTRACT');
  return r;
}
export function validatePlan(p){
  return !!(p&&/^[a-f0-9]{64}$/.test(p.token)&&typeof p.diff==='string'&&typeof p.publicListener==='boolean'&&p.fullReload===true&&p.applied===false);
}
