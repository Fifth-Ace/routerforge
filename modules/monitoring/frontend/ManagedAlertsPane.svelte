<script>
  import { alertSourcePath } from './alert-source-path.js';
  import { saveManagedAlertRules, acknowledgeManagedAlert } from '$lib/api.js';
  export let snapshot = null;
  export let unavailable = false;
  export let showSettings = true;
  export let locale = 'ru';
  export let refresh = () => {};
  export let showIncident = () => {};
  let draft = null;
  let busy = false;
  let error = '';
  const kinds = ['cpu','ram','storage','thermal'];
  $: ru = locale === 'ru';
  $: labels = ru ? {cpu:'CPU',ram:'RAM',storage:'Накопители',thermal:'Температура'} : {cpu:'CPU',ram:'RAM',storage:'Storage',thermal:'Temperature'};
  $: statuses = ru ? {normal:'Норма',pending:'Ожидание',active:'Активно',acknowledged:'Подтверждено',fresh:'Актуально',unknown:'Нет данных',stale:'Устарело',disabled:'Выключено',partial:'Часть данных отсутствует',warning:'Предупреждение',critical:'Критично',info:'Норма'} : {normal:'Normal',pending:'Pending',active:'Active',acknowledged:'Acknowledged',fresh:'Fresh',unknown:'No data',stale:'Stale',disabled:'Disabled',partial:'Partial data',warning:'Warning',critical:'Critical',info:'Normal'};
  $: episodes = snapshot?.episodes || [];
  function normalResource(e) {
    return kinds.includes(e.kind) && e.state==='normal' && ['info','normal'].includes(e.severity) && !e.id && !e.pending_since && !e.pending_severity && !e.acknowledged_at;
  }
  function metricValue(e) {
    return e.freshness==='fresh' && Number.isFinite(e.value) ? `${e.value.toFixed(1)} ${e.kind==='thermal'?'°C':'%'}` : '—';
  }
  $: normalEpisodes = episodes.filter(normalResource);
  $: otherEpisodes = episodes.filter(e=>!normalResource(e));
  $: tr = locale === 'ru' ? ((r,e) => r) : ((r,e) => e);
  function format(value) { if (!value) return '—'; const date = new Date(value); return Number.isFinite(date.getTime()) && date.getFullYear()>1 ? date.toLocaleString(locale === 'ru'?'ru-RU':'en-US') : '—'; }
  function edit() { draft = JSON.parse(JSON.stringify(snapshot.config)); error = ''; }
  function valid(config) {
    return kinds.every(k => { const r=config?.rules?.[k]; const max=k==='thermal'?125:100; return r && [r.warning,r.critical,r.hysteresis,r.delay_seconds,r.recovery_seconds].every(Number.isFinite) && r.warning>=1 && r.warning<r.critical && r.critical<=max && r.hysteresis>=0 && r.hysteresis<r.warning && [r.delay_seconds,r.recovery_seconds].every(v=>Number.isInteger(v)&&v>=0&&v<=3600); });
  }
  $: validDraft = draft && valid(draft);
  async function save() {
    if (busy || !validDraft) return;
    busy=true;error='';try { await saveManagedAlertRules(draft); draft=null; await refresh(); } catch(e) {error=e?.payload?.error==='ALERT_REVISION_CONFLICT'?tr('Настройки изменились. Отмените редактирование и откройте свежую редакцию.','Settings changed. Cancel editing and open the current revision.'):tr('Не удалось сохранить. Проверьте состояние и обновите данные.','Save not confirmed. Refresh and check the current settings.');} finally {busy=false;}
  }
  async function ack(id) {
    if (busy) return;busy=true;error='';try {await acknowledgeManagedAlert(id);await refresh();}catch(e){error=tr('Подтверждение не получено. Обновите состояние.','Acknowledgement not confirmed. Refresh state.');}finally{busy=false;}
  }
