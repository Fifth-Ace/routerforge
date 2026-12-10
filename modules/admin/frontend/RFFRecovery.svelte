<script>
  import {onDestroy} from 'svelte';

  export let locale='ru';
  const base='/api/modules/admin/files/universal-backup/';
  $: tr=locale==='ru'?((ru,en)=>ru):((ru,en)=>en);
  let file=null, archive='', digest='', key='', mount='', phase='new', targets=[], preview=null;
  let kind='', busy=false, error='', detail='', destination='', showExisting=false, encrypted=true;
  let alive=true, upload=null, activeJobId='', progressEntries=0, progressBytes=0;
  $: validKey=/^[a-fA-F0-9]{64}$/.test(key);
  $: existing=/^[a-f0-9]{32}$/.test(archive);
  $: needKey=encrypted||phase!=='uploaded';
  onDestroy(()=>{alive=false;upload?.abort();key='';});

  async function request(route,body,options={}){
    const json=body===undefined?{}:{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)};
    const reply=await fetch(base+route,{credentials:'same-origin',cache:'no-store',redirect:'error',...json,...options});
    const result=await reply.json();
    if(!reply.ok)throw Error(result.error||'RFF_RECOVERY_UNAVAILABLE');
    return result;
  }

  function fail(e){
    detail=e.message||String(e);
    const messages={
      BACKUP_INVALID_KEY_OR_ENCRYPTED_ARCHIVE:tr('Ключ не подходит или копия повреждена.','The key is wrong or the backup is damaged.'),
      RFF_RECOVERY_SAFETY_CHECK_FAILED:tr('Проверка безопасности не прошла. Проверьте копию и выбранный накопитель.','A safety check failed. Check the backup and selected drive.'),
      FULL_BACKUP_INSUFFICIENT_FREE_SPACE:tr('На накопителе недостаточно места.','There is not enough space on the drive.'),
      BACKUP_BUSY:tr('Дождитесь окончания текущей операции.','Wait for the current operation to finish.'),
      BACKUP_CANCELLED:tr('Операция отменена.','Operation cancelled.'),
    };
    error=messages[detail]||tr('Операция недоступна. Проверьте отдельное хранилище для загрузок и технические сведения.','The operation is unavailable. Check the separate upload storage and technical details.');
  }

  async function perform(action,work){
    if(busy)return;
    busy=true;kind=action;error='';detail='';activeJobId='';progressEntries=0;progressBytes=0;
    try{await work();}catch(e){if(alive)fail(e);}
    finally{if(alive){busy=false;kind='';}}
  }

  function select(event){
    file=event.currentTarget.files?.[0]||null;
    archive='';digest='';key='';mount='';preview=null;targets=[];destination='';phase='new';encrypted=true;
  }

  async function loadFile(){
    if(!file)return;
    await perform('upload',async()=>{
      upload=new AbortController();
      try{
        const result=await request('upload',undefined,{
          method:'POST',headers:{'Content-Type':'application/octet-stream',
            'X-RouterForge-Backup-Upload':'IMPORT_BACKUP_UPLOAD','X-RouterForge-Backup-Format':'recovery-rff'},
          body:file,signal:upload.signal,
        });
        if(!alive)return;
        archive=result.id;encrypted=result.worker_format.encrypted;phase='uploaded';file=null;
      }finally{upload=null;}
    });
  }

  async function job(op,body){
    const accepted=await request('rff-'+op,body);
    activeJobId=accepted.id;
    try{
      while(alive){
        const result=await request('rff-job');
        if(result.job?.id!==accepted.id)throw Error('RFF_RECOVERY_STATUS_CHANGED');
        progressEntries=result.job.entries||0;
        progressBytes=result.job.bytes||0;
        if(!result.busy){
          if(result.job.error)throw Error(result.job.error);
          return result.job;
        }
        await new Promise(resolve=>setTimeout(resolve,750));
      }
      return null;
    }finally{
      if(activeJobId===accepted.id)activeJobId='';
    }
  }

  async function verify(){
    await perform('verify',async()=>{
      const verified=await job('verify',{archive,key});
      if(!alive||!verified)return;
      digest=verified.worker.Archive.sha256;
      encrypted=verified.worker.Archive.format.encrypted;
      preview=verified.full_preview;
      phase='archive_verified';
      const listed=await job('targets',{archive});
      if(alive&&listed)targets=listed.worker_targets||[];
    });
  }

  function changeMount(){phase='archive_verified';destination='';}
  async function transition(op){
    const mutation=['stage','promote','resume','rollback'].includes(op);
    if(mutation&&!window.confirm(tr('Подтвердите операцию на выбранном отдельном накопителе.','Confirm this operation on the selected separate drive.')))return;
    await perform(op,async()=>{
      const result=await job(op,{archive,mount,digest,key,...(mutation?{confirm:true}:{})});
      if(!alive||!result)return;
      phase=result.worker.State;
      destination=result.worker.Destination||'';
    });
  }

  async function cancel(){
    try{
      if(upload)upload.abort();
      else if(activeJobId)await request('cancel',{confirm:'CANCEL_BACKUP',id:activeJobId});
    }catch(e){if(alive)fail(e);}
  }
</script>

