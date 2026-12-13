<script>
  import ServerResourceChart from '$lib/components/ServerResourceChart.svelte';
  import { sparkSegments, animateChartPath } from '$lib/chart-primitives.js';
  import { visibleRows, chartCeilingFor } from './monitoring-history.js';
  import { bytes, fmtDuration } from '$lib/utils.js';
  export let history = {};
  export let data = {};
  export let tab = 'system';
  export let minutes = 15;
  export let locale = 'ru';
  export let selectTab = () => {};
  $: ru = locale === 'ru';
  const tr = (ru, a,b) => ru?a:b;
  const percent = v=>Number.isFinite(v)?`${v.toFixed(1)}%`:'—';
  const temp = v=>Number.isFinite(v)?`${v.toFixed(1)} °C`:'—';
  const rate = v=>Number.isFinite(v)?`${bytes(v)}/s`:'—';
  const current = (h,k,key)=>h[k]?.current?.[key];
  const safeBytes = v=>Number.isFinite(v)?bytes(v):'—';
  const names = {
    cpu:['Загрузка процессора','CPU usage'], memory:['Использование памяти','Memory usage'], thermal:['Температуры, °C','Temperatures, °C'],
    wan:['Трафик WAN','WAN traffic'], disk:['Активность накопителей','Drive activity'], conntrack:['Активные соединения (conntrack)','Active connections (conntrack)']
  };
  const options = {system:['cpu','memory','thermal','wan','disk'], processes:['cpu','memory'],thermal:['thermal'],storage:['disk'],network:['wan','conntrack']};
  const seriesName=(s,ru)=>s.label==='Read'?tr(ru,'Чтение','Read'):s.label==='Write'?tr(ru,'Запись','Write'):s.label;
  const chartModels=(h,tab,mins,ru)=> (options[tab]||[]).map(key=>{
    const g=h[key];const rows=visibleRows(g,mins);const defs=(g?.series || [{key:'unknown',label:'—',color:'var(--rf-accent)'}]).map(s=>({...s,label:seriesName(s,ru),current:g?.current?.[s.key]}));
    const kind=['cpu','memory'].includes(key)?'percent':['wan','disk'].includes(key)?'speed':'count';
    return {key,rows,series:defs,kind,ceiling:kind==='percent'?100:key==='thermal'?Math.max(100,chartCeilingFor(rows,defs)):chartCeilingFor(rows,defs),label:names[key][ru?0:1]+(key==='wan'&&g?.identity?` · ${g.identity.replaceAll('|',', ')}`:'')};
  });
  $: models = chartModels(history,tab,minutes,ru);
  const cards=(h,d,ru)=>{
    const m=d.memory, s=d.summary, opt=d.storage?.mounts?.find(m=>m.mount==='/opt');
    const sensor=d.thermal?.sensors?.find(s=>s.role==='soc'||s.category==='cpu') || d.thermal?.sensors?.find(s=>s.category!=='storage');
    const sensorKey=h.thermal?.series?.find(s=>s.label===(sensor?.name||sensor?.id))?.key;
    return [
      {key:'cpu',title:tr(ru,'Процессор','CPU'),value:percent(current(h,'cpu','average')),detail:Number.isFinite(s?.cpu_count)?`${s.cpu_count} · CPU`:'—',spark:'average',target:'processes',icon:'CPU'},
      {key:'memory',title:tr(ru,'Память','Memory'),value:percent(current(h,'memory','used')),detail:`${safeBytes(Number.isFinite(m?.used_kb)?m.used_kb*1024:null)} / ${safeBytes(Number.isFinite(m?.total_kb)?m.total_kb*1024:null)}`,spark:'used',target:'processes',icon:'RAM'},
      {key:'thermal',title:tr(ru,'Температура','Temperature'),value:temp(sensorKey?current(h,'thermal',sensorKey):null),detail:sensor?.name || '—',spark:sensorKey,target:'thermal',icon:'°C'},
      {key:'wan',title:tr(ru,'Сеть (WAN)','Network (WAN)'),value:'↓ '+rate(current(h,'wan','rx')),second:'↑ '+rate(current(h,'wan','tx')),detail:h.wan?.identity?`${h.wan.identity.replaceAll('|',', ')} · RX`:'—',spark:'rx',target:'network',icon:'↕'},
      {key:'capacity',title:tr(ru,'Накопители','Drives'),value:percent(current(h,'capacity','used')),detail:opt?`/opt · ${safeBytes(opt.used_bytes)} / ${safeBytes(opt.total_bytes)}`:'—',spark:'used',target:'storage',icon:'▤'},
      {key:'uptime',title:tr(ru,'Время работы','Uptime'),value:Number.isFinite(s?.uptime_seconds)?fmtDuration(s.uptime_seconds,ru?'ru':'en'):'—',detail:[s?.load_1,s?.load_5,s?.load_15].every(Number.isFinite)?`${ru?'Нагрузка':'Load'} · ${s.load_1.toFixed(2)} / ${s.load_5.toFixed(2)} / ${s.load_15.toFixed(2)}`:'—',icon:'◷'}
    ];
  };
  $: summaryCards=cards(history,data,ru);
  $: interfaces=(data.interfaces?.interfaces||[]).slice(0,6);
  $: drives=(data.storage?.mounts||[]).filter(m=>m.mount==='/opt'||m.mount==='/storage');
  $: alerts=Array.isArray(data.alerts?.alerts)?data.alerts.alerts:null;
