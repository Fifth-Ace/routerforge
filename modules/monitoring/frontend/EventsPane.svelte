<script>
  import { rfUi } from './rf-localization.js';

  import { onMount, tick } from 'svelte';

  import { getPlatformAlerts, getPlatformEvents, getModule, getManagedAlertRules } from '$lib/api.js';
  import ManagedAlertsPane from './ManagedAlertsPane.svelte';
  import AlertDeliveryPane from './AlertDeliveryPane.svelte';
  import AlertSourcesPane from './AlertSourcesPane.svelte';
  import TLSMonitorPane from './TLSMonitorPane.svelte';
  import { alertSourcePath } from './alert-source-path.js';
  import { createReadSessions } from '$lib/readSessions.js';

  import { settings } from '$lib/stores/settings.js';
  import { t } from '$lib/i18n/index.js';



  const POLL_MS = 5000;



  let events = [];

  let alerts = [];
  let dnsSources = {};
  let historyStatus = "unknown";
  let historyOverflow = false;
  let managed = null;
  let managedUnavailable = false;
  let incidentFilter = '';
  let severityFilter = '';
  let periodFilter = '';
  let settingsOpen = false;
  let filtersOpen = false;
  let historyLimit = 25;
  $: { category; componentFilter; severityFilter; periodFilter; incidentFilter; historyLimit = 25; }
  async function openTLS(event) {
    event.preventDefault();
    settingsOpen = true;
    await tick();
    document.getElementById('tls-certificates')?.scrollIntoView({block:'start'});
  }
  function eventDay(value, language) {
    const date = new Date(value || '');
    return Number.isFinite(date.getTime()) ? date.toLocaleDateString(language==='ru'?'ru-RU':'en-US',{day:'numeric',month:'long',year:'numeric'}) : '—';
  }
  function eventClock(value, language) {
    const date = new Date(value || '');
    return Number.isFinite(date.getTime()) ? date.toLocaleTimeString(language==='ru'?'ru-RU':'en-US',{hour:'2-digit',minute:'2-digit',second:'2-digit',hour12:false}) : '—';
  }
  $: legacyAlerts = managed ? alerts.filter(a=>!a.context?.incident_id || a.context?.source === "dns-upstream" || a.id?.startsWith("module-health:") || !["cpu","ram","storage","thermal"].includes(a.component)) : alerts;
  let ackBusy = false;
  let ackError = '';
  async function acknowledgeLegacy(id) {
    if(ackBusy)return;
    ackBusy=true; ackError='';
    try {const r=await fetch('/api/platform/alert-sources/ack',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id})});if(!r.ok)throw Error();await load({quiet:true});}
    catch {ackError=locale==='ru'?'Подтверждение не получено. Обновите данные.':'Acknowledgement not confirmed. Refresh data.';}
    finally {ackBusy=false;}
  }
  async function selectIncident(id) { incidentFilter=id; category='all'; componentFilter=''; severityFilter=''; periodFilter=''; historyLimit=25; await load({quiet:true}); await tick(); document.getElementById('event-history')?.scrollIntoView({block:'start'}); }
  function exportIncident() {
    const rows = visibleEvents.filter(e=>e.incident_id).map(e=>({id:e.id, time:e.time, incident_id:e.incident_id, component:e.component, severity:e.severity, type:e.type, recovery:!!e.recovery}));
    const url=URL.createObjectURL(new Blob([JSON.stringify(rows,null,2)],{type:'application/json'}));
    const link=document.createElement('a'); link.href=url; link.download='routerforge-incidents.json'; link.click(); setTimeout(()=>URL.revokeObjectURL(url),1000);
  }

  let loading = true;

  let refreshing = false;

  let errorText = '';

  let timer = null;

  let requestEpoch = 0;
  const eventReads = createReadSessions();

  let category = 'all';

  let componentFilter = '';



  $: locale = $settings.locale || 'ru';

  const eventCopyKeys = ['title', 'subtitle', 'refresh', 'auto', 'current', 'healthy', 'activeProblems', 'history', 'all', 'problems', 'recoveries', 'actions', 'component', 'anyComponent', 'empty', 'details', 'since', 'loadError', 'problem', 'recovery', 'action', 'normal'];
  $: copy = Object.fromEntries(eventCopyKeys.map((key) => [key, t(locale, `monitoring.events.${key}`)]));



  $: componentOptions = [...new Set([

    ...events.map((event) => event.component).filter(Boolean),

    ...alerts.map((alert) => alert.component).filter(Boolean)

  ])].sort();



  $: visibleEvents = events.filter((event) => {

    if (componentFilter && event.component !== componentFilter) return false;
    if (incidentFilter && event.incident_id !== incidentFilter) return false;
    if (severityFilter && event.severity !== severityFilter) return false;
    if (periodFilter && new Date(event.time).getTime() < Date.now()-Number(periodFilter)*3600000) return false;

    if (category === 'problems') return eventCategory(event) === 'problem';

    if (category === 'recoveries') return eventCategory(event) === 'recovery';

    if (category === 'actions') return eventCategory(event) === 'action';

    return true;

  });



  function componentName(value) {
    const id = String(value || 'core').toLowerCase();
    const key = `monitoring.events.components.${id}`;
    const label = t(locale, key);
    if (id==='dns-router'||id==='dns-router-lite') return 'DNS Router';
    if (id==='server-manager') return locale==='ru'?'Серверы':'Servers';
    return label === key ? value || 'RouterForge' : label;
  }



  function humanAlert(alert) {
    const component = String(alert?.component || '');
    if (alert?.context?.source === 'network-doctor') return `${alert?.context?.target || ''} · ${locale==='ru'?'Расхождение доступности между точками':'Reachability differs between observers'}`;
    if (component === 'tls') return `${alert?.context?.target || ''} · ${alert?.context?.reason==='trust' ? (locale==='ru'?'Ошибка доверия TLS':'TLS trust error') : (locale==='ru'?'Истекает сертификат':'Certificate expiring')}`;
    if (alert?.context?.tls_pin_mismatch===true) return `${alert.context.upstream || ''} · ${locale==='ru'?'SPKI не совпадает: TLS отклонён':'SPKI mismatch: TLS rejected'}`;
    if (alert?.context?.source === 'dns-upstream') return [locale==='ru'?'Проблема DNS-сервера':'DNS server problem', alert.context.upstream].filter(Boolean).join(' · ');
    if (component === 'storage') return t(locale, 'monitoring.events.alerts.storage', {
      target: alert?.context?.mount || alert?.id || t(locale, 'monitoring.events.alerts.storageFallback')
    });
    if (component === 'thermal') return t(locale, 'monitoring.events.alerts.thermal', {
      target: alert?.context?.sensor || alert?.id || t(locale, 'monitoring.events.alerts.thermalFallback'),
      temperature: alert?.context?.temp_c != null ? ` · ${Number(alert.context.temp_c).toFixed(1)} °C` : ''
    });
    if (component === 'network') return t(locale, 'monitoring.events.alerts.network', {
      target: alert?.context?.interface || alert?.id || t(locale, 'monitoring.events.alerts.networkFallback')
    });
    if (component === 'watchdog') return t(locale, 'monitoring.events.alerts.watchdog', {
      target: alert?.context?.name || alert?.id || t(locale, 'monitoring.events.alerts.watchdogFallback')
    });
    return t(locale, 'monitoring.events.alerts.default');
  }



  function eventCategory(event) {

    const type = String(event?.type || '');

    if (event?.recovery || type.includes('recovered') || type.includes('rolled_back')) return 'recovery';

    if (

      event?.severity === 'critical' ||

      event?.severity === 'warning' ||

      type.includes('.down') ||

      type.includes('.failed') ||

      type.includes('.rejected') ||

      type.includes('.ambiguous')

    ) return 'problem';

    if (type.startsWith('service.action.') || type.startsWith('transaction.')) return 'action';

    return 'normal';

  }



  function humanEvent(event) {
    const type = String(event?.type || '');
    const name = componentName(event?.component);
    if (type.startsWith('network-doctor.')) return {title:type==='network-doctor.recovered'?(locale==='ru'?'Доступность восстановлена':'Reachability recovered'):(locale==='ru'?'Расхождение между точками':'Observer reachability differs'),text:name};
    if (type.startsWith('tls.')) {const labels=locale==='ru'?{problem:'Проблема сертификата',changed:'Сертификат изменился','key-changed':'Изменился публичный ключ',recovered:'Сертификат в норме'}:{problem:'Certificate problem',changed:'Certificate changed','key-changed':'Public key changed',recovered:'Certificate recovered'};return {title:labels[type.slice(4)]||type,text:`TLS · ${event.object_id||''}`};}
    if (type.startsWith('dns.upstream.')) {const labels=locale==='ru'?{down:'Проблема DNS-сервера','pin-mismatch':'DNS: публичный ключ не совпадает',severity_changed:'Изменена критичность DNS',recovered:'DNS-сервер восстановлен',retired:'Наблюдение DNS устарело'}:{down:'DNS upstream unhealthy','pin-mismatch':'DNS: public key mismatch',severity_changed:'DNS severity changed',recovered:'DNS upstream recovered',retired:'DNS observation expired'};return {title:labels[type.slice(13)]||type,text:`${name} · ${event.object_id||''}`};}
    if (type.startsWith('alert.')) {
      const labels = locale==='ru' ? {opened:'Предупреждение открыто',severity_changed:'Изменена критичность',acknowledged:'Предупреждение подтверждено',resolved:'Восстановление',retired:'Правило изменено'} : {opened:'Alert opened',severity_changed:'Severity changed',acknowledged:'Alert acknowledged',resolved:'Recovered',retired:'Rule changed'};
      return {title: labels[type.slice(6)] || type, text: `${name} · ${event.object_id || ''}`};
    }
    const object = event?.object_id || name;
    const action = event?.context?.action || '';
    const sensor = event?.context?.sensor || object;
    const service = event?.context?.name || object;
    const textOf = (key, vars = {}) => t(locale, `monitoring.events.historyMessages.${key}`, vars);
    const result = (key, vars = {}) => ({
      title: textOf(`${key}Title`, vars),
      text: textOf(`${key}Text`, vars)
    });

    if (type.startsWith('storage.doctor.')) {
      const kind = type.slice('storage.doctor.'.length);
      const titles = {
        usb_disconnect: [rfUi('USB-накопитель отключился',"USB storage device disconnected"),'USB drive disconnected'],
        usb_reset: [rfUi('Сброс USB-подключения',"USB connection reset"),'USB connection reset'],
        io_error: [rfUi('Ошибка чтения или записи',"Read/write error"),'Disk I/O error'],
        fs_error: [rfUi('Ошибка файловой системы',"File system error"),'Filesystem error'],
        read_only: [rfUi('Накопитель только для чтения',"Storage device is read-only"),'Filesystem switched to read-only'],
        disappeared: [rfUi('Точка монтирования исчезла',"Mount point disappeared"),'Mount disappeared'],
        appeared: [rfUi('Точка монтирования появилась',"Mount point appeared"),'Mount appeared'],
        writable_again: [rfUi('Запись восстановлена',"Write access restored"),'Writable again'],
        smart_degradation: [rfUi('SMART: ухудшение показателей',"SMART: indicators degraded"),'SMART counters increased'],
        smart_critical: [rfUi('SMART: критический статус',"SMART: critical status"),'SMART critical health'],
        overheat: [rfUi('Перегрев накопителя',"Storage device overheating"),'Drive overheating'],
        cooled: [rfUi('Температура нормализовалась',"Temperature back to normal"),'Temperature recovered']
      };
      const translated = titles[kind] || [kind,kind];
      return { title: locale === 'ru' ? translated[0] : translated[1], text: locale === 'ru' ? rfUi('Устройство: ',"Device:") + (object || rfUi('накопитель',"storage device")) + rfUi('. Подробности — в карточке события.',". See the event card for details.") : 'Device: ' + (object || 'drive') + '. Technical details are available below.' };
    }
    if (type === 'module.health.escalated') return {title:locale==='ru'?'Модуль остаётся недоступен':'Module remains unavailable',text:name};
    if (type === 'automation.restart-verified') return { title: locale === 'ru' ? 'Автоматизация: служба запущена' : 'Automation: service running', text: locale === 'ru' ? 'Подтверждена идентичность процесса после restart. Правило выключено.' : 'Executable identity confirmed after restart. Rule disabled.' };
    if (type === 'automation.restart-rejected' || type === 'automation.restart-unverified') return { title: locale === 'ru' ? 'Автоматизация: восстановление не подтверждено' : 'Automation: recovery not verified', text: locale === 'ru' ? 'Правило выключено, автоматического повтора нет.' : 'Rule disabled, no automatic retry.' };
    if (type === 'automation.notification') return { title: locale === 'ru' ? 'Автоматизация: запрос уведомления' : 'Automation: notification requested', text: locale === 'ru' ? 'Критическое условие подтверждено свежими данными. Доставка зависит от правил F03.' : 'Critical condition confirmed by fresh observations. Delivery depends on F03 rules.' };
    if (type === 'module.health.down') return result('healthDown', { name });
    if (type === 'module.health.recovered') return result('healthRecovered', { name });
    if (type === 'module.health.up') return {title:locale==='ru'?'Модуль доступен':'Module available',text:result('healthUp', { name }).text};
    if (type === 'core.ready') return result('coreReady');
    if (type === 'device.network.down' || type === 'device.network.missing') return result('networkDown', { object });
    if (type === 'device.network.recovered') return result('networkRecovered', { object });

    if (type === 'device.storage.warning' || type === 'device.storage.critical') return {
      title: textOf('storageLowTitle', { object }),
      text: event?.context?.used_pct != null
        ? textOf('storageUsed', { percent: Number(event.context.used_pct).toFixed(1) })
        : textOf('storageLowText')
    };
    if (type === 'device.storage.recovered') return {
      title: textOf('storageRecoveredTitle', { object }),
      text: event?.context?.used_pct != null
        ? textOf('storageUsed', { percent: Number(event.context.used_pct).toFixed(1) })
        : textOf('storageRecoveredText')
    };
    if (type === 'device.thermal.warning' || type === 'device.thermal.critical') return {
      title: textOf('thermalHighTitle', { sensor }),
      text: event?.context?.temp_c != null
        ? textOf('thermalValue', { temperature: Number(event.context.temp_c).toFixed(1) })
        : textOf('thermalHighText')
    };
    if (type === 'device.thermal.recovered') return {
      title: textOf('thermalRecoveredTitle', { sensor }),
      text: event?.context?.temp_c != null
        ? textOf('thermalValue', { temperature: Number(event.context.temp_c).toFixed(1) })
        : textOf('thermalRecoveredText')
    };

    if (type === 'device.watchdog.failed') return result('watchdogFailed', { service });
    if (type === 'device.watchdog.recovered') return result('watchdogRecovered', { service });
    if (type === 'service.action.committed') return {
      title: textOf('serviceCommittedTitle', { object }),
      text: action ? textOf('serviceCommittedAction', { action }) : textOf('serviceCommittedText')
    };
    if (type === 'service.action.failed') return {
      title: textOf('serviceFailedTitle', { object }),
      text: action ? textOf('serviceFailedAction', { action }) : textOf('serviceFailedText')
    };
    if (type === 'service.action.rejected') return result('serviceRejected', { object });

    if (type.startsWith('transaction.')) {
      const state = type.slice('transaction.'.length);
      const states = { committed:'txCommitted', failed:'txFailed', rolled_back:'txRolledBack', ambiguous:'txAmbiguous' };
      const translatedState = states[state] ? textOf(states[state]) : state;
      return {
        title: textOf('transactionTitle', { state: translatedState }),
        text: object ? textOf('transactionObject', { object }) : textOf('transactionText')
      };
    }
    return {
      title: event?.message || textOf('defaultTitle'),
      text: textOf('defaultText', { name })
    };
  }



  function categoryLabel(kind) {

    if (kind === 'problem') return copy.problem;

    if (kind === 'recovery') return copy.recovery;

    if (kind === 'action') return copy.action;

    return copy.normal;

  }



  function formatTime(value) {

    if (!value) return '—';

    const parsed = new Date(value);

    if (Number.isNaN(parsed.getTime())) return String(value);

    return new Intl.DateTimeFormat(locale === 'ru' ? 'ru-RU' : 'en-US', {

      dateStyle: 'short',

      timeStyle: 'medium'

    }).format(parsed);

  }



  function contextEntries(context) {

    if (!context || typeof context !== 'object' || Array.isArray(context)) return [];

    return Object.entries(context).sort(([a], [b]) => a.localeCompare(b));

  }



  async function load({ quiet = false } = {}) {

    const epoch = ++requestEpoch;
    const read = eventReads.begin('events');

    if (quiet) refreshing = true;

    else loading = true;

    try {

      const [timeline, health, doctor, managedResult] = await Promise.all([

        getPlatformEvents({ limit: 256, incident_id: incidentFilter, signal: read.signal }),

        getPlatformAlerts(read.signal),

        getModule('storage', 'doctor', read.signal).catch(() => null),
        getManagedAlertRules(read.signal).catch(() => null)

      ]);

      if (epoch !== requestEpoch || !read.isCurrent()) return;

      historyStatus = timeline?.history_status || "unknown";
      historyOverflow = !!timeline?.incident_link_overflow;
      const coreEvents = Array.isArray(timeline?.events) ? timeline.events : [];
      const storageEvents = (doctor?.history || []).map((e) => ({
        id: e.id, time: e.at, component: 'storage', object_id: e.device,
        type: 'storage.doctor.' + e.kind, severity: e.severity,
        recovery: !!e.recovery, message: e.summary,
        context: { origin: e.origin, detail: e.detail, observed_at: e.at }
      }));
      events = [...coreEvents, ...(incidentFilter ? [] : storageEvents)]
        .sort((a,b) => new Date(b.time).getTime() - new Date(a.time).getTime())
        .slice(0, 200);

      alerts = Array.isArray(health?.alerts) ? health.alerts : [];
      dnsSources = health?.dns_sources || {};
      managed = managedResult?.config ? managedResult : null; managedUnavailable = !managed;

      errorText = '';

    } catch (error) {

      if (epoch !== requestEpoch || !read.isCurrent()) return;

      errorText = error?.payload?.error || error?.message || copy.loadError;

    } finally {

      if (epoch === requestEpoch && read.isCurrent()) {

        loading = false;

        refreshing = false;

      }
      read.finish();

    }

  }



  onMount(() => {

    load();

    timer = window.setInterval(() => {

      if (!document.hidden) load({ quiet: true });

    }, POLL_MS);

    return () => {

      requestEpoch += 1;
      eventReads.dispose();

      if (timer) window.clearInterval(timer);

    };

  });

