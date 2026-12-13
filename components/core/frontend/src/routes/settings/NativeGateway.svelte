<script>
  import { onMount } from 'svelte';
  export let locale = 'ru';
  const endpoint = '/api/settings/native-gateway';
  const capabilities = ['interfaces.read', 'policies.read', 'dns.resolvers.read'];
  let integrations = [], busy = false, loginRequired = false, password = '', error = '', token = '';
  let id = '', name = '', requested = [...capabilities], selection = {};
  let disposed = false;
  const translate = (language) => (ru, en) => language === 'ru' ? ru : en;
  $: tr = translate(locale);
  function label(cap, language) {
    return ({'interfaces.read': language === 'ru' ? 'Интерфейсы' : 'Interfaces', 'policies.read': language === 'ru' ? 'Политики' : 'Policies', 'dns.resolvers.read': language === 'ru' ? 'DNS-серверы' : 'DNS resolvers'})[cap] || cap;
  }
  async function request(action = null, login = false) {
    if (busy) return;
    busy = true; error = ''; token = '';
    try {
      if (login) {
        const auth = await fetch('/api/auth/login', {method:'POST', credentials:'same-origin', headers:{'Content-Type':'application/json'}, body:JSON.stringify({username:'root', password})});
        if (!auth.ok) throw new Error(tr('Не удалось войти. Проверьте пароль root.', 'Login failed. Check the root password.'));
      }
      const opts = {credentials:'same-origin', cache:'no-store', headers:{Accept:'application/json'}};
      if (action) { opts.method = 'POST'; opts.headers['Content-Type'] = 'application/json'; opts.body = JSON.stringify(action); }
      const res = await fetch(endpoint, opts);
      if (disposed) return;
      if (res.status === 401) { loginRequired = true; integrations = []; return; }
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
      if (!Array.isArray(data.integrations)) throw new Error(tr('Некорректный ответ API', 'Unexpected API response'));
      loginRequired = false; integrations = data.integrations; token = data.token || '';
      selection = Object.fromEntries(integrations.map(r => [r.id, [...(r.active ? r.grants : r.capabilities)]]));
      if (action?.action === 'register') { id = ''; name = ''; requested = [...capabilities]; }
    } catch (e) { if (!disposed) error = String(e.message || e); }
    finally { password = ''; busy = false; }
  }
  function toggleGrant(row, cap, checked) {
    const next = new Set(selection[row.id] || []);
    if (checked) next.add(cap); else next.delete(cap);
    selection = {...selection, [row.id]: [...next]};
  }
  onMount(() => { void request(); return () => { disposed = true; token = ''; password = ''; }; });
</script>
<section class="settings-section panel">
  <div class="settings-title"><div><strong>Native Gateway</strong><p>{tr('Локальные интеграции с KeeneticOS — доступ только на чтение.', 'Local KeeneticOS integrations — read-only access.')}</p></div></div>
  {#if error}<p class="gateway-note" role="alert">{error}</p>{/if}
  {#if loginRequired}
    <div class="gateway-body"><p>{tr('Для управления интеграциями войдите как root Entware.', 'Sign in as Entware root to manage integrations.')}</p>
      <form class="gateway-form" onsubmit={(e) => { e.preventDefault(); void request(null, true); }}>
        <input aria-label={tr('Пароль root','Root password')} type="password" autocomplete="current-password" bind:value={password} required />
        <button type="submit" disabled={busy || !password}>{tr('Войти', 'Sign in')}</button>
      </form>
    </div>
  {:else}
    <div class="gateway-body">
      <form class="gateway-form" onsubmit={(e) => { e.preventDefault(); void request({action:'register', manifest:{id:id.trim(),name:name.trim(),api_version:1,capabilities:requested}}); }}>
        <label>ID <input bind:value={id} placeholder="org.example.reader" maxlength="96" required pattern="[A-Za-z0-9][A-Za-z0-9._\-]*" /></label>
        <label>{tr('Название', 'Name')} <input bind:value={name} maxlength="128" required /></label>
        <div class="gateway-checks">{#each capabilities as cap}<label><input type="checkbox" bind:group={requested} value={cap} />{label(cap, locale)}</label>{/each}</div>
        <button type="submit" disabled={busy || !requested.length}>{tr('Добавить интеграцию', 'Register integration')}</button>
      </form>
      {#each integrations as row (row.id)}
        <div class="gateway-entry">
          <div class="gateway-title"><strong>{row.name}</strong><span class="state-chip" class:good={row.active}>{row.active ? tr('Активна','Active') : tr('Нет доступа','No access')}</span></div>
          <code>{row.id}</code>
          <div class="gateway-checks">{#each row.capabilities as cap}<label><input type="checkbox" checked={selection[row.id]?.includes(cap)} disabled={busy} onchange={(e) => toggleGrant(row,cap,e.currentTarget.checked)} />{label(cap, locale)}</label>{/each}</div>
          <div class="gateway-buttons">
            <button type="button" disabled={busy || !selection[row.id]?.length} onclick={() => request({action:'grant',id:row.id,grants:selection[row.id]})}>{row.active ? tr('Обновить доступ','Update access') : tr('Выдать доступ','Grant access')}</button>
            {#if row.active}<button type="button" disabled={busy} onclick={() => request({action:'rotate',id:row.id})}>{tr('Новый токен','Rotate token')}</button><button type="button" disabled={busy} onclick={() => request({action:'revoke',id:row.id})}>{tr('Отозвать','Revoke')}</button>{/if}
            <button type="button" disabled={busy} onclick={() => request({action:'remove',id:row.id})}>{tr('Удалить','Remove')}</button>
          </div>
        </div>
      {/each}
      {#if token}<div class="gateway-entry"><strong>{tr('Токен показывается один раз', 'Token is shown once')}</strong><p>{tr('Сохраните его в приватном файле приложения. Новый токен заменяет старый.', 'Save it in the application’s private file. The new token replaces the old one.')}</p><input class="gateway-token" aria-label={tr('Токен интеграции','Integration token')} value={token} readonly onclick={(e)=>e.currentTarget.select()} /><button type="button" onclick={()=>token=''}>{tr('Скрыть','Hide')}</button></div>{/if}
    </div>
  {/if}
</section>
<style>
  .gateway-body { padding: 12px 16px; display:grid; gap:12px; }
  .gateway-form,.gateway-buttons,.gateway-checks,.gateway-title { display:flex; flex-wrap:wrap; align-items:center; gap:8px; }
  .gateway-title { justify-content:space-between; }
  .gateway-form label,.gateway-checks label { display:flex; align-items:center; gap:6px; }
  .gateway-form input:not([type=checkbox]),.gateway-token { min-width:0; max-width:100%; padding:6px 8px; color:inherit; background:var(--rf-surface); border:1px solid var(--rf-border); border-radius:6px; }
  .gateway-token { width:100%; box-sizing:border-box; font-family:monospace; }
  .gateway-entry { display:grid; gap:8px; border-top:1px solid var(--rf-border); padding-top:12px; }
  .gateway-note { margin: 8px 16px; color:var(--rf-warn, #d29922); }
  button { padding:6px 10px; border:1px solid var(--rf-border); border-radius:6px; color:inherit; background:var(--rf-surface); cursor:pointer; }
  button:disabled { opacity:.5; cursor:default; }
  p { margin:0; }
</style>