</script>
{#if tab === 'system'}
  <div class="mon-metrics" data-mon-overview>
    {#each summaryCards as card (card.key)}
      <article class="mon-metric">
        <div class="mon-metric-label"><span class="mon-metric-icon">{card.icon}</span><span>{card.title}</span></div>
        <strong class="mon-metric-value">{card.value}</strong>
        {#if card.second}<strong class="mon-metric-secondary">{card.second}</strong>{/if}
        <small>{card.detail}</small>
        {#if card.spark}
          {@const samples = visibleRows(history[card.key],minutes)}
          {@const segments = sparkSegments(samples.map(row=>row[card.spark]),samples.map(row=>row.at))}
          <svg class="mon-spark" viewBox="0 0 100 32" preserveAspectRatio="none" role="img" aria-label={card.title}>
            {#each segments as segment}<path use:animateChartPath={{segment,bottom:32,area:false}} fill="none" stroke="currentColor" stroke-width="1.5" vector-effect="non-scaling-stroke"/>{#if segment.points.length===1}<circle cx={segment.points[0].x} cy={segment.points[0].y} r="1.5" fill="currentColor"/>{/if}{/each}
          </svg>
        {/if}
        {#if card.target}<button class="mon-metric-link" type="button" onclick={()=>selectTab(card.target)}>{ru?'Подробнее':'Details'} ›</button>{/if}
      </article>
    {/each}
  </div>
{/if}
<div class="mon-chart-grid" data-mon-charts={tab}>
  {#each models as model (model.key)}
    <ServerResourceChart compact rows={model.rows} series={model.series} ceiling={model.ceiling} label={model.label} kind={model.kind} {locale} chartId={'monitor-'+model.key}/>
  {/each}
</div>
{#if tab === 'system'}
  <div class="mon-summary-grid">
    <section class="panel mon-summary"><div class="panel-head"><strong>{ru?'Интерфейсы':'Interfaces'}</strong><button class="button" onclick={()=>selectTab('network')}>›</button></div>
      {#each interfaces as item}<div class="mon-summary-row"><span><strong>{item.name}</strong><small>{item.display_name || item.name}</small></span><span class="state-chip {item.logical_state==='up'||item.oper_state==='up'?'good':'neutral'}">{item.logical_state==='up'||item.oper_state==='up'?(ru?'Работает':'Up'):(ru?'Нет связи / неизвестно':'Down / unknown')}</span></div>{:else}<div class="empty">{ru?'Нет данных':'No data'}</div>{/each}
    </section>
    <section class="panel mon-summary"><div class="panel-head"><strong>{ru?'Накопители':'Drives'}</strong><button class="button" onclick={()=>selectTab('storage')}>›</button></div>
      {#each drives as item}<div class="mon-summary-row"><span><strong>{item.mount}</strong><small>{safeBytes(item.used_bytes)} / {safeBytes(item.total_bytes)}</small></span><strong>{percent(item.used_pct)}</strong></div>{:else}<div class="empty">{ru?'Нет данных':'No data'}</div>{/each}
    </section>
    <section class="panel mon-summary"><div class="panel-head"><strong>{ru?'Активные проблемы':'Active problems'}</strong><button class="button" onclick={()=>selectTab('events')}>{ru?'События':'Events'} ›</button></div>
      {#if alerts===null}<div class="empty">{ru?'Нет данных':'No data'}</div>{:else if !alerts.length}<div class="empty good">{ru?'Нет активных проблем':'No active problems'}</div>{:else}{#each alerts.slice(0,4) as item}<div class="mon-summary-row"><span><strong>{item.component || '—'}</strong><small>{item.context?.upstream || item.context?.mount || item.context?.sensor || item.id || '—'}</small></span><span class="state-chip {item.severity==='critical'?'error':'warn'}">{item.severity==='critical'?(ru?'Критично':'Critical'):(ru?'Внимание':'Warning')}</span></div>{/each}{/if}
    </section>
  </div>
{/if}
