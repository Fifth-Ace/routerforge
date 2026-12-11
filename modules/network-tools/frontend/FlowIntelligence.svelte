<script>
 import {flowGroups} from './flow-intelligence.js';
 let {list=[],dimension='source',lx,fmtBytes,onDoctor=()=>{},onFilter=()=>{}}=$props();
 let groups=$derived(flowGroups(list,dimension));
</script>
<div class="f12-flow">
 <small>{lx('Только текущая выборка. Объём — счётчики соединений.','Current sample only. Volume is connection counters.')}</small>
 {#if groups.length}<div class="f12-table"><table><thead><tr><th>{lx('Группа','Group')}</th><th>{lx('Соединения','Connections')}</th><th>{lx('Объём','Volume')}</th><th></th></tr></thead><tbody>{#each groups as g (g.key)}<tr><td class="mono">{g.key||lx('Не определено','Unconfirmed')}</td><td>{g.count}</td><td>{g.missing===g.count?'—':fmtBytes(g.bytes)}{g.missing>0?' · '+lx('неполные данные','partial'):''}</td><td>{#if g.key&&['source','destination'].includes(dimension)}<button type="button" class="nt-button compact" onclick={()=>onFilter(dimension,g.key)}>{lx('Открыть','Open')}</button>{/if}{#if g.key&&dimension==='destination'}<button type="button" class="nt-button compact" onclick={()=>onDoctor(g.key)}>{lx('Проверить','Check')}</button>{/if}</td></tr>{/each}</tbody></table></div>{:else}<p>{lx('Нет наблюдаемых потоков.','No observed flows.')}</p>{/if}
</div>
<style>.f12-flow{min-width:0;display:grid;gap:8px}.f12-table{overflow:auto;max-height:420px}small,p{font-size:12px;color:var(--rf-muted)}td,th{font-size:12px;overflow-wrap:anywhere;white-space:normal}td button{margin:2px}</style>
