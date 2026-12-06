<script>
 export let view;
 export let candidates=[];
 export let busy=false;
 export let tr;
 export let onRun;
 export let onStop;
 let address='',kind='https',selected=[];
 $: active=['queued','running'].includes(view?.quick?.state);
 $: ready=candidates.filter(c=>c.enabled&&c.deviceEnabled&&c.sshTrust==='trusted'&&c.sshProfile==='stored');
 $: readySelected=selected.filter(id=>ready.some(c=>c.id===id));
 function toggle(id,on){selected=on?[...readySelected.filter(v=>v!==id),id].slice(0,3):readySelected.filter(v=>v!==id);}
 function run(){if(!address.trim()||busy||active||view.running||view.queued)return;const value=address.trim();const spec=value.includes('://')?value:kind+'://'+value;const observers=ready.filter(c=>selected.includes(c.id)).map(c=>({connectionId:c.id,locationLabel:c.deviceName}));onRun({schemaVersion:1,localLabel:view.config.localLabel||'RouterForge',targets:[{group:'Quick',spec}],observers,automatic:false,notify:false,intervalSec:3600});}
 function status(r){return r.status==='up'?(r.httpStatus?'HTTP '+r.httpStatus:tr('Доступно','Reachable')):r.status==='observer-error'?tr('Точка недоступна','Observer unavailable'):r.status==='unsupported'?tr('Не поддерживается','Unsupported'):r.httpStatus?'HTTP '+r.httpStatus:tr('Ошибка цели','Target failed');}
</script>
<section class="nt-panel quick-doctor" data-quick-doctor>
 <strong>{tr('Разовая проверка','Quick check')}</strong>
 <div class="quick-fields"><label>{tr('Тип','Type')}<select class="rfu-control" bind:value={kind} disabled={busy||active}>{#each ['https','http','dns','tcp','tls','icmp'] as k}<option value={k}>{k.toUpperCase()}</option>{/each}</select></label><label>{tr('Адрес','Address')}<input type="text" class="rfu-control" bind:value={address} disabled={busy||active} placeholder="example.org" maxlength="1024"/></label></div>
 <div class="quick-locations"><span>{tr('Откуда','From')}: <b>{view.config.localLabel||'RouterForge'}</b></span>{#each ready as c (c.id)}<label><input type="checkbox" checked={selected.includes(c.id)} disabled={busy||active||(!selected.includes(c.id)&&readySelected.length>=3)} onchange={e=>toggle(c.id,e.currentTarget.checked)}/>{c.deviceName}</label>{/each}</div>
 <div class="quick-locations"><button type="button" class="nt-button primary" disabled={busy||active||view.running||view.queued||!address.trim()} onclick={run}>{tr('Проверить сейчас','Check now')}</button>{#if active}<button type="button" class="nt-button" disabled={busy} onclick={onStop}>{tr('Остановить','Stop')}</button>{/if}<small>{tr('Не изменяет сохранённые цели и расписание.','Does not change saved targets or scheduling.')}</small></div>
 {#if view.quick}<div role="status">{view.quick.target?.spec} · {view.quick.state==='queued'?tr('В очереди','Queued'):view.quick.state==='running'?tr('Проверяем','Checking'):view.quick.state==='stopped'?tr('Остановлено','Stopped'):tr('Готово','Finished')} · {view.quick.rows?.length||0}/{view.quick.total}</div>{#each view.quick.rows||[] as r (r.observerId)}<div class="quick-row"><strong>{r.locationLabel}</strong><span class:good={r.status==='up'}>{status(r)}</span><small>{[r.latencyMs!=null?r.latencyMs+' ms':'',r.errorCode,...(r.dnsAnswers||[])].filter(Boolean).join(' · ')||'—'}</small></div>{/each}{/if}
</section>
<style>.quick-doctor{display:grid;gap:10px;padding:12px;min-width:0}.quick-fields{display:grid;grid-template-columns:minmax(90px,1fr) minmax(0,3fr);gap:8px}.quick-fields label{display:grid;gap:4px;min-width:0}.quick-locations{display:flex;align-items:center;gap:10px;flex-wrap:wrap}.quick-locations label{display:flex;align-items:center;gap:5px}.quick-row{display:flex;flex-wrap:wrap;justify-content:space-between;gap:8px;border-top:1px solid var(--rf-border);padding-top:7px;overflow-wrap:anywhere}small{color:var(--rf-muted);font-size:12px}.good{color:#42bc88}@media(max-width:440px){.quick-fields{grid-template-columns:1fr}}</style>
