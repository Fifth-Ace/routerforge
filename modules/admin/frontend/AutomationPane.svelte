<script>
  import { onMount } from 'svelte';
  import BackupSchedules from './BackupSchedules.svelte';
  import { getAutomation, changeAutomation, previewAutomation } from '$lib/api.js';
  export let locale = 'ru';
  $: tr = locale === 'ru' ? ((ru, en) => ru) : ((ru, en) => en);
  let view = null;
  let busy = false;
  let error = '';
  let editID = '';
  let trigger = 'interval';
  let source = 'dns';
  let action = 'inspect';
  let minutes = 15;
  let preview = null;
  let previewID = '';
  let confirmEnable = false;
  let mounted = false;
  const serviceIDs = ['S51nfqws2','S99adguardhome','S99AdGuardHome'];
  $: if (trigger === 'service-down') {
    if (!serviceIDs.includes(source)) source = serviceIDs[0];
    if (action !== 'restart') action = 'restart';
    if (minutes < 30) minutes = 30;
  } else {
    if (serviceIDs.includes(source)) source = 'dns';
    if (action === 'restart' || (trigger === 'interval' && action === 'notify')) action = 'inspect';
  }
  $: rules = view?.state?.rules || [];
  $: journal = view?.state?.journal || [];
  $: labels = {cpu:'CPU',ram:'RAM',storage:tr('Накопители','Storage'),thermal:tr('Температура','Temperature'),dns:'DNS Manager','dns-router':'DNS Router'};
  $: format = (date) => !date || date.startsWith('0001-') ? '—' : new Date(date).toLocaleString(locale === 'ru' ? 'ru-RU' : 'en-US');
  function clearPreview(){preview=null;previewID='';confirmEnable=false;}
  async function refresh(){if(busy)return;busy=true;error='';try{const next=await getAutomation();if(mounted){if(view?.state?.revision!==next.state?.revision)clearPreview();view=next;}}catch(e){if(mounted)error=String(e?.message||e);}finally{if(mounted)busy=false;}}
  async function change(operation,id='',extra={}){if(busy||!view?.available)return;busy=true;error='';try{const next=await changeAutomation({revision:view.state.revision,operation,id,...extra});if(mounted){view=next;clearPreview();if(operation==='create'||operation==='edit')editID='';}}catch(e){if(mounted){error=String(e?.message||e);clearPreview();}}finally{if(mounted)busy=false;}}
  async function dryRun(rule){if(busy)return;busy=true;error='';clearPreview();try{const next=await previewAutomation({revision:view.state.revision,id:rule.id});if(mounted){preview=next;previewID=rule.id;}}catch(e){if(mounted)error=String(e?.message||e);}finally{if(mounted)busy=false;}}
  function edit(rule){editID=rule.id;trigger=rule.trigger;source=rule.source;action=rule.action;minutes=rule.minutes;clearPreview();}
  function save(){return change(editID?'edit':'create',editID,{trigger,source,action,minutes:Number(minutes)});}
  onMount(()=>{mounted=true;refresh();const timer=setInterval(refresh,30000);return()=>{mounted=false;clearInterval(timer);};});
</script>

