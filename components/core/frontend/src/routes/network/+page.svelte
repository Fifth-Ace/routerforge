<script>
  import { onMount } from 'svelte';
  let devices = [], busy = false, error = '', locale = 'ru';
  let remote = {id:'', endpoint:'', adapter:'keenetic-rci', credential_ref:'', token:''};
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
  async function probe(id) {
    busy = true; error = '';
    try { const r = await fetch('/api/network/devices/remote/probe', { method:'POST', credentials:'same-origin', headers:{'Content-Type':'application/json'}, body:JSON.stringify({id}) }); if (!r.ok) throw new Error('HTTP '+r.status); await load(); }
    catch (e) { error = e.message; } finally { busy = false; }
  }
  async function addRemote() {
    busy = true; error = '';
    try { const r = await fetch('/api/network/devices/remote', {method:'POST', credentials:'same-origin', headers:{'Content-Type':'application/json'}, body:JSON.stringify(remote)}); if (!r.ok) throw new Error('HTTP '+r.status); remote={id:'',endpoint:'',adapter:'keenetic-rci',credential_ref:'',token:''}; await load(); }
    catch(e) { error=e.message; } finally { busy=false; }
  }
  onMount(load);
</script>

<svelte:head><title>{tr('Сетевые устройства','Network devices')}</title></svelte:head>
<main class="network-page">
  <header><div><h1>{tr('Сетевые устройства','Network devices')}</h1><p>{tr('Единый реестр локальных и удалённых устройств RouterForge.','Unified RouterForge registry for local and remote devices.')}</p></div><div class="actions"><button type="button" onclick={() => locale = locale === 'ru' ? 'en' : 'ru'}>{locale.toUpperCase()}</button><button type="button" disabled={busy} onclick={discover}>{busy ? tr('Поиск…','Discovering…') : tr('Обновить','Discover')}</button></div></header>
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  {#if devices.length === 0}<p class="empty">{tr('Устройства ещё не обнаружены. Используется только чтение ARP/NDP; активное сканирование отключено.','No devices discovered yet. Only ARP/NDP neighbor reads are used; active scanning is disabled.')}</p>{/if}
  <div class="legend">{tr('Локальные устройства · Mesh/AP · самостоятельные роутеры','Local devices · Mesh/AP · standalone routers')}</div>
  <form class="remote-form" onsubmit={(e)=>{e.preventDefault(); addRemote();}}><strong>{tr('Добавить удалённый роутер','Add remote router')}</strong><input required placeholder="ID" bind:value={remote.id}/><input required placeholder="https://router.example" bind:value={remote.endpoint}/><select bind:value={remote.adapter}><option value="keenetic-rci">Keenetic/Netcraze RCI</option><option value="routerforge-core">RouterForge Core Native Gateway</option></select><input required placeholder={tr('Ссылка на учётные данные Vault','Vault credential reference')} bind:value={remote.credential_ref}/><input type="password" placeholder={tr('Токен (сохраняется в Vault)','Token (stored in Vault)')} bind:value={remote.token}/><button type="submit" disabled={busy}>{tr('Подключить','Connect')}</button></form>
  <section class="grid" aria-label={tr('Реестр устройств','Device registry')}>
    {#each devices as d (d.id)}
      <article><div class="title"><strong>{d.name || d.id}</strong><span class="state">{d.state}</span></div><div class="meta">{d.kind} · {d.management}{#if d.adapter} · {d.adapter}{/if}</div>{#if d.endpoint}<code>{d.endpoint}</code><button type="button" disabled={busy} onclick={() => probe(d.id)}>{tr('Проверить подключение','Probe connection')}</button>{/if}{#if d.auth_state}<div>{tr('Авторизация','Authorization')}: {d.auth_state}</div>{/if}{#if d.mac}<code>{d.mac}</code>{/if}{#if d.ipv4?.length}<div>{d.ipv4.join(', ')}</div>{/if}{#if d.ipv6?.length}<div>{d.ipv6.join(', ')}</div>{/if}{#if d.mesh_access_points?.length}<h3>{tr('Точки доступа Mesh','Mesh access points')}</h3>{#each d.mesh_access_points as ap}<div class="ap"><b>{ap.name || ap.id}</b> · {ap.state} · {ap.backhaul || tr('канал не указан','backhaul unknown')}<small>{ap.model || ''} {ap.firmware || ''} · {ap.clients || 0} {tr('клиентов','clients')}</small></div>{/each}{/if}{#if d.capabilities?.length}<small>{tr('Возможности','Capabilities')}: {d.capabilities.join(', ')}</small>{/if}<small>{tr('Источник','Source')}: {(d.source || []).join(', ') || tr('неизвестен','unknown')}</small></article>
    {/each}
  </section>
</main>

<style>
  .network-page{max-width:1100px;margin:0 auto;padding:24px;color:var(--rf-text,#e8e8e8)}header{display:flex;justify-content:space-between;gap:16px;align-items:flex-start}h1{margin:0 0 6px}p{color:var(--rf-muted,#9ba0a8)}.actions{display:flex;gap:8px}.actions button{padding:8px 12px}.legend{margin-top:14px;color:var(--rf-muted,#9ba0a8)}.remote-form{display:flex;flex-wrap:wrap;gap:8px;align-items:center;margin-top:14px;padding:12px;border:1px solid var(--rf-border,#343943);border-radius:10px}.remote-form input,.remote-form select,.remote-form button{padding:8px;min-width:130px}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(240px,1fr));gap:12px;margin-top:12px}article{border:1px solid var(--rf-border,#343943);border-radius:10px;padding:14px;background:var(--rf-surface,#17191d)}.title{display:flex;justify-content:space-between;gap:8px}.state{font-size:.75rem;color:#7ddc9b}.meta,small{display:block;color:var(--rf-muted,#9ba0a8);margin-top:7px}.ap{margin-top:8px;padding:8px;border-left:2px solid #6da9ff}.error{color:#ff8b8b}.empty{padding:24px;border:1px dashed var(--rf-border,#343943);border-radius:10px}
</style>
