<script>
  import { onMount } from 'svelte';
  import { getTLSMonitor, saveTLSMonitor } from '$lib/api.js';
  export let locale = 'ru';
  $: tr = locale === 'ru' ? ((ru,en)=>ru) : ((ru,en)=>en);
  let view = null, busy = false, error = '', mounted = false;
  let host = '', port = 443, warning = 30, critical = 7;
  let editing='', editWarning=30, editCritical=7;
  function editThreshold(t){editing=key(t);editWarning=t.warning_days;editCritical=t.critical_days;}
  async function applyThreshold(t){if(!Number.isInteger(editWarning)||!Number.isInteger(editCritical)||editWarning<1||editWarning>90||editCritical<1||editCritical>editWarning)return;await update(t,{warning_days:editWarning,critical_days:editCritical});if(!error)editing='';}
  const key = t => `${t.host}:${t.port}`;
  $: targets = view?.config?.targets || [];
  const date = (s,lang) => s ? new Date(s).toLocaleString(lang==='ru'?'ru-RU':'en-US') : '—';
  async function refresh(){if(busy)return;busy=true;error='';try{const v=await getTLSMonitor();if(mounted)view=v;}catch(e){if(mounted)error=String(e?.message||e);}finally{if(mounted)busy=false;}}
  async function save(next){if(busy||!view?.available)return;busy=true;error='';try{const v=await saveTLSMonitor({...view.config,targets:next});if(mounted)view=v;}catch(e){if(mounted)error=String(e?.message||e);}finally{if(mounted)busy=false;}}
  function create(){const h=host.trim().toLowerCase();if(!h)return;return save([...targets,{host:h,port:Number(port),enabled:false,notify:false,warning_days:Number(warning),critical_days:Number(critical)}]);}
  function update(target,delta){return save(targets.map(t=>key(t)===key(target)?{...t,...delta}:t));}
  function remove(target){if(target.enabled)return;return save(targets.filter(t=>key(t)!==key(target)));}
  onMount(()=>{mounted=true;refresh();const timer=setInterval(()=>{if(targets.length)refresh();},60000);return()=>{mounted=false;clearInterval(timer);};});
