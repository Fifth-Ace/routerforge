<script>
 import { onDestroy } from 'svelte';
 import DoctorCertificates from './DoctorCertificates.svelte';
 export let locale='ru';export let req;
 $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
 let text='',rows=[],history={},running=false,issue='',controller,signature='',targets=[],selected='';
 let quickAddress='',quickKind='https';
 function runSingle(){const v=quickAddress.trim();if(v)void run([{group:'Quick',spec:v.includes('://')?v:quickKind+'://'+v}]);}
 function parse(input){return input.split(/\r?\n/).map(x=>x.trim()).filter(Boolean).map(line=>{const i=line.indexOf('|');return {group:i<0?'General':line.slice(0,i).trim(),spec:(i<0?line:line.slice(i+1)).trim()};});}
 $: specs=parse(text);
 function stop(){controller?.abort();}
 onDestroy(stop);
 async function run(override=null){
   const input=Array.isArray(override)?override:specs;
   if(running||!input.length||input.length>16)return;
   const plan=input.map(s=>({...s})),sig=JSON.stringify(plan);
   if(sig!==signature){history={};targets=[];selected='';signature=sig;}
   issue='';rows=plan.map(s=>({spec:s.spec,group:s.group,status:'queued'}));
   const c=new AbortController();controller=c;running=true;
   try{for(let i=0;i<plan.length&&!c.signal.aborted;i++){
     rows=rows.map((r,j)=>i===j?{...r,status:'running'}:r);
     try{
       const next=await req('/api/platform/network-doctor-local',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(plan[i]),signal:c.signal});
       if(c.signal.aborted)return;
       if(!next?.target?.id||!next?.result?.status||next.result.targetId!==next.target.id)throw Error('RESULT_CONTRACT');
       targets=[...targets.filter(t=>t.id!==next.target.id),next.target];
       history={...history,[next.target.id]:[...(history[next.target.id]||[]),next.result].slice(-20)};
       rows=rows.map((r,j)=>i===j?{...r,...next.result,id:next.target.id,spec:next.target.spec}:r);
     }catch(e){if(c.signal.aborted)return;rows=rows.map((r,j)=>i===j?{...r,status:e.status===400?'invalid':'observer-error',errorCode:e.message||String(e)}:r);if(e.status===401||e.status===403){issue=tr('Доступ к проверкам запрещён.','Probe access denied.');break;}}
   }}finally{if(controller===c){rows=rows.map(r=>['running','queued'].includes(r.status)?{...r,status:'stopped'}:r);running=false;controller=null;}}
 }
 function label(r){return ({up:tr('Доступно','Reachable'),down:tr('Ошибка цели','Target failed'),'http-error':tr('Ошибка HTTP','HTTP error'),'observer-error':tr('Проверка недоступна','Observer unavailable'),unsupported:tr('Не поддерживается','Unsupported'),invalid:tr('Некорректная цель','Invalid target'),queued:tr('В очереди','Queued'),running:tr('Проверяется','Checking'),stopped:tr('Не выполнено','Not run')})[r.status]||r.status;}
 function guidance(r){const m={DNS_FAILED:tr('Проверь DNS и маршрут до резолвера.','Check DNS and the route to the resolver.'),TIMEOUT:tr('Проверь маршрут, VPN и доступность цели.','Check routing, VPN and target reachability.'),TCP_REFUSED:tr('Сервис доступен по адресу, но порт закрыт или служба не запущена.','The host is reachable, but the port is closed or the service is not running.'),TLS_CERTIFICATE:tr('Проверь сертификат и имя хоста.','Check the certificate and host name.'),TLS_FAILED:tr('Проверь TLS-службу и сетевой маршрут.','Check the TLS service and network route.'),HTTP_STATUS:tr('Проверь состояние HTTP-сервиса и его политику доступа.','Check the HTTP service and its access policy.'),ADDRESS_BLOCKED:tr('Адрес запрещён политикой безопасной проверки.','The address is blocked by the safe probe policy.')};return m[r?.errorCode]||((r?.status&&r.status!=='up')?tr('Проверь устройство, маршрут и службу на целевой стороне.','Check the device, route and service at the target.'): '');}
 function detail(r){return [r.httpStatus?'HTTP '+r.httpStatus:'',r.latencyMs!=null?r.latencyMs+' ms':'',r.errorCode,...(r.dnsAnswers||[]),guidance(r)].filter(Boolean).join(' · ')||'—';}
