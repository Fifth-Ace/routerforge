<script>
  import { onMount } from 'svelte';
  let devices = [], busy = false, error = '', locale = 'ru';
  const tr = (ru, en) => locale === 'ru' ? ru : en;
  async function load() {
    error = '';
    try { const r = await fetch('/api/network/devices', { credentials: 'same-origin' }); if (!r.ok) throw new Error('HTTP ' + r.status); devices = (await r.json()).devices || []; }
    catch (e) { error = e.message; }
  }
  async function discover() {
    busy = true; error = '';
    try { const r = await fetch('/api/network/devices/discover', { method: 'POST', credentials: 'same-origin', headers: {'Content-Type':'application/json'} }); if (!r.ok) throw new Error('HTTP ' + r.status); devices = (await r.json()).devices || []; }
    catch (e) { error = e.message; }
    finally { busy = false; }
  }
  onMount(load);
</script>

<svelte:head><title>{tr('Сетевые устройства','Network devices')}</title></svelte:head>
<main class="network-page">
  <header><div><h1>{tr('Сетевые устройства','Network devices')}</h1><p>{tr('Единый реестр локальных и удалённых устройств RouterForge.','Unified RouterForge registry for local and remote devices.')}</p></div><div class="actions"><button type="button" onclick={() => locale = locale === 'ru' ? 'en' : 'ru'}>{locale.toUpperCase()}</button><button type="button" disabled={busy} onclick={discover}>{busy ? tr('Поиск…','Discovering…') : tr('Обновить','Discover')}</button></div></header>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if devices.length === 0}<p class="empty">{tr('Устройства ещё не обнаружены. Используется только чтение ARP/NDP; активное сканирование отключено.','No devices discovered yet. Only ARP/NDP neighbor reads are used; active scanning is disabled.')}</p>{/if}
  <section class="grid" aria-label={tr('Реестр устройств','Device registry')}>
    {#each devices as d (d.id)}
      <article><div class="title"><strong>{d.name || d.id}</strong><span class="state">{d.state}</span></div><div class="meta">{d.kind} · {d.management}</div>{#if d.mac}<code>{d.mac}</code>{/if}{#if d.ipv4?.length}<div>{d.ipv4.join(', ')}</div>{/if}{#if d.ipv6?.length}<div>{d.ipv6.join(', ')}</div>{/if}<small>{tr('Источник','Source')}: {(d.source || []).join(', ') || tr('неизвестен','unknown')}</small></article>
    {/each}
  </section>
</main>

<style>
  .network-page{max-width:1100px;margin:0 auto;padding:24px;color:var(--rf-text,#e8e8e8)}header{display:flex;justify-content:space-between;gap:16px;align-items:flex-start}h1{margin:0 0 6px}p{color:var(--rf-muted,#9ba0a8)}.actions{display:flex;gap:8px}.actions button{padding:8px 12px}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:12px;margin-top:20px}article{border:1px solid var(--rf-border,#343943);border-radius:10px;padding:14px;background:var(--rf-surface,#17191d)}.title{display:flex;justify-content:space-between;gap:8px}.state{font-size:.75rem;color:#7ddc9b}.meta,small{display:block;color:var(--rf-muted,#9ba0a8);margin-top:7px}.error{color:#ff8b8b}.empty{padding:24px;border:1px dashed var(--rf-border,#343943);border-radius:10px}
</style>
