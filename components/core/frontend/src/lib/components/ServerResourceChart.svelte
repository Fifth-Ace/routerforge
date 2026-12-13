<script>
  import { animateChartPath } from '$lib/chart-primitives.js';
  import { chartStats, chartGeometry } from '$lib/server-dashboard.js';
  export let rows = [];
  export let series = [];
  export let ceiling = 100;
  export let label = '';
  export let locale = 'ru';
  export let kind = 'percent';
  export let wide = false;
  export let compact = false;
  export let totals = null;
  export let chartId = 'resource';
  let focused = null, plotWidth = 400;
  $: graphWidth = Math.max(280, Math.min(compact ? 1800 : 1100, plotWidth || 400));
  $: graphHeight = compact ? 112 : wide ? 208 : 144;
  $: bottom = graphHeight - 24;
  $: ru = locale === 'ru';
  $: plots = series.map(s=>({...s,stats:chartStats(rows,s.key),segments:chartGeometry(rows,s.key,ceiling,graphWidth,graphHeight)}));
  function format(v, mode=kind, russian=ru) {
    if (!Number.isFinite(v)) return '—';
    if (mode==='percent') return v.toFixed(1)+'%';
    if (mode==='count') return v.toLocaleString(russian?'ru-RU':'en-GB',{maximumFractionDigits:1});
    const n=v>=1073741824?3:v>=1048576?2:v>=1024?1:0;
    const unit=(russian?['Б','КиБ','МиБ','ГиБ']:['B','KiB','MiB','GiB'])[n];
    return (v/1024**n).toFixed(n?1:0)+' '+unit+(mode==='speed'?(russian?'/с':'/s'):'');
  }
  function time(at, lang=locale){return at?new Date(at).toLocaleTimeString(lang==='ru'?'ru-RU':'en-GB',{hour:'2-digit',minute:'2-digit',second:'2-digit'}):'—';}
</script>
<section class="rf-chart" class:wide class:compact aria-label={label}>
  <div class="chart-heading"><strong>{label}</strong>{#if wide}<small>{ru?'Общая шкала':'Shared scale'}</small>{/if}</div>
  <div class="chart-summary">
    {#each plots as s (s.key)}
      <div class="chart-series"><span class="series-label"><i style:background={s.color}></i>{s.label}</span><strong>{format(s.current,kind,ru)}</strong><small>{ru?'Среднее':'Average'} {format(s.stats.avg,kind,ru)} · {ru?'Пик':'Peak'} {format(s.stats.peak,kind,ru)}</small></div>
    {/each}
  </div>
  {#if plots.some(s=>s.stats.count)}
    <div class="chart-plot" bind:clientWidth={plotWidth}><svg viewBox={`0 0 ${graphWidth} ${graphHeight}`} role="img" aria-label={label}>
      <defs>{#each plots as s (s.key)}<linearGradient id={'rf-area-'+chartId+'-'+s.key} x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stop-color={s.color} stop-opacity=".26"/><stop offset="100%" stop-color={s.color} stop-opacity=".025"/></linearGradient>{/each}</defs>
      {#each [0,1,2,3,4] as n}<line x1="54" y1={16+n*(bottom-16)/4} x2={graphWidth-8} y2={16+n*(bottom-16)/4} stroke="currentColor" stroke-opacity=".14" stroke-dasharray="3 4"/><text x="48" y={19+n*(bottom-16)/4} text-anchor="end" class="axis-label">{format(ceiling*(4-n)/4,kind,ru)}</text>{/each}
      {#each plots as s (s.key)}{#each s.segments as segment}
        {#if segment.area}<path class="chart-area" use:animateChartPath={{segment, bottom, area:true}} style:fill={'url(#rf-area-'+chartId+'-'+s.key+')'} style:stroke="none"/>{/if}
        <path class="chart-line" use:animateChartPath={{segment, bottom, area:false}} style:stroke={s.color} style:stroke-width="1.7" style:fill="none" stroke-linecap="round" vector-effect="non-scaling-stroke"/>
        {#each segment.points as pt}<circle class="chart-hit" cx={pt.x} cy={pt.y} r={segment.points.length===1?2.8:5} fill={s.color} opacity={segment.points.length===1?1:0} onpointerenter={()=>focused={label:s.label,at:pt.at,value:pt.value}} onpointerleave={()=>focused=null}><title>{time(pt.at,locale)} · {s.label}: {format(pt.value,kind,ru)}</title></circle>{/each}
      {/each}{/each}
      <text x="54" y={graphHeight-7} class="axis-label">{time(rows[0]?.at,locale)}</text><text x={graphWidth-8} y={graphHeight-7} text-anchor="end" class="axis-label">{time(rows.at(-1)?.at,locale)}</text>
    </svg></div>
    <small class="chart-inspect">{focused?`${time(focused.at,locale)} · ${focused.label}: ${format(focused.value,kind,ru)}`:(ru?'Наведите на замер':'Hover over a sample')}</small>
  {:else}<p class="chart-empty">{ru?'Нет замеров за период':'No samples in this period'}</p>{/if}
  {#if totals}<div class="chart-totals"><div><small>{ru?'Получено · счётчик интерфейса':'Received · interface counter'}</small><strong>{format(totals.rx,'bytes',ru)}</strong></div><div><small>{ru?'Отправлено · счётчик интерфейса':'Sent · interface counter'}</small><strong>{format(totals.tx,'bytes',ru)}</strong></div></div>{/if}
</section>
<style>
  .rf-chart{display:grid;align-content:start;gap:8px;min-width:0;padding:14px;background:var(--rf-surface-2,var(--rf-panel,transparent));border:1px solid var(--rf-border,var(--border,#30353c));border-radius:11px}
  .wide{grid-column:1/-1}.chart-heading{display:flex;justify-content:space-between;align-items:center;gap:8px}.chart-summary{display:flex;gap:16px;flex-wrap:wrap}.chart-series{display:grid;gap:3px;min-width:0;flex:1}.series-label{font-size:.77rem;display:flex;align-items:center;gap:6px;color:var(--rf-muted,#8993a1)}.series-label i{width:9px;height:9px;border-radius:50%;flex:none}.chart-series strong{font-size:1.55rem;font-weight:650;font-variant-numeric:tabular-nums}.chart-summary small,.chart-heading small,.chart-inspect,.chart-totals small{font-size:.72rem;color:var(--rf-muted,#8993a1)}svg{display:block;width:100%;height:auto;overflow:visible}.chart-plot{min-width:0}.axis-label{fill:currentColor;opacity:.63;font-size:9px}.chart-hit:hover{opacity:1}.chart-inspect{min-height:1em}.chart-totals{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px;border-top:1px solid var(--rf-border,#30353c);padding-top:10px}.chart-totals>div{display:grid;gap:4px}.chart-empty{min-height:80px;display:grid;place-items:center;color:var(--rf-muted,#8993a1);font-size:.8rem}
  .compact{gap:5px;padding:10px 12px}.compact .chart-series{gap:1px}.compact .chart-series strong{font-size:1.28rem}.compact .chart-summary{gap:8px 14px}.compact .chart-inspect{line-height:1.2}.compact .chart-plot svg{max-height:120px}.compact .chart-empty{min-height:55px}
</style>
