<script>
  import {onDestroy} from 'svelte';
  import BackupIcon from './BackupIcon.svelte';

  export let locale='ru';
  const base='/api/modules/admin/files/universal-backup/';
  $: tr=locale==='ru'?((ru,en)=>ru):((ru,en)=>en);
  let file=null, archive='', digest='', key='', mount='', phase='new', targets=[], preview=null;
  let kind='', busy=false, error='', detail='', destination='', showExisting=false, encrypted=true;
  let alive=true, upload=null, activeJobId='', progressEntries=0, progressBytes=0, uploadBytes=0, uploadTotal=0;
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
    error='';detail='';
    archive='';digest='';key='';mount='';preview=null;targets=[];destination='';phase='new';encrypted=true;
  }

  async function loadFile(){
    if(!file)return;
    await perform('upload',async()=>{
      uploadBytes=0;
      uploadTotal=file.size;
      try{
        const result=await new Promise((resolve,reject)=>{
          const xhr=new XMLHttpRequest();
          upload=xhr;
          xhr.open('POST',base+'upload');
          xhr.responseType='json';
          xhr.setRequestHeader('Content-Type','application/octet-stream');
          xhr.setRequestHeader('X-RouterForge-Backup-Upload','IMPORT_BACKUP_UPLOAD');
          xhr.setRequestHeader('X-RouterForge-Backup-Format','recovery-rff');
          xhr.upload.onprogress=event=>{if(alive)uploadBytes=Math.min(event.loaded,uploadTotal);};
          xhr.onload=()=>{
            if(xhr.status>=200&&xhr.status<300&&xhr.response?.worker_format)resolve(xhr.response);
            else reject(Error(xhr.response?.error||'RFF_RECOVERY_UNAVAILABLE'));
          };
          xhr.onerror=()=>reject(Error('RFF_RECOVERY_UNAVAILABLE'));
          xhr.onabort=()=>reject(Error('BACKUP_CANCELLED'));
          xhr.send(file);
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
  export let operationBusy=false;
  $: operationBusy=busy;
  $: step=['new','uploaded'].includes(phase)?1:phase==='archive_verified'?2:['restored','rolled_back'].includes(phase)?4:3;
  function actionName(action,t){return ({upload:t('Загрузка копии','Uploading backup'),verify:t('Проверка резервной копии','Verifying backup'),targets:t('Поиск накопителей','Finding drives'),preflight:t('Проверка накопителя','Checking drive'),status:t('Чтение состояния восстановления','Reading recovery status'),stage:t('Подготовка и проверка данных','Preparing and verifying data'),promote:t('Завершение подготовки','Finishing preparation'),resume:t('Продолжение восстановления','Resuming recovery'),rollback:t('Отмена подготовки','Reversing preparation')})[action]||t('Операция выполняется','Operation running');}
  function generateTransactionKey(){if(busy)return;if(!globalThis.crypto?.getRandomValues){error=tr('Генератор ключей недоступен.','Key generator unavailable.');return;}key=Array.from(crypto.getRandomValues(new Uint8Array(32)),v=>v.toString(16).padStart(2,'0')).join('');}
  function saveTransactionKey(){if(!validKey)return;const url=URL.createObjectURL(new Blob([key+'\n'],{type:'text/plain;charset=utf-8'}));const a=document.createElement('a');a.href=url;a.download='routerforge-recovery-key.txt';document.body.append(a);a.click();a.remove();setTimeout(()=>URL.revokeObjectURL(url),1000);}
  async function readKey(event){const f=event.currentTarget.files?.[0];if(!f||busy)return;const id=archive;try{if(f.size>66)throw Error('INVALID_KEY');const value=(await f.text()).trim();if(!alive||id!==archive||busy)return;if(!/^[a-fA-F0-9]{64}$/.test(value))throw Error('INVALID_KEY');key=value;error='';}catch{if(alive&&id===archive){key='';error=tr('Не удалось прочитать ключ восстановления.','Could not read the recovery key.');}}}
  async function refreshTargets(){if(!digest)return;await perform('targets',async()=>{const result=await job('targets',{archive});if(alive&&result)targets=result.worker_targets||[];});}

</script>

<section class="rff-worker" data-testid="recovery-flow">
  <div class="rff-head"><BackupIcon name="restore" size={28}/><div><h3>{tr('Подготовка восстановления системы','Prepare system recovery')}</h3><small>{tr('Данные будут проверены и подготовлены на отдельном накопителе. Текущая установка не меняется.','Data is checked and prepared on a separate drive. Your current installation is not changed.')}</small></div></div>
  <div class="rff-steps">{#each [tr('Выбрать копию','Choose backup'),tr('Накопитель','Choose drive'),tr('Подготовить','Prepare'),tr('Результат','Result')] as label,i}<div class:current={step===i+1} class:passed={step>i+1}>{i+1}. {label}</div>{/each}</div>
  {#if step===1}
    <h4>{tr('Выберите резервную копию с компьютера','Choose a backup from your computer')}</h4>
    {#if phase==='new'}
      <label class="rff-field">{tr('Файл резервной копии','Backup file')}<input type="file" accept=".rff" disabled={busy} onchange={select}/></label>
      {#if file}<button class="button primary" disabled={busy} onclick={loadFile}><BackupIcon name="upload" size={16}/>{tr('Загрузить копию','Upload backup')}</button>{/if}
      <details><summary>{tr('Продолжить ранее начатое восстановление','Continue an existing recovery')}</summary><label class="rff-field">{tr('Сохранённый номер восстановления','Saved recovery reference')}<input bind:value={archive} maxlength="32" disabled={busy}/></label></details>
    {/if}
    {#if existing}
      {#if encrypted||phase==='new'}<label class="rff-field">{tr('Ключ восстановления','Recovery key')}<input type="file" accept=".txt" disabled={busy} onchange={readKey}/></label><details><summary>{tr('Ввести ключ вручную','Enter key manually')}</summary><input aria-label={tr('Ключ восстановления','Recovery key')} type="password" maxlength="64" autocomplete="off" bind:value={key} disabled={busy}/></details>{#if validKey}<small>{tr('Ключ загружен','Key loaded')}</small>{/if}{:else}<small>{tr('Копия без шифрования. Для проверки ключ не требуется.','Unencrypted backup. No key is required for verification.')}</small>{/if}
      <button class="button primary" disabled={busy||((encrypted||phase==='new')&&!validKey)} onclick={verify}>{tr('Проверить копию','Verify backup')}</button>
    {/if}
    <details><summary>{tr('Как подготовить хранилище для загрузки?','How do I prepare upload storage?')}</summary><small>{tr('Для текущей версии загрузочное хранилище должно быть на физически отдельном накопителе от рабочей системы и цели восстановления. Оно настраивается администратором.','This version requires upload storage on a physical drive separate from the running system and the recovery target. An administrator configures it.')}</small></details>
  {:else if step===2}
    <div class="rff-note"><BackupIcon name="check" size={20}/><span><strong>{tr('Резервная копия проверена','Backup verified')}</strong><small>{tr('Выберите свободный накопитель, на котором будут подготовлены данные.','Select a free drive on which to prepare the data.')}</small></span></div>
    {#if !encrypted}
      <div class="rff-note"><BackupIcon name="lock" size={20}/><span><strong>{tr('Ключ продолжения восстановления','Recovery continuation key')}</strong><small>{tr('Для незашифрованной копии нужен отдельный ключ операции. Сохраните его для продолжения или отмены.','An unencrypted backup needs a separate transaction key. Save it for resuming or reversing recovery.')}</small></span></div>
      <div class="rff-actions"><button class="button" disabled={busy} onclick={generateTransactionKey}>{tr('Создать ключ','Generate key')}</button><button class="button" disabled={busy||!validKey} onclick={saveTransactionKey}>{tr('Скачать ключ','Download key')}</button></div>
      <details><summary>{tr('У меня уже есть ключ','I already have a key')}</summary><label class="rff-field">{tr('Файл ключа','Key file')}<input type="file" accept=".txt" disabled={busy} onchange={readKey}/></label><input aria-label={tr('Ключ операции','Transaction key')} type="password" maxlength="64" autocomplete="off" bind:value={key} disabled={busy}/></details>
    {/if}
    <label class="rff-field">{tr('Накопитель для восстановления','Recovery drive')}<select bind:value={mount} disabled={busy} onchange={changeMount}><option value="">{tr('Выберите накопитель','Select a drive')}</option>{#each targets as target (target.id)}<option value={target.id}>{target.label}</option>{/each}</select></label>
    {#if !targets.length}<p class="rff-warning">{tr('Подходящие накопители не найдены. Нужен отдельный подготовленный пустой накопитель, который не используется системой или загрузкой копии.','No eligible drives were found. A separate prepared empty drive is required, not used by the system or archive upload.')}</p><button class="button" disabled={busy} onclick={refreshTargets}>{tr('Проверить накопители снова','Check drives again')}</button>{/if}
    {#if mount}<div class="rff-actions"><button class="button primary" disabled={busy||!validKey} onclick={()=>transition('preflight')}>{tr('Проверить накопитель','Check drive')}</button><button class="button" disabled={busy||!validKey} onclick={()=>transition('status')}>{tr('Открыть ранее начатую операцию','Open existing operation')}</button></div>{/if}
  {:else if step===3}
    {#if phase==='target_verified'}<div class="rff-note"><BackupIcon name="check" size={20}/><span><strong>{tr('Копия и накопитель готовы','Backup and drive are ready')}</strong><small>{preview?.Total||0} {tr('записей в архиве','archive entries')}</small></span></div>
    {#if preview}<details><summary>{tr('Содержимое и исключения','Contents and exclusions')}</summary><ul>{#each preview.Sample as row}<li>{row.Path} {row.Kind==='excluded'?tr('(исключено)','(excluded)'):''}</li>{/each}</ul></details>{/if}
    <p>{tr('Начните подготовку данных. Действующие приложения не будут остановлены или заменены.','Start preparing the data. Running applications will not be stopped or replaced.')}</p><div class="rff-actions"><button class="button" disabled={busy} onclick={changeMount}>{tr('Назад','Back')}</button><button class="button primary" disabled={busy||!validKey} onclick={()=>transition('stage')}>{tr('Подготовить данные','Prepare data')}</button></div>
    {:else if phase==='staged'}<div class="rff-note"><BackupIcon name="check" size={20}/><span><strong>{tr('Данные подготовлены и проверены','Data prepared and verified')}</strong><small>{tr('Откройте готовую копию на выбранном накопителе.','Make the prepared copy available on the selected drive.')}</small></span></div><button class="button primary" disabled={busy||!validKey} onclick={()=>transition('promote')}>{tr('Завершить подготовку','Finish preparation')}</button>
    {:else}<p class="rff-warning">{tr('Предыдущая операция не завершена. Продолжите её с сохранённым ключом.','The previous operation is incomplete. Resume it using your saved key.')}</p><button class="button primary" disabled={busy||!mount||!validKey} onclick={()=>transition('resume')}>{tr('Продолжить','Resume')}</button>{/if}
  {:else}
    <div class="rff-note"><BackupIcon name="check" size={24}/><span><strong>{phase==='rolled_back'?tr('Подготовка отменена','Preparation reversed'):tr('Данные готовы к проверке','Data ready for inspection')}</strong><small>{phase==='rolled_back'?tr('Данные возвращены в закрытый каталог.','Data returned to private staging.'):tr('Данные подготовлены на выбранном накопителе. Работающая система не заменена.','Data is prepared on the selected drive. The running system has not been replaced.')}</small></span></div>
    {#if phase==='restored'}<p class="rff-warning">{tr('Автоматический запуск восстановленной системы пока не поддерживается.','Automatic activation of the restored system is not supported yet.')}</p><button class="button" disabled={busy||!validKey} onclick={()=>transition('rollback')}>{tr('Отменить подготовку','Reverse preparation')}</button>{/if}
  {/if}
  {#if busy}<div class="rff-progress" role="status"><strong>{actionName(kind,tr)}</strong>{#if kind==='upload' && uploadBytes<uploadTotal}<progress max={uploadTotal} value={uploadBytes} aria-label={tr('Загрузка копии','Uploading backup')}></progress><small>{(uploadBytes/1048576).toFixed(1)} / {(uploadTotal/1048576).toFixed(1)} MiB</small>{:else}<progress aria-label={tr('Операция выполняется','Operation running')}></progress>{#if kind==='upload'}<small>{tr('Сервер завершает приём файла','The server is finishing the upload')}</small>{/if}{/if}{#if progressEntries>0||progressBytes>0}<small>{tr('Обработано объектов','Processed entries')}: {progressEntries} · {(progressBytes/1048576).toFixed(1)} MiB</small>{/if}<button class="button" disabled={!upload&&!activeJobId} onclick={cancel}>{tr('Остановить операцию','Stop operation')}</button></div>{/if}
  {#if error}<p class="rff-warning" role="alert">{error}</p>{/if}
  {#if archive||detail}<details><summary>{tr('Технические сведения','Technical details')}</summary>{#if archive}<small>{tr('Номер восстановления','Recovery reference')}: <code>{archive}</code></small>{/if}{#if destination}<small>{tr('Каталог','Directory')}: <code>{destination}</code></small>{/if}{#if detail}<code>{detail}</code>{/if}</details>{/if}
</section>
<style>
.rff-worker{display:grid;gap:14px;min-width:0;width:100%;max-width:920px;margin:0 auto;padding:16px;border:1px solid var(--rf-border,#30353a);border-radius:8px}.rff-head,.rff-note{display:grid;grid-template-columns:auto minmax(0,1fr);align-items:center;gap:12px}.rff-head{padding-bottom:12px;border-bottom:1px solid var(--rf-border,#30353a)}.rff-head h3,.rff-worker h4{margin:0;font-size:16px}.rff-head small,.rff-note small{display:block;line-height:1.45;margin-top:3px;color:var(--rf-muted,#a0a9b0)}.rff-steps{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:7px}.rff-steps>div{border-bottom:3px solid var(--rf-border,#30353a);padding:7px 0;font-size:12px;color:var(--rf-muted,#a0a9b0);overflow-wrap:anywhere}.rff-steps>.current,.rff-steps>.passed{border-color:var(--rf-accent,#69d84f)}.rff-steps>.current{color:var(--rf-accent,#69d84f);font-weight:600}.rff-note,.rff-progress,details{padding:12px;border:1px solid var(--rf-border,#30353a);border-radius:8px}.rff-note,.rff-progress{background:var(--rf-surface-2,#1b1e22)}.rff-note svg,.rff-head svg{color:var(--rf-accent,#69d84f)}.rff-field,.rff-progress{display:grid;gap:8px;min-width:0}.rff-worker input,.rff-worker select{width:100%;min-width:0;max-width:100%;padding:8px;height:auto;box-sizing:border-box}.rff-worker p{margin:0;line-height:1.45}.rff-actions{display:flex;gap:8px;flex-wrap:wrap;align-items:center}.rff-worker .button{justify-self:start;max-width:100%;min-height:36px;padding:8px 12px;white-space:normal;line-height:1.35}.rff-warning{border-left:2px solid var(--warn,#d29922);padding:8px 12px;background:var(--rf-surface-2,#1b1e22);border-radius:3px}.rff-progress progress{width:100%;accent-color:var(--rf-accent,#69d84f)}.rff-worker code,.rff-worker li{overflow-wrap:anywhere}.rff-worker ul{max-height:14rem;overflow:auto}summary{cursor:pointer}details>*+*{margin-top:8px}.rff-worker small{font-size:12px;line-height:1.45;color:var(--rf-muted,#a0a9b0)}.rff-worker button:focus-visible,.rff-worker input:focus-visible{outline:2px solid var(--rf-accent,#69d84f);outline-offset:2px}@media(max-width:520px){.rff-worker{padding:11px}.rff-steps{grid-template-columns:repeat(2,minmax(0,1fr))}}
</style>
