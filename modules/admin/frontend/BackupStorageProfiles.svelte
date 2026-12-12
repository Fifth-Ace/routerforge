<script>
  import { onMount } from 'svelte';
  import BackupIcon from './BackupIcon.svelte';
  import { markUnauthorized } from '$lib/stores/auth.js';

  export let locale = 'ru';
  export let mounts = [];
  export let disabled = false;
  export let onchange = () => {};
  $: tr = locale === 'ru' ? (ru, en) => ru : (ru, en) => en;

  const base = '/api/modules/admin/files/universal-backup/';
  let profiles = [], mountID = '', name = '', editing = '', confirmed = '', error = '', busy = false;

  let showForm = false;
  let configure = false, native = false, host = '', port = 445, share = '', directory = '', user = '', domain = '', password = '';

  $: if (!native) password = "";

  async function request(action, payload = {}) {
    if (busy) return;
    busy = true;
    error = '';
    confirmed = '';
    try {
      const options = { credentials: 'same-origin', cache: 'no-store', redirect: 'error' };
      if (action) {
        options.method = 'POST';
        options.headers = { 'Content-Type': 'application/json' };
        options.body = JSON.stringify({ action, ...payload });
      }
      const response = await fetch(base + (action ? 'storage-profile' : 'storage-profiles'), options);
      if (response.status === 401) markUnauthorized();
      const data = await response.json();
      if (!response.ok) throw Error(data.error);
      profiles = data.profiles || [];
      if (action === 'create-native' || action === 'edit-native') password = '';
      if (action) void onchange();
      if (action === 'check') confirmed = payload.id;
      if (action === 'create' || action === 'create-native' || action === 'edit-native' || action === 'rename') {
        name = '';
        editing = '';
        configure = false;
        showForm = false;
      }
    } catch (e) {
      const messages = {
        BACKUP_STORAGE_PROFILE_IN_USE: tr('Профиль используется в расписании.','A schedule still uses this profile.'),
        BACKUP_STORAGE_PROFILE_DUPLICATE: tr('Это хранилище уже добавлено.','This storage is already registered.'),
        BACKUP_STORAGE_LOCAL_PROFILE_FAILED: tr('Не удалось прочитать или сохранить профиль на роутере. Проверьте накопитель Entware.','Cannot read or save the profile on the router. Check the Entware drive.'),
        BACKUP_STORAGE_LOCAL_CREDENTIAL_FAILED: tr('Не удалось сохранить или открыть учётные данные на роутере. Проверьте накопитель Entware.','Cannot save or open credentials on the router. Check the Entware drive.'),
        BACKUP_SMB_SESSION_FAILED: tr('Не удалось установить SMB-сеанс. Проверьте доступность порта, имя пользователя, пароль и поддержку подписи SMB.','Cannot establish an SMB session. Check port reachability, username, password and SMB signing.'),
        BACKUP_SMB_SHARE_FAILED: tr('Нет доступа к общей папке SMB. Проверьте её имя и разрешения на NAS.','Cannot access the SMB share. Check its name and NAS permissions.'),
        BACKUP_SMB_DIRECTORY_FAILED: tr('Не удалось открыть каталог резервных копий. Проверьте вложенный путь и права на чтение и запись.','Cannot open the backup directory. Check the subdirectory and read/write permissions.'),
        BACKUP_SMB_BINDING_FAILED: tr('Не удалось проверить идентификатор хранилища. Проверьте доступ к существующему каталогу резервных копий.','Cannot verify storage identity. Check access to the existing backup directory.'),
        BACKUP_SMB_LIST_FAILED: tr('Не удалось получить список резервных копий на NAS. Проверьте доступ к каталогу.','Cannot list backups on the NAS. Check directory access.'),
        BACKUP_BUSY: tr('Выполняется другая операция резервного копирования.','Another backup operation is running.'),
        INVALID_REQUEST: tr('Проверьте параметры подключения.','Check the connection settings.')
      };
      error = Object.prototype.hasOwnProperty.call(messages, e.message)
        ? messages[e.message]
        : tr('Хранилище недоступно или операция отклонена.','Storage is unavailable or the action was rejected.');
    } finally {
      busy = false;
    }
  }

  onMount(() => { void request(); });

  function closeForm(){showForm=false;editing='';configure=false;password='';name='';host='';share='';directory='';user='';domain='';port=445;mountID='';error='';}
  function newProfile(){closeForm();native=!mounts.some(m=>m.same_filesystem===false);showForm=true;}
  function save() {
    if (editing && !configure) void request('rename', { id: editing, name: name.trim() });
    else if (native) {
      void request(editing ? 'edit-native' : 'create-native', { ...(editing ? { id: editing } : {}), name: name.trim(), smb: { host: host.trim(), port, share: share.trim(), directory: directory.trim(), user, domain }, password });
    } else void request('create', { mount_id: mountID, name: name.trim() });
  }
