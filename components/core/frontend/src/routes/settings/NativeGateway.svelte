<script>
  import { onMount } from 'svelte';
  import SettingsIcon from './SettingsIcon.svelte';
  export let locale = 'ru';
  const endpoint = '/api/settings/native-gateway';
  const capabilities = ['interfaces.read', 'policies.read', 'dns.resolvers.read'];
  let integrations = [], busy = false, loginRequired = false, loaded = false, password = '', error = '', token = '';
  let id = '', name = '', mode = 'full', requested = [...capabilities], selection = {}, editing = '', warning = '';
  let disposed = false, openAccess = false, confirmOpen = false;
  const translate = (language) => (ru, en) => language === 'ru' ? ru : en;
  $: tr = translate(locale);
  $: activeCount = integrations.filter(row => row.active).length;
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
      if (res.status === 401) { loginRequired = true; integrations = []; openAccess = false; confirmOpen = false; loaded = true; return; }
      const data = await res.json();
      if (!res.ok) throw new Error(data.error || `HTTP ${res.status}`);
      if (!Array.isArray(data.integrations)) throw new Error(tr('Некорректный ответ API', 'Unexpected API response'));
      loginRequired = false; loaded = true; integrations = data.integrations; token = data.token || ''; openAccess = data.open_access === true; confirmOpen = false;
      selection = Object.fromEntries(integrations.map(r => [r.id, [...(r.active ? r.grants : r.capabilities)]]));
      editing = ''; warning = '';
      if (action?.action === 'register_and_grant') { id = ''; name = ''; mode = 'full'; requested = [...capabilities]; }
    } catch (e) { if (!disposed) error = String(e.message || e); }
    finally { password = ''; busy = false; }
  }
  function create() {
    const grants = mode === 'full' ? [...capabilities] : [...requested];
    if (!grants.length || !id.trim() || !name.trim()) return;
    void request({action:'register_and_grant', manifest:{id:id.trim(),name:name.trim(),api_version:1,capabilities:[...capabilities]}, grants});
  }
  function toggleGrant(row, cap, checked) {
    const next = new Set(selection[row.id] || []);
    if (checked) next.add(cap); else next.delete(cap);
    selection = {...selection, [row.id]: [...next]};
  }
  onMount(() => { void request(); return () => { disposed = true; token = ''; password = ''; }; });
</script>

