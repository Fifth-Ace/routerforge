<script>
  import { rfUi } from './rf-localization.js';
  import {onMount} from 'svelte';
  import DnsPolicyAudit from './DnsPolicyAudit.svelte';
  import F10Nat64Check from './F10Nat64Check.svelte';

  let loading = $state(false);
  let error = $state('');
  let upstreams = $state([]);
  let traces = $state([]);
  let serviceActive = $state(false);
  let updated = $state('');
  let nameFilter = $state('');
  let clientFilter = $state('');
  let disposed = false;
  let current = null;

  let visibleTraces = $derived(traces.filter(row =>
    String(row.name||'').toLowerCase().includes(nameFilter.trim().toLowerCase()) &&
    [row.client,row.device_mac,row.device_name].some(value =>
      String(value||'').toLowerCase().includes(clientFilter.trim().toLowerCase()))
  ).slice(-30).reverse());

  const pct = (x,n) => n > 0 ? (100*x/n).toFixed(1)+'%' : '—';
  const ms = (v,requests,errors) => Number(requests)>Number(errors)&&Number.isFinite(Number(v)) ? Number(v).toFixed(1)+' ms' : '—';
  let hour=$derived(upstreams.reduce((a,row)=>{const w=row.last_four_buckets||{};const n=Number(w.requests)||0,e=Number(w.errors)||0,ok=Math.max(0,n-e);return {requests:a.requests+n,errors:a.errors+e,successes:a.successes+ok,latency:a.latency+ok*(Number(w.avg_rtt_ms)||0)};},{requests:0,errors:0,successes:0,latency:0}));
  function detail(row) {
    return [row.policy_layer,row.route_reason,row.rule,row.device_group].filter(Boolean).join(' · ') || rfUi('Общее правило',"Shared rule");
  }
  async function refresh() {
    if (loading) return;
    loading=true;error='';
    const ctl=new AbortController();current=ctl;
    try {
      const [historyResponse,traceResponse] = await Promise.all([
        fetch('../service/diagnostics',{method:'GET',cache:'no-store',signal:ctl.signal}),
        fetch('../service/traces',{method:'GET',cache:'no-store',signal:ctl.signal})
      ]);
      if (!historyResponse.ok || !traceResponse.ok) throw Error('HTTP diagnostics '+historyResponse.status+' / traces '+traceResponse.status);
      const [diagnostics, recent] = await Promise.all([historyResponse.json(),traceResponse.json()]);
      if (disposed || ctl.signal.aborted) return;
      upstreams = Array.isArray(diagnostics.upstreams) ? diagnostics.upstreams : [];
      serviceActive = Boolean(diagnostics.active);
      traces = Array.isArray(recent.traces) ? recent.traces.slice(-128) : [];
      updated=new Date().toLocaleTimeString('ru-RU');
    } catch (e) {
      if (!disposed && !ctl.signal.aborted) error=String(e.message||e);
    } finally {if (current===ctl)current=null;loading=false;}
  }
  onMount(() => {void refresh(); return () => {disposed=true;current?.abort();};});
</script>

