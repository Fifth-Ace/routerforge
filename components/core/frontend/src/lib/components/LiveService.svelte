<script>
  import { onMount } from 'svelte';
  import { withRequestTimeout } from '$lib/http.js';
  export let locale = 'ru';
  let status = null;
  let open = false;
  let busy = false;
  let error = '';
  let reloadNeeded = false;
  let timer;
  let stopped = false;
  let inFlight = false;
  let controller;
  let prefs = {enabled:true,notifications:true,policy:'manual'};
  $: ru = locale === 'ru';
  $: items = status?.items || [];
  $: unread = prefs.notifications ? items.filter(x=>!x.dismissed && !x.applied).length : 0;
  $: critical = prefs.notifications && items.some(x=>x.type==='CRITICAL' && !x.dismissed);
  function text(value, language) { return value?.[language] || value?.ru || value?.en || ''; }
  function update(next) {
    const before = (status?.items || []).filter(x=>x.applied).map(x=>x.id).sort().join(',');
    const after = (next?.items || []).filter(x=>x.applied).map(x=>x.id).sort().join(',');
    if (status && before !== after) reloadNeeded = true;
    status = next;
    if (next.preferences) prefs = {...next.preferences};
  }
  async function api(body, signal) {
    return withRequestTimeout('Live Service', 45000, async requestSignal=>{
      const response = await fetch('/api/live-service', {cache:'no-store', credentials:'same-origin', signal:requestSignal,
        ...(body ? {method:'POST', headers:{'Content-Type':'application/json'},body:JSON.stringify(body)} : {})});
      const data = await response.json();
      if (!response.ok) throw new Error(data.error || `HTTP ${response.status}`);
      return data;
    },signal);
  }
  async function refresh() {
    if (stopped || inFlight || busy || document.hidden) return;
    inFlight = true;
    controller = new AbortController();
    try {const next = await api(null,controller.signal); if(!stopped && !busy) { update(next); error = ''; }}
    catch(e){if(!stopped && !controller.signal.aborted) error = String(e.message || e);}
    finally {inFlight = false;}
  }
  async function act(action,id,preferences) {
    if (busy) return;
    if (action === 'apply' && !confirm(ru?'Установить официальное исправление?':'Install the official hotfix?')) return;
    if (action === 'rollback' && !confirm(ru?'Отменить исправление?':'Roll back this hotfix?')) return;
    if (action === 'settings' && preferences?.policy==='auto' && prefs.policy!=='auto' && !confirm(ru?'Разрешить автоматическую установку подписанных UI-исправлений?':'Allow automatic installation of signed UI hotfixes?')) return;
    busy = true; error = ''; controller?.abort();
    try { update(await api({action,...(id?{id}:{}),...(preferences?{preferences}:{})})); }
    catch(e){error=String(e.message || e);}
    finally {busy=false;}
  }
  function change(key,value){void act('settings','',{...prefs,[key]:value});}
  onMount(()=>{
    const visible=()=>{if(!document.hidden)void refresh();};
    document.addEventListener('visibilitychange',visible);
    timer=setInterval(refresh,30000);void refresh();
    return()=>{stopped=true;clearInterval(timer);controller?.abort();document.removeEventListener('visibilitychange',visible);};
  });