</script>
{#if unavailable}
  <section class="panel"><div class="managed-warning">{tr('Настраиваемые предупреждения недоступны. Показана совместимая история событий.','Managed alerts unavailable. The compatible event history is shown.')}</div></section>
{:else if snapshot}
  <section class="panel managed-alerts">
    <div class="managed-head"><div><strong>{tr('Ресурсы и предупреждения','Resources & alerts')}</strong><small>{tr('Активные эпизоды текущего Core','Active episodes of current Core')}</small></div></div>
    <div class="managed-grid">
      {#each kinds as kind}
        <div class="managed-cell">
          <strong>{labels[kind]}</strong><span class:unfresh={snapshot.coverage?.[kind] !== 'fresh'}>{statuses[snapshot.coverage?.[kind]] || '—'}</span>
          {#each normalEpisodes.filter(e=>e.kind===kind) as e (e.key)}
            <div class="managed-normal-row"><span>{e.label} · {statuses[e.state]||e.state} · {statuses[e.freshness]||e.freshness}</span><strong>{metricValue(e)}</strong></div>
          {/each}
        </div>
      {/each}
    </div>
    {#if snapshot.overflow}<p class="managed-warning">{tr('Достигнут предел наблюдаемых объектов; покрытие неполное.','Observation capacity reached; coverage is incomplete.')}</p>{/if}
    {#if error}<p role="alert" class="managed-warning">{error}</p>{/if}
    <div class="managed-settings" hidden={!showSettings}>
      <div class="managed-actions"><button onclick={edit} disabled={busy || !!draft}>{tr('Правила','Rules')}</button></div>
    {#if draft}
      <div class="managed-rules">
        <p>{tr('Изменённые правила завершают старый эпизод без отметки восстановления.','Changed rules retire old episodes without reporting recovery.')}</p>
        {#each kinds as kind}
          <fieldset disabled={busy}>
            <legend>{labels[kind]}</legend>
            <label class="enable"><input type="checkbox" bind:checked={draft.rules[kind].enabled}/> {tr('Включено','Enabled')}</label>
            <div class="managed-inputs">
              <label>{tr('Предупреждение','Warning')} ({kind==='thermal'?'°C':'%'})<input type="number" min="1" max={kind==='thermal'?124:99} step="any" bind:value={draft.rules[kind].warning}/></label>
              <label>{tr('Критично','Critical')} ({kind==='thermal'?'°C':'%'})<input type="number" min="2" max={kind==='thermal'?125:100} step="any" bind:value={draft.rules[kind].critical}/></label>
              <label>{tr('Гистерезис','Hysteresis')}<input type="number" min="0" step="any" bind:value={draft.rules[kind].hysteresis}/></label>
              <label>{tr('Задержка, с','Delay, s')}<input type="number" min="0" max="3600" step="1" bind:value={draft.rules[kind].delay_seconds}/></label>
              <label>{tr('Восстановление, с','Recovery, s')}<input type="number" min="0" max="3600" step="1" bind:value={draft.rules[kind].recovery_seconds}/></label>
            </div>
          </fieldset>
        {/each}
        <div class="managed-actions"><button onclick={save} disabled={busy || !validDraft}>{tr('Сохранить','Save')}</button><button onclick={()=>{draft=null;error='';}} disabled={busy}>{tr('Отмена','Cancel')}</button></div>
        {#if !validDraft}<small class="managed-warning">{tr('Проверьте диапазоны и порядок порогов.','Check threshold ranges and order.')}</small>{/if}
      </div>
    {/if}
    </div>
    {#each otherEpisodes as e (e.kind+':'+e.key)}
      <article class="managed-episode" data-severity={e.severity}>
        <div><strong>{labels[e.kind]} · {e.label}</strong><small>{statuses[e.state] || e.state} · {statuses[e.severity] || e.severity} · {statuses[e.freshness] || e.freshness}</small></div>
        <strong>{metricValue(e)}</strong>
        {#if e.id || e.pending_since}<div class="managed-details"><small>{tr('Начало','Since')}: {format(e.id ? e.since : e.pending_since)}</small>{#if e.acknowledged_at}<small>{tr('Подтверждено','Acknowledged')}: {format(e.acknowledged_at)}</small>{/if}{#if e.pending_severity}<small>{tr('Ожидается переход','Pending transition')}: {statuses[e.pending_severity]}</small>{/if}</div>{/if}
        {#if e.id}<div class="managed-actions">{#if !e.acknowledged_at}<button disabled={busy} onclick={()=>ack(e.id)}>{tr('Подтвердить','Acknowledge')}</button>{/if}<button onclick={()=>showIncident(e.id)}>{tr('Хронология','Timeline')}</button>{#if alertSourcePath(e.kind)}<a href={alertSourcePath(e.kind)} target="_top">{tr('Открыть источник','Open source')}</a>{/if}</div>{/if}
      </article>
    {/each}
  </section>
{/if}
<style>
  .managed-alerts{display:grid;gap:12px}.managed-head{display:flex;justify-content:space-between;align-items:start;gap:8px}.managed-head>div,.managed-episode>div:first-child{display:grid;gap:3px;min-width:0;overflow-wrap:anywhere}.managed-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(112px,1fr));gap:8px}.managed-cell,.managed-episode,fieldset{border:1px solid var(--line);border-radius:8px;padding:9px;min-width:0}.managed-cell{display:grid;gap:3px}.managed-cell span,small{color:var(--muted);font-size:12px}.unfresh,.managed-warning{color:var(--warn,#d97706)}.managed-episode{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:8px}.managed-episode[data-severity="critical"]{border-color:var(--error,#ef4444)}.managed-episode[data-severity="warning"]{border-color:var(--warn,#d97706)}.managed-details,.managed-actions{grid-column:1/-1;display:flex;flex-wrap:wrap;gap:8px}.managed-rules{display:grid;gap:8px}.managed-inputs{display:grid;grid-template-columns:repeat(auto-fit,minmax(120px,1fr));gap:8px;margin-top:8px}.managed-inputs label{display:grid;gap:4px;font-size:12px}.managed-inputs input{width:100%;box-sizing:border-box;background:var(--panel);color:var(--text);border:1px solid var(--line);border-radius:6px;padding:5px}.enable{display:flex;align-items:center;gap:5px}button{background:var(--panel);color:var(--text);border:1px solid var(--line);border-radius:6px;padding:6px 9px;cursor:pointer}button:disabled{opacity:.55;cursor:default}
</style>
