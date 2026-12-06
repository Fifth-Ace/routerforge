<script>
 import {flowGroups,flowObservation} from './f12-intelligence.js';
 let {list=[],samples=[],lx,fmtBytes,onDoctor=()=>{},onFilter=()=>{}}=$props();
 let dimension=$state('source');
 let groups=$derived(flowGroups(list,dimension));
 let links=$derived(flowObservation(list));
</script>
<details class="f12-flow">
 <summary>{lx('Анализ выборки потоков','Flow sample analysis')}</summary>
 <div class="f12-controls"><label>{lx('Группировать по','Group by')} <select bind:value={dimension}><option value="source">{lx('Источнику','Source')}</option><option value="destination">{lx('Назначению','Destination')}</option><option value="route_interface">{lx('Маршруту','Route')}</option><option value="process">{lx('Процессу','Process')}</option><option value="mark">Mark</option></select></label><small>{lx('Только текущая выборка, не весь трафик. Объём — счётчики соединений.','Current sample only, not all traffic. Volume is connection counters.')}</small></div>
 <div class="f12-table"><table><thead><tr><th>{lx('Группа','Group')}</th><th>{lx('Потоки','Flows')}</th><th>{lx('Объём','Volume')}</th><th></th></tr></thead><tbody>{#each groups.slice(0,20) as g (g.key)}<tr><td class="mono">{g.key||lx('Не определено','Unconfirmed')}</td><td>{g.count}</td><td>{g.missing===g.count?'—':fmtBytes(g.bytes)}{g.missing>0?' · '+lx('неполные данные','partial'):''}</td><td>{#if g.key&&['source','destination'].includes(dimension)}<button type="button" class="nt-button compact" onclick={()=>onFilter(dimension,g.key)}>{lx('Фильтр','Filter')}</button>{/if}</td></tr>{/each}</tbody></table></div>
 {#if !groups.length}<p>{lx('Нет наблюдаемых потоков.','No observed flows.')}</p>{/if}
 {#if samples.length}<h4>{lx('История нефильтрованных выборок','Unfiltered sample history')}</h4><small>{lx('До 64 снимков за час · максимум 256 строк на снимок · не общий conntrack.','Up to 64 snapshots over an hour · max 256 rows each · not total conntrack.')}</small><div class="f12-table"><table><thead><tr><th>{lx('Время','Time')}</th><th>{lx('Выборка','Sample')}</th><th>TCP</th><th>UDP</th><th>NAT</th><th>PID</th></tr></thead><tbody>{#each samples.slice(-12).reverse() as row,i (i)}<tr><td>{new Date(row.at).toLocaleTimeString()}</td><td>{row.sample_count}</td><td>{row.tcp}</td><td>{row.udp}</td><td>{row.nat}</td><td>{row.attributed}</td></tr>{/each}</tbody></table></div>{/if}
 <h4>{lx('Наблюдаемые связи','Observed connections')}</h4><small>{lx('Источник → назначение; маршрут по текущим данным, не физическая топология.','Source → destination; route evidence, not physical topology.')}</small>
 {#each links as v,i (i)}<div class="f12-link"><span class="mono">{v.source}</span><span class="f12-arrow">→ <small>{v.interface||'—'} · {v.count}</small> →</span><span class="mono">{v.destination}</span><button type="button" class="nt-button compact" onclick={()=>onDoctor(v.destination)}>{lx('Проверить','Doctor')}</button></div>{/each}
</details>
<style>
 .f12-flow{margin:10px 0;padding:12px;border:1px solid var(--rf-border);border-radius:8px;min-width:0;background:var(--rf-surface)}summary{cursor:pointer;font-size:14px;font-weight:600}.f12-controls{display:flex;align-items:end;gap:12px;flex-wrap:wrap;margin:10px 0}label{display:grid;gap:4px}small,p{font-size:12px;color:var(--rf-muted)}.f12-table{overflow:auto;max-height:300px}td,th{font-size:12px;overflow-wrap:anywhere;white-space:normal}.f12-link{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1fr) minmax(0,1fr) auto;align-items:center;gap:8px;border-top:1px solid var(--rf-border);padding:8px 0;font-size:12px;overflow-wrap:anywhere}.f12-arrow{text-align:center;color:var(--rf-muted)}h4{margin:12px 0 4px;font-size:14px}@media(max-width:600px){.f12-link{grid-template-columns:minmax(0,1fr) minmax(0,1fr)}.f12-arrow{order:3}}
</style>