<section class="settings-section panel gateway-card">
  <div class="settings-title rf-rci-heading gateway-heading">
    <div class="gateway-heading-main"><SettingsIcon name="interface"/><div><strong>Native Gateway</strong><p>{tr('Доступ локальных приложений к данным KeeneticOS.', 'Local applications access to KeeneticOS data.')}</p></div></div>
    <span class="state-chip" class:good={activeCount > 0 && !openAccess}>{!loaded ? tr('Загрузка','Loading') : loginRequired ? tr('Требуется вход','Sign-in required') : openAccess ? tr('Открытый доступ','Open access') : `${activeCount} / ${integrations.length} ${tr('активно','active')}`}</span>
  </div>
  {#if error}<div class="settings-security-error" role="alert">{error}</div>{/if}
  {#if !loaded && !busy}
    <div class="setting-row"><div><strong>{tr('Не удалось загрузить интеграции','Unable to load integrations')}</strong></div><div class="setting-control-slot"><button type="button" onclick={() => request()}>{tr('Повторить','Retry')}</button></div></div>
  {:else if loginRequired}
    <form class="setting-row" onsubmit={(e) => { e.preventDefault(); void request(null, true); }}>
      <div class="gateway-heading-main"><SettingsIcon name="security"/><div><strong>{tr('Управление доступом','Manage access')}</strong><p>{tr('Войдите под root Entware, чтобы менять режим и выдавать токены.','Sign in as Entware root to change access mode and issue tokens.')}</p></div></div>
      <div class="setting-control-slot"><input aria-label={tr('Пароль root','Root password')} placeholder={tr('Пароль root','Root password')} type="password" autocomplete="current-password" bind:value={password} required disabled={busy}/><button class="rf-settings-primary" type="submit" disabled={busy || !password}>{tr('Войти', 'Sign in')}</button></div>
    </form>
  {:else if loaded}
    <div class="setting-row"><div class="gateway-heading-main"><SettingsIcon name="security"/><div><strong>{tr('Общий доступ для всех приложений','Access for all applications')}</strong><p>{tr('Одна настройка для всех текущих и будущих локальных приложений.','One setting for all current and future local applications.')}</p></div></div><div class="setting-control-slot"><span class="state-chip">{openAccess ? tr('Открытый','Open') : tr('По разрешениям','Managed')}</span>{#if openAccess}<button type="button" disabled={busy} onclick={() => request({action:'disable_open_access'})}>{tr('Вернуть доступ по разрешениям','Return to managed access')}</button>{:else}<button class="rf-settings-primary" type="button" disabled={busy} onclick={() => confirmOpen = true}>{tr('Разрешить всем','Allow all applications')}</button>{/if}</div></div>
    {#if confirmOpen && !openAccess}
      <div class="gateway-notice gateway-warning" role="alert"><strong>{tr('Открыть доступ всем локальным приложениям?','Open access to all local applications?')}</strong><p>{tr('Любой процесс на роутере, в том числе незарегистрированный, сможет читать все данные Native Gateway без токена и индивидуальных разрешений. Отзыв отдельного токена в этом режиме не ограничивает приложение. Доступ извне и изменение настроек KeeneticOS не разрешаются.','Any process on the router, including unregistered applications, can read all Native Gateway data without a token or individual permissions. Revoking a token does not restrict an application in this mode. Remote access and changes to KeeneticOS settings are not enabled.')}</p><div class="setting-control-slot"><button type="button" disabled={busy} onclick={() => confirmOpen = false}>{tr('Отмена','Cancel')}</button><button class="rf-settings-primary" type="button" disabled={busy} onclick={() => request({action:'enable_open_access'})}>{tr('Включить общий доступ','Enable open access')}</button></div></div>
    {/if}
    {#if openAccess}
      <div class="gateway-notice gateway-warning"><strong>{tr('Все локальные приложения имеют доступ','All local applications have access')}</strong><p>{tr('Регистрация, токены и индивидуальные разрешения не требуются. Сохранённые разрешения снова вступят в силу после отключения общего доступа.','Registration, tokens and individual permissions are not required. Saved grants take effect again when open access is disabled.')}</p></div>
    {:else}
    {#if token}
      <div class="gateway-notice" role="status"><strong>{tr('Токен интеграции готов', 'Integration token ready')}</strong><p>{tr('Скопируйте токен в приложение. Он показывается один раз.','Copy the token into your application. It is shown once.')}</p><div class="gateway-token-row"><input aria-label={tr('Токен интеграции','Integration token')} value={token} readonly onclick={(e)=>e.currentTarget.select()}/><button type="button" onclick={()=>token=''}>{tr('Готово','Done')}</button></div></div>
    {/if}
    <form onsubmit={(e) => { e.preventDefault(); if (mode === 'custom') create(); }}>
      <div class="setting-row"><div class="gateway-heading-main"><SettingsIcon name="general"/><div><strong>{tr('Добавить интеграцию', 'Add integration')}</strong><p>{tr('Укажите уникальный ID и понятное название приложения.','Enter a unique ID and a recognizable application name.')}</p></div></div><div class="setting-control-slot gateway-fields"><input aria-label={tr('ID интеграции','Integration ID')} bind:value={id} placeholder="org.example.reader" maxlength="96" required pattern="[A-Za-z0-9][A-Za-z0-9._\-]*" disabled={busy}/><input aria-label={tr('Название интеграции','Integration name')} placeholder={tr('Название','Name')} bind:value={name} maxlength="128" required disabled={busy}/></div></div>
      <div class="setting-row"><div class="gateway-heading-main"><SettingsIcon name="security"/><div><strong>{tr('Режим доступа','Access mode')}</strong><p>{tr('Выдайте все доступные разрешения или выберите необходимые.','Grant all available permissions or choose specific ones.')}</p></div></div><div class="setting-control-slot"><select aria-label={tr('Режим доступа','Access mode')} bind:value={mode} disabled={busy}><option value="full">{tr('Полный доступ на чтение','Full read access')}</option><option value="custom">{tr('Выборочный доступ','Custom access')}</option></select></div></div>
      {#if mode === 'full'}
        <div class="gateway-notice gateway-warning"><strong>{tr('Полный доступ на чтение','Full read access')}</strong><p>{tr('Приложение сможет читать данные интерфейсов, политик и DNS-серверов. Выдавайте доступ только доверенным приложениям. Изменять настройки KeeneticOS через этот API нельзя.','The application can read interfaces, policies and DNS resolver data. Grant access only to trusted applications. This API cannot change KeeneticOS settings.')}</p><div class="setting-control-slot"><button class="rf-settings-primary" type="button" onclick={(e) => { if (e.currentTarget.form?.reportValidity()) create(); }} disabled={busy || !id.trim() || !name.trim()}>{tr('Разрешить всё и выдать токен','Allow all and issue token')}</button></div></div>
      {:else}
        <div class="setting-row"><div><strong>{tr('Разрешения','Permissions')}</strong><p>{tr('Выберите данные, доступные приложению.','Choose the data the application can access.')}</p></div><div class="gateway-checks">{#each capabilities as cap}<label><input type="checkbox" bind:group={requested} value={cap} disabled={busy}/>{label(cap, locale)}</label>{/each}</div></div>
        <div class="gateway-footer"><button class="rf-settings-primary" type="submit" disabled={busy || !requested.length || !id.trim() || !name.trim()}>{tr('Выдать токен','Issue token')}</button></div>
      {/if}
    </form>
    <div class="gateway-list-heading"><strong>{tr('Интеграции','Integrations')}</strong><span>{integrations.length}</span></div>
    {#if !integrations.length}<div class="gateway-empty">{tr('Пока нет интеграций. Добавьте приложение выше.','No integrations yet. Add an application above.')}</div>{/if}
    {#each integrations as row (row.id)}
      <div class="setting-row"><div class="gateway-heading-main"><SettingsIcon name="interface"/><div><strong>{row.name}</strong><p>{row.id}</p><p>{row.active ? row.grants.map(cap => label(cap, locale)).join(' · ') : tr('Нет выданных разрешений','No granted permissions')}</p></div></div><div class="setting-control-slot"><span class="state-chip" class:good={row.active}>{row.active ? tr('Активна','Active') : tr('Нет доступа','No access')}</span><button type="button" disabled={busy} onclick={() => { warning = ''; editing = editing === row.id ? '' : row.id; }}>{tr('Настроить','Configure')}</button></div></div>
      {#if editing === row.id}
        <div class="gateway-editor"><div class="gateway-checks">{#each row.capabilities as cap}<label><input type="checkbox" checked={selection[row.id]?.includes(cap)} disabled={busy} onchange={(e) => toggleGrant(row,cap,e.currentTarget.checked)} />{label(cap, locale)}</label>{/each}</div>
          <div class="setting-control-slot"><button class="rf-settings-primary" type="button" disabled={busy || !selection[row.id]?.length} onclick={() => { if (selection[row.id]?.length === row.capabilities.length) warning = row.id; else void request({action:'grant',id:row.id,grants:selection[row.id]}); }}>{row.active ? tr('Обновить доступ','Update access') : tr('Выдать доступ','Grant access')}</button><button type="button" disabled={busy} onclick={() => warning = row.id}>{tr('Разрешить всё','Allow all')}</button>{#if row.active}<button type="button" disabled={busy} onclick={() => request({action:'rotate',id:row.id})}>{tr('Новый токен','Rotate token')}</button><button type="button" disabled={busy} onclick={() => request({action:'revoke',id:row.id})}>{tr('Отозвать','Revoke')}</button>{/if}<button type="button" disabled={busy} onclick={() => request({action:'remove',id:row.id})}>{tr('Удалить','Remove')}</button></div>
          {#if warning === row.id}<div class="gateway-notice gateway-warning"><strong>{tr('Разрешить все запрошенные операции чтения?','Allow all requested read operations?')}</strong><p>{row.capabilities.map(cap => label(cap, locale)).join(' · ')}. {tr('Будет выдан новый токен; старый перестанет работать.','A new token will be issued; the old token will stop working.')}</p><div class="setting-control-slot"><button type="button" disabled={busy} onclick={() => warning = ''}>{tr('Отмена','Cancel')}</button><button class="rf-settings-primary" type="button" disabled={busy} onclick={() => request({action:'grant',id:row.id,grants:row.capabilities})}>{tr('Разрешить всё и выдать токен','Allow all and issue token')}</button></div></div>{/if}
        </div>
      {/if}
    {/each}
    {/if}
  {/if}
</section>
<style>
  .gateway-heading { justify-content: space-between; flex-wrap: wrap; }
  .gateway-heading-main { display: flex; align-items: center; gap: 12px; min-width: 0; }
  .gateway-heading-main > div { min-width: 0; }
  .gateway-card p { margin: 3px 0 0; font-size: 11px; line-height: 1.45; color: var(--rf-muted); font-weight: 400; overflow-wrap: anywhere; }
  .gateway-fields input { flex: 1 1 130px; min-width: 0; }
  .gateway-card form { margin: 0; min-width: 0; }
  .gateway-notice { margin: 10px 15px; padding: 12px; border: 1px solid var(--rf-accent-border); border-radius: var(--rf-radius-card); background: var(--rf-accent-soft); }
  .gateway-warning { border-color: color-mix(in srgb, var(--rf-warn, #d29922) 35%, var(--rf-border)); background: color-mix(in srgb, var(--rf-warn, #d29922) 7%, var(--rf-surface)); }
  .gateway-warning > strong { color: var(--rf-warn, #d29922); }
  .gateway-notice .setting-control-slot { margin-top: 10px; }
  .gateway-list-heading { display: flex; justify-content: space-between; padding: 12px 15px; border-top: 1px solid var(--rf-border); }
  .gateway-empty { padding: 4px 15px 15px; color: var(--rf-muted); font-size: 12px; }
  .gateway-checks { display: flex; flex-wrap: wrap; gap: 8px 14px; align-items: center; }
  .gateway-checks label { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; }
  .gateway-checks input { accent-color: var(--rf-accent); }
  .gateway-editor { display: grid; gap: 12px; padding: 12px 15px; background: var(--rf-surface-2); }
  .gateway-editor .gateway-notice { margin: 0; }
  .gateway-footer { display: flex; justify-content: flex-end; padding: 0 15px 12px; }
  .gateway-token-row { display: flex; flex-wrap: wrap; gap: 8px; margin-top: 10px; }
  .gateway-token-row input { flex: 1 1 220px; min-width: 0; max-width: 100%; font-family: monospace; }
  .gateway-footer button, .gateway-token-row button { padding: 7px 13px; border: 1px solid var(--rf-border); border-radius: var(--rf-radius-control); background: var(--rf-surface-2); color: var(--rf-text); cursor: pointer; }
  .gateway-footer button { background: var(--rf-accent-soft); border-color: var(--rf-accent-border); color: var(--rf-accent); }
  button:disabled { opacity: .48; cursor: default; }
  @media (max-width: 600px) { .gateway-footer { justify-content: flex-start; } .gateway-fields input { width: 100%; flex-basis: 100%; } }
</style>
