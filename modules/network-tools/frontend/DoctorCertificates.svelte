<script>
 import { onMount } from 'svelte';
 export let locale='ru';export let req;export let targets=[];
 $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
 let view=null,error='',busy=false,mounted=false;
 const endpoint='/api/platform/tls-monitor';
 const key=t=>`${t.host}:${t.port}`;
 function eligible(t){return ['tls','https'].includes(t.protocol)&&typeof t.host==='string'&&t.host.includes('.')&&!/^\d+(\.\d+){3}$/.test(t.host)&&(t.port===443||t.port===853||(t.port>=1024&&t.port<=65535));}
 $: candidates=[...new Map((targets||[]).filter(eligible).map(t=>[key(t),t])).values()];
 $: configured=new Map((view?.config?.targets||[]).map(t=>[key(t),t]));
 async function refresh(){if(busy)return;busy=true;error='';try{const next=await req(endpoint);if(mounted)view=next;}catch(e){if(mounted)error=e.message||String(e);}finally{busy=false;}}
 async function add(t){if(busy||!view?.available||configured.has(key(t)))return;busy=true;error='';try{
  const next=await req(endpoint,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({...view.config,targets:[...view.config.targets,{host:t.host,port:t.port,enabled:true,notify:false,warning_days:30,critical_days:7}]})});if(mounted)view=next;
 }catch(e){if(mounted)error=e.message||String(e);}finally{busy=false;}}
 onMount(()=>{mounted=true;void refresh();const timer=setInterval(refresh,60000);return()=>{mounted=false;clearInterval(timer);};});
 function date(s){return s&&!String(s).startsWith('0001-')?new Date(s).toLocaleString(locale==='ru'?'ru-RU':'en-GB'):'—';}
 function days(o){const n=Date.parse(o?.certificate?.not_after||'');return Number.isFinite(n)?Math.ceil((n-Date.now())/86400000):null;}
</script>
<section class="nt-panel certificates">
 <div class="cert-head"><div><strong>{tr('TLS и сертификаты','TLS & certificates')}</strong><small>{tr('Тот же монитор Core · без повторных TLS-проверок','Existing Core monitor · no duplicate TLS probes')}</small></div><div class="actions"><button class="nt-button compact" disabled={busy} onclick={refresh}>{tr('Обновить','Refresh')}</button><a class="nt-button compact" href="/monitoring?tab=events" target="_top">{tr('Монитор и уведомления','Monitor & notifications')} →</a></div></div>
 {#if error}<p role="alert">{error}</p>{/if}
 {#if !candidates.length}<small>{tr('Добавьте TLS или HTTPS-цели с доменным именем, чтобы связать их с монитором сертификатов.','Add TLS or HTTPS hostname targets to link them with certificate monitoring.')}</small>
 {:else if !view?.available}<small>{tr('Монитор ещё не доступен.','Monitor not available yet.')}</small>
 {:else}{#each candidates as t (key(t))}{@const config=configured.get(key(t))}{@const row=view.observations?.[key(t)]}{@const o=row?.observation}
 <div class="cert-row"><div><strong>{key(t)}</strong><small>{!config?tr('Не добавлен','Not monitored'):!config.enabled?tr('Наблюдение выключено','Monitoring disabled'):!o?tr('Ожидание проверки','Awaiting check'):o.status==='verified'?tr('Цепочка и имя проверены','Chain and hostname verified'):o.status==='untrusted'?tr('Ошибка доверия','Trust error'):tr('Проверка недоступна','Check unavailable')}{config?.enabled&&o&&!row.fresh?' · '+tr('Устарело','Stale'):''}</small></div>
 {#if !config}<button class="nt-button compact" disabled={busy||view.config.targets.length>=view.max_targets} onclick={()=>add(t)}>{tr('Наблюдать сертификат','Monitor certificate')}</button>{:else}<span class:warn={row?.severity==='warning'||row?.severity==='critical'}>{days(o)!=null?days(o)+' '+tr('дн.','days'):'—'}</span><small>{tr('Пороги','Thresholds')}: {config.warning_days}/{config.critical_days} · {tr('Уведомления','Notifications')}: {config.notify?'ON':'OFF'}</small>{/if}
 {#if o}<small class="details">{tr('Проверено','Checked')}: {date(o.checked_at)} · {o.address||'—'}{o.certificate?.issuer?' · '+o.certificate.issuer:''}{o.trust_error||o.error_class?' · '+(o.trust_error||o.error_class):''}</small>{/if}</div>{/each}{/if}
 <small>{tr('Наблюдение использует общие настройки и стандартные пороги 30/7 дней. Уведомления включаются отдельно.','Monitoring uses the shared registry and default 30/7-day thresholds. Notifications are enabled separately.')}</small>
</section>
<style>.certificates{padding:14px;display:grid;gap:10px;min-width:0}.cert-head,.actions{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap}.cert-head small,.cert-row small{display:block;margin-top:3px}small{color:var(--rf-muted);font-size:12px;overflow-wrap:anywhere}.cert-row{display:grid;grid-template-columns:minmax(0,1.5fr) auto minmax(0,1fr);align-items:center;gap:8px;border-top:1px solid var(--rf-border);padding-top:10px}.cert-row strong{overflow-wrap:anywhere}.details{grid-column:1/-1}.warn,[role=alert]{color:#e6a14b}a{text-decoration:none}@media(max-width:680px){.cert-row{grid-template-columns:1fr}.details{grid-column:auto}}</style>
