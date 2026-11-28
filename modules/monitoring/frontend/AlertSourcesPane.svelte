<script>
  import { onMount } from 'svelte';
  export let locale='ru';
  let view=null,draft=null,busy=false,error='';
  const keys=['module','network','watchdog','dns','dns-router','cpu','ram','storage','thermal'];
  $: labels=locale==='ru'?{module:'Доступность модулей',network:'Сеть',watchdog:'Watchdog',dns:'DNS Manager', 'dns-router':'DNS Router',cpu:'CPU',ram:'RAM',storage:'Накопители',thermal:'Температура'}:{module:'Module availability',network:'Network',watchdog:'Watchdog',dns:'DNS Manager','dns-router':'DNS Router',cpu:'CPU',ram:'RAM',storage:'Storage',thermal:'Temperature'};
  async function load(){try{const r=await fetch('/api/platform/alert-sources',{cache:'no-store'});if(!r.ok)throw Error();view=await r.json();error='';}catch{error='unavailable';}}
  async function save(){if(busy||!draft)return;busy=true;try{const r=await fetch('/api/platform/alert-sources',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(draft)});if(!r.ok)throw Error();view=await r.json();draft=null;error='';}catch{error='save';}finally{busy=false;}}
  onMount(()=>{load();});
</script>
<details class="source-rules"><summary>{locale==='ru'?'Правила доставки по источникам':'Notification rules by source'}</summary>
<p>{locale==='ru'?'Отключение уведомлений не скрывает проблемы, не изменяет измерения и не останавливает запись истории.':'Muting notifications never hides faults, changes measurements or stops event history.'}</p>
{#if view?.available}
{#if draft}
{#each keys as k}<label><input type="checkbox" bind:checked={draft.notify[k]} disabled={busy}/> {labels[k]}</label>{/each}
<button onclick={save} disabled={busy}>{locale==='ru'?'Сохранить':'Save'}</button> <button onclick={()=>{draft=null;error='';}} disabled={busy}>{locale==='ru'?'Отмена':'Cancel'}</button>
{:else}
<p>{locale==='ru'?'Разрешено источников':'Sources permitted'}: {keys.filter(k=>view.config.notify[k]).length}/{keys.length}</p>
<button onclick={()=>{draft=JSON.parse(JSON.stringify(view.config));}}>{locale==='ru'?'Настроить':'Configure'}</button>
{/if}
{:else}<p>{locale==='ru'?'Настройки недоступны':'Settings unavailable'}</p>{/if}
<button onclick={load} disabled={busy||!!draft}>{locale==='ru'?'Обновить':'Refresh'}</button>
{#if error}<p role="alert">{locale==='ru'?'Операция не подтверждена. Обновите настройки.':'Operation not confirmed. Refresh settings.'}</p>{/if}
</details>
<style>.source-rules{border:1px solid var(--line);border-radius:8px;padding:12px;background:var(--panel);color:var(--text)}summary{cursor:pointer;font-weight:600}label{display:flex;gap:8px;align-items:center;margin:6px 0}p{font-size:12px;color:var(--muted)}button{border:1px solid var(--line);background:var(--panel);color:var(--text);border-radius:6px;padding:6px 10px;cursor:pointer}button:disabled{opacity:.55}</style>