<section class="automation-center maintenance-section" aria-label="Automation Center">
  <header><div><strong>{tr('Центр автоматизации','Automation Center')}</strong><small>{tr('Локальные правила · без произвольных команд','Local rules · no arbitrary commands')}</small></div><button onclick={refresh} disabled={busy}>{tr('Обновить','Refresh')}</button></header>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if !view}<p>{busy?tr('Загрузка…','Loading…'):tr('Нет данных','No data')}</p>
  {:else if !view.available}<p role="alert">{tr('Автоматизация недоступна: состояние или накопитель требуют проверки.','Automation unavailable: check state or storage.')}</p>
  {:else}
    {#if view.restart_in_flight}<p>{tr('Восстановление зарезервировано. Дождитесь результата.','Recovery reserved. Wait for its outcome.')}</p>{/if}
    <p>{tr('Новые правила выключены. Перед включением выполните dry-run. При критическом условии учитываются только свежие наблюдения; повтор — не чаще заданного интервала.','New rules are disabled. Preview before enabling. Critical conditions require fresh observations; repeat at most once per interval.')}</p>
    <div class="automation-form">
      <label>{tr('Триггер','Trigger')}<select bind:value={trigger}><option value="interval">{tr('По интервалу','Interval')}</option><option value="critical">{tr('Критический инцидент','Critical incident')}</option>{#if view.restart_available}<option value="service-down">{tr('Остановка службы','Service stopped')}</option>{/if}</select></label>
      <label>{tr('Источник','Source')}<select bind:value={source}>{#if trigger==='service-down'}{#each serviceIDs as id}<option value={id}>{id}</option>{/each}{:else}{#each Object.entries(labels) as [id,label]}<option value={id}>{label}</option>{/each}{/if}</select></label>
      <label>{tr('Действие','Action')}<select bind:value={action}>{#if trigger==='service-down'}<option value="restart">{tr('Однократный restart','One-shot restart')}</option>{:else}<option value="inspect">{tr('Проверка состояния','Inspect state')}</option>{#if trigger==='critical'}<option value="notify">{tr('Уведомление F03','F03 notification')}</option>{/if}{/if}</select></label>
      <label>{tr('Интервал / мин.','Interval / min')}<input type="number" min={trigger==='service-down'?30:5} max="1440" step="1" bind:value={minutes}/></label>
      <button onclick={save} disabled={busy||(!editID&&rules.length>=view.max_rules)||!Number.isInteger(minutes)||minutes<(trigger==='service-down'?30:5)||minutes>1440||view.restart_in_flight}>{editID?tr('Сохранить','Save'):tr('Создать выключенным','Create disabled')}</button>
      {#if editID}<button onclick={()=>editID=''}>{tr('Отмена','Cancel')}</button>{/if}
    </div>
    {#each rules as rule (rule.id)}
      <article class="automation-rule"><div><strong>{labels[rule.source]||rule.source} · {rule.trigger==='service-down'?tr('Остановка службы','Service stopped'):rule.trigger==='critical'?tr('Критический','Critical'):tr('Интервал','Interval')} · {rule.action==='restart'?tr('Однократный restart','One-shot restart'):rule.action==='notify'?tr('Уведомление','Notify'):tr('Проверка','Inspect')}</strong><small>{rule.minutes} min · {rule.enabled?tr('Включено','Enabled'):tr('Выключено','Disabled')} · {tr('Последний запуск','Last run')}: {format(rule.last_run)}{#if rule.enabled} · {tr('Следующая проверка не ранее','Next check no earlier than')}: {format(rule.next_due)}{/if}</small></div><div class="automation-actions"><button onclick={()=>dryRun(rule)} disabled={busy}>Dry-run</button>{#if rule.enabled}<button onclick={()=>change('disable',rule.id)} disabled={busy||view.restart_in_flight}>{tr('Выключить','Disable')}</button>{:else}<button onclick={()=>edit(rule)} disabled={busy||view.restart_in_flight}>{tr('Изменить','Edit')}</button><button onclick={()=>change('delete',rule.id)} disabled={busy||view.restart_in_flight}>{tr('Удалить','Delete')}</button>{/if}</div></article>
      {#if previewID===rule.id&&preview}
        <div class="automation-preview"><strong>Dry-run · {preview.would_run?tr('Условие выполнено','Condition met'):tr('Условие не выполнено','Condition not met')}</strong><small>{tr('Свежие критические инциденты','Fresh critical incidents')}: {preview.fresh_critical} · {tr('Ничего не выполнено','Nothing executed')}</small>
          {#if rule.action==='notify'}<small>{tr('Уведомления используют включённые каналы и правила F03; доставка не гарантируется.','Notifications use enabled F03 channels and routing; delivery is not guaranteed.')}</small>{/if}
          {#if rule.action==='restart'}<small>{tr('Состояние службы','Service state')}: {preview.service_state==='running'?tr('Работает','Running'):preview.service_state==='stopped'?tr('Остановлена','Stopped'):tr('Не подтверждено','Unconfirmed')} · {tr('Активация только при подтверждённой работающей службе. После попытки правило выключится.','Activation requires a confirmed running service. The rule disables after one attempt.')}</small>{/if}
          {#if !rule.enabled&&(rule.action!=='restart'||preview.can_enable===true)}<label><input type="checkbox" bind:checked={confirmEnable}/> {tr('Разрешаю автоматическое действие по этому правилу','I authorize this rule to run automatically')}</label><button disabled={busy||!confirmEnable||view.restart_in_flight} onclick={()=>change('enable',rule.id,{preview:preview.preview})}>{tr('Включить правило','Enable rule')}</button>{/if}
        </div>
      {/if}
    {/each}
    {#if !rules.length}<p>{tr('Нет правил. Автоматических действий нет.','No rules. No automatic actions.')}</p>{/if}
    <h4>{tr('Журнал выполнения','Execution journal')}</h4>
    {#each journal as item}<div class="automation-log"><time>{format(item.at)}</time><span>{labels[item.source]||item.source}</span><span>{item.action==='restart'?({ 'restart-reserved':tr('Попытка зарезервирована / исход неизвестен','Attempt reserved / outcome unknown'),'restart-verified':tr('Процесс запущен','Process running'),'restart-rejected':tr('Действие отклонено','Action rejected'),'restart-unverified':tr('Результат не подтверждён','Outcome unverified')})[item.status]:item.status==='notification-requested'?tr('Запрошено уведомление','Notification requested'):tr('Проверено','Inspected')} {#if item.action!=='restart'}· {item.fresh_critical}{/if}</span></div>{/each}
    {#if !journal.length}<small>{tr('Нет выполнений','No executions')}</small>{/if}
    <small>{view.restart_available?tr('Restart: только точные поддерживаемые службы, от 30 минут до проверки, две свежие остановки, одна попытка. После перезапуска Core требуется новое разрешение. Активный Watchdog блокирует действие.','Restart: exact supported services only, checks after at least 30 minutes, two fresh stopped observations, one attempt. Core restart requires new authorization. An enabled watchdog blocks recovery.'):tr('Автоматический restart доступен только в DEV ARM64.','Automatic restart is available only on DEV ARM64.')}</small>
  {/if}
</section>
<BackupSchedules {locale}/>
<style>
  .automation-center{display:grid;gap:10px;min-width:0;padding:12px;border:1px solid var(--rf-border,#29313a);border-radius:var(--rf-radius-panel,6px);background:var(--rf-surface,#12151a)}
  header,.automation-rule{display:flex;justify-content:space-between;gap:10px;align-items:center;flex-wrap:wrap} header div,.automation-rule>div:first-child,.automation-preview{display:grid;gap:5px;min-width:0} small,p{color:var(--rf-muted,#8d98a4);margin:0;font-size:12px} .automation-form{display:flex;align-items:end;gap:8px;flex-wrap:wrap} label{display:grid;gap:4px;font-size:12px} input,select,button{font:inherit;color:var(--rf-text,#f5f7fa);border:1px solid var(--rf-border,#29313a);border-radius:5px;background:var(--rf-surface-2,#171b21);padding:6px 8px} input[type=number]{width:86px} button{cursor:pointer} button:disabled{opacity:.5;cursor:default} .automation-rule,.automation-preview,.automation-log{border-top:1px solid var(--rf-border,#29313a);padding:8px 0} .automation-actions,.automation-log{display:flex;gap:8px;flex-wrap:wrap} .automation-preview label{display:flex;align-items:center;gap:5px} .automation-log{font-size:12px} h4{margin:4px 0} [role=alert]{color:var(--error,#ef4444)}
</style>
