<script>
  import ServerResourceChart from './ServerResourceChart.svelte';
  import { dnsHistoryRows, countCeiling } from '../chart-primitives.js';
  export let history = {};
  export let locale = 'ru';
  export let labels = {};
  $: ru = locale === 'ru';
  $: rows = dnsHistoryRows(history?.points);
  $: last = rows.at(-1) || {};
  $: coverage = typeof history?.coverage === 'number' ? Math.round(history.coverage * 100) : null;
  $: requestSeries = [{key:'requests', label:labels.requests || (ru?'Запросы':'Requests'), color:'#42bc88', current:last.requests}];
  $: eventSeries = [
    {key:'fallbacks',label:labels.fallback || 'Fallback',color:'#e6a14b',current:last.fallbacks},
    {key:'errors',label:labels.errors || (ru?'Ошибки':'Errors'),color:'#f87171',current:last.errors},
    {key:'timeouts',label:labels.timeouts || (ru?'Таймауты':'Timeouts'),color:'#a795eb',current:last.timeouts}
  ];
</script>
<div class="rf-dns-history" data-chart-standard="rf-v1">
  {#if history?.sufficient === false}
    <small class="coverage" role="status">{ru?'История ещё накапливается':'History is still accumulating'}{coverage !== null ? ` · ${ru?'Покрытие':'Coverage'} ${coverage}%` : ''}</small>
  {/if}
  <ServerResourceChart wide chartId="dns-requests" {rows} {locale} kind="count" label={ru?'Запросы за интервал':'Requests per bucket'} ceiling={countCeiling(rows,['requests'])} series={requestSeries}/>
  <ServerResourceChart wide chartId="dns-events" {rows} {locale} kind="count" label={ru?'События DNS за интервал':'DNS events per bucket'} ceiling={countCeiling(rows,['fallbacks','errors','timeouts'])} series={eventSeries}/>
</div>
<style>
  .rf-dns-history{display:grid;gap:12px;min-width:0;padding:12px}.coverage{color:var(--rf-muted,var(--muted,#8993a1));font-size:.77rem}
</style>
