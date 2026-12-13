<script>
  import { onMount } from 'svelte';
  import { withRequestTimeout } from '$lib/http.js';
  import { moduleDisplayName } from '$lib/app-center-i18n.js';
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
  $: pendingItems = items.filter(item => item.type === 'HOTFIX' ? !item.applied : !item.dismissed);
  $: readItems = items.filter(item => item.type !== 'HOTFIX' && item.dismissed);
  $: installedItems = items.filter(item => item.type === 'HOTFIX' && item.applied);
  $: unread = prefs.notifications ? pendingItems.length : 0;
  $: bellLabel = (ru ? 'Оперативное обслуживание' : 'Live Service') + (unread ? (ru ? ` · Непрочитанных: ${unread}` : ` · Unread: ${unread}`) : '');
  $: critical = prefs.notifications && pendingItems.some(item => item.type === 'CRITICAL');
  const typeNames = {
    ru: {INFO:'Информация',NOTICE:'Уведомление',WARNING:'Предупреждение',CRITICAL:'Критическая проблема',HOTFIX:'Исправление',RESOLVED:'Проблема устранена'},
    en: {INFO:'Information',NOTICE:'Notice',WARNING:'Warning',CRITICAL:'Critical issue',HOTFIX:'Hotfix',RESOLVED:'Resolved'}
  };
  const historyNames = {
    ru: {applied:'Установлено',rolled_back:'Отменено пользователем',integrated:'Включено в обновление',withdrawn:'Отозвано разработчиком',superseded:'Заменено новой редакцией',incompatible:'Несовместимо с текущей версией',retired:'Действие завершено'},
    en: {applied:'Installed',rolled_back:'Rolled back by user',integrated:'Integrated into update',withdrawn:'Withdrawn by developer',superseded:'Superseded by a new revision',incompatible:'Incompatible with current version',retired:'No longer active'}
  };
  function historyLabel(action, language) { return historyNames[language === 'ru' ? 'ru' : 'en'][action] || (language === 'ru' ? 'Неизвестное событие' : 'Unknown event'); }
  function historyTone(action) { return ['applied','integrated'].includes(action) ? 'good' : ['withdrawn','superseded','incompatible'].includes(action) ? 'warn' : 'neutral'; }
  function typeLabel(type, language) { return typeNames[language === 'ru' ? 'ru' : 'en'][type] || type; }
  function moduleLabel(id, language) { return moduleDisplayName({kind:'module',id:id === 'core' ? 'routerforge-core' : id},language); }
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
{#snippet messageCard(item)}
    <article class="live-item" class:warning={item.type==='WARNING'||item.type==='CRITICAL'}>
      <div class="live-row"><small>{typeLabel(item.type,locale)} · {item.id}</small>{#if item.applied}<small class="live-good">{ru?'Установлено':'Installed'}</small>{/if}</div>
      <strong>{text(item.title,locale)}</strong><p>{text(item.message,locale)}</p>
      {#if item.type==='HOTFIX'}
        <small>{moduleLabel(item.target.module,locale)} · {ru?'Файлов':'Files'}: {item.files} · {Math.ceil(item.bytes/1024)} {ru?'КБ':'KB'}</small>
        {#if item.applied}<button class="button compact" disabled={busy} onclick={()=>act('rollback',item.id)}>{ru?'Отменить исправление':'Roll back'}</button>{:else}<button class="button primary compact" disabled={busy||!prefs.enabled||prefs.policy==='notify'||status.stale} onclick={()=>act('apply',item.id)}>{ru?'Установить исправление':'Install hotfix'}</button>{/if}
      {:else if !item.dismissed}<button class="button compact" disabled={busy} onclick={()=>act('dismiss',item.id)}>{ru?'Прочитано':'Mark read'}</button>{/if}
    </article>
{/snippet}
<svelte:window onkeydown={(event)=>{if(event.key==='Escape')open=false;}} />
<button type="button" class="live-trigger" class:critical aria-label={bellLabel} aria-expanded={open} title={bellLabel} onclick={()=>{open=!open;if(open)void refresh();}}>
  <svg width="17" height="17" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" aria-hidden="true"><path d="M18 8a6 6 0 0 0-12 0c0 7-3 7-3 9h18c0-2-3-2-3-9M10 21h4" stroke-linecap="round" stroke-linejoin="round"/></svg>
  {#if unread}<span class="live-count" aria-hidden="true">{unread > 99 ? '99+' : unread}</span>{/if}
  {#if reloadNeeded}<span class="live-dot" aria-hidden="true"></span>{/if}
</button>
{#if open}
  <section class="live-panel" aria-label="RouterForge Live Service">
    <header class="live-head"><div><strong>Live Service</strong><small>{ru?'Оперативные уведомления и исправления':'Live notifications and hotfixes'}</small></div><button type="button" class="button compact" onclick={()=>open=false}>{ru?'Закрыть':'Close'}</button></header>
    <div class="live-body">
      {#if reloadNeeded}<div class="live-item"><strong>{ru?'Исправления изменились':'Hotfixes changed'}</strong><p>{ru?'Обновите страницу для применения изменений интерфейса.':'Reload the page to use the changed UI assets.'}</p><button class="button primary compact" onclick={()=>location.reload()}>{ru?'Обновить страницу':'Reload'}</button></div>{/if}
      {#if error}<p class="live-error" role="alert">{error}</p>{/if}
      {#if status?.stale}<p class="live-muted">{ru?'Лента недоступна или устарела. Сохранённые исправления продолжают работать.':'Feed unavailable or stale. Installed hotfixes remain active.'}</p>{/if}
      {#if !status}<p class="live-muted">{ru?'Получение сообщений…':'Loading messages…'}</p>{:else if !pendingItems.length}<div class="live-item live-empty"><strong>{status.stale || !prefs.enabled ? (ru?'Нет сохранённых новых сообщений':'No cached new messages') : (ru?'Всё актуально':'All caught up')}</strong><small>{ru?'Новых уведомлений и исправлений нет.':'No new notifications or hotfixes.'}</small></div>{/if}
      <div class="live-active">
        {#each pendingItems as item (item.id)}
          {@render messageCard(item)}
        {/each}
      </div>
      {#if readItems.length}
        <details class="live-item live-read">
          <summary>{ru?'Прочитанные уведомления':'Read notifications'} ({readItems.length})</summary>
          <div class="live-group">
            {#each readItems as item (item.id)}{@render messageCard(item)}{/each}
          </div>
        </details>
      {/if}
      {#if installedItems.length}
        <details class="live-item live-installed">
          <summary>{ru?'Установленные исправления':'Installed hotfixes'} ({installedItems.length})</summary>
          <div class="live-group">
            {#each installedItems as item (item.id)}{@render messageCard(item)}{/each}
          </div>
        </details>
      {/if}
      {#if status}
        <details class="live-item"><summary>{ru?'Настройки обслуживания':'Service settings'}</summary>
          <label><input type="checkbox" checked={prefs.enabled} disabled={busy} onchange={e=>change('enabled',e.currentTarget.checked)} /> {ru?'Получать сообщения и исправления':'Receive messages and fixes'}</label>
          <label><input type="checkbox" checked={prefs.notifications} disabled={busy} onchange={e=>change('notifications',e.currentTarget.checked)} /> {ru?'Индикатор уведомлений':'Notification indicator'}</label>
          <label>{ru?'Установка исправлений':'Hotfix installation'} <select value={prefs.policy} disabled={busy} onchange={e=>change('policy',e.currentTarget.value)}><option value="manual">{ru?'По подтверждению':'Confirm first'}</option><option value="auto">{ru?'Автоматически':'Automatic'}</option><option value="notify">{ru?'Только уведомления':'Notify only'}</option></select></label>
          <small>{ru?'Отключение ленты не удаляет уже установленные исправления.':'Disabling the feed does not remove installed hotfixes.'}</small>
        </details>
        <details class="live-item live-history"><summary>{ru?'История исправлений':'Hotfix history'} ({status.history?.length||0})</summary>
          <div class="live-group">
            {#each [...(status.history||[])].reverse() as event}
              <div class="live-history-event" data-action={event.action}>
                <strong>{event.id}</strong>
                <span class="live-history-state" data-tone={historyTone(event.action)}>{historyLabel(event.action,locale)}</span>
                {#if event.action === 'retired' && status.integrated_core_fixes?.includes(event.id)}
                  <span class="live-history-state" data-tone="good">{ru?'Включено в текущую версию':'Integrated into current version'}</span>
                {/if}
                {#if event.action === 'retired'}<small>{ru?'Причина завершения ранее не записывалась.':'The earlier retirement reason was not recorded.'}</small>{/if}
                <small class="live-history-time">{new Date(event.at).toLocaleString(locale)}</small>
              </div>
            {/each}
          </div>
        </details>
        <small class="live-muted">{ru?'Ревизия ленты':'Feed revision'}: {status.revision||'—'} · {status.last_sync && !status.last_sync.startsWith('0001')?new Date(status.last_sync).toLocaleString(locale):'—'}</small>
      {/if}
    </div>
  </section>
{/if}