</script>

<section class="storage-manager">
  <div class="storage-heading"><div><strong>{tr('Профили хранилищ','Storage profiles')}</strong><small>{tr('Подключения к NAS и дополнительным томам','NAS and external volume connections')}</small></div><button class="button primary" disabled={disabled||busy} onclick={newProfile}><BackupIcon name="plus" size={16}/>{tr('Добавить хранилище','Add storage')}</button></div>
  {#each profiles as profile (profile.id)}
    <article class="storage-card">
      <header>
        <span class="storage-icon"><BackupIcon name="drive" size={21}/></span><strong>{profile.name}</strong>
        <small class="storage-kind">{profile.kind === 'smb-native' ? 'SMB 2/3' : profile.kind.toUpperCase()}</small>
      </header>
      <div class="storage-metrics">
        <div><small>{tr('Копий при проверке','Backups at last check')}</small><strong>{profile.archive_count ?? '—'}</strong></div>
        <div><small>{tr('Свободное место при проверке','Free space at last check')}</small><strong>{profile.free_bytes==null?'—':(profile.free_bytes/1073741824).toFixed(2)+' GiB'}</strong></div>
        <div><small>{tr('Последняя успешная проверка','Last successful check')}</small><strong>{new Date(profile.checked).toLocaleString(locale)}</strong></div>
      </div>
      {#if confirmed === profile.id}<small role="status">{tr('Хранилище доступно','Storage is available')}</small>{/if}
      <div class="storage-actions">
        <button class="button" disabled={disabled || busy} onclick={() => request('check', { id: profile.id })}>{tr('Проверить','Check')}</button>
        <button class="button" disabled={disabled || busy} onclick={() => { editing = profile.id; configure = false; name = profile.name; showForm=true; error=''; }}>{tr('Переименовать','Rename')}</button>
        {#if profile.connection}
          <button class="button" disabled={disabled || busy} onclick={() => {
            editing = profile.id;
            name = profile.name;
            configure = true;
            showForm = true;
            error = '';
            native = true;
            ({ host, port, share, directory, user, domain } = profile.connection);
            password = '';
          }}>{tr('Изменить подключение','Edit connection')}</button>
        {/if}
        <button class="button" disabled={disabled || busy} onclick={() => {
          if (confirm(tr('Удалить профиль хранилища? Архивы останутся.','Delete this storage profile? Archives remain.'))) {
            if (editing === profile.id) closeForm();
            void request('delete', { id: profile.id });
          }
        }}>{tr('Удалить','Delete')}</button>
      </div>
    </article>
  {:else}<small>{tr('Нет добавленных хранилищ.','No storage profiles yet.')}</small>{/each}
  {#if showForm}<div class="storage-form">
  <div class="storage-heading"><strong>{editing?tr('Изменить хранилище','Edit storage'):tr('Новое хранилище','New storage')}</strong><button class="button" disabled={busy} onclick={closeForm}>{tr('Закрыть','Close')}</button></div>
  {#if !editing}
    <label>{tr('Тип хранилища','Storage type')}<select data-testid="backup-storage-kind" bind:value={native} disabled={disabled || busy}><option value={false}>{tr('Подключённый том','Mounted volume')}</option><option value={true}>SMB 2/3</option></select></label>
  {/if}
  {#if (!editing || configure) && native}
    <div class="storage-grid">
    <p class="storage-note">{tr('Если требуется шифрование трафика, включите обязательное шифрование SMB3 на NAS. RouterForge требует подпись SMB, а политику шифрования задаёт NAS.','For encrypted transport, require SMB3 encryption on the NAS. RouterForge requires SMB signing, and the NAS sets the transport encryption policy.')}</p>
    <div class="storage-field">
    <label>{tr('Сервер','Server')}<input bind:value={host} maxlength="253" disabled={disabled || busy} placeholder={tr('192.168.1.50 или nas.local','192.168.1.50 or nas.local')} aria-describedby="storage-hint-host"/></label>
    <small class="storage-hint" id="storage-hint-host">{tr('IP-адрес или сетевое имя NAS.','IP address or network name of your NAS.')}</small>
    </div>
    <div class="storage-field">
    <label>{tr('Порт','Port')}<input type="number" bind:value={port} min="1" max="65535" disabled={disabled || busy} placeholder="445" aria-describedby="storage-hint-port"/></label>
    <small class="storage-hint" id="storage-hint-port">{tr('Стандартный порт SMB — 445.','The standard SMB port is 445.')}</small>
    </div>
    <div class="storage-field">
    <label>{tr('Общая папка','Share')}<input bind:value={share} maxlength="64" disabled={disabled || busy} placeholder="Backups" aria-describedby="storage-hint-share"/></label>
    <small class="storage-hint" id="storage-hint-share">{tr('Имя общей папки на NAS, без слэшей.','The shared folder name on the NAS, without slashes.')}</small>
    </div>
    <div class="storage-field">
    <label>{tr('Вложенный каталог (необязательно)','Subdirectory (optional)')}<input bind:value={directory} maxlength="240" disabled={disabled || busy} placeholder="RouterForge/Backups" aria-describedby="storage-hint-directory"/></label>
    <small class="storage-hint" id="storage-hint-directory">{tr('Путь внутри общей папки. Можно оставить пустым.','Path inside the share. Leave blank to use its root.')}</small>
    </div>
    <div class="storage-field">
    <label>{tr('Пользователь','User')}<input bind:value={user} maxlength="128" disabled={disabled || busy} placeholder="backup-user" aria-describedby="storage-hint-user"/></label>
    <small class="storage-hint" id="storage-hint-user">{tr('Учётная запись NAS с доступом к папке.','NAS account with access to the folder.')}</small>
    </div>
    <div class="storage-field">
    <label>{tr('Домен (необязательно)','Domain (optional)')}<input bind:value={domain} maxlength="128" disabled={disabled || busy} placeholder="WORKGROUP" aria-describedby="storage-hint-domain"/></label>
    <small class="storage-hint" id="storage-hint-domain">{tr('Для обычной домашней сети можно оставить пустым.','For a typical home network, leave blank.')}</small>
    </div>
    <div class="storage-field">
    <label>{tr('Пароль','Password')}<input type="password" autocomplete="new-password" bind:value={password} maxlength="512" disabled={disabled || busy} placeholder={tr('Введите пароль','Enter password')} aria-describedby="storage-hint-password"/></label>
    <small class="storage-hint" id="storage-hint-password">{tr('Пароль учётной записи NAS.','Password for the NAS account.')}</small>
    </div>
    </div>
  {:else if !editing}
    <label>{tr('Подключённый том','Mounted volume')}
      <select data-testid="backup-mounted-volume" bind:value={mountID} disabled={disabled || busy}>
        <option value="">{tr('Выберите том','Choose a volume')}</option>
        {#each mounts.filter(m => m.same_filesystem === false) as mount (mount.id)}
          <option value={mount.id}>{mount.kind.toUpperCase()} · {mount.point}</option>
        {/each}
      </select>
    </label>
  {/if}
  <label>{tr('Имя хранилища','Storage name')}<input bind:value={name} maxlength="120" disabled={disabled || busy} placeholder={tr('Домашнее хранилище','Home storage')} aria-describedby="storage-hint-name"/></label>
    <small class="storage-hint" id="storage-hint-name">{tr('Имя, по которому вы узнаете хранилище в RouterForge.','A name to identify this storage in RouterForge.')}</small>
  <div class="storage-actions">
    <button class="button primary" disabled={disabled || busy || !name.trim() || ((!editing || configure) && (native ? !host.trim() || !Number.isInteger(port) || port < 1 || port > 65535 || !share.trim() || !user || !password : !mountID))} onclick={save}>{editing && !configure ? tr('Сохранить имя','Save name') : tr('Сохранить профиль','Save profile')}</button>
    <button class="button" disabled={busy} onclick={closeForm}>{tr('Отмена','Cancel')}</button>
  </div>
  </div>{/if}
  {#if error}<small class="storage-error" role="alert">{error}</small>{/if}
</section>

<style>
  .storage-manager, .storage-card, .storage-form, label { display:grid; gap:.45rem; min-width:0 }
  .storage-manager { gap:.7rem }
  .storage-card, .storage-form { border:1px solid var(--rf-border,#30353e); border-radius:8px; padding:.75rem; background:var(--rf-surface,#17191c) }
  .storage-card header { display:flex; flex-wrap:wrap; align-items:center; gap:.3rem .6rem }
  .storage-kind { border:1px solid var(--rf-border,#30353e); border-radius:999px; padding:.1rem .4rem }
  .storage-card strong, .storage-note { overflow-wrap:anywhere }
  .storage-card small, .storage-note { color:var(--rf-muted,#a1aab8) }
  .storage-form { gap:.7rem }
  label { font-size:.9rem }
  input, select { box-sizing:border-box; width:100%; min-width:0; max-width:100%; min-height:2.4rem; border:1px solid var(--rf-border,#30353e); border-radius:6px; background:var(--rf-bg,#191c21); color:inherit; padding:.35rem .55rem; font:inherit }
  input::placeholder { color:var(--rf-muted,#a1aab8); opacity:.78 }
  .storage-hint { color:var(--rf-muted,#a1aab8); font-size:.78rem; line-height:1.35; margin-top:-.35rem; overflow-wrap:anywhere }
  .storage-actions { display:flex; flex-wrap:wrap; gap:.4rem }
  .storage-actions .button { border:1px solid var(--rf-border,#30353e); border-radius:6px; background:var(--rf-surface-2,#1b1e22); color:inherit; font:inherit; cursor:pointer; padding:.4rem .65rem; min-height:2.25rem; max-width:100%; white-space:normal }
  .storage-actions .primary { border-color:var(--rf-accent-border,#397b30); background:var(--rf-accent-soft,#1a2d1b); color:var(--rf-accent,#69d84f) }
  .storage-actions :disabled { opacity:.55; cursor:not-allowed }
  .storage-note { margin:0; font-size:.85rem; line-height:1.45 }
  .storage-error { color:var(--bad,#f85149) }
  @media(max-width:480px) { .storage-card, .storage-form { padding:.6rem } }
  .storage-heading{display:flex;justify-content:space-between;align-items:center;gap:10px;flex-wrap:wrap}.storage-heading>div{display:grid;gap:3px}.storage-heading small,.storage-metrics small{color:var(--rf-muted,#a1aab8)}.storage-heading>.button{display:inline-flex;align-items:center;gap:6px;max-width:100%;white-space:normal}.storage-icon{color:var(--rf-accent,#69d84f);display:grid;place-items:center}.storage-metrics{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,150px),1fr));gap:8px;padding:5px 0}.storage-metrics>div{display:grid;gap:3px;min-width:0;padding:8px 10px;border:1px solid var(--rf-border,#30353e);border-radius:6px}.storage-metrics strong{font-size:13px;font-variant-numeric:tabular-nums}.storage-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px 12px}.storage-grid .storage-note{grid-column:1/-1}.storage-field{display:grid;gap:6px;align-content:start;min-width:0}.storage-field .storage-hint{margin:0}.storage-actions{justify-content:flex-end;align-items:center}.storage-card .storage-actions{justify-content:flex-start}.storage-error{padding:9px 12px;border-left:2px solid var(--bad,#f85149);overflow-wrap:anywhere}@media(max-width:600px){.storage-grid{grid-template-columns:1fr}.storage-metrics{grid-template-columns:repeat(auto-fit,minmax(min(100%,130px),1fr))}}
</style>