<section class="choice rff-worker">
  <strong>{tr('Восстановить Entware','Recover Entware')}</strong>
  <p>{tr('Копия будет подготовлена в отдельном каталоге на выбранном накопителе. Текущая установка продолжит работать.','The backup is prepared in a separate directory on the selected drive. The current installation keeps running.')}</p>
  <label>{tr('Выбрать резервную копию','Choose a backup')}<input type="file" accept=".rff" disabled={busy} onchange={select}/></label>
  {#if file}<button class="button" disabled={busy} onclick={loadFile}>{tr('Загрузить копию','Upload backup')}</button>{/if}
  {#if phase==='new'}
    <button class="button" disabled={busy} onclick={()=>showExisting=!showExisting}>{tr('Открыть ранее начатое восстановление','Open a previous recovery')}</button>
    {#if showExisting}<label>{tr('Номер восстановления','Recovery reference')}<input bind:value={archive} maxlength="32" disabled={busy}/></label>{/if}
  {/if}
  {#if existing}
    {#if phase==='new'||needKey}
      <label>{encrypted?tr('Ключ восстановления','Recovery key'):tr('Ключ операции (64 шестнадцатеричных символа)','Transaction key (64 hex characters)')}<input type="password" maxlength="64" autocomplete="off" bind:value={key} disabled={busy}/></label>
      {#if !encrypted}<small>{tr('Для открытой копии сохраните отдельный случайный ключ операции. Он потребуется для продолжения и отката.','For an unencrypted backup, keep a separate random transaction key. It is required to resume or roll back.')}</small>{/if}
    {/if}
    {#if phase==='new'||phase==='uploaded'}<button class="button" disabled={busy||(encrypted&&!validKey)} onclick={verify}>{tr('Проверить копию','Verify backup')}</button>{/if}
  {/if}
  {#if digest}
    <label>{tr('Выбрать накопитель','Choose a drive')}<select bind:value={mount} disabled={busy} onchange={changeMount}><option value="">—</option>{#each targets as target (target.id)}<option value={target.id}>{target.label}</option>{/each}</select></label>
    {#if !targets.length}<small>{tr('Подходящие независимые накопители не обнаружены.','No eligible independent drives were found.')}</small>{/if}
    {#if mount&&phase==='archive_verified'}
      <button class="button" disabled={busy||!validKey} onclick={()=>transition('preflight')}>{tr('Проверить накопитель','Check drive')}</button>
      <button class="button" disabled={busy||!validKey} onclick={()=>transition('status')}>{tr('Проверить состояние восстановления','Check recovery status')}</button>
    {/if}
    {#if preview&&phase==='target_verified'}
      <strong>{tr('Предпросмотр','Preview')} · {preview.Total}</strong>
      <details><summary>{tr('Показать файлы и исключения','Show files and exclusions')}</summary><ul>{#each preview.Sample as row}<li>{row.Path} {row.Kind==='excluded'?tr('(исключено)','(excluded)'):''}</li>{/each}</ul></details>
      <button class="button primary" disabled={busy||!validKey} onclick={()=>transition('stage')}>{tr('Подготовить восстановление','Prepare recovery')}</button>
    {/if}
    {#if phase==='staged'}<p>{tr('Файлы проверены и подготовлены.','The files are verified and staged.')}</p><button class="button" disabled={busy||!validKey} onclick={()=>transition('promote')}>{tr('Завершить подготовку','Finish preparation')}</button>{/if}
    {#if phase==='restored'}<p>{tr('Каталог готов для проверки. Система не запущена из этого каталога.','The directory is ready for inspection. The system has not been started from it.')}</p><button class="button" disabled={busy||!validKey} onclick={()=>transition('rollback')}>{tr('Отменить восстановление','Roll back recovery')}</button>{/if}
    {#if phase==='rolled_back'}<p>{tr('Файлы возвращены в закрытый каталог.','The files were returned to private staging.')}</p>{/if}
    {#if ['promotion_pending','rollback_pending','staged','restored'].includes(phase)}
      <button class="button" disabled={busy||!mount||!validKey} onclick={()=>transition('resume')}>{tr('Продолжить','Resume')}</button>
    {/if}
  {/if}
  {#if busy}<small role="status">{tr('Операция выполняется…','Operation in progress…')}</small>{#if progressEntries>0||progressBytes>0}<small>{tr('Обработано объектов','Processed entries')}: {progressEntries} | {tr('Объём','Bytes')}: {progressBytes} B</small>{/if}<button class="button" disabled={!upload&&!activeJobId} onclick={cancel}>{tr('Остановить операцию','Stop operation')}</button>{/if}
  {#if error}<p role="alert">{error}</p>{/if}
  {#if archive||detail}<details><summary>{tr('Технические сведения','Technical details')}</summary>{#if archive}<small>{tr('Номер восстановления','Recovery reference')}: <code>{archive}</code></small>{/if}{#if destination}<small>{tr('Каталог','Directory')}: <code>{destination}</code></small>{/if}{#if detail}<code>{detail}</code>{/if}</details>{/if}
</section>

<style>
  .rff-worker{display:grid;gap:.75rem;min-width:0}
  label{display:grid;gap:.25rem;min-width:0}
  input,select{min-width:0;max-width:100%}
  button{justify-self:start;max-width:100%}
  li,code{overflow-wrap:anywhere}
  ul{max-height:16rem;overflow:auto}
</style>