</script>
<section class="tls-monitor panel" id="tls-certificates">
  <header><div><strong>{tr('TLS и сертификаты','TLS & certificates')}</strong><small>{tr('Наблюдатель: Core · публичный IPv4 · TLS · каждые 30 минут','Observer: Core · public IPv4 · TLS · every 30 minutes')}</small></div><button onclick={refresh} disabled={busy}>{tr('Обновить','Refresh')}</button></header>
  {#if error}<p role="alert">{error}</p>{/if}
  {#if !view?.available}<p>{tr('Реестр недоступен или ещё загружается','Registry unavailable or loading')}</p>
  {:else}
    <p>{tr('Проверяются только включённые цели. Доверие не изменяется. Уведомления F03 — отдельно для каждой цели. Смена сертификата и ключа отслеживается в рамках текущего запуска Core. Порты: 443, 853 и 1024–65535.','Only enabled targets are checked. Trust is unchanged. F03 notifications are opt-in per target. Certificate and key changes are tracked during the current Core process. Ports: 443, 853 and 1024–65535.')}</p>
    <div class="tls-form">
      <label>{tr('Имя узла','Hostname')}<input bind:value={host} maxlength="253" placeholder="example.com"/></label>
      <label>{tr('Порт','Port')}<input type="number" min="1" max="65535" bind:value={port} aria-label={tr('Порт TLS','TLS port')}/></label>
      <label>{tr('Предупреждение, дней','Warning, days')}<input type="number" min="1" max="90" bind:value={warning}/></label>
      <label>{tr('Критично, дней','Critical, days')}<input type="number" min="1" max="90" bind:value={critical}/></label>
      <button onclick={create} disabled={busy||targets.length>=view.max_targets||!host.trim()||!Number.isInteger(port)||!(port===443||port===853||port>=1024&&port<=65535)||!Number.isInteger(warning)||!Number.isInteger(critical)||warning<1||warning>90||critical<1||critical>warning}>{tr('Добавить выключенным','Add disabled')}</button>
    </div>
    {#each targets as target (key(target))}
      {@const row = view.observations?.[key(target)]}
      {@const o = row?.observation}
      <article class="tls-target">
        <div class="tls-title"><strong>{key(target)}</strong><small>{!target.enabled?tr('Выключен','Disabled'):!o?tr('Ожидание проверки','Awaiting check'):o.status==='verified'?tr('Цепочка и имя проверены','Chain and hostname verified'):o.status==='untrusted'?tr('Ошибка доверия','Trust error'):tr('Проверка недоступна','Check unavailable')}{o&&!row.fresh?` · ${tr('Нет свежего подтверждения','No fresh confirmation')}`:''}</small></div>
        <div class="tls-actions"><button disabled={busy} onclick={()=>update(target,{enabled:!target.enabled})}>{target.enabled?tr('Выключить','Disable'):tr('Включить наблюдение','Enable monitoring')}</button><button disabled={busy} onclick={()=>update(target,{notify:!target.notify})}>{target.notify?tr('Отключить уведомления','Disable notifications'):tr('Включить уведомления','Enable notifications')}</button><button disabled={busy||target.enabled} onclick={()=>remove(target)}>{tr('Удалить','Delete')}</button></div>
        <button disabled={busy} onclick={()=>editThreshold(target)}>{tr('Изменить пороги','Edit thresholds')}</button>{#if editing===key(target)}<div class="tls-form"><label>{tr('Предупреждение, дней','Warning, days')}<input type="number" min="1" max="90" bind:value={editWarning}/></label><label>{tr('Критично, дней','Critical, days')}<input type="number" min="1" max="90" bind:value={editCritical}/></label><button disabled={busy||!Number.isInteger(editWarning)||!Number.isInteger(editCritical)||editWarning<1||editWarning>90||editCritical<1||editCritical>editWarning} onclick={()=>applyThreshold(target)}>{tr('Сохранить','Save')}</button><button onclick={()=>editing=''}>{tr('Отмена','Cancel')}</button></div>{/if}
        <small>{tr('Пороги','Thresholds')}: {target.warning_days} / {target.critical_days} {tr('дн.','days')} · F03: {target.notify?'ON':'OFF'}</small>
        {#if o}
          <dl><dt>{tr('Проверено','Checked')}</dt><dd>{date(o.checked_at,locale)}</dd><dt>IP</dt><dd>{o.address||'—'}</dd><dt>{tr('Ошибка','Error')}</dt><dd>{o.trust_error||o.error_class||'—'}</dd>
            {#if o.certificate}<dt>{tr('Субъект','Subject')}</dt><dd>{o.certificate.subject||'—'}</dd><dt>{tr('Издатель','Issuer')}</dt><dd>{o.certificate.issuer}</dd><dt>{tr('Действует до','Valid until')}</dt><dd>{date(o.certificate.not_after,locale)}</dd><dt>SHA256</dt><dd class="fingerprint">{o.certificate.fingerprint_sha256}</dd><dt>SPKI SHA256</dt><dd class="fingerprint">{o.certificate.spki_sha256||'—'}</dd><dt>{tr('Доверие','Trust')}</dt><dd>{o.verified?tr('Проверено','Verified'):tr('Недоверенные данные сертификата','Untrusted certificate data')}</dd>{/if}
            {#if row.severity}<dt>{tr('Инцидент','Incident')}</dt><dd>{row.severity} · {row.reason}</dd>{/if}
          </dl>
        {/if}
      </article>
    {/each}
    {#if !targets.length}<small>{tr('Нет целей. Сетевые проверки не выполняются.','No targets. No network checks are performed.')}</small>{/if}
  {/if}
</section>
<style>
  .tls-monitor{display:grid;gap:10px;padding:12px;min-width:0}.tls-monitor header,.tls-title,.tls-actions,.tls-form{display:flex;gap:8px;flex-wrap:wrap;align-items:center}.tls-monitor header,.tls-title{justify-content:space-between}.tls-monitor header>div,.tls-form label{display:grid;gap:4px}.tls-form{align-items:end}.tls-form input[type=number]{width:76px}.tls-form input,.tls-form select,button{font:inherit;color:var(--rf-text,#f5f7fa);background:var(--rf-surface-2,#171b21);border:1px solid var(--rf-border,#29313a);border-radius:5px;padding:6px 8px}.tls-form label{font-size:12px}button:disabled{opacity:.5}small,p{font-size:12px;color:var(--rf-muted,#8d98a4);margin:0}.tls-target{display:grid;gap:8px;padding:10px 0;border-top:1px solid var(--rf-border,#29313a);min-width:0}dl{display:grid;grid-template-columns:minmax(80px,auto) minmax(0,1fr);gap:5px 10px;margin:0;font-size:12px}dd{margin:0;overflow-wrap:anywhere}dt{color:var(--rf-muted,#8d98a4)}.fingerprint{font-family:monospace}[role=alert]{color:var(--bad,#ef4444)}
</style>