</script>
<section class="nt-panel local-doctor">
 <div class="local-head"><div><strong>{tr('Проверки с роутера','Router checks')}</strong><small>{tr('Ручной режим, без фонового опроса. История сохраняется в открытой вкладке.','Manual mode, no background polling. History stays in the open tab.')}</small></div><div class="actions"><button class="nt-button primary" disabled={running||!specs.length||specs.length>16} onclick={()=>run()}>{tr('Запустить','Run')} ({specs.length}/16)</button>{#if running}<button class="nt-button" onclick={stop}>{tr('Остановить','Stop')}</button>{/if}</div></div>
 <div class="actions"><label>{tr('Тип','Type')}<select bind:value={quickKind} disabled={running}>{#each ['https','http','dns','tcp','tls','icmp'] as k}<option value={k}>{k.toUpperCase()}</option>{/each}</select></label><label>{tr('Адрес','Address')}<input type="text" bind:value={quickAddress} disabled={running} placeholder={quickKind==='tcp'?'example.org:443':'example.org'}/></label><button class="nt-button primary" disabled={running||!quickAddress.trim()} onclick={runSingle}>{tr('Проверить сейчас','Check now')}</button></div>
 <details><summary>{tr('Несколько целей','Multiple targets')}</summary><label>{tr('Одна цель на строку · группа | URI','One target per line · group | URI')}<textarea rows="5" bind:value={text} disabled={running} placeholder={'Web | https://example.org/health\nDNS | dns://example.org\nTCP | tcp://example.org:443\nTLS | tls://example.org:443\nICMP | icmp://example.org'}></textarea></label></details>
 {#if issue}<p role="alert">{issue}</p>{/if}
 {#if rows.length}<div class="table-scroll"><table><thead><tr><th>{tr('Цель','Target')}</th><th>{tr('Роутер','Router')}</th><th>{tr('Результат','Result')}</th></tr></thead><tbody>{#each rows as row}<tr><td>{row.spec}<small>{row.group}</small></td><td class:good={row.status==='up'} class:bad={['down','http-error'].includes(row.status)}>{label(row)}</td><td>{detail(row)}{#if row.id}<button class="nt-button compact" onclick={()=>selected=selected===row.id?'':row.id}>{tr('История','History')}</button>{/if}</td></tr>{/each}</tbody></table></div>{/if}
 {#if selected}<div><strong>{tr('Последние наблюдения','Recent observations')}</strong>{#each [...(history[selected]||[])].reverse() as row}<div class="history-row"><span>{new Date(row.finishedAt).toLocaleString()}</span><span>{label(row)} · {detail(row)}</span></div>{/each}</div>{/if}
</section>
<DoctorCertificates {locale} {req} {targets}/>
<style>.local-doctor{display:grid;gap:12px;padding:14px;min-width:0}.local-head,.actions{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap}.local-head small,td small{display:block;color:var(--rf-muted);font-size:12px;margin-top:3px}label{display:grid;gap:6px}textarea{width:100%;font:inherit;color:var(--rf-text);background:var(--rf-surface-2);border:1px solid var(--rf-border);border-radius:6px;padding:9px;resize:vertical}.table-scroll{overflow:auto;min-width:0}td,th{white-space:normal;overflow-wrap:anywhere;vertical-align:middle;font-size:12px}td .nt-button{margin-left:7px}.good{color:#42bc88}.bad,[role=alert]{color:#f18181}.history-row{display:flex;justify-content:space-between;gap:10px;padding:8px 0;border-bottom:1px solid var(--rf-border);font-size:12px;flex-wrap:wrap}</style>
