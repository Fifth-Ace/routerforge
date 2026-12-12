<script>
  import BackupIcon from './BackupIcon.svelte';
  import { libraryEncryption, libraryActions, filterLibrary } from './backup-library.mjs';
  export let locale='ru';
  export let mode='overview';
  export let rows=[];
  export let remoteSources=[];
  export let remoteCatalogLoading=false;
  export let remoteProfileError=false;
  export let onRemoteImport=()=>{};
  export let available=false;
  export let storageOK=false;
  export let disabled=false;
  export let uploadDisabled=false;
  export let onCreate=()=>{};
  export let onRestore=()=>{};
  export let onAll=()=>{};
  export let onUpload=()=>{};
  export let onOpen=()=>{};
  export let onFiles=()=>{};
  export let onDownload=()=>{};
  export let onVerify=()=>{};
  export let onExport=()=>{};
  export let onDelete=()=>{};
  $: tr=locale==='ru'?((ru,en)=>ru):((ru,en)=>en);
  let filter='all', search='', menu='', sourceFilter='all';
  $: if(sourceFilter!=='all'&&sourceFilter!=='local'&&!remoteSources.some(s=>s.source===sourceFilter))sourceFilter='all';
  $: latest=rows[0];
  $: visible=filterLibrary(rows,filter,sourceFilter,search,value=>date(value,locale));
  function date(value,lang){const d=new Date(value);return Number.isFinite(d.getTime())?d.toLocaleString(lang==='ru'?'ru-RU':'en-GB',{day:'numeric',month:'short',year:'numeric',hour:'2-digit',minute:'2-digit'}):'—';}
  function size(n){return n>=1048576?`${(n/1048576).toFixed(1)} MiB`:n>=1024?`${(n/1024).toFixed(1)} KiB`:`${n||0} B`;}
  function encryption(r){const value=libraryEncryption(r);return value==='encrypted'?tr('С шифрованием','Encrypted'):value==='plain'?tr('Без шифрования','Unencrypted'):tr('Шифрование неизвестно','Encryption unknown');}
  function location(r){return r.source==='local'?tr('На роутере','On router'):r.location+' · NAS';}
</script>

