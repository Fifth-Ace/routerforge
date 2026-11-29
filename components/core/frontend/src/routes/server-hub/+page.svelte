<script>
  import { onMount } from 'svelte';
  import { settings } from '$lib/stores/settings.js';
  import { markUnauthorized } from '$lib/stores/auth.js';
  import { routerForgeServerPreview } from '$lib/routerforge-server-preview.js';
  let locale = 'ru', busy = false, state = 'loading', data = null, health = null, query = '', controller;
  $: locale = $settings.locale === 'en' ? 'en' : 'ru';
  let tr;
  $: tr = locale === 'en' ? (ru,en)=>en : (ru,en)=>ru;
  const base = '/api/modules/server-manager';
  const names = {linux:['Linux / VPS','Linux / VPS'],router:['Роутер','Router'],nas:['NAS','NAS'],web:['Веб-сервис','Web service'],other:['Другое','Other']};
  $: filtered = (data?.devices || []).filter(d=>`${d.name} ${d.kind} ${d.tags.join(' ')}`.toLowerCase().includes(query.trim().toLowerCase()));
  async function req(path, signal){
    const r = await fetch(base+path,{cache:'no-store',signal});
    if(r.status===401){markUnauthorized();throw Error('auth');}
    if(!r.ok) throw Error(`HTTP_${r.status}`);
    return await r.json();
  }
  async function refresh(){
    if(busy)return;
    busy=true;state='loading';data=null;health=null;
    const c = new AbortController();controller=c;
    const timeout=setTimeout(()=>c.abort(),8000);
    let ready=false;
    try{
      const h=await req('/health',c.signal);
      if(h.id!=='server-manager'||h.api_version!==1||h.mode!=='catalog-read-only')throw Error('contract');
      ready=true;health=h;
      const d=await req('/devices',c.signal);
      if(d.schemaVersion!==1||!Array.isArray(d.devices)||!d.devices.every(x=>typeof x.name==='string'&&Array.isArray(x.tags)&&Array.isArray(x.connections)))throw Error('contract');
      data=d;state='ready';
    }catch{state=ready?'catalog-error':'unavailable';}
    finally{clearTimeout(timeout);busy=false;}
  }
  onMount(()=>{void refresh();return ()=>controller?.abort();});
</script>
<svelte:head><title>RouterForge Server</title></svelte:head>
<div class="page rf-server-hub-page">
  <div class="page-head"><div><span class="page-kicker">ROUTERFORGE ECOSYSTEM / SERVER</span><h1>RouterForge Server</h1><p>{tr('Единый каталог инфраструктуры. На этом этапе — только просмотр метаданных.','Shared infrastructure catalogue. Metadata viewing only at this stage.')}</p></div></div>
  <section class="panel rf-server-block">
    <div class="rf-server-top"><div><h2>{tr('Устройства','Devices')}</h2><p aria-live="polite">{state==='loading'?tr('Проверяем модуль…','Checking module…'):state==='ready'?tr('Каталог доступен · редакция ','Catalogue available · revision ')+data.generation:state==='catalog-error'?tr('Модуль отвечает, каталог недоступен.','Module responds, catalogue unavailable.'):tr('Server Module не отвечает или не установлен.','Server Module is unavailable or not installed.')}</p></div><button class="button" type="button" disabled={busy} onclick={refresh}>{tr('Обновить','Refresh')}</button></div>
    {#if state==='ready'}
      <label class="rf-server-search">{tr('Поиск','Search')} <input bind:value={query} placeholder={tr('Имя, тип, тег','Name, kind, tag')}/></label>
      <div class="rf-server-grid">
        {#each filtered as d (d.id)}
          <article class="rf-device"><h3>{d.name}</h3><p>{names[d.kind]?.[locale==='ru'?0:1]||d.kind} · {d.enabled?tr('Включено в каталоге','Enabled in catalogue'):tr('Выключено в каталоге','Disabled in catalogue')}</p>
            <small>{tr('Доступность не проверялась','Availability not checked')}</small>
            {#if d.tags.length}<p>{d.tags.join(' · ')}</p>{/if}
            <h4>{tr('Подключения','Connections')} ({d.connections.length})</h4>
            {#each d.connections as c (c.id)}<div class="rf-connection"><strong>{c.adapterId}</strong><span>{c.protocol} · {c.transport} · {c.purpose} · {c.enabled?tr('Включено','Enabled'):tr('Выключено','Disabled')}</span></div>{:else}<small>{tr('Нет подключений','No connections')}</small>{/each}
          </article>
        {:else}<p>{data.devices.length?tr('Ничего не найдено','No matching devices'):tr('Каталог пуст. Добавьте устройство в общем каталоге.','Catalogue empty. Add a device in the shared catalogue.')}</p>{/each}
      </div>
      <p><a class="button" href="/policy-objects">{tr('Открыть общий каталог','Open shared catalogue')}</a></p>
    {:else if state==='unavailable'}
      <p>{tr('Модуль опционален. Эта страница не запускает установку или службу.','The module is optional. This page never installs or starts it.')}</p>
      <a class="button" href="/apps?tab=routerforge">{tr('Центр приложений','App Center')}</a>
    {/if}
    {#if health}<small>Server Module · {health.version}</small>{/if}
  </section>
  <section class="panel rf-server-block"><h2>{tr('Возможности','Capabilities')}</h2><p>{tr('Мониторинг, SSH, SFTP и Vault пока недоступны. Нет сетевого опроса и удалённых действий.','Monitoring, SSH, SFTP and Vault are not available yet. No network polling or remote actions.')}</p><a class="button" href={routerForgeServerPreview.repository} target="_blank" rel="noopener noreferrer">{tr('Независимый rfs на GitHub','Standalone rfs on GitHub')}</a></section>
</div>
<style>
 .rf-server-hub-page{min-width:0}.rf-server-block{padding:20px;margin-bottom:14px}.rf-server-top{display:flex;justify-content:space-between;gap:12px;align-items:start}.rf-server-block h2{margin:0 0 8px}.rf-server-search{display:grid;gap:6px;margin:12px 0}.rf-server-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px}.rf-device{border:1px solid var(--rf-border,var(--border));border-radius:9px;padding:14px;overflow-wrap:anywhere}.rf-device h3,.rf-device h4{margin:0 0 8px}.rf-device p{margin:6px 0}.rf-connection{display:grid;gap:4px;padding:8px 0;border-top:1px solid var(--rf-border,var(--border))}.rf-connection span,small{color:var(--rf-muted,var(--muted))}.rf-server-block p{line-height:1.5}@media(max-width:760px){.rf-server-grid{grid-template-columns:minmax(0,1fr)}.rf-server-block{padding:14px}}
</style>