<div class="p34-diagnostics" data-p34-native="true">
  <div class="f10-overview">
    <div class="f10-overview-head"><strong>{rfUi('Состояние DNS · ~1 ч','DNS status · ~1 h')}</strong><span class="f10-flag" class:up={serviceActive}>{!updated?rfUi('Нет данных','No data'):serviceActive?rfUi('Работает','Running'):rfUi('Остановлен','Stopped')}</span><button class="button" type="button" disabled={loading} onclick={refresh}>{loading?rfUi('Обновляем…','Refreshing…'):rfUi('Обновить','Refresh')}</button></div>
    <div class="f10-overview-grid"><div><small>{rfUi('Попытки upstream','Upstream attempts')}</small><strong>{hour.requests}</strong></div><div><small>{rfUi('Ошибки','Errors')}</small><strong>{pct(hour.errors,hour.requests)}</strong></div><div><small>{rfUi('Средний RTT','Mean RTT')}</small><strong>{ms(hour.successes?hour.latency/hour.successes:null,hour.requests,hour.errors)}</strong></div></div>
    <small class="muted" role="status">{error||rfUi('Последнее обновление: ','Last updated: ')+(updated||'—')}</small>
  </div>
  <DnsPolicyAudit />
  <F10Nat64Check />
  <details class="f10-diag-section"><summary>{rfUi('Статистика DNS и история','DNS statistics and history')}</summary>
  <p class="p25-settings-info">{rfUi("История запросов хранится только в памяти до перезапуска DNS. Окна приблизительные: последние 4 или 96 пятнадцатиминутных интервалов. Альтернативный DNS не обязательно означает аварию — это может быть балансировка.","Query history is held in memory until DNS restarts. Time windows are approximate: the latest 4 or 96 fifteen-minute intervals. Using another DNS does not necessarily indicate an outage; it may be load balancing.")}</p>
  {#if !serviceActive}<p class="notice">{rfUi("DNS Lite остановлен: показатели появятся после запуска сервиса и обработки запросов.","DNS Lite is stopped. Metrics will appear after the service starts and handles queries.")}</p>{/if}
  <div class="p34-comparison" style="overflow-x:auto">
    <table aria-label={rfUi("Сравнение DNS за 24 часа","24-hour DNS comparison")} style="width:100%;min-width:520px;text-align:left">
      <thead><tr><th>{rfUi("DNS / протокол","DNS / protocol")}</th><th>{rfUi("~1 ч · запросы","~1 h · queries")}</th><th>{rfUi("~1 ч · ошибки","~1 h · errors")}</th><th>{rfUi("~1 ч · RTT","~1 h · RTT")}</th><th>{rfUi("~24 ч · запросы","~24 h · queries")}</th><th>{rfUi("~24 ч · ошибки","~24 h · errors")}</th><th>{rfUi("Альтернативный выбор","Alternative selection")}</th></tr></thead>
      <tbody>
        {#each upstreams as row (row.id)}
          <tr><td><strong>{row.id}</strong><small> · {row.transport}</small></td><td>{row.last_four_buckets?.requests||0}</td><td>{pct(row.last_four_buckets?.errors||0,row.last_four_buckets?.requests||0)}</td><td>{ms(row.last_four_buckets?.avg_rtt_ms,row.last_four_buckets?.requests,row.last_four_buckets?.errors)}</td><td>{row.last_96_buckets?.requests||0}</td><td>{pct(row.last_96_buckets?.errors||0,row.last_96_buckets?.requests||0)}</td><td>{row.last_96_buckets?.alternate_choices||0}</td></tr>
        {/each}
      </tbody>
    </table>
  </div>
  {#if !upstreams.length}<p class="muted">{rfUi("Нет измерений для применённых DNS-серверов.","No measurements for active DNS servers.")}</p>{/if}
  <details><summary>{rfUi("История по интервалам (15 минут)","History by 15-minute intervals")}</summary>
    {#each upstreams as server (server.id)}
      <details><summary>{server.id} · {server.history?.length||0} {rfUi("интервалов","intervals")}</summary>
        <div style="overflow-x:auto"><table style="width:100%;text-align:left"><thead><tr><th>UTC</th><th>{rfUi("Запросы","Queries")}</th><th>{rfUi("Ошибки","Errors")}</th><th>RTT</th><th>{rfUi("Другой DNS","Other DNS")}</th></tr></thead><tbody>
          {#each server.history||[] as bucket (bucket.start)}
            <tr><td>{bucket.start}</td><td>{bucket.requests}</td><td>{bucket.errors}</td><td>{ms(bucket.avg_rtt_ms,bucket.requests,bucket.errors)}</td><td>{bucket.alternate_choices}</td></tr>
          {/each}
        </tbody></table></div>
      </details>
    {/each}
  </details>
  </details>
  <details class="f10-diag-section"><summary>{rfUi("Последние решения маршрутизации","Recent routing decisions")} · {traces.length}/128</summary>
  <p class="p25-settings-info">{rfUi("Только последние 128 событий сервиса. Фильтры работают локально; MAC отображается лишь при подтверждённом определении клиента. Для проверки правила без сетевого запроса используй «Объяснить маршрут» в разделе устройств.","Only the last 128 service events are shown. Filters run locally; MAC addresses appear only for verified clients. To inspect a rule without a network request, use Explain route in the Devices section.")}</p>
  <div class="fields two">
    <label class="field"><span>{rfUi("Домен","Domain")}</span><input type="text" maxlength="253" placeholder="example.org" bind:value={nameFilter}/></label>
    <label class="field"><span>{rfUi("Клиент / MAC","Client / MAC")}</span><input type="text" maxlength="80" placeholder="02:11:22:33:44:55" bind:value={clientFilter}/></label>
  </div>
  <div class="f10-trace-scroll"><table class="f10-trace-table"><thead><tr><th>{rfUi("Время","Time")}</th><th>{rfUi("Домен","Domain")}</th><th>{rfUi("Клиент","Client")}</th><th>{rfUi("Назначен → использован","Assigned → used")}</th><th>{rfUi("Решение","Decision")}</th><th>{rfUi("Итог","Result")}</th></tr></thead><tbody>
    {#each visibleTraces as row, index (`${row.time}-${row.name}-${row.client}-${index}`)}
      <tr><td>{row.time ? new Date(row.time).toLocaleTimeString('ru-RU') : '—'}</td><td>{row.name}</td><td>{row.device_name||row.device_mac||row.client||'—'}</td><td>{row.assigned||'—'} → {row.used||'—'}</td><td><span class="f10-trace-reason" title={detail(row)}>{detail(row)}</span></td><td><span class="f10-flag" class:up={row.success}>{row.success?'PASS':'FAIL'}</span>{row.cache?' · cache':''}</td></tr>
    {/each}
  </tbody></table></div>
  {#if !visibleTraces.length}<p class="muted">{rfUi("Нет событий по фильтру.","No events match the filter.")}</p>{/if}
  </details>
</div>

<style>
.p34-diagnostics{display:grid;gap:10px;min-width:0;font-size:13px;line-height:1.45}.f10-overview,.f10-diag-section{min-width:0;border:1px solid var(--rfds-border);border-radius:var(--rfds-radius-panel);background:var(--rfds-surface);padding:12px}.f10-overview{display:grid;gap:8px}.f10-overview-head{display:flex;align-items:center;gap:8px;flex-wrap:wrap}.f10-overview-head strong{font-size:14px;flex:1}.f10-overview-head .button{width:auto;min-height:32px}.f10-overview-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,130px),1fr));gap:8px}.f10-overview-grid>div{display:grid;gap:3px;border:1px solid var(--rfds-border);border-radius:var(--rfds-radius-control);padding:9px;background:var(--rfds-surface-2)}.f10-overview-grid small{font-size:12px;color:var(--rfds-muted)}.f10-overview-grid strong{font-size:20px;line-height:1.2;font-variant-numeric:tabular-nums}.f10-flag{font-size:11px;font-weight:600;color:var(--rfds-danger);white-space:nowrap}.f10-flag.up{color:var(--rfds-accent)}.f10-diag-section>summary{cursor:pointer;font-size:14px;font-weight:650}.f10-diag-section>p{margin:8px 0}.f10-diag-section .fields{margin:10px 0}.f10-diag-section :global(table){border-collapse:collapse;font-size:12px;line-height:1.4}.f10-diag-section :global(th),.f10-diag-section :global(td){padding:7px 8px;vertical-align:middle;border-bottom:1px solid var(--rfds-border);text-align:left}.f10-diag-section :global(th){font-size:11px;color:var(--rfds-muted);background:var(--rfds-surface-2);position:sticky;top:0;z-index:1}.f10-diag-section :global(td){overflow-wrap:anywhere}.f10-trace-scroll,.p34-comparison{max-height:320px;overflow:auto;margin-top:8px;border:1px solid var(--rfds-border);border-radius:var(--rfds-radius-control)}.f10-trace-table{width:100%;min-width:820px;table-layout:fixed}.f10-trace-table th:nth-child(1){width:76px}.f10-trace-table th:nth-child(2){width:29%}.f10-trace-table th:nth-child(3){width:16%}.f10-trace-table th:nth-child(4){width:17%}.f10-trace-table th:nth-child(6){width:86px}.f10-trace-reason{display:block;max-height:3em;overflow:auto}.f10-diag-section details{margin:8px 0}.f10-diag-section details>summary{cursor:pointer;font-size:12px;color:var(--rfds-muted)}.f10-diag-section details>div{max-height:260px;overflow:auto}
</style>