{#snippet archiveRow(r,compact=false)}
  <div class="backup-row" data-testid="backup-row">
    <span class="archive-icon"><BackupIcon name={r.full?'archive':'folder'} size={21}/></span>
    <div class="archive-name">
      <strong>{r.full?tr('Полная копия приложений','Full application backup'):tr('Выборочная копия','Selected-data backup')}</strong>
      <small>{date(r.a.created_at,locale)} <span class="separator">·</span> {encryption(r)} <span class="separator">·</span> {location(r)}</small>
    </div>
    <span class="archive-size">{size(r.a.size)}</span>
    <div class="archive-actions">
      {#if libraryActions(r).import}
        {#if libraryActions(r).restore}<button class="button" disabled={disabled} onclick={()=>onOpen(r)}>{tr('Восстановить систему','Restore system')}</button>{/if}
        <button class="button" disabled={disabled} onclick={()=>onRemoteImport(r)}>{tr('Импортировать','Import')}</button>
      {:else}
        {#if !compact}<button class="button" disabled={disabled} onclick={()=>onOpen(r)}>{r.full?tr('Восстановить систему','Restore system'):tr('Восстановить файлы','Recover files')}</button>{/if}
        <button class="button icon-action" title={tr('Скачать на компьютер','Download to computer')} aria-label={tr('Скачать на компьютер','Download to computer')} disabled={disabled} onclick={()=>onDownload(r.a)}><BackupIcon name="download" size={17}/></button>
        {#if !compact}<button class="button icon-action" title={tr('Другие действия','More actions')} aria-label={tr('Другие действия','More actions')} aria-expanded={menu===r.id} onclick={()=>menu=menu===r.id?'':r.id}><BackupIcon name="more" size={18}/></button>{/if}
      {/if}
    </div>
    {#if !compact&&r.source==='local'&&menu===r.id}
      <div class="archive-menu">
        {#if r.full}<button class="button" disabled={disabled} onclick={()=>{menu='';onFiles(r);}}>{tr('Восстановить файлы','Recover files')}</button>{/if}
        <button class="button" disabled={disabled} onclick={()=>{menu='';onVerify(r);}}>{tr('Проверить копию','Verify backup')}</button>
        <button class="button" disabled={disabled} onclick={()=>{menu='';onExport(r);}}>{tr('Копировать в другое хранилище','Copy to another storage')}</button>
        <button class="button" disabled={disabled} onclick={()=>{menu='';onDelete(r);}}>{tr('Удалить копию','Delete backup')}</button>
        <details><summary>{tr('Сведения о файле','File details')}</summary><code>{r.a.name}</code>{#if r.a.format}<small>RFF v{r.a.format.version||2} · {r.a.format.compression||''} {r.a.format.profile||''}</small>{/if}</details>
      </div>
    {/if}
  </div>
{/snippet}

{#snippet sourceStatus()}
  {#if remoteCatalogLoading||remoteProfileError||remoteSources.length}
    <div class="storage-summary" aria-label={tr('Хранилища','Storage')}>
      <span><BackupIcon name="drive" size={18}/><strong>{tr('На роутере','On router')}</strong><small>{rows.filter(r=>r.source==='local').length}</small></span>
      {#each remoteSources as src (src.source)}<span class:offline={src.failed}><BackupIcon name={src.failed?'alert':'drive'} size={18}/><strong>{src.name}</strong><small>{src.failed?tr('Недоступно','Unavailable'):rows.filter(r=>r.source===src.source).length}</small></span>{/each}
      {#if remoteCatalogLoading}<small role="status">{tr('Обновляем список NAS…','Refreshing NAS backups…')}</small>{/if}
      {#if remoteProfileError}<small role="status">{tr('Не удалось получить профили NAS.','Could not load NAS profiles.')}</small>{/if}
    </div>
  {/if}
{/snippet}

{#if mode==='overview'}
  <section class="hub" aria-label={tr('Обзор резервного копирования','Backup overview')}>
    <div class="summary-card">
      <span class="summary-icon" class:unavailable={!storageOK}><BackupIcon name={storageOK&&latest?'check':storageOK?'archive':'alert'} size={28}/></span>
      <div class="summary-info"><small>{tr('Последняя резервная копия','Latest backup')}</small>
        <h3>{!available?tr('Проверяем состояние','Checking status'):latest?date(latest.a.created_at,locale):remoteCatalogLoading?tr('Получаем список копий','Loading backups'):!storageOK||remoteProfileError||remoteSources.some(s=>s.failed)?tr('Список получен не полностью','Backup list incomplete'):tr('Создайте первую копию','Create your first backup')}</h3>
        <small>{latest?`${latest.full?tr('Полная копия приложений','Full application backup'):tr('Выборочная копия','Selected-data backup')} · ${size(latest.a.size)} · ${location(latest)}`:tr('Сохраните важные данные до сбоя.','Save important data before a failure.')}</small>
      </div>
      {#if latest&&latest.source==='local'}<button class="button" disabled={disabled} onclick={()=>onDownload(latest.a)}><BackupIcon name="download" size={17}/>{tr('Скачать на компьютер','Download to computer')}</button>{:else if latest}<button class="button" disabled={disabled} onclick={()=>onRemoteImport(latest)}>{tr('Импортировать','Import')}</button>{/if}
      <div class="summary-note"><BackupIcon name="shield" size={16}/><span>{tr('Храните копии на NAS или компьютере, отдельно от основного накопителя.','Keep backups on NAS or your computer, separate from the main drive.')}</span></div>
    </div>
    <div class="primary-actions">
      <button class="hub-action featured" disabled={disabled} onclick={onCreate}><span class="action-icon"><BackupIcon name="archive" size={26}/></span><span><strong>{tr('Создать копию','Create backup')}</strong><small>{tr('Сохранить все приложения или только нужные данные.','Save all applications or just the data you need.')}</small></span><BackupIcon name="chevron" size={18}/></button>
      <button class="hub-action" disabled={disabled} onclick={onRestore}><span class="action-icon"><BackupIcon name="restore" size={26}/></span><span><strong>{tr('Восстановить','Recover')}</strong><small>{tr('Выбрать копию и вернуть систему.','Choose a backup and restore the system.')}</small></span><BackupIcon name="chevron" size={18}/></button>
    </div>
    {@render sourceStatus()}
    <div class="list-heading"><h3>{tr('Последние копии','Recent backups')}</h3><button class="text-action" onclick={onAll}>{tr('Все копии','All backups')} <BackupIcon name="chevron" size={15}/></button></div>
    <div class="backup-list">{#each rows.slice(0,3) as r (r.id)}{@render archiveRow(r,true)}{:else}<div class="empty-state">{remoteCatalogLoading?tr('Получаем список с NAS…','Loading backups from NAS…'):remoteProfileError||remoteSources.some(s=>s.failed)?tr('Не удалось получить весь список.','Could not load the complete list.'):tr('Здесь появятся созданные копии.','Your backups will appear here.')}</div>{/each}</div>
  </section>
{:else}
  <section class="hub" aria-label={tr('Список резервных копий','Backup list')}>
    <div class="list-heading"><div><h3>{tr('Ваши резервные копии','Your backups')}</h3><small>{tr('Выберите копию или загрузите файл с компьютера.','Choose a backup or upload a file from your computer.')}</small></div><div class="toolbar-actions"><button class="button" disabled={uploadDisabled} onclick={onUpload}><BackupIcon name="upload" size={17}/>{tr('Загрузить копию','Upload backup')}</button><button class="button primary" disabled={disabled} onclick={onCreate}><BackupIcon name="plus" size={17}/>{tr('Создать копию','Create backup')}</button></div></div>
    {@render sourceStatus()}
    <div class="filters"><div class="filter-group" aria-label={tr('Тип копии','Backup type')}>{#each [['all',tr('Все','All')],['full',tr('Полные','Full')],['files',tr('Выборочные','Selected')]] as f}<button class="button" class:active={filter===f[0]} aria-pressed={filter===f[0]} onclick={()=>{filter=f[0];menu='';}}>{f[1]}</button>{/each}</div><input aria-label={tr('Поиск копий','Search backups')} placeholder={tr('Поиск по дате или имени','Search date or name')} bind:value={search}/><select aria-label={tr('Хранилище','Storage')} bind:value={sourceFilter}><option value="all">{tr('Все хранилища','All storage')}</option><option value="local">{tr('На роутере','On router')}</option>{#each remoteSources as src (src.source)}<option value={src.source}>{src.name}</option>{/each}</select></div>
    <div class="backup-list">{#each visible as r (r.id)}{@render archiveRow(r)}{:else}<div class="empty-state">{remoteCatalogLoading?tr('Получаем список с NAS…','Loading backups from NAS…'):remoteProfileError||remoteSources.some(s=>s.failed)?tr('Список неполный. Проверьте доступность хранилищ.','List incomplete. Check storage availability.'):rows.length?tr('Нет подходящих копий','No matching backups'):tr('Резервных копий пока нет','No backups yet')}</div>{/each}</div>
    <small>{tr('Восстановление файлов сначала проверяет копию. Действующие данные не заменяются автоматически.','File recovery checks the backup first. Live data is not replaced automatically.')}</small>
  </section>
{/if}

<style>
.hub{display:grid;gap:12px;min-width:0;color:var(--rf-text,var(--text,#eee))}.hub h3{margin:0;font-size:15px;line-height:1.35}.hub small{display:block;color:var(--rf-muted,var(--muted,#a0a9b0));font-size:12px;line-height:1.45;overflow-wrap:anywhere}.summary-card,.hub-action,.backup-list{border:1px solid var(--rf-border,#30353a);border-radius:var(--rf-radius-card,8px);background:var(--rf-surface,#17191c);min-width:0}.summary-card{display:grid;grid-template-columns:auto minmax(0,1fr) auto;gap:12px;align-items:center;padding:15px}.summary-icon,.action-icon,.archive-icon{display:grid;place-items:center;flex:none;color:var(--rf-accent,var(--accent,#69d84f))}.summary-icon{width:46px;height:46px;border-radius:10px;background:var(--rf-accent-soft,rgba(105,216,79,.09))}.summary-icon.unavailable{color:var(--warn,#d29922);background:transparent}.summary-info{display:grid;gap:3px;min-width:0}.summary-note{grid-column:1/-1;display:flex;align-items:flex-start;gap:8px;padding-top:10px;border-top:1px solid var(--rf-border,#30353a);font-size:12px;color:var(--rf-muted,#a0a9b0);line-height:1.4}.summary-note svg{flex:none}.primary-actions{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}.hub-action{color:inherit;display:grid;grid-template-columns:auto minmax(0,1fr) auto;gap:12px;align-items:center;padding:15px;text-align:left;cursor:pointer;min-height:74px;font:inherit}.hub-action strong{font-size:15px;font-weight:650;display:block;margin-bottom:4px}.hub-action.featured{border-color:var(--rf-accent-border,#497f3c);background:var(--rf-accent-soft,rgba(105,216,79,.08))}.hub-action:hover:not(:disabled){border-color:var(--rf-accent,#69d84f);background:var(--rf-hover,#23282b)}.hub-action:disabled{opacity:.55;cursor:not-allowed}.list-heading{display:flex;justify-content:space-between;align-items:center;flex-wrap:wrap;gap:8px;margin-top:3px}.list-heading>div:first-child{min-width:0}.text-action{display:inline-flex;align-items:center;gap:4px;background:none;border:0;color:var(--rf-accent,#69d84f);font:inherit;cursor:pointer;padding:7px 0}.backup-list{overflow:hidden}.backup-row{display:grid;grid-template-columns:28px minmax(0,1fr) auto auto;gap:10px;align-items:center;min-height:56px;padding:9px 12px;border-bottom:1px solid var(--rf-border,#30353a)}.backup-row:last-child{border-bottom:0}.archive-icon{color:var(--rf-muted,#a0a9b0)}.archive-name{display:grid;gap:3px;min-width:0}.archive-name strong{font-weight:600;font-size:13px;overflow-wrap:anywhere}.archive-name small{font-size:11px}.archive-size{font-size:12px;color:var(--rf-muted,#a0a9b0);white-space:nowrap;font-variant-numeric:tabular-nums}.archive-actions,.toolbar-actions,.filters,.filter-group{display:flex;align-items:center;gap:6px;flex-wrap:wrap}.archive-actions{justify-content:flex-end}.hub .button{min-height:34px;padding:6px 10px;white-space:normal;line-height:1.25}.icon-action{min-width:34px;padding:6px!important}.archive-menu{grid-column:2/-1;display:flex;align-items:center;gap:6px;flex-wrap:wrap;padding:6px 0}.archive-menu details{flex-basis:100%;font-size:12px;color:var(--rf-muted,#a0a9b0)}.archive-menu code{display:block;overflow-wrap:anywhere;padding-top:6px}.filters{justify-content:space-between}.filters input{flex:1 1 180px;max-width:320px;width:100%;min-width:0;padding:8px 10px;border:1px solid var(--rf-border,#30353a);border-radius:5px;background:var(--rf-surface-2,#1b1e22);color:inherit;font:inherit}.empty-state{text-align:center;padding:24px;color:var(--rf-muted,#a0a9b0)}.hub button:focus-visible,.hub input:focus-visible{outline:2px solid var(--rf-accent,#69d84f);outline-offset:2px}
@media(max-width:700px){.summary-card{grid-template-columns:auto minmax(0,1fr)}.summary-card>.button{grid-column:1/-1;justify-self:start}.primary-actions{grid-template-columns:1fr}.backup-row{grid-template-columns:25px minmax(0,1fr) auto;gap:7px;padding:10px}.archive-actions{grid-column:2/-1;justify-content:flex-start}.archive-menu{grid-column:2/-1}.hub-action{padding:12px;gap:9px}.filters input{max-width:none}.toolbar-actions{width:100%}.toolbar-actions>.button{flex:1}.summary-note{font-size:11px}}
  .storage-summary{display:flex;align-items:center;gap:8px;flex-wrap:wrap}.storage-summary>span{display:flex;align-items:center;gap:8px;padding:8px 11px;border:1px solid var(--rf-border,#30353a);border-radius:8px;min-width:0}.storage-summary strong{font-size:12px;overflow-wrap:anywhere}.storage-summary :global(svg){color:var(--rf-accent,#69d84f);flex:none}.storage-summary .offline :global(svg){color:var(--warn,#d29922)}.filters select{max-width:100%;min-width:140px;padding:8px 10px;border:1px solid var(--rf-border,#30353a);border-radius:5px;background:var(--rf-surface-2,#1b1e22);color:inherit;font:inherit}.archive-actions>.button{font-size:12px}
</style>