</script>
<svelte:window onkeydown={(event)=>{if(event.key==='Escape')open=false;}} />
<button type="button" class="live-trigger" class:critical aria-label={ru?'Оперативное обслуживание':'Live Service'} aria-expanded={open} title={ru?'Оперативное обслуживание':'Live Service'} onclick={()=>{open=!open;if(open)void refresh();}}>
  <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="M18 8a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9M10 21h4" stroke-linecap="round" stroke-linejoin="round"/></svg>
  {#if unread}<span class="live-count">{unread}</span>{/if}
  {#if reloadNeeded}<span class="live-dot" aria-hidden="true"></span>{/if}
</button>
{#if open}
  <section class="live-panel" aria-label="RouterForge Live Service">
    <header class="live-head"><div><strong>Live Service</strong><small>{ru?'Оперативные уведомления и исправления':'Live notifications and hotfixes'}</small></div><button type="button" class="button compact" onclick={()=>open=false}>{ru?'Закрыть':'Close'}</button></header>
    <div class="live-body">
      {#if reloadNeeded}<div class="live-item"><strong>{ru?'Исправления изменились':'Hotfixes changed'}</strong><p>{ru?'Обновите страницу для применения изменений интерфейса.':'Reload the page to use the changed UI assets.'}</p><button class="button primary compact" onclick={()=>location.reload()}>{ru?'Обновить страницу':'Reload'}</button></div>{/if}
      {#if error}<p class="live-error" role="alert">{error}</p>{/if}
      {#if status?.stale}<p class="live-muted">{ru?'Лента недоступна или устарела. Сохранённые исправления продолжают работать.':'Feed unavailable or stale. Installed hotfixes remain active.'}</p>{/if}
      {#if !status}<p class="live-muted">{ru?'Получение сообщений…':'Loading messages…'}</p>{:else if !items.length}<p class="live-muted">{ru?'Нет сообщений для вашего устройства.':'No messages for this device.'}</p>{/if}
      {#each items as item (item.id)}
        <article class="live-item" class:warning={item.type==='WARNING'||item.type==='CRITICAL'}>
          <div class="live-row"><small>{item.type} · {item.id}</small>{#if item.applied}<small class="live-good">{ru?'Установлено':'Installed'}</small>{/if}</div>
          <strong>{text(item.title,locale)}</strong><p>{text(item.message,locale)}</p>
          {#if item.type==='HOTFIX'}
            <small>{item.target.module} · {item.files} · {Math.ceil(item.bytes/1024)} KB</small>
            {#if item.applied}<button class="button compact" disabled={busy} onclick={()=>act('rollback',item.id)}>{ru?'Отменить исправление':'Roll back'}</button>{:else}<button class="button primary compact" disabled={busy||!prefs.enabled||prefs.policy==='notify'||status.stale} onclick={()=>act('apply',item.id)}>{ru?'Установить исправление':'Install hotfix'}</button>{/if}
          {:else if !item.dismissed}<button class="button compact" disabled={busy} onclick={()=>act('dismiss',item.id)}>{ru?'Прочитано':'Mark read'}</button>{/if}
        </article>
      {/each}
      {#if status}
        <details class="live-item"><summary>{ru?'Настройки обслуживания':'Service settings'}</summary>
          <label><input type="checkbox" checked={prefs.enabled} disabled={busy} onchange={e=>change('enabled',e.currentTarget.checked)} /> {ru?'Получать сообщения и исправления':'Receive messages and fixes'}</label>
          <label><input type="checkbox" checked={prefs.notifications} disabled={busy} onchange={e=>change('notifications',e.currentTarget.checked)} /> {ru?'Индикатор уведомлений':'Notification indicator'}</label>
          <label>{ru?'Установка исправлений':'Hotfix installation'} <select value={prefs.policy} disabled={busy} onchange={e=>change('policy',e.currentTarget.value)}><option value="manual">{ru?'По подтверждению':'Confirm first'}</option><option value="auto">{ru?'Автоматически':'Automatic'}</option><option value="notify">{ru?'Только уведомления':'Notify only'}</option></select></label>
          <small>{ru?'Отключение ленты не удаляет уже установленные исправления.':'Disabling the feed does not remove installed hotfixes.'}</small>
        </details>
        <details class="live-item"><summary>{ru?'История исправлений':'Hotfix history'} ({status.history?.length||0})</summary>{#each [...(status.history||[])].reverse() as event}<div class="live-row"><small>{event.id} · {ru?({applied:'установлено',rolled_back:'отменено',retired:'снято'}[event.action]||event.action):event.action}</small><small>{new Date(event.at).toLocaleString(locale)}</small></div>{/each}</details>
        <small class="live-muted">{ru?'Ревизия ленты':'Feed revision'}: {status.revision||'—'} · {status.last_sync && !status.last_sync.startsWith('0001')?new Date(status.last_sync).toLocaleString(locale):'—'}</small>
      {/if}
    </div>
  </section>
{/if}
<style>
  .live-trigger{display:inline-flex;position:relative;align-items:center;justify-content:center;gap:3px;flex:none;border:0;background:transparent;color:var(--rf-text,var(--text));padding:5px;cursor:pointer;border-radius:6px;min-height:28px;}
  .live-trigger:hover{background:var(--rf-surface,var(--surface));}.live-trigger.critical,.live-error{color:#ef7777;}.live-count{font-size:10px;font-weight:700;color:var(--rf-accent,var(--accent));}.live-dot{height:5px;width:5px;border-radius:50%;background:#e5b34d;}
  .live-panel{position:fixed;right:12px;top:calc(var(--header-height,58px) + 8px);z-index:125;width:min(440px,calc(100vw - 24px));max-height:calc(100dvh - var(--header-height,58px) - 24px);overflow:auto;background:var(--rf-surface,var(--surface));color:var(--rf-text,var(--text));border:1px solid var(--rf-border,var(--border));border-radius:8px;box-shadow:0 12px 30px #0005;font-family:inherit;font-size:13px;font-weight:400;white-space:normal;}
  .live-head{display:flex;justify-content:space-between;align-items:center;gap:8px;padding:12px;border-bottom:1px solid var(--rf-border,var(--border));}.live-head div,.live-body,.live-item{display:flex;flex-direction:column;gap:7px;}.live-head small,.live-muted,.live-item small{color:var(--rf-muted,var(--muted));}.live-body{padding:10px;}.live-item{border:1px solid var(--rf-border,var(--border));border-radius:6px;padding:10px;overflow-wrap:anywhere;}.live-item.warning{border-left:3px solid #e5b34d;}.live-item p,.live-body p{margin:0;white-space:pre-wrap;}.live-row{display:flex;gap:6px;justify-content:space-between;}.live-item .live-good{color:#56cb79;}.live-item button{align-self:flex-start;}.live-item summary{cursor:pointer;}.live-item label{display:flex;align-items:center;gap:7px;margin-top:8px;}.live-item select{max-width:100%;}.live-error{overflow-wrap:anywhere;}
</style>