</script>

<div class="events-view events-center">
  <section class="panel events-intro">
    <div class="panel-head">
      <div><strong>{copy.title}</strong><span>{copy.subtitle}</span></div>
      <div class="events-tools">
        <span class="events-live"><i></i>{copy.auto}</span>
        <button class="events-refresh event-settings-toggle" aria-expanded={settingsOpen} aria-controls="event-settings" disabled={loading||!!errorText} onclick={()=>settingsOpen=!settingsOpen}>{locale==='ru'?'Настройки событий':'Event settings'}</button>
        <button class="events-refresh" onclick={() => load({quiet:true})} disabled={refreshing}>{refreshing?'…':'↻'} {copy.refresh}</button>
      </div>
    </div>
  </section>
  {#if errorText}
    <section class="panel"><div class="empty events-error">{errorText}</div></section>
  {:else if loading}
    <section class="panel"><div class="empty">{locale==='ru'?'Загрузка…':'Loading…'}</div></section>
  {:else}
    {#if ackError}<p role="alert">{ackError}</p>{/if}
    {#if !managed || legacyAlerts.length > 0}
      <section class:healthy={legacyAlerts.length===0} class="panel current-state">
        <div class="panel-head">
          <div><strong>{legacyAlerts.length===0?copy.current:copy.activeProblems}</strong></div>
          <span class="state-chip {legacyAlerts.length===0?'good':'warn'}">{legacyAlerts.length===0?'OK':legacyAlerts.length}</span>
        </div>
        {#if legacyAlerts.length===0}
          <div class="events-healthy"><span class="status-dot good"></span><strong>{copy.healthy}</strong></div>
        {:else}
          <div class="active-list">
            {#each legacyAlerts as alert}
              <article class="active-problem" data-severity={alert.severity||'warning'}>
                <div class="active-problem-main">
                  <div class="active-problem-title"><strong>{componentName(alert.component)}</strong><span class="event-severity">{alert.severity==='critical'?(locale==='ru'?'Критично':'Critical'):alert.severity==='warning'||!alert.severity?(locale==='ru'?'Предупреждение':'Warning'):alert.severity}</span></div>
                  <strong class="active-problem-message">{humanAlert(alert)}</strong>
                  <small>{copy.since} {formatTime(alert.since)}{#if alert.context?.freshness==='stale'} · {locale==='ru'?'Данные устарели':'Stale data'}{:else if alert.context?.freshness==='unknown'} · {locale==='ru'?'Свежесть неизвестна':'Freshness unknown'}{/if}</small>
                </div>
                <div class="active-problem-actions">
                  {#if alert.context?.source==='network-doctor'}<a class="events-refresh" href="/network-tools?view=distributed" target="_top">{locale==='ru'?'Открыть диагностику':'Open diagnostics'}</a>{:else if alert.component==='tls'}<a class="events-refresh" href="#tls-certificates" onclick={openTLS}>{locale==='ru'?'Открыть источник':'Open source'}</a>{:else if alertSourcePath(alert.component)}<a class="events-refresh" href={alertSourcePath(alert.component)} target="_top">{locale==='ru'?'Открыть источник':'Open source'}</a>{/if}
                  {#if alert.context?.incident_id}
                    <button class="events-refresh" onclick={()=>selectIncident(alert.context.incident_id)}>{locale==='ru'?'Хронология':'Timeline'}</button>
                    {#if !alert.context?.acknowledged_at}<button class="events-refresh" disabled={ackBusy} onclick={()=>acknowledgeLegacy(alert.context.incident_id)}>{locale==='ru'?'Подтвердить':'Acknowledge'}</button>{:else}<small>{locale==='ru'?'Подтверждено':'Acknowledged'}</small>{/if}
                  {/if}
                  {#if alert.context?.notification_muted}<small>{locale==='ru'?'Доставка отключена':'Notifications muted'}</small>{/if}
                </div>
              </article>
            {/each}
          </div>
        {/if}
      </section>
    {/if}
    <ManagedAlertsPane snapshot={managed} unavailable={managedUnavailable} {locale} showSettings={settingsOpen} refresh={()=>load({quiet:true})} showIncident={selectIncident}/>
    <div class="event-settings" id="event-settings" hidden={!settingsOpen}>
      <AlertSourcesPane {locale}/>
      <TLSMonitorPane {locale}/>
      <AlertDeliveryPane {locale}/>
      <section class="panel events-dns-sources"><strong>{locale==='ru'?'Источники DNS':'DNS sources'}</strong>
        {#each ['dns','dns-router'] as source}<div class="events-live">{componentName(source)}: {({observed:locale==='ru'?'Снимок получен':'Snapshot received',inactive:locale==='ru'?'Не активен':'Inactive',unavailable:locale==='ru'?'Недоступен':'Unavailable',capacity:locale==='ru'?'Лимит':'Capacity'})[dnsSources[source]] || (locale==='ru'?'Неизвестно':'Unknown')}</div>{/each}
      </section>
    </div>
    <section class="panel event-history" id="event-history">
      <div class="panel-head history-head">
        <div><strong>{copy.history}</strong><span>{visibleEvents.length}</span></div>
        <div class="events-tools">
          <button class="events-refresh event-filter-toggle" aria-expanded={filtersOpen} aria-controls="event-filters-extra" onclick={()=>filtersOpen=!filtersOpen}>{locale==='ru'?'Фильтры':'Filters'}{componentFilter||severityFilter||periodFilter?' •':''}</button>
          <button class="events-refresh" onclick={exportIncident} disabled={!visibleEvents.some(e=>e.incident_id)}>{locale==='ru'?'Экспорт инцидентов':'Export incidents'}</button>
        </div>
      </div>
      <div class="event-filters event-category-bar" role="group" aria-label={copy.history}>
        <button class:active={category==='all'} aria-pressed={category==='all'} onclick={()=>category='all'}>{copy.all}</button>
        <button class:active={category==='problems'} aria-pressed={category==='problems'} onclick={()=>category='problems'}>{copy.problems}</button>
        <button class:active={category==='recoveries'} aria-pressed={category==='recoveries'} onclick={()=>category='recoveries'}>{copy.recoveries}</button>
        <button class:active={category==='actions'} aria-pressed={category==='actions'} onclick={()=>category='actions'}>{copy.actions}</button>
        {#if incidentFilter}<button onclick={()=>selectIncident('')}>{locale==='ru'?'Все инциденты':'All incidents'}</button>{/if}
      </div>
      <div class="event-filters event-extra-filters" id="event-filters-extra" hidden={!filtersOpen}>
        <div class="event-component-filter"><label for="event-component">{copy.component}</label><select id="event-component" bind:value={componentFilter}><option value="">{copy.anyComponent}</option>{#each componentOptions as component}<option value={component}>{componentName(component)}</option>{/each}</select></div>
        <select aria-label={locale==='ru'?'Критичность':'Severity'} bind:value={severityFilter}><option value="">{locale==='ru'?'Любая критичность':'Any severity'}</option><option value="info">{locale==='ru'?'Информация':'Info'}</option><option value="warning">{locale==='ru'?'Предупреждение':'Warning'}</option><option value="critical">{locale==='ru'?'Критично':'Critical'}</option></select>
        <select aria-label={locale==='ru'?'Период':'Period'} bind:value={periodFilter}><option value="">{locale==='ru'?'Вся доступная история':'All available history'}</option><option value="1">{locale==='ru'?'1 час':'1 h'}</option><option value="24">{locale==='ru'?'24 часа':'24 h'}</option></select>
      </div>
      {#if historyStatus!=='ready'}<p class="event-history-note events-error">{locale==='ru'?'Долговременная история недоступна или не подтверждена':'Durable history unavailable or unconfirmed'}</p>{/if}
      {#if historyOverflow}<p class="event-history-note events-error">{locale==='ru'?'Лимит корреляции достигнут':'Incident correlation capacity reached'}</p>{/if}
      {#if visibleEvents.length===0}
        <div class="empty">{copy.empty}</div>
      {:else}
        <div class="event-list compact-event-list">
          {#each visibleEvents.slice(0,historyLimit) as event,i (event.component+':'+event.type+':'+event.id)}
            {@const kind=eventCategory(event)}
            {@const human=humanEvent(event)}
            {#if i===0 || eventDay(event.time,locale)!==eventDay(visibleEvents[i-1].time,locale)}<div class="event-day">{eventDay(event.time,locale)}</div>{/if}
            <article class="event-row" data-kind={kind} data-severity={event.severity||'info'}>
              <details class="event-details compact-event-details">
                <summary class="event-summary">
                  <span class="event-marker" aria-hidden="true"></span>
                  <span class="event-title">{human.title}</span>
                  <span class="event-meta"><span>{componentName(event.component)}</span><span class="event-kind">{categoryLabel(kind)}</span>{#if event.context?.archived_metadata}<span class="event-archive">{locale==='ru'?'Архив':'Archived'}</span>{/if}</span>
                  <time datetime={event.time||''} title={formatTime(event.time)}>{eventClock(event.time,locale)}</time>
                  <span class="event-chevron" aria-hidden="true">›</span>
                </summary>
                <div class="event-main event-expanded">
                  {#if event.context?.archived_metadata}<small>{locale==='ru'?'Архивные метаданные · без исходных подробностей':'Archived metadata · original details excluded'}</small>{/if}
                  <p>{human.text}</p>
                  <div class="event-actions">
                    {#if String(event.type||'').startsWith('network-doctor.')}<a class="events-refresh" href="/network-tools?view=distributed" target="_top">{locale==='ru'?'Открыть диагностику':'Open diagnostics'}</a>{:else if event.component==='tls'}<a class="events-refresh" href="#tls-certificates" onclick={openTLS}>{locale==='ru'?'Открыть источник':'Open source'}</a>{:else if alertSourcePath(event.component)}<a class="events-refresh" href={alertSourcePath(event.component)} target="_top">{locale==='ru'?'Открыть источник':'Open source'}</a>{/if}
                    {#if event.incident_id}<button class="events-refresh" onclick={()=>selectIncident(event.incident_id)}>{locale==='ru'?'Хронология':'Timeline'}</button>{/if}
                  </div>
                  <dl>
                    <div><dt>{t(locale,'monitoring.events.detailLabels.type')}</dt><dd>{event.type||'—'}</dd></div>
                    {#if event.object_id}<div><dt>{t(locale,'monitoring.events.detailLabels.object')}</dt><dd>{event.object_id}</dd></div>{/if}
                    {#if event.incident_id}<div><dt>Incident ID</dt><dd>{event.incident_id}</dd></div>{/if}
                    {#if event.transaction_id}<div><dt>{t(locale,'monitoring.events.detailLabels.transaction')}</dt><dd>{event.transaction_id}</dd></div>{/if}
                    {#each contextEntries(event.context) as [key,value]}<div><dt>{key}</dt><dd>{typeof value==='object'?JSON.stringify(value):String(value)}</dd></div>{/each}
                  </dl>
                </div>
              </details>
            </article>
          {/each}
        </div>
        {#if visibleEvents.length>historyLimit}<div class="event-more"><button class="events-refresh" onclick={()=>historyLimit+=25}>{locale==='ru'?'Показать предыдущие события':'Show older events'} · {Math.min(historyLimit,visibleEvents.length)}/{visibleEvents.length}</button></div>{/if}
      {/if}
      {#if historyStatus==='ready'}<p class="event-history-note">{locale==='ru'?'Ограниченная история на накопителе · запись до 60 с · прошлые события не подтверждают текущее состояние':'Bounded disk history · writes within 60 s · past events do not establish current health'}</p>{/if}
    </section>
  {/if}
</div>
