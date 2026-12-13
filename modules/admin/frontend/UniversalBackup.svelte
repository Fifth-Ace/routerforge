<script>
  import BackupStorageProfiles from './BackupStorageProfiles.svelte';
  import { onMount, onDestroy } from 'svelte';
  import BackupSchedules from './BackupSchedules.svelte';
  import RFFRecovery from './RFFRecovery.svelte';
  import BackupHub from './BackupHub.svelte';
  import BackupIcon from './BackupIcon.svelte';
  import BackupOperationProgress from './BackupOperationProgress.svelte';
  import { isRecoveryResult, shouldOpenRecovery } from './backup-progress.mjs';
  import { libraryRows, archiveSourceResults } from './backup-library.mjs';
  import { getCatalog, getAdminFiles } from '$lib/api.js';
  import { backupPath, detectedApps, mergeBackupPaths } from './backup-catalog.mjs';
  import { markUnauthorized } from '$lib/stores/auth.js';
  export let locale = 'ru';
  export let operationBusy = false;
  export let active = true;
  export let onOpenTools = () => {};
  export let toolsDisabled = false;
  let sourceMode = '';
  let wizardStep=1, recoveryBusy=false;
  let remoteSources=[], remoteCatalogLoading=false, remoteProfileError=false, catalogGeneration=0, remoteCatalogKey='';
  $: archiveRows=libraryRows(fullArchives,archives,remoteSources);
  function openBackupRow(r){if(r.source!=='local'){if(r.full)openSystemRestore(r.a,r.source);else openRemoteImport(r);return;}if(r.full)openSystemRestore(r.a);else openArchive(r.a,'inspect');}
  function openRemoteImport(r){
    if(disabled||r.source==='local')return;
    openImport();importMode='external';mountId=r.source;
    const source=r.source;
    void run(async()=>{
      const rows=await req('external-archives?'+new URLSearchParams(destination(source)));
      if(!alive||!importing||mountId!==source)return;
      externalRows=Array.isArray(rows)?rows:[];
      if(externalRows.some(a=>a.name===r.a.name)){importName=r.a.name;externalEncrypted=r.a.format?.encrypted!==false;}
      else throw Error(tr('Копия больше не найдена в хранилище.','Backup is no longer present in storage.'));
    });
  }
  function verifyBackupRow(r){if(r.full)openFullRestore(r.a);else openArchive(r.a,'verify');}
  function deleteBackupRow(r){if(r.full)void fullDelete(r.a);else void remove(r.a);}
  function wizardBack(){if(busy||loading)return;clearFeedback();if(wizardStep===2){reset();clearKey();fullAck=false;sourceMode='';picker=false;wizardStep=1;}else if(wizardStep>2){wizardStep--;fullAck=false;}}

  let nativeProfiles=[];
  function destination(id){return id.startsWith('nas:')?{storage_profile_id:id.slice(4)}:{mount_id:id};}
  async function readRemoteCatalog(source){
    const controller=new AbortController();const timeout=setTimeout(()=>controller.abort(),30000);
    try{
      const response=await fetch(base+'external-archives?'+new URLSearchParams(destination(source)),{credentials:'same-origin',cache:'no-store',redirect:'error',signal:controller.signal});
      if(response.status===401)markUnauthorized();
      if(!response.ok)throw Error('BACKUP_REMOTE_LIST_FAILED');
      return await response.json();
    }finally{clearTimeout(timeout);}
  }
  async function refreshRemoteCatalog(profiles){
    const identity=JSON.stringify(profiles.map(p=>[p.id,p.name]));
    if(remoteCatalogLoading&&remoteCatalogKey===identity)return;
    remoteCatalogKey=identity;
    const generation=++catalogGeneration;
    remoteCatalogLoading=profiles.length>0;
    // Results are per storage. An offline NAS must not hide another NAS or local copies.
    const results=await Promise.allSettled(profiles.map(p=>readRemoteCatalog('nas:'+p.id)));
    if(!alive||generation!==catalogGeneration)return;
    remoteSources=archiveSourceResults(profiles,results);remoteCatalogLoading=false;
  }
  async function loadNativeProfiles(){
    try{const r=await req('storage-profiles');if(!alive)return;nativeProfiles=(r.profiles||[]).filter(p=>p.kind==='smb-native');remoteProfileError=false;if(mountId.startsWith('nas:')&&!nativeProfiles.some(p=>'nas:'+p.id===mountId))mountId='';void refreshRemoteCatalog(nativeProfiles);}
    catch{if(alive){++catalogGeneration;remoteProfileError=true;remoteCatalogLoading=false;remoteSources=[];}}
  }
  let fullDestination='', fullRemoteOnly=false, fullExporting=false;
  let fullArchives=[], fullAvailable=false, fullStorageError=false, fullAck=false, fullSelected=null, fullEncrypt=true, fullProfile='balanced', fullVerifyEncrypted=true, uploadFormat=null, localImportEncrypted=false;
  let ticks = 0;
  $: latestArchive = [...archives,...fullArchives].sort((a,b)=>Date.parse(b.created_at)-Date.parse(a.created_at))[0];
  $: sameMounts = mounts.filter(m=>m.same_filesystem===true);
  $: otherMounts = mounts.filter(m=>m.same_filesystem!==true);
  $: selectedMountSame = mounts.some(m=>m.id===mountId&&m.same_filesystem===true);
  $: if(!active) { key=''; showKey=false; }
  let view='overview', wizard=false, appSearch='', packageSearch='', catalog=null, catalogError='';
  let selectedApps=[], hints=[], omissions=0, picker=false, folder='/opt', entries=[], selectedArchive=null, archiveAction='';
  $: apps=detectedApps(catalog,packages);
  $: filteredApps=apps.filter(a=>`${a.name} ${a.packages.join(' ')}`.toLowerCase().includes(appSearch.toLowerCase()));
  $: filteredPackages=packages.filter(p=>p.name.toLowerCase().includes(packageSearch.toLowerCase())).slice(0,100);
  $: operationBusy=busy||loading||recoveryBusy;
  $: validPaths=paths.length>0&&paths.length<=64&&paths.every(backupPath);
  const base='/api/modules/admin/files/universal-backup/';
  let tr; $: tr=locale==='ru'?((ru,en)=>ru):((ru,en)=>en);
  let profiles=[], presets=[], packages=[], archives=[], job={}, busy=false, loading=false, available=false;
  let name='', profileId='', pathText='', packageName='', error='', notice='', storageError='', packageState='', alive=true, timer;
  let controller;
  let migrationID='', migrationRows=[], migrationOffset=0, migrationTotal=0;
  async function loadMigration(offset=0){if(job.kind!=='inspect'||busy||!job.result||!job.migration)return;await run(async()=>{const id=job.id;const r=await req('migration?'+new URLSearchParams({id,offset:String(offset)}));if(!alive||job.id!==id)return;migrationID=id;migrationRows=r.rows||[];migrationOffset=r.offset;migrationTotal=r.total;});}
  async function downloadMigration(){if(job.kind!=='inspect'||busy||!job.result||!job.migration)return;await run(async()=>{
    const id=job.id, archive=job.result.archive.name, sha256=job.result.sha256, summary=job.migration;let rows=[],total=null;
    for(let offset=0;;offset+=100){const p=await req('migration?'+new URLSearchParams({id,offset:String(offset)}));if(!alive||job.id!==id)return;if(!Number.isInteger(p.total)||p.total<0||p.total>2048||p.offset!==offset||!Array.isArray(p.rows)||p.rows.length!==Math.min(100,p.total-offset)||(total!==null&&p.total!==total))throw Error('BACKUP_PREVIEW_EXPIRED');total=p.total;rows.push(...p.rows);if(rows.length===total)break;}
    const url=URL.createObjectURL(new Blob([JSON.stringify({schema:1,archive,sha256,summary,rows},null,2)],{type:'application/json'}));const a=document.createElement('a');a.href=url;a.download='routerforge-migration.json';document.body.append(a);a.click();a.remove();setTimeout(()=>URL.revokeObjectURL(url),1000);
  });}
  function migrationState(state){return ({matched:tr('Версия и архитектура совпадают','Version and architecture match'),missing:tr('Нет на целевом Entware','Missing on target Entware'),version_different:tr('Другая версия','Different version'),architecture_different:tr('Другая архитектура пакета','Different package architecture'),architecture_unknown:tr('Архитектура неизвестна','Unknown architecture'),unknown:tr('Сравнение недоступно','Comparison unavailable'),target_only:tr('Только на целевом Entware','Target only')})[state]||state;}
  let scheduleProfile = "", creatingScheduleProfile = false;
  $: validSources=validPaths;
  let key='', showKey=false, encrypted=true, mounts=[], mountId='', mountsError='';
  let applyJournals=[], applyJournalsError=false, recoveryStages=[], recoveryStagesError=false, stageName='', quiescent=false;
  let uploadFile=null, uploadXHR=null, uploadLoaded=0, uploadTotal=0, uploading=false;
  const maxUploadBytes=2*1024*1024*1024+64*1024*1024;
  let externalRows=[], externalEncrypted=true;
  let importing=false, importMode='browser', importSource='', importName='', previewPage=[], previewOffset=0, previewTotal=0, previewID='', restorePaths=[], restoreAll=false;
  $: remoteArchive=externalRows.find(a=>a.name===importName);
  $: importEncrypted=importMode==='external'?(importName.endsWith('.rfub')||(importName.endsWith('.rff')&&externalEncrypted)):importMode==='browser'?!!uploadFormat?.encrypted:localImportEncrypted;
  $: importValid=importMode==='browser'?!!uploadFile&&uploadFile.size>0&&uploadFile.size<=maxUploadBytes&&!!uploadFormat:importMode==='external'?!!mountId&&!!remoteArchive:backupPath(importSource);
  $: restoreReady=job.kind==='inspect'&&!busy&&!!job.result&&previewID===job.id&&(restoreAll||restorePaths.length>0)&&(!job.result.archive.name.endsWith('.rfub')||validKey);
  $: validKey=/^[0-9a-fA-F]{64}$/.test(key);
  function isEncrypted(a){return typeof a.format?.encrypted==='boolean'?a.format.encrypted:/\.(rfub|rff)$/.test(a.name)}
  function generateKey(){if(!globalThis.crypto?.getRandomValues){error=tr('Генератор ключей недоступен','Random generator unavailable');return;}key=Array.from(crypto.getRandomValues(new Uint8Array(32)),b=>b.toString(16).padStart(2,'0')).join('');showKey=false;}
  async function loadMounts(){try{const r=await req('mounts');if(!alive)return;mounts=r.mounts||[];if(!mountId.startsWith('nas:')&&!mounts.some(m=>m.id===mountId))mountId='';mountsError='';}catch(e){if(alive){mounts=[];mountId='';mountsError=tr('Подключённые хранилища недоступны','Mounted destinations unavailable');}}}
  $: paths=pathText.split(/\r?\n/).map(x=>x.trim()).filter(Boolean);
  $: disabled=busy||loading||!available||!!storageError;
  function bytes(n){return n>=1048576?`${(n/1048576).toFixed(1)} MiB`:n>=1024?`${(n/1024).toFixed(1)} KiB`:`${n||0} B`}
  async function req(route,body){
    const c=new AbortController();controller=c;
    const timeout=setTimeout(()=>c.abort(),route.startsWith('external-archives?')?30000:20000);
    try{
      const response=await fetch(base+route,{method:body?'POST':'GET',credentials:'same-origin',cache:'no-store',redirect:'error',signal:c.signal,...(body?{headers:{'Content-Type':'application/json'},body:JSON.stringify(body)}:{})});
      if(response.status===401)markUnauthorized();
      const data=await response.json();if(!response.ok)throw Error(data.error||`HTTP ${response.status}`);return data;
    }catch(e){if(body&&alive){available=false;clearKey();}throw e;}finally{clearTimeout(timeout);if(controller===c)controller=null;}
  }
  async function update(){const r=await req('status');await refreshCurrentRestore();if(!alive)return;available=true;const wasBusy=busy;busy=!!r.busy;job=r.job||{};if(wasBusy&&!busy)void loadNativeProfiles();if(r.archives)archives=r.archives;if(!r.busy){fullArchives=r.full_archives||[];fullStorageError=!!r.full_storage_error;fullAvailable=Array.isArray(r.full_archives)&&!fullStorageError;}if(r.profiles)profiles=r.profiles;if(r.apply_journals)applyJournals=r.apply_journals;if(r.recovery_stages)recoveryStages=r.recovery_stages;if(!r.busy){applyJournalsError=!!r.apply_journals_error;recoveryStagesError=!!r.recovery_stages_error;}storageError=r.storage_error||'';if(view==='restore'&&job.id===systemJobID&&job.kind==='full-current-prepare-direct'&&job.state==='failed'&&job.error==='BACKUP_INVALID_KEY_OR_ENCRYPTED_ARCHIVE')systemKeyRequired=true;}
  async function discover(){const r=await req('discover');if(!alive)return;presets=r.presets||[];packages=r.packages||[];packageState=r.package_state;try{const data=await getCatalog();if(alive){catalog=data;catalogError='';}}catch(e){if(alive){catalog=null;catalogError=tr('Каталог главной недоступен. Используйте список пакетов или файлы.','Home catalogue unavailable. Use packages or files.');}}}
  let pollTask=null;
  function requestError(e){return e&&e.name==='AbortError'?tr('Ответ сервера не получен вовремя. Проверьте состояние операции в журнале.','The server response timed out. Check the operation status in the journal.'):String(e.message||e);}
  async function run(fn,clear=true){
    if(loading||!alive)return;
    loading=true;
    if(clear){error='';notice='';}
    try{
      // A user operation must not be dropped or race an in-flight status refresh.
      if(pollTask)await pollTask;
      if(alive)await fn();
    }catch(e){if(alive)error=requestError(e);}finally{if(alive)loading=false;}
  }
  function poll(){
    ticks++;
    if(!alive||loading||pollTask||(!busy&&(!active||(view!=='restore'&&(ticks%6!==0||wizard||importing||selectedArchive||key||view==='schedules')))))return;
    // Status reads do not disable controls or remove keyboard focus.
    pollTask=(async()=>{
      try{await update();if(alive&&!busy&&!presets.length){await discover();if(alive)await Promise.all([loadMounts(),loadNativeProfiles()]);}}
      catch(e){if(alive&&!loading){restoreStatusKnown=false;if(!['activation_pending','switching'].includes(currentRestoreState))error=requestError(e);}}
    })().finally(()=>{pollTask=null;});
  }
  onMount(()=>{void run(async()=>{await update();if(shouldOpenRecovery(currentRestoreState,restoreStatusKnown,job,busy))view='restore';if(!busy){await discover();await Promise.all([loadMounts(),loadNativeProfiles()])}});timer=setInterval(poll,2500)});
  onDestroy(()=>{alive=false;clearInterval(timer);controller?.abort();uploadXHR?.abort();key='';showKey=false});
  function edit(p,saved=false){profileId=saved?p.id:'';name=p.name;pathText=p.paths.join('\n');notice='';}
  function reset(){profileId='';name='';pathText='';notice='';selectedApps=[];hints=[];omissions=0;}
  function clearKey(){key='';showKey=false;}
  function downloadRecoveryKey(){
    if(!validKey)return;
    const url=URL.createObjectURL(new Blob([key+'\n'],{type:'text/plain;charset=utf-8'}));
    const a=document.createElement('a');a.href=url;a.download='routerforge-recovery-key.txt';document.body.append(a);a.click();a.remove();setTimeout(()=>URL.revokeObjectURL(url),1000);
  }
  function chooseSource(mode){clearFeedback();sourceMode=mode;wizardStep=2;}
  function fullPhase(phase){return ({prepare:tr('Подготовка','Preparing'),capture:tr('Копирование архива','Writing archive'),verify:tr('Проверка архива','Verifying archive'),receive:tr('Загрузка с хранилища','Reading from external storage'),transfer:tr('Передача архива','Transferring archive'),'remote-verify':tr('Проверка копии на хранилище','Verifying external copy'),complete:tr('Копия проверена','Backup verified')})[phase]||'';}
  async function fullCapture(){if(disabled||!fullAvailable||!fullAck||(fullEncrypt&&!validKey))return;await run(async()=>{job=await req('full-capture',{confirm:'CAPTURE_LIVE_ENTWARE',key:fullEncrypt?key:'',encrypt:fullEncrypt,profile:fullProfile,...(fullDestination?{...destination(fullDestination),remote_only:fullRemoteOnly}:{})});busy=true;closeWizard();view='journal';});}
  async function fullExport(){
    if(!fullSelected||disabled||!fullDestination||(fullVerifyEncrypted&&!validKey))return;
    await run(async()=>{
      job=await req('full-export',{confirm:'EXPORT_FULL_BACKUP',name:fullSelected.name,...destination(fullDestination),key:fullVerifyEncrypted?key:''});
      busy=true;closeWizard();view='journal';
    });
  }
  async function fullVerify(preview=false){if(!fullSelected||disabled||(fullVerifyEncrypted&&!validKey))return;await run(async()=>{job=await req(preview?'full-preview':'full-verify',{confirm:preview?'PREVIEW_FULL_BACKUP':'VERIFY_FULL_BACKUP',name:fullSelected.name,key:fullVerifyEncrypted?key:''});busy=true;fullSelected=null;clearKey();view='journal';});}
  let currentRestoreState='', restoreStatusKnown=false;
  async function refreshCurrentRestore(){
    try {const response=await req('full-current-status');if(alive){currentRestoreState=response.state;restoreStatusKnown=typeof response.state==='string'&&response.state.length>0;}}
    catch { if(alive)restoreStatusKnown=false; /* Keep the last known state while Core/Admin restart. */ }
  }
  async function discardCurrentVolume(){
    if(disabled||!confirm(tr('Удалить подготовленные данные восстановления?','Discard staged recovery data?')))return;
    await run(async()=>{await req('full-current-discard',{confirm:'DISCARD_CURRENT_RESTORE'});await update();await refreshCurrentRestore();});
  }

  async function activateCurrentVolume(fromReady=false){
    if(disabled||!restoreStatusKnown||!['prepared','activation_pending'].includes(currentRestoreState))return;
    const explicitReady=fromReady===true&&view==='restore'&&currentRestoreState==='prepared';
    const expectedState=currentRestoreState,expectedJob=job.id||'';
    if(!explicitReady&&!confirm(tr('Восстановить систему? Приложения и настройки на текущем накопителе будут заменены данными копии. Версии Core и Admin сохранятся; допустимые сторонние стартовые файлы будут принадлежать root. KeeneticOS не изменится. Веб-интерфейс может временно отключиться.','Restore the system? Apps and settings on the current drive will be replaced by the backup. Core and Admin versions are retained; eligible third-party startup files will be root-owned. KeeneticOS is unchanged. The web interface may briefly disconnect.')))return;
    await run(async()=>{
      await update();
      if(!restoreStatusKnown||busy||currentRestoreState!==expectedState||(explicitReady&&(job.id||'')!==expectedJob))throw Error(tr('Состояние восстановления изменилось. Проверьте результат перед повтором.','Recovery state changed. Check the result before retrying.'));
      currentRestoreState='activation_pending';
      try{await req('full-current-activate',{confirm:'ACTIVATE_CURRENT_RESTORE'});}
      catch{notice=tr('Соединение прервано или запуск отклонён. Состояние обновится автоматически.','The connection was interrupted or activation was rejected. Status will refresh automatically.');}
      await refreshCurrentRestore();
    });
  }
  async function forgetCurrentVolume(){
    if(disabled||!confirm(tr('Удалить страховочную копию предыдущего дерева?','Delete the safety copy of the previous tree?')))return;
    await run(async()=>{await req('full-current-forget',{confirm:'FORGET_CURRENT_RESTORE_SAFETY_COPY'});await update();await refreshCurrentRestore();});
  }

  async function prepareCurrentVolume(){
    const full=job.full;
    if(!job.full_preview||disabled||(full.format.encrypted&&!validKey))return;
    if(!confirm(tr('Подготовить полную копию на текущем томе? Для безопасного запуска допустимые сторонние стартовые файлы с владельцем не root будут подготовлены с владельцем root. Исходный архив и работающая система не изменятся.', 'Prepare a full recovery on this volume? For safe startup, eligible third-party startup files owned by non-root users will be staged with root ownership. The original archive and running system will not be changed.')))return;
    await run(async()=>{job=await req('full-current-prepare',{confirm:'PREPARE_CURRENT_RESTORE',name:full.archive.name,digest:full.sha256,key:full.format.encrypted?key:''});busy=true;clearKey();view='journal';});
  }

  // The simple workflow delegates verify/import + preparation to one backend
  // job. The only destructive request is the separately confirmed activation.
  let systemSource='local',systemArchive='',systemExternalRows=[],systemKeyRequired=false,systemJobID='',systemLoadingCopies=false;
  $: systemRows=systemSource==='local'?fullArchives:systemExternalRows;
  $: systemCopy=systemRows.find(a=>a.name===systemArchive);
  $: systemEncrypted=systemSource==='computer'?!!uploadFormat?.encrypted:systemCopy?.format?.encrypted===true||systemKeyRequired;
  $: systemUnknownKey=systemSource!=='computer'&&!!systemCopy&&typeof systemCopy.format?.encrypted!=='boolean'&&!systemKeyRequired;
  $: systemFileReady=!!uploadFile&&uploadFile.size>0&&uploadFile.size<=maxUploadBytes&&uploadFile.name.toLowerCase().endsWith('.rff')&&!!uploadFormat?.label?.startsWith('RFF');
  $: systemReady=(systemSource==='computer'?systemFileReady:!!systemCopy)&&(systemEncrypted?validKey:!key||validKey);
  function systemCopyTitle(a){
    const date=new Date(a.created_at);
    const label=Number.isFinite(date.getTime())?date.toLocaleString(locale==='ru'?'ru-RU':'en-GB',{day:'numeric',month:'long',year:'numeric',hour:'2-digit',minute:'2-digit'}):a.name;
    return `${label} · ${bytes(a.size)}${a.format?.encrypted===true?' · '+tr('с ключом','encrypted'):''}`;
  }
  async function readSystemCopies(source){
    systemExternalRows=[];systemArchive='';systemKeyRequired=false;clearKey();
    if(source==='local'||source==='computer')return;
    systemLoadingCopies=true;
    try{
      const rows=await req('external-archives?'+new URLSearchParams(destination(source)));
      if(alive&&view==='restore'&&systemSource===source)systemExternalRows=(Array.isArray(rows)?rows:[]).filter(a=>typeof a.name==='string'&&a.name.endsWith('.rff')&&a.size>0&&a.size<=maxUploadBytes).sort((a,b)=>Date.parse(b.created_at)-Date.parse(a.created_at));
    }finally{systemLoadingCopies=false;}
  }
  function chooseSystemSource(source){
    systemSource=source;systemArchive='';systemJobID='';systemKeyRequired=false;uploadFile=null;uploadFormat=null;clearKey();clearFeedback();
    void run(()=>readSystemCopies(source));
  }
  function chooseSystemArchive(name){systemArchive=name;systemJobID='';systemKeyRequired=false;clearKey();clearFeedback();}
  function openSystemRestore(a=null,source='local'){
    switchView('restore');systemSource='local';systemArchive='';systemExternalRows=[];systemKeyRequired=false;systemJobID='';uploadFile=null;uploadFormat=null;
    void run(async()=>{
      await update();if(!alive||view!=='restore'||busy||!restoreStatusKnown||currentRestoreState!=='idle')return;
      if(a){
        if(source==='local'){if(fullArchives.some(x=>x.name===a.name))systemArchive=a.name;}
        else{systemSource=source;await readSystemCopies(source);if(alive&&view==='restore'&&systemSource===source&&systemExternalRows.some(x=>x.name===a.name))systemArchive=a.name;}
        return;
      }
      if(fullArchives.length)return;
      await Promise.all([loadMounts(),loadNativeProfiles()]);
      if(!alive||view!=='restore')return;
      const sources=mounts.filter(m=>m.same_filesystem!==true);
      systemSource=nativeProfiles.length?'nas:'+nativeProfiles[0].id:(sources.length?sources[0].id:'computer');
      await readSystemCopies(systemSource);
    });
  }
  async function startSystemPreparation(){
    if(disabled||!systemReady||!restoreStatusKnown||currentRestoreState!=='idle')return;
    const source=systemSource, chosen=systemCopy, file=uploadFile;
    let recoveryKey=(systemEncrypted||systemUnknownKey)?key:'';
    await run(async()=>{
      try{
        await update();
        if(!alive||!active||view!=='restore')return;
        if(busy||!restoreStatusKnown||currentRestoreState!=='idle')throw Error(tr('Сначала завершите предыдущую операцию восстановления.','Finish the previous recovery operation first.'));
        let body={confirm:'PREPARE_SELECTED_FULL_RESTORE',key:recoveryKey};
        if(source==='computer'){
          uploading=true;
          try{
            const uploaded=await uploadRequest(file,recoveryKey);
            if(!alive||!active||view!=='restore')return;
            if(!uploaded.full?.archive?.name||uploaded.state!=='full_verified'||uploaded.full.format?.encrypted!==(recoveryKey!==''))throw Error(tr('Выберите полную резервную копию RFF.','Choose a full RFF backup.'));
            body={...body,name:uploaded.full.archive.name};
            // Retain the imported copy for a retry without another PC upload.
            systemSource='local';systemArchive=body.name;uploadFile=null;uploadFormat=null;
            await update();
            if(busy||!restoreStatusKnown||currentRestoreState!=='idle')throw Error(tr('Состояние восстановления изменилось.','Recovery state changed.'));
          }finally{uploading=false;uploadXHR=null;}
        }else{
          if(!chosen?.name)throw Error(tr('Выберите копию.','Choose a backup.'));
          body={...body,name:chosen.name,...(source==='local'?{}:{...destination(source),size:chosen.size})};
        }
        if(!alive||!active||view!=='restore')return;
        job=await req('full-current-prepare-direct',body);
        systemJobID=job.id;busy=true;
      }finally{recoveryKey='';clearKey();}
    });
  }
  function simpleFailure(code){return ({BACKUP_INVALID_KEY_OR_ENCRYPTED_ARCHIVE:tr('Копия защищена ключом, либо ключ неверный. Укажите ключ восстановления и повторите.','The backup needs a recovery key, or the key was incorrect. Enter it and retry.'),BACKUP_CURRENT_RESTORE_PENDING:tr('Сначала завершите предыдущее восстановление.','Finish the previous recovery first.'),BACKUP_CURRENT_JOURNAL_UNAVAILABLE:tr('Не удаётся прочитать состояние восстановления. Обновите страницу.','Cannot read the recovery status. Refresh the page.')})[code]||fullError(code);}

  async function fullStage(){
    const full=job.full;
    if(!job.full_preview||disabled||(full.format.encrypted&&!validKey))return;
    if(!confirm(tr('Извлечь обычные файлы в закрытый каталог без применения к системе?','Extract regular files to a private directory without applying them to the system?')))return;
    await run(async()=>{job=await req('full-stage',{confirm:'STAGE_FULL_BACKUP',name:full.archive.name,digest:full.sha256,key:full.format.encrypted?key:''});busy=true;clearKey();});
  }
  async function fullDelete(a){if(disabled||!confirm(tr('Удалить эту локальную копию? Файл на компьютере не изменится.','Delete this local copy? The copy on your computer stays.')))return;await run(async()=>{await req('full-delete',{confirm:'DELETE_FULL_BACKUP',name:a.name});await update();});}
  async function readFullKey(event){const f=event.currentTarget.files?.[0];clearKey();if(!f||f.size>66){error=tr('Выберите файл ключа восстановления.','Choose the recovery key file.');return;}const selected=fullSelected;let text;try{text=(await f.text()).trim();}catch{if(alive&&selected===fullSelected)error=tr('Не удалось прочитать ключ.','Could not read the key.');return;}if(!alive||!selected||selected!==fullSelected)return;if(!/^[a-f0-9A-F]{64}$/.test(text)){error=tr('Некорректный ключ.','Invalid recovery key.');return;}key=text;}
  function fullError(code){return ({FULL_BACKUP_INSUFFICIENT_FREE_SPACE:tr('Недостаточно места для копии. Освободите место на накопителе.','Not enough space for a backup. Free space on the drive.'),FULL_BACKUP_INSUFFICIENT_MEMORY:tr('Недостаточно свободной памяти.','Not enough available memory.'),FULL_BACKUP_RESOURCE_BUDGET:tr('Копия превышает доступный бюджет ресурсов роутера.','Backup exceeds the router resource budget.'),FULL_BACKUP_INVALID_OR_CHANGED:tr('Данные изменились во время чтения или встретился неподдерживаемый объект. Копия не создана.','Data changed during capture or an unsupported object was found. Backup not created.'),BACKUP_EXTERNAL_COPY_UNAVAILABLE_OR_UNCERTAIN:tr('Передача не подтверждена. Проверьте внешнее хранилище. Локальная копия сохранена.','Transfer was not confirmed. Check the external storage. The local backup was retained.'),BACKUP_CANCELLED:tr('Операция отменена.','Operation cancelled.')})[code]||code;}
  function mountTitle(m){return m.same_filesystem===true?tr('Основной накопитель (тот же том)','Main drive (same filesystem)'):m.kind.toUpperCase()+' · '+m.fs;}
  function mountNote(m){return m.same_filesystem===true?tr('Не подходит для защиты от отказа основной флешки.','Does not protect against main drive failure.'):m.same_filesystem===false?tr('Другой том; физический носитель не проверен.','Different filesystem; physical device not verified.'):tr('Связь с основным накопителем не проверена.','Relationship to main drive not verified.');}

  function clearFeedback(){notice='';error='';}
  function closeWizard(){clearFeedback();fullDestination='';fullRemoteOnly=false;fullExporting=false;wizard=false;picker=false;sourceMode='';fullAck=false;fullSelected=null;clearKey();}
  function switchView(v){if(recoveryBusy)return;const changed=view!==v;creatingScheduleProfile=false;closeWizard();selectedArchive=null;archiveAction='';importing=false;view=v;if(changed&&(v==='overview'||v==='archives')&&!busy&&!remoteCatalogLoading)void refreshRemoteCatalog(nativeProfiles);}
  function newBackup(p=null,saved=false){clearFeedback();fullDestination='';fullRemoteOnly=false;fullExporting=false;creatingScheduleProfile=false;importing=false;fullAck=false;fullSelected=null;fullEncrypt=true;fullProfile='balanced';reset();clearKey();selectedArchive=null;archiveAction='';encrypted=true;sourceMode=p?'files':'';wizardStep=p?2:1;view='archives';wizard=true;if(p)edit(p,saved);}
  function appendPaths(list){if(![...paths,...list].every(backupPath)){error=tr('Исправьте недопустимые пути перед добавлением.','Correct invalid paths before adding.');return false;}const merged=mergeBackupPaths(paths,list);if(merged.length>64){error=tr('Более 64 исходных путей. Уточните состав вручную.','More than 64 source paths. Narrow the selection manually.');return false;}pathText=merged.join('\n');return true;}
  function removePath(p){pathText=paths.filter(x=>x!==p).join('\n');}
  function addPreset(p){if(appendPaths(p.paths)&&!name)name=presetName(p);}
  async function packagePlan(pkg){return await req('package?'+new URLSearchParams({name:pkg}));}
  async function addApplication(app){await run(async()=>{
    const found=[],suggested=[...app.hints];let omitted=0;
    for(const pkg of app.packages){const p=await packagePlan(pkg);found.push(...(p.paths||[]));suggested.push(...(p.suggested_paths||[]));omitted+=p.omitted||0;}
    if(!alive)return;
    if(!appendPaths(found)){hints=[...new Set([...hints,...found,...suggested])].filter(backupPath);return;}
    hints=[...new Set([...hints,...suggested.filter(backupPath)])].filter(p=>p!=='/opt');omissions+=omitted;
    selectedApps=[...selectedApps.filter(a=>a.id!==app.id),app];if(!name)name=app.name;
    notice=app.packages.length?tr('Файлы пакетов добавлены. Проверьте конфигурацию и данные.','Package files added. Review configuration and data.'):tr('Пакет-владелец не установлен или неизвестен. Выберите файлы вручную.','Package owner unknown or unavailable. Choose files manually.');
  });}
  async function addPackage(){if(!packageName)return;await run(async()=>{const p=await packagePlan(packageName);if(!alive)return;if(appendPaths(p.paths||[])){hints=[...new Set([...hints,...(p.suggested_paths||[]).filter(backupPath)])];omissions+=p.omitted||0;if(!name)name=packageName;notice=tr('Пакет добавлен. Проверьте дополнительные каталоги.','Package added. Review additional directories.');}});}
  async function browse(p='/opt'){if(!backupPath(p))return;await run(async()=>{const r=await getAdminFiles(p);if(!alive)return;if(!backupPath(r.path)||r.path!==p)throw Error('INVALID_PATH');folder=p;entries=(r.entries||[]).filter(e=>backupPath(e.path)&&['directory','file'].includes(e.kind));picker=true;});}
  function openArchive(a,action){closeWizard();importing=false;clearKey();view='archives';selectedArchive=a;archiveAction=action;}
  function openFullRestore(a, encryptedHint=null){
    if(!a||!a.name)return;
    closeWizard();selectedArchive=null;archiveAction='';importing=false;
    const format=a.format||{encrypted:encryptedHint===null?true:!!encryptedHint};
    fullSelected={...a,format};fullVerifyEncrypted=!!format.encrypted;
    clearKey();view='archives';
  }
  function openImport(){closeWizard();externalRows=[];externalEncrypted=true;selectedArchive=null;archiveAction='';view='archives';importMode='browser';importSource='';importName='';localImportEncrypted=false;uploadFile=null;uploadFormat=null;uploadLoaded=0;uploadTotal=0;importing=true;}
  async function selectUpload(event){
    const file=event.currentTarget.files?.[0]||null;
    uploadFile=file;uploadFormat=null;uploadLoaded=0;uploadTotal=0;clearKey();
    if(!file)return;
    try{
      const data=new Uint8Array(await file.slice(0,11).arrayBuffer());
      if(!alive||uploadFile!==file)return;
      const prefix=new TextDecoder().decode(data);
      if(prefix.startsWith('RFRFF\n')&&data.length>=10){
        const profiles={2:'Fast',6:'Balanced',17:'Maximum'};
        if(data[6]!==2)throw Error(tr('Версия RFF не поддерживается.','Unsupported RFF version.'));
        if(data[7]!==1||!profiles[data[8]]||data[9]>1)throw Error(tr('Недопустимый заголовок RFF.','Invalid RFF header.'));
        uploadFormat={label:'RFF v2 · Zstd · '+profiles[data[8]],encrypted:data[9]===1};
      }else if(prefix==='RFUB-ENC-1\n'){
        uploadFormat={label:'RFF v1 / RFUB',encrypted:true};
      }else if(data[0]===31&&data[1]===139){
        uploadFormat={label:'TAR.GZ',encrypted:false};
      }else throw Error(tr('Формат архива не распознан.','Unrecognized archive format.'));
      error='';
    }catch(e){if(alive&&uploadFile===file)error=e.message;}
  }
  function uploadRequest(file,recoveryKey){return new Promise((resolve,reject)=>{
    const xhr=new XMLHttpRequest();uploadXHR=xhr;
    const format=recoveryKey?'auto-key':'auto';
    // Blob composition does not load the archive into JS memory. The key is
    // a fixed-size body prefix, not part of the stored archive or the headers.
    const body=recoveryKey?new Blob([recoveryKey,file],{type:'application/octet-stream'}):file;
    uploadLoaded=0;uploadTotal=body.size;
    xhr.open('POST',base+'upload');xhr.timeout=31*60*1000;
    xhr.setRequestHeader('Content-Type','application/octet-stream');
    xhr.setRequestHeader('X-RouterForge-Backup-Upload','IMPORT_BACKUP_UPLOAD');
    xhr.setRequestHeader('X-RouterForge-Backup-Format',format);
    xhr.upload.onprogress=e=>{if(alive)uploadLoaded=Math.min(e.loaded,uploadTotal);};
    xhr.upload.onload=()=>{if(alive)uploadLoaded=uploadTotal;};
    xhr.onload=()=>{if(xhr.status===401)markUnauthorized();let data;try{data=JSON.parse(xhr.responseText);}catch{reject(Error(`HTTP ${xhr.status}`));return;}if(xhr.status!==200||!(data.result||data.full)||!['verified','verified_partial','full_verified'].includes(data.state)){reject(Error(data.error||`HTTP ${xhr.status}`));return;}resolve(data);};
    xhr.onerror=()=>reject(Error(tr('Соединение прервано. Проверьте журнал перед повтором.','Connection interrupted. Check the journal before retrying.')));
    xhr.onabort=()=>reject(Error(tr('Загрузка отменена. Проверьте журнал.','Upload cancelled. Check the journal.')));
    xhr.ontimeout=()=>reject(Error(tr('Время импорта истекло. Проверьте журнал.','Import timed out. Check the journal.')));
    xhr.send(body);
  });}
  async function importBrowser(){
    if(!uploadFile||!importValid||(importEncrypted&&!validKey))return;
    if(!confirm(tr('Загрузить и проверить архив? Исходный файл на компьютере останется.','Upload and verify the archive? The original on your computer stays.')))return;
    const file=uploadFile;
    await run(async()=>{uploading=true;try{
      const promise=uploadRequest(file,importEncrypted?key:'');clearKey();job=await promise;
      if(!alive)return;importing=false;uploadFile=null;view='journal';await update();
    }catch(e){if(alive){try{await update();}catch{available=false;}if(busy){importing=false;view='journal';}throw e;}}finally{uploading=false;uploadXHR=null;clearKey();}});
  }
  async function loadExternalArchives(){
    externalRows=[];importName='';externalEncrypted=true;clearKey();
    if(!mountId)return;
    const mount=mountId;
    await run(async()=>{
      const rows=await req('external-archives?'+new URLSearchParams(destination(mount)));
      if(alive&&mountId===mount)externalRows=rows;
    });
  }
  async function importArchive(){
    if(!importValid||(importEncrypted&&!validKey))return;
    if(importMode==='browser'){await importBrowser();return;}
    const full=importMode==='external'&&importName.endsWith('.rff');
    const body={confirm:full?'IMPORT_FULL_BACKUP':'IMPORT_BACKUP',...(importMode==='external'?{...destination(mountId),name:importName}:{source:importSource}),...(full?{size:remoteArchive.size}:{}),...(importEncrypted?{key}:{})};
    if(!confirm(tr('Импортировать архив в локальное хранилище? Исходный файл останется.','Import the archive into the local store? The source stays.')))return;
    await run(async()=>{job=await req(full?'full-import':'import',body);busy=true;importing=false;clearKey();view='journal';});
  }
  async function inspectArchive(a){if(isEncrypted(a)&&!validKey)return;await run(async()=>{job=await req('inspect',{confirm:'INSPECT_BACKUP',name:a.name,...(isEncrypted(a)?{key}:{})});busy=true;previewID='';previewPage=[];previewTotal=0;previewOffset=0;restorePaths=[];restoreAll=false;clearKey();});}
  async function loadPreview(offset=0){if(job.kind!=='inspect'||busy||!job.result)return;await run(async()=>{const p=await req('preview?'+new URLSearchParams({id:job.id,offset:String(offset)}));if(!alive)return;previewID=job.id;previewPage=p.entries||[];previewOffset=p.offset;previewTotal=p.total;});}
  function toggleRestore(p){restorePaths=restorePaths.includes(p)?restorePaths.filter(x=>x!==p):[...restorePaths,p];}
  async function stageRestore(){if(!restoreReady)return;const body={confirm:'RESTORE_TO_PRIVATE_DIRECTORY',id:job.id,name:job.result.archive.name,digest:job.result.sha256,all:restoreAll,paths:restoreAll?[]:restorePaths,...(job.result.archive.name.endsWith('.rfub')?{key}:{})};if(new TextEncoder().encode(JSON.stringify(body)).length>8192){error=tr('Слишком много путей для запроса. Сократите выбор или выберите весь архив.','Too many paths for one request. Narrow the selection or choose the entire archive.');return;}if(!confirm(tr('Извлечь данные в новый закрытый каталог без изменения действующих файлов? Извлечённые данные не зашифрованы.','Extract into a new private directory without changing live files? Extracted data is plaintext.')))return;await run(async()=>{job=await req('restore-stage',body);busy=true;clearKey();previewPage=[];previewID='';restorePaths=[];restoreAll=false;});}
  async function archiveSubmit(){const a=selectedArchive;if(!a)return;if(archiveAction==='verify')await verify(a);else if(archiveAction==='export')await exportArchive(a);else if(archiveAction==='inspect')await inspectArchive(a);if(busy){selectedArchive=null;archiveAction='';view='journal';}}
  function createScheduleProfile(){
    newBackup();
    creatingScheduleProfile=true;
    sourceMode='files';
  }
  async function save(){const id=profileId||`profile-${globalThis.crypto?.getRandomValues?Array.from(crypto.getRandomValues(new Uint8Array(8)),v=>v.toString(16).padStart(2,'0')).join(''):Date.now().toString(36)}`;if(!name.trim()||!validPaths)return;await run(async()=>{await req('save-profile',{confirm:'SAVE_BACKUP_PROFILE',profile:{id,name:name.trim(),paths}});profileId=id;await update();if(creatingScheduleProfile){scheduleProfile=id;switchView('schedules');}notice=tr('Профиль сохранён','Profile saved');});}
  async function removeProfile(p){if(!confirm(tr(`Удалить профиль «${p.name}»? Архивы останутся.`,`Delete profile “${p.name}”? Archives remain.`)))return;await run(async()=>{await req('delete-profile',{confirm:'DELETE_BACKUP_PROFILE',profile:{id:p.id,name:p.name,paths:p.paths}});if(profileId===p.id)reset();await update();});}
  async function capture(){
    if(!validSources||(encrypted&&!validKey))return;
    const message=encrypted?tr('Случайный ключ сохранён отдельно? Без ключа проверка и восстановление невозможны. Создать зашифрованный архив?','Have you saved the random key separately? Verification and recovery require it. Create encrypted archive?'):tr('Архив содержит незашифрованные данные, включая пароли и ключи. Создать копию в выбранном хранилище? Службы не будут остановлены.','The archive can contain unencrypted passwords and keys. Create the backup in the selected storage? Services will not be stopped.');
    if(!confirm(message))return;
    await run(async()=>{job=await req('capture',{confirm:encrypted?'BACKUP_ENCRYPTED_LOCAL':'BACKUP_PLAINTEXT_LOCAL',paths,...(encrypted?{key}:{}),...(fullDestination?destination(fullDestination):{})});busy=true;closeWizard();view='journal';});
  }
  async function verify(a){if(isEncrypted(a)&&!validKey)return;await run(async()=>{job=await req('verify',{confirm:'VERIFY_BACKUP',name:a.name,...(isEncrypted(a)?{key}:{})});busy=true;key='';showKey=false;});}
  async function exportArchive(a){if((isEncrypted(a)&&!validKey)||!mountId||selectedMountSame)return;const m=mounts.find(x=>x.id===mountId);if(!m&&!mountId.startsWith('nas:'))return;const target=m?m.point:nativeProfiles.find(p=>'nas:'+p.id===mountId)?.name;if(!target||!confirm(tr(`Копировать ${a.name} в ${target}/routerforge-universal-backup? Исходный архив останется.`,`Copy ${a.name} to ${target}/routerforge-universal-backup? The original stays.`)))return;await run(async()=>{job=await req('export',{confirm:isEncrypted(a)?'EXPORT_ENCRYPTED_BACKUP':'EXPORT_PLAINTEXT_BACKUP',name:a.name,key:isEncrypted(a)?key:'',...destination(mountId)});busy=true;key='';showKey=false;});}
  async function previewApply(stage){if(!/^recovery-[0-9a-f]{32}$/.test(stage))return;await run(async()=>{job=await req('apply-preview',{confirm:'PREVIEW_LIVE_RESTORE',name:stage});busy=true;quiescent=false;view='journal';});}
  async function prepareDirectories(){const p=job.apply_plan;if(!p||job.state!=='directories_required'||!p.digest||!p.directories?.length||!quiescent)return;if(!confirm(tr('Создать только перечисленные отсутствующие каталоги с правами 0700? При отмене или ошибке созданные каталоги останутся; файлы пока не восстанавливаются.','Create only the listed missing directories with mode 0700? Created directories remain on cancellation or error; files are not restored yet.')))return;await run(async()=>{job=await req('apply-prepare-dirs',{confirm:'PREPARE_QUIESCENT_DIRECTORIES',id:job.id,name:p.stage,digest:p.digest});busy=true;quiescent=false;});}
  async function applyFiles(){const p=job.apply_plan;if(!p||job.state!=='planned'||!quiescent)return;if(!confirm(tr('Восстановить перечисленные файлы? Убедитесь, что приложение остановлено и другие процессы не пишут в эти каталоги. Страховочная копия содержит открытые данные.','Restore the listed files? Ensure the application is stopped and no other processes are writing to these directories. The safety copy contains plaintext.')))return;await run(async()=>{job=await req('apply',{confirm:'APPLY_QUIESCENT_FILES',id:job.id,name:p.stage,digest:p.digest});busy=true;quiescent=false;});}
  async function rollbackFiles(id){if(!confirm(tr('Вернуть сохранённые файлы и удалить неизменённые файлы, созданные этой операцией? Остановите затронутые приложения. Изменённые после восстановления файлы не будут перезаписаны.','Restore the safety copy and remove unchanged files created by this operation? Stop affected applications. Files changed after restore will not be overwritten.')))return;await run(async()=>{job=await req('apply-rollback',{confirm:'ROLLBACK_QUIESCENT_FILES',name:id});busy=true;quiescent=false;view='journal';});}
  async function forgetApply(id){if(!confirm(tr('Удалить страховочную копию и служебные ссылки? Восстановленные файлы останутся, откат будет невозможен.','Delete the safety copy and private links? Restored files remain; rollback will no longer be possible.')))return;await run(async()=>{await req('apply-forget',{confirm:'FORGET_RESTORE_SAFETY_COPY',name:id});await update();});}
  async function cancel(){if(!job.id)return;await run(async()=>{job=await req('cancel',{confirm:'CANCEL_BACKUP',id:job.id});});}
  async function remove(a){if(!confirm(tr(`Удалить архив ${a.name}?`,`Delete archive ${a.name}?`)))return;await run(async()=>{await req('delete',{confirm:'DELETE_BACKUP',name:a.name});await update();});}
  function download(a){if(!isEncrypted(a)&&!confirm(tr('Архив не зашифрован. Скачивайте только через доверенное соединение и храните защищённо. Продолжить?','The archive is not encrypted. Download only over a trusted connection and store securely. Continue?')))return;const link=document.createElement('a');link.href=base+'download?'+new URLSearchParams({name:a.name});link.download=a.name;document.body.append(link);link.click();link.remove();}
  function presetName(p){return ({entware:tr('Entware — доступные файлы /opt','Entware — accessible /opt files'),routerforge:tr('RouterForge — настройки и данные','RouterForge — settings and data')})[p.id]||p.name}
  function conflictLabel(code){return ({UNSUPPORTED_PATH:tr('Путь не поддерживается для применения','Unsupported live path'),INVALID_OR_LARGE_ENTRY:tr('Запись невалидна или слишком велика','Invalid or oversized entry'),STAGED_FILE_UNAVAILABLE:tr('Извлечённый файл недоступен','Extracted file unavailable'),STAGED_CONTENT_CHANGED:tr('Извлечённый файл изменился','Extracted file changed'),UNSAFE_OR_MISSING_PARENT:tr('Каталог отсутствует или небезопасен','Parent missing or unsafe'),MISSING_PARENT_PREPARATION:tr('Сначала необходимо создать каталог','Create the parent directory first'),UNSAFE_OR_MISSING_TARGET:tr('Файл имеет неподдерживаемые права / тип','Unsupported file permissions or type'),UNSUPPORTED_NEW_MODE:tr('Создание исполняемых файлов не поддерживается','Creating executable files is not supported'),TARGET_UNAVAILABLE_OR_CHANGED:tr('Файл недоступен или изменён','File unavailable or changed'),SELECTION_LIMIT:tr('Превышен лимит 64 файлов / 128 МиБ','64 file / 128 MiB limit exceeded')})[code]||code;}
  function stateName(s){return ({current_prepared:tr('Полная копия подготовлена','Full backup prepared'),running:tr('Выполняется','Running'),cancelling:tr('Отмена…','Cancelling…'),verified:tr('Проверено','Verified'),full_verified:tr('Полная файловая копия проверена','Full filewise copy verified'),verified_partial:tr('Проверено, есть пропуски','Verified, with omissions'),staged:tr('Извлечено в отдельный каталог','Extracted into separate directory'),planned:tr('План готов','Plan ready'),directories_required:tr('Нужны каталоги','Directories required'),directories_prepared:tr('Каталоги подготовлены','Directories prepared'),blocked:tr('Есть конфликты','Conflicts found'),committed:tr('Файлы восстановлены','Files restored'),rolled_back:tr('Отменено с откатом','Rolled back'),recovery_required:tr('Требуется восстановление','Recovery required'),applying:tr('Восстановление прервано','Restore interrupted'),failed:tr('Не выполнено','Failed')})[s]||s}
</script>

{#snippet manualDestination()}
  <label>{tr('Хранилище','Storage')}<select bind:value={fullDestination} disabled={disabled}><option value="">{tr('На роутере с возможностью скачать на ПК','On router, with a download to PC')}</option>{#each mounts.filter(m=>m.same_filesystem===false) as m}<option value={m.id}>{mountTitle(m)} · {m.label||m.point}</option>{/each}{#each nativeProfiles as p (p.id)}<option value={'nas:'+p.id}>{p.name} · SMB</option>{/each}</select></label>
          {#if fullDestination}<small>{tr('Нужно локальное место для создания и проверки архива перед передачей. При ошибке передачи локальная копия сохраняется.','Local space is required to create and verify the archive before transfer. A transfer failure preserves the local copy.')}</small>{/if}
{/snippet}

<section class="universal panel">
  <div class="head"><div><strong class="section-title">{tr('Резервное копирование','Backup & recovery')}</strong><small>{tr('Сохраняйте приложения, настройки и файлы роутера','Protect your router applications, settings and files')}</small></div><button class="button" disabled={loading||busy} onclick={()=>run(async()=>{await update();if(!busy){await discover();await Promise.all([loadMounts(),loadNativeProfiles()])}})}>{tr('Обновить','Refresh')}</button></div>
  <nav class="tabs ubr-tabs" aria-label={tr('Резервное копирование','Backup & recovery')}>{#each [['overview',tr('Обзор','Overview')],['archives',tr('Копии','Backups')],['schedules',tr('Автоматизация','Automation')],['storage',tr('Настройки','Settings')]] as t}<button class="button" class:active={view===t[0]||(view==='profiles'&&t[0]==='storage')||(['restore','entware'].includes(view)&&t[0]==='overview')} aria-pressed={view===t[0]||(view==='profiles'&&t[0]==='storage')||(['restore','entware'].includes(view)&&t[0]==='overview')} disabled={loading||recoveryBusy} onclick={()=>switchView(t[0])}>{t[1]}</button>{/each}</nav>
  {#if error}{#if error==='BACKUP_CURRENT_FORGET_UNSAFE'}<div class="choice" role="alert"><strong class="err">{tr('Страховочная копия не удалена','Safety copy was not deleted')}</strong><small>{tr('Данные оставлены на накопителе. Удаление отклонено; требуется выяснить причину.','The data is retained. Cleanup was rejected; the cause needs investigation.')}</small><details><summary>{tr('Техническая информация','Technical information')}</summary><code>{error}</code></details></div>{:else}<p class="err" role="alert">{error}{#if !available} · {tr('Обновите состояние перед повтором.','Refresh state before retrying.')}{/if}</p>{/if}{/if}
  {#if storageError}<p class="err" role="alert">{storageError}</p>{/if}
  {#if notice}<p class="notice" role="status">{notice}</p>{/if}
  {#if job.id && view!=='journal' && view!=='entware' && view!=='restore' && (busy||job.state==='failed')}
    <div class="ubr-operation choice">
      {#if busy}<BackupOperationProgress {locale} mode={job.kind==='full-capture'?'capture':'job'} {job} {busy}/>{:else}<div class="head"><strong>{tr('Последняя операция','Last operation')}</strong><small>{stateName(job.state)} · {job.entries||0} {tr('объектов','entries')} · {bytes(job.bytes)}</small></div>{/if}
      <div class="ubr-progress-actions"><button class="button" disabled={loading} onclick={()=>switchView('journal')}>{tr('Подробности','Details')}</button></div>
    </div>
  {/if}
  {#if wizard}
    <div class="wizard ubr-create ubr-flow" data-testid="backup-wizard">
      <div class="head"><div><strong class="ubr-flow-title">{creatingScheduleProfile?tr('Набор для расписания','Backup schedule selection'):tr('Новая резервная копия','New backup')}</strong>{#if !creatingScheduleProfile}<small>{tr('Шаг','Step')} {wizardStep} / 4</small>{/if}</div><button class="button" disabled={loading} onclick={()=>creatingScheduleProfile?switchView('schedules'):closeWizard()}>{tr('Закрыть','Close')}</button></div>
      {#if !creatingScheduleProfile}
      <div class="steps ubr-flow-steps" aria-label={tr('Этапы создания копии','Backup steps')}>{#each [tr('Что сохранить','What to save'),tr('Содержимое','Contents'),tr('Защита','Protection'),tr('Создание','Create')] as label,i}<div class:current={wizardStep===i+1} class:passed={wizardStep>i+1}><span>{i+1}</span> {label}</div>{/each}</div>
      {/if}
      {#if wizardStep===1&&!creatingScheduleProfile}
        <h3>{tr('Что нужно сохранить?','What would you like to save?')}</h3>
        <div class="ubr-choice-grid">
          <button class="ubr-choice-card" disabled={disabled||!fullAvailable} onclick={()=>chooseSource('full')}><BackupIcon name="archive" size={25}/><span><strong>{tr('Все приложения и данные','All applications and data')}</strong><small>{tr('Полная копия среды приложений. Без прошивки и настроек KeeneticOS.','Complete application environment. Excludes firmware and KeeneticOS settings.')}</small></span><BackupIcon name="chevron" size={17}/></button>
          <button class="ubr-choice-card" disabled={disabled} onclick={()=>chooseSource('applications')}><BackupIcon name="apps" size={25}/><span><strong>{tr('Отдельные приложения','Selected applications')}</strong><small>{tr('Выберите нужные приложения и их данные.','Choose the apps and data you need.')}</small></span><BackupIcon name="chevron" size={17}/></button>
          <button class="ubr-choice-card" disabled={disabled} onclick={()=>chooseSource('files')}><BackupIcon name="folder" size={25}/><span><strong>{tr('Файлы и папки','Files and folders')}</strong><small>{tr('Сохраните только выбранные файлы.','Keep only the selected files.')}</small></span><BackupIcon name="chevron" size={17}/></button>
        </div>
        {#if profiles.length}<details><summary>{tr('Использовать сохранённый набор','Use a saved selection')}</summary>{#each profiles as p (p.id)}<button class="button" disabled={disabled} onclick={()=>newBackup(p,true)}>{p.name}</button>{/each}</details>{/if}
      {:else if sourceMode==='full'}
        {#if wizardStep===2}
          <h3>{tr('Что войдёт в копию?','What will be saved?')}</h3>
          <div class="ubr-review-row"><BackupIcon name="apps"/><span><strong>{tr('Приложения, настройки приложений и данные','Applications, app settings and data')}</strong><small>{tr('Сохраняются доступные файлы среды Entware. Временные файлы исключаются.','Available Entware files are saved. Temporary files are excluded.')}</small></span></div>
          <div class="ubr-review-row"><BackupIcon name="download"/><span><strong>{tr('Скачать на компьютер после создания','Download to your computer after creation')}</strong><small>{tr('Сначала роутер сохранит и проверит архив на своём накопителе. Для этого нужно свободное место.','The router saves and verifies the archive on its drive first. Free space is required.')}</small></span></div>
          <p class="warning">{tr('Приложения продолжат работать. Если данные изменятся во время копирования, операция может завершиться ошибкой.','Applications keep running. Changes during capture can cause the backup to fail.')}</p>
        {:else if wizardStep===3}
          <h3>{tr('Как защитить копию?','How should the backup be protected?')}</h3>
          <label class="check ubr-check"><input type="checkbox" bind:checked={fullEncrypt} disabled={disabled} onchange={()=>{clearKey();fullAck=false;}}/><span><strong>{tr('Шифровать копию','Encrypt backup')}</strong><small>{tr('Рекомендуется для архивов с настройками и паролями.','Recommended for backups containing settings and passwords.')}</small></span></label>
          {#if fullEncrypt}<div class="ubr-key-card"><strong>{tr('Сохраните ключ восстановления','Save your recovery key')}</strong><small>{tr('Без ключа открыть копию невозможно. Сохраните его отдельно от архива.','The backup cannot be opened without this key. Keep it separate from the archive.')}</small><div class="actions"><button class="button" disabled={disabled} onclick={()=>{generateKey();fullAck=false;}}>{tr('Создать ключ','Generate key')}</button><button class="button" disabled={disabled||!validKey} onclick={downloadRecoveryKey}><BackupIcon name="download" size={16}/>{tr('Скачать ключ','Download key')}</button></div>{#if validKey}<small>{tr('Ключ создан. Скачайте его перед продолжением.','Key generated. Download it before continuing.')}</small>{/if}</div>{:else}<p class="warning">{tr('Открытая копия может содержать пароли и другие личные данные. Храните её в защищённом месте.','An unencrypted backup may contain passwords and private data. Store it securely.')}</p>{/if}
          <details class="ubr-advanced"><summary>{tr('Дополнительные настройки · сжатие','Advanced settings · compression')}</summary><label>{tr('Степень сжатия','Compression')}<select bind:value={fullProfile} disabled={disabled}><option value="fast">{tr('Быстрое','Fast')}</option><option value="balanced">{tr('Оптимальное (рекомендуется)','Balanced (recommended)')}</option><option value="maximum">{tr('Максимальное','Maximum')}</option></select></label></details>
        {:else}
          <h3>{tr('Всё готово к созданию копии','Ready to create your backup')}</h3>
          <dl class="ubr-review"><div><dt>{tr('Содержимое','Contents')}</dt><dd>{tr('Все приложения и данные','All applications and data')}</dd></div><div><dt>{tr('Защита','Protection')}</dt><dd>{fullEncrypt?tr('С шифрованием','Encrypted'):tr('Без шифрования','Unencrypted')}</dd></div><div><dt>{tr('Сжатие','Compression')}</dt><dd>{fullProfile==='fast'?tr('Быстрое','Fast'):fullProfile==='maximum'?tr('Максимальное','Maximum'):tr('Оптимальное','Balanced')}</dd></div></dl>
          {@render manualDestination()}
          <label class="check ubr-check"><input type="checkbox" bind:checked={fullAck} disabled={disabled||(fullEncrypt&&!validKey)}/><span>{fullEncrypt?tr('Я сохранил ключ отдельно и понимаю ограничения копии работающей системы.','I saved the key separately and understand the live-backup limitations.'):tr('Я понимаю ограничения копии работающей системы и разрешаю сохранить данные без шифрования.','I understand the live-backup limitations and agree to store data without encryption.')}</span></label>
          {#if fullDestination}<label class="check ubr-check"><input type="checkbox" bind:checked={fullRemoteOnly} disabled={disabled}/>{tr('После проверки внешней копии удалить локальный экземпляр','Remove the local copy after external verification')}</label>{/if}
        {/if}
      {:else}
        {#if wizardStep===2||creatingScheduleProfile}
          <h3>{sourceMode==='applications'?tr('Выберите приложения','Choose applications'):tr('Выберите файлы и папки','Choose files and folders')}</h3>
        {#if sourceMode==='applications'}
          <input aria-label={tr('Поиск приложений','Search applications')} placeholder={tr('Найти приложение…','Find an application…')} bind:value={appSearch}/>
          {#if catalogError}<small class="warning">{catalogError}</small>{/if}
          <div class="scroll ubr-apps">{#each filteredApps as a (a.id)}<div class="source-row"><div><strong>{a.name}</strong><small>{a.version||tr('Версия неизвестна','Version unknown')} · {a.running?tr('Запущено','Running'):tr('Установлено','Installed')}</small></div><button class="button" disabled={disabled||selectedApps.some(x=>x.id===a.id)} onclick={()=>addApplication(a)}>{selectedApps.some(x=>x.id===a.id)?tr('Добавлено','Added'):tr('Добавить','Add')}</button></div>{:else}<small>{tr('Нет подходящих приложений','No matching applications')}</small>{/each}</div>
          <small>{tr('Копируются найденные файлы пакетов, а не гарантированно всё приложение. Проверьте конфигурацию и дополнительные данные.','Copies contain detected package files, not necessarily the complete application. Review configuration and additional data.')}</small>
        {/if}
        {#if sourceMode==='files'}<button class="button" disabled={disabled} onclick={()=>browse('/opt')}>{tr('Выбрать файлы и каталоги','Choose files and folders')}</button>{/if}
        <details class="choice" open={creatingScheduleProfile||(sourceMode==='files'&&!!paths.length)}><summary>{tr('Состав и дополнительные данные','Contents and additional data')} · {paths.length}</summary>
          {#if selectedApps.length}<small>{tr('Добавленные приложения','Added applications')}: {selectedApps.map(a=>a.name).join(', ')}</small>{/if}
          <div class="scroll">{#each paths as p}<div class="source-row"><code>{p}</code><button class="button" disabled={disabled} aria-label={tr(`Убрать ${p}`,`Remove ${p}`)} onclick={()=>removePath(p)}>×</button></div>{:else}<small>{tr('Пока ничего не выбрано','Nothing selected yet')}</small>{/each}</div>
          {#if hints.length}<details open><summary>{tr('Найденные дополнительные данные — проверьте','Suggested additional data — review')}</summary>{#each hints as p}<div class="source-row"><code>{p}</code><button class="button" disabled={disabled||paths.some(a=>a===p||p.startsWith(a+'/'))} onclick={()=>appendPaths([p])}>+</button></div>{/each}</details>{/if}
          {#each presets as p}<button class="button source" disabled={disabled} onclick={()=>addPreset(p)}>{presetName(p)} <span>+</span></button>{/each}
          <button class="button" disabled={disabled} onclick={()=>browse('/opt')}>{tr('Добавить файлы и каталоги','Add files and folders')}</button>
          <details><summary>{tr('Любой установленный пакет','Any installed package')}</summary><input aria-label={tr('Поиск пакетов','Search packages')} placeholder={tr('Название пакета…','Package name…')} bind:value={packageSearch}/><select aria-label={tr('Пакет','Package')} bind:value={packageName} disabled={disabled}><option value="">—</option>{#each filteredPackages as p}<option value={p.name}>{p.name} · {p.version}</option>{/each}</select><small>{tr('Показано до 100 совпадений; уточните поиск.','Up to 100 matches; refine search.')}</small><button class="button" disabled={disabled||!packageName||!filteredPackages.some(p=>p.name===packageName)} onclick={addPackage}>{tr('Добавить файлы пакета','Add package files')}</button>{#if packageState==='unavailable'}<small>{tr('Инвентаризация пакетов недоступна.','Package inventory unavailable.')}</small>{/if}</details>
          <details><summary>{tr('Ручной выбор путей','Manual paths')}</summary><textarea aria-label={tr('Пути /opt','/opt paths')} rows="5" bind:value={pathText} disabled={disabled} placeholder="/opt/etc/my-service"></textarea></details>
          <details open={creatingScheduleProfile}><summary>{tr('Сохранить выбор для будущих копий','Save selection for future backups')}</summary><label>{tr('Название набора','Set name')}<input bind:value={name} maxlength="120" disabled={disabled}/></label><button class="button" disabled={disabled||!validPaths||!name.trim()} onclick={save}>{tr('Сохранить набор','Save set')}</button></details>
        </details>
        {#if picker}<div class="picker"><div class="head"><code>{folder}</code><button class="button" disabled={loading} onclick={()=>picker=false}>{tr('Закрыть','Close')}</button></div><div class="actions"><button class="button" disabled={disabled||folder==='/opt'} onclick={()=>browse(folder.slice(0,folder.lastIndexOf('/')))}>{tr('Вверх','Up')}</button><button class="button" disabled={disabled} onclick={()=>appendPaths([folder])}>{tr('Добавить текущий каталог','Add current folder')}</button></div><div class="scroll">{#each entries as e (e.path)}<div class="source-row">{#if e.kind==='directory'}<button class="button browse" disabled={disabled} onclick={()=>browse(e.path)}>▸ {e.name}</button>{:else}<span>{e.name}</span>{/if}<button class="button" disabled={disabled} aria-label={tr(`Добавить ${e.name}`,`Add ${e.name}`)} onclick={()=>appendPaths([e.path])}>+</button></div>{:else}<small>{tr('Нет доступных файлов','No available files')}</small>{/each}</div></div>{/if}
        {#if omissions}<p class="warning">{tr('Некоторые файлы пакетов пропущены','Some package files were omitted')}: {omissions}. {tr('Полнота копии приложения не подтверждена.','Complete application coverage is not established.')}</p>{/if}
        {#if !validSources}<p class="warning">{tr('Выберите данные для копирования (до 64 исходных путей) и исправьте недопустимые пути.','Select backup data (up to 64 source paths) and correct invalid paths.')}</p>{/if}

        {:else if wizardStep===3}
          <h3>{tr('Как защитить копию?','How should the backup be protected?')}</h3>
          <label class="check ubr-check"><input type="checkbox" bind:checked={encrypted} disabled={disabled}/><span><strong>{tr('Шифровать копию','Encrypt backup')}</strong><small>{tr('Рекомендуется для настроек и паролей.','Recommended for settings and passwords.')}</small></span></label>
          {#if encrypted}<div class="ubr-key-card"><strong>{tr('Ключ восстановления','Recovery key')}</strong><small>{tr('Создайте и сохраните ключ отдельно от архива.','Generate and save the key separately from the archive.')}</small><div class="actions"><button class="button" disabled={disabled} onclick={generateKey}>{tr('Создать ключ','Generate key')}</button><button class="button" disabled={disabled||!validKey} onclick={downloadRecoveryKey}><BackupIcon name="download" size={16}/>{tr('Скачать ключ','Download key')}</button></div><details><summary>{tr('Использовать существующий ключ','Use an existing key')}</summary><input aria-label={tr('Ключ восстановления','Recovery key')} type="password" bind:value={key} autocomplete="off" maxlength="64" disabled={disabled}/></details></div>{:else}<p class="warning">{tr('Незашифрованный архив может содержать пароли. Храните его защищённо.','An unencrypted archive may contain passwords. Store it securely.')}</p>{/if}
        {:else}
          <h3>{tr('Всё готово к созданию копии','Ready to create your backup')}</h3>
          <dl class="ubr-review"><div><dt>{tr('Содержимое','Contents')}</dt><dd>{sourceMode==='applications'?tr('Выбранные приложения','Selected applications'):tr('Выбранные файлы','Selected files')} · {paths.length} {tr('путей','paths')}</dd></div><div><dt>{tr('Защита','Protection')}</dt><dd>{encrypted?tr('С шифрованием','Encrypted'):tr('Без шифрования','Unencrypted')}</dd></div></dl>
          {@render manualDestination()}
          <details><summary>{tr('Состав копии и ограничения','Contents and limits')}</summary>{#each paths as p}<code>{p}</code>{/each}<small>{tr('Копирование без остановки служб; ссылки, прошивка и вложенные тома не входят. Лимит: 2 ГиБ / 8192 объекта.','File backup without stopping services; links, firmware and nested mounts are excluded. Limit: 2 GiB / 8192 entries.')}</small></details>
        {/if}
      {/if}
      {#if !creatingScheduleProfile&&wizardStep>1}
        <div class="wizard-footer ubr-flow-footer"><button class="button" disabled={loading||busy} onclick={wizardBack}>{tr('Назад','Back')}</button>
        {#if wizardStep<4}<button class="button primary" disabled={disabled||(sourceMode==='full'?!fullAvailable||(wizardStep===3&&fullEncrypt&&!validKey):!validSources||(wizardStep===3&&encrypted&&!validKey))} onclick={()=>wizardStep+=1}>{tr('Продолжить','Continue')} <BackupIcon name="chevron" size={16}/></button>
        {:else if sourceMode==='full'}<button class="button primary" disabled={disabled||!fullAvailable||(fullEncrypt&&!validKey)||!fullAck} onclick={fullCapture}>{tr('Создать полную копию','Create full backup')}</button>
        {:else}<button class="button primary" disabled={disabled||!validSources||(encrypted&&!validKey)||archives.length>=16} onclick={capture}>{tr('Создать копию','Create backup')}</button>{/if}
        </div>
      {/if}
    </div>
  {:else if view==='overview'}
    {#if restoreStatusKnown&&isRecoveryResult(currentRestoreState)}
      <div class="choice">
        <div class="head"><div><strong>{tr('Последнее восстановление','Last recovery')}</strong><small>{currentRestoreState.startsWith('restored')?tr('Система восстановлена','System restored'):tr('Прежняя система возвращена','Previous system recovered')}{#if currentRestoreState.endsWith('_unverified')} · {tr('Требует внимания','Needs attention')}{/if}</small></div><button class="button" disabled={loading||busy} onclick={()=>switchView('restore')}>{tr('Подробности','Details')}</button></div>
      </div>
    {/if}
    <BackupHub {locale} rows={archiveRows} {remoteSources} {remoteCatalogLoading} {remoteProfileError} onRemoteImport={openRemoteImport} {available} storageOK={available&&!storageError&&!fullStorageError} {disabled} uploadDisabled={disabled||archives.length>=16} onCreate={()=>newBackup()} onRestore={()=>openSystemRestore()} onAll={()=>switchView('archives')} onUpload={openImport} onOpen={openBackupRow} onFiles={r=>openFullRestore(r.a)} onDownload={download} onVerify={verifyBackupRow} onExport={r=>{if(r.full){openFullRestore(r.a);fullExporting=true;}else openArchive(r.a,'export');}} onDelete={deleteBackupRow}/>
  {:else if view==='restore'}
    <div class="wizard ubr-flow ubr-simple-restore" data-testid="simple-restore">
      <div class="head"><div><strong class="ubr-flow-title">{tr('Восстановить систему','Restore system')}</strong><small>{tr('Верните приложения, настройки и данные из полной резервной копии.','Recover apps, settings and data from a full backup.')}</small></div><button class="button" disabled={loading||busy} onclick={()=>switchView('overview')}>{tr('Назад','Back')}</button></div>
      {#if busy||uploading}
        <BackupOperationProgress {locale} mode={uploading||job.kind?.startsWith('full-current-prepare')?'restore':job.kind==='full-capture'?'capture':'job'} {job} {busy} {uploading} {uploadLoaded} {uploadTotal} restoreState={currentRestoreState} statusKnown={restoreStatusKnown}/>
        <div class="ubr-progress-actions">{#if uploading}<button class="button" onclick={()=>uploadXHR?.abort()}>{tr('Отменить','Cancel')}</button>{:else}<button class="button" disabled={loading||job.state==='cancelling'} onclick={cancel}>{tr('Отменить','Cancel')}</button>{/if}</div>
      {:else if !restoreStatusKnown}
        <BackupOperationProgress {locale} mode="restore" {job} restoreState={currentRestoreState} statusKnown={restoreStatusKnown}/>
      {:else if currentRestoreState==='prepared'}
        <BackupOperationProgress {locale} mode="restore" {job} restoreState={currentRestoreState} statusKnown={restoreStatusKnown}/>
        <div class="ubr-progress-context"><strong>{tr('Всё готово к восстановлению','Ready to restore')}</strong><small>{tr('Копия проверена. RouterForge вернёт приложения и настройки и сам перезапустит службы. Текущие данные будут заменены; настройки KeeneticOS останутся прежними.','The backup is verified. RouterForge will restore apps and settings and restart services. Current data will be replaced; KeeneticOS settings are unchanged.')}</small>{#if job.kind==='full-current-prepare-direct'&&job.full?.archive}<small>{systemCopyTitle(job.full.archive)}</small>{/if}<small>{tr('Версии Core и Admin сохраняются. Допустимые сторонние стартовые файлы будут принадлежать root.','Core and Admin versions are retained. Eligible third-party startup files will be root-owned.')}</small></div>
        <div class="ubr-progress-actions"><button class="button" disabled={disabled} onclick={discardCurrentVolume}>{tr('Отменить подготовку','Discard preparation')}</button><button class="button primary" disabled={disabled} onclick={()=>activateCurrentVolume(true)}>{tr('Восстановить систему','Restore system')}</button></div>
      {:else if ['activation_pending','switching'].includes(currentRestoreState)}
        <BackupOperationProgress {locale} mode="restore" {job} restoreState={currentRestoreState} statusKnown={restoreStatusKnown}/>
        {#if currentRestoreState==='activation_pending'}<details><summary>{tr('Если запуск не начался','If recovery did not start')}</summary><div class="ubr-progress-actions"><button class="button" disabled={disabled} onclick={activateCurrentVolume}>{tr('Повторить запуск','Retry activation')}</button></div></details>{/if}
      {:else if ['restored','rolled_back','restored_unverified','rolled_back_unverified'].includes(currentRestoreState)}
        <BackupOperationProgress {locale} mode="restore" {job} restoreState={currentRestoreState} statusKnown={restoreStatusKnown}/>
        <div class="ubr-progress-actions"><button class="button primary" onclick={()=>switchView('overview')}>{tr('Готово','Done')}</button></div>
        <details><summary>{tr('Страховочная копия','Safety copy')}</summary><div class="ubr-progress-actions"><button class="button" disabled={disabled} onclick={forgetCurrentVolume}>{tr('Удалить страховочную копию','Delete safety copy')}</button></div></details>
      {:else if currentRestoreState==='recovery_required'}
        <div class="choice" role="alert"><strong class="err">{tr('Восстановление прервано','Recovery interrupted')}</strong><small>{tr('Данные для восстановления сохранены. Не удаляйте их и не запускайте повторное восстановление.','Recovery data is retained. Do not remove it or start another recovery.')}</small><button class="button" onclick={()=>switchView('journal')}>{tr('Подробности','Details')}</button></div>
      {:else if ['incomplete','activation_failed'].includes(currentRestoreState)}
        <div class="choice" role="alert"><strong>{tr('Восстановление не началось','Recovery did not start')}</strong><small>{tr('Действующая система не заменена. Отмените незавершённую подготовку перед повтором.','The live system was not replaced. Discard the incomplete preparation before retrying.')}</small><button class="button" disabled={disabled} onclick={discardCurrentVolume}>{tr('Отменить подготовку','Discard preparation')}</button></div>
      {:else if currentRestoreState==='idle'}
        <label>{tr('Где находится копия?','Where is your backup?')}<select bind:value={systemSource} disabled={disabled} onchange={(e)=>chooseSystemSource(e.currentTarget.value)}><option value="local">{tr('На роутере','On the router')}</option><option value="computer">{tr('На компьютере','On your computer')}</option>{#each nativeProfiles as p (p.id)}<option value={'nas:'+p.id}>{p.name} · NAS</option>{/each}{#each otherMounts as m (m.id)}<option value={m.id}>{m.label||m.point} · USB / SMB</option>{/each}</select></label>
        {#if !nativeProfiles.length}<button class="button" disabled={disabled} onclick={()=>switchView('storage')}>{tr('Подключить сетевое хранилище','Connect network storage')}</button>{/if}
        {#if systemSource==='computer'}<label>{tr('Резервная копия','Backup file')}<input type="file" accept=".rff" disabled={disabled} onchange={selectUpload}/></label>{#if uploadFile&&!systemFileReady}<small class="warning">{tr('Выберите полную копию RFF поддерживаемого размера.','Choose a full RFF backup of a supported size.')}</small>{/if}
        {:else if systemLoadingCopies||loading}<small role="status">{tr('Ищем резервные копии…','Finding backups…')}</small>
        {:else if systemRows.length}<label>{tr('Какую копию восстановить?','Which backup should be restored?')}<select bind:value={systemArchive} disabled={disabled} onchange={(e)=>chooseSystemArchive(e.currentTarget.value)}><option value="">{tr('Выберите дату копии','Choose the backup date')}</option>{#each systemRows as a (a.name)}<option value={a.name}>{systemCopyTitle(a)}</option>{/each}</select></label>
        {:else}<small>{tr('Полные копии не найдены. Выберите другое хранилище или файл с компьютера.','No full backups found. Choose another storage location or a file from your computer.')}</small>{/if}
        {#if systemEncrypted}<label>{tr('Ключ восстановления','Recovery key')}<input type="password" maxlength="64" autocomplete="off" bind:value={key} disabled={disabled}/></label>
        {:else if systemUnknownKey}<details><summary>{tr('Копия защищена ключом?','Is the backup encrypted?')}</summary><label>{tr('Ключ восстановления','Recovery key')}<input type="password" maxlength="64" autocomplete="off" bind:value={key} disabled={disabled}/></label></details>{/if}
        <small>{tr('Мы проверим копию и подготовим систему. До окончательного подтверждения ничего не будет заменено.','We will verify the backup and prepare the system. Nothing will be replaced until you confirm.')}</small>
        <button class="button primary" disabled={disabled||!systemReady} onclick={startSystemPreparation}>{tr('Продолжить','Continue')}</button>
        <details class="ubr-advanced"><summary>{tr('Другие варианты восстановления','Other recovery options')}</summary><div class="stack"><button class="button" disabled={disabled} onclick={()=>switchView('archives')}>{tr('Восстановить отдельные файлы','Recover individual files')}</button><button class="button" disabled={disabled} onclick={()=>switchView('entware')}>{tr('Подготовить отдельный накопитель','Prepare a separate drive')}</button><button class="button" disabled={disabled} onclick={()=>switchView('storage')}>{tr('Настроить хранилище NAS','Configure NAS storage')}</button></div></details>
      {:else}<small class="warning">{tr('Неизвестное состояние восстановления. Обновите страницу.','Unknown recovery state. Refresh the page.')}</small>{/if}
      {#if !busy&&!uploading&&job.kind==='full-current-prepare-direct'&&job.state==='failed'}<div class="choice" role="alert"><strong>{simpleFailure(job.error)}</strong>{#if job.error_detail}<details><summary>{tr('Технические сведения','Technical details')}</summary><code>{job.error_detail}</code></details>{/if}{#if currentRestoreState==='idle'&&job.full?.archive?.name&&systemSource!=='local'}<button class="button" disabled={disabled} onclick={()=>openSystemRestore(job.full.archive)}>{tr('Повторить с сохранённой копией','Retry with the saved copy')}</button>{/if}</div>{/if}
    </div>
  {:else if view==='entware'}
    <div class="head"><button class="button" disabled={recoveryBusy} onclick={()=>switchView('restore')}>{tr('Назад к восстановлению','Back to recovery')}</button></div>
    <RFFRecovery {locale} bind:operationBusy={recoveryBusy}/>
  {:else if view==='archives'}
    {#if !importing&&!fullSelected&&!selectedArchive}
      <BackupHub mode="archives" {locale} rows={archiveRows} {remoteSources} {remoteCatalogLoading} {remoteProfileError} onRemoteImport={openRemoteImport} {available} storageOK={available&&!storageError&&!fullStorageError} {disabled} uploadDisabled={disabled||archives.length>=16} onCreate={()=>newBackup()} onRestore={()=>openSystemRestore()} onAll={()=>switchView('archives')} onUpload={openImport} onOpen={openBackupRow} onFiles={r=>openFullRestore(r.a)} onDownload={download} onVerify={verifyBackupRow} onExport={r=>{if(r.full){openFullRestore(r.a);fullExporting=true;}else openArchive(r.a,'export');}} onDelete={deleteBackupRow}/>
    {:else}
      <div class="head"><button class="button" disabled={loading||uploading} onclick={()=>switchView('archives')}>{tr('Назад к копиям','Back to backups')}</button></div>
    {/if}
    {#if importing}<div class="wizard ubr-flow"><div class="head"><strong>{tr('Загрузить резервную копию','Upload backup')}</strong><button class="button" disabled={loading} onclick={()=>{importing=false;clearKey();}}>{tr('Закрыть','Close')}</button></div><label>{tr('Источник','Source')}<select bind:value={importMode} disabled={disabled} onchange={()=>{clearKey();uploadFile=null;}}><option value="browser">{tr('Файл с компьютера','File from computer')}</option><option value="local">{tr('Файл в /opt (в том числе загруженный по SFTP)','File in /opt (including SFTP uploads)')}</option><option value="external">USB / SMB</option></select></label>{#if importMode==='browser'}<label>{tr('Файл резервной копии','Backup file')}<input type="file" disabled={disabled} onchange={selectUpload}/></label>{#if uploadFile}<small>{uploadFile.name} · {bytes(uploadFile.size)}</small>{#if uploadFormat}<small>{uploadFormat.label} · {uploadFormat.encrypted?tr('Зашифрован','Encrypted'):tr('Без шифрования','Unencrypted')}</small>{/if}{#if !importValid}<p class="err">{tr('Выберите непустой RFF, RFUB или TAR.GZ размером не более 2 ГиБ + 64 МиБ.','Choose a nonempty RFF, RFUB or TAR.GZ no larger than 2 GiB + 64 MiB.')}</p>{/if}{/if}<small>{tr('Используйте доверенное соединение. После загрузки копия будет проверена.','Use a trusted connection. The backup will be checked after upload.')}</small>{:else if importMode==='local'}<label>{tr('Путь к архиву','Archive path')}<input bind:value={importSource} oninput={(e)=>{localImportEncrypted=e.currentTarget.value.endsWith('.rfub');clearKey();}} placeholder="/opt/tmp/backup.rff" disabled={disabled}/></label><label class="check"><input type="checkbox" bind:checked={localImportEncrypted} disabled={disabled}/>{tr('Для архива нужен ключ восстановления','Archive requires a recovery key')}</label><small>{tr('Поддерживаются RFF, RFUB и TAR.GZ с манифестом. Формат проверяется по содержимому.','RFF, RFUB and TAR.GZ with a manifest are supported. Format is determined from content.')}</small>{:else}<label>{tr('Хранилище','Storage')}<select bind:value={mountId} disabled={disabled} onchange={()=>{externalRows=[];importName='';clearKey();}}><option value="">—</option>{#each mounts as m}<option value={m.id}>{m.kind.toUpperCase()} · {m.point} · {m.fs}</option>{/each}{#each nativeProfiles as p (p.id)}<option value={'nas:'+p.id}>{p.name} · SMB</option>{/each}</select></label><button class="button" disabled={disabled||!mountId} onclick={loadExternalArchives}>{tr('Показать копии','List backups')}</button><label>{tr('Копия в хранилище','Backup in storage')}<select bind:value={importName} disabled={disabled} onchange={()=>{externalEncrypted=true;clearKey();}}><option value="">—</option>{#each externalRows as a}<option value={a.name}>{a.name} · {bytes(a.size)}</option>{/each}</select></label>{#if importName.endsWith('.rff')}<label class="check"><input type="checkbox" bind:checked={externalEncrypted} onchange={clearKey}/>{tr('Архив зашифрован','Archive is encrypted')}</label>{/if}{/if}{#if importEncrypted}<label>{tr('Ключ восстановления','Recovery key')}<input type="password" autocomplete="off" bind:value={key} maxlength="64" disabled={disabled}/></label>{/if}<small>{tr('Исходник не удаляется. Импорт проверяет весь архив до публикации локальной копии.','The source remains. Import verifies the complete archive before publishing a local copy.')}</small>{#if uploading}<BackupOperationProgress {locale} {job} {uploading} {uploadLoaded} {uploadTotal}/><div class="ubr-progress-actions"><button class="button" onclick={()=>uploadXHR?.abort()}>{tr('Отменить','Cancel')}</button></div>{:else}<button class="button primary" disabled={disabled||!importValid||(importEncrypted&&!validKey)||archives.length>=16} onclick={importArchive}>{tr('Загрузить и проверить','Upload and verify')}</button>{/if}</div>{/if}
     {#if fullStorageError}<p class="err">{tr('Хранилище полных копий недоступно','Full backup storage unavailable')}</p>{/if}
     {#if fullSelected}
       <div class="wizard ubr-restore-wizard ubr-flow">
         <div class="head"><strong>{fullExporting?tr('Копировать полную копию','Copy full backup'):tr('Восстановление файлов из полной копии','Recover files from full backup')}</strong><button class="button" disabled={loading} onclick={()=>{closeWizard();}}>{tr('Закрыть','Close')}</button></div>
         {#if !fullExporting}<div class="choice"><strong>{tr('Сначала проверим архив','First, verify the archive')}</strong><small>{tr('После проверки можно просмотреть содержимое и извлечь файлы в закрытый каталог на текущем Entware. Действующие файлы и службы не изменяются.','After verification, you can preview the contents and extract files into a private directory on the current Entware volume. Live files and services are not changed.')}</small><small class="warning">{tr('Для восстановления всей системы используйте главный экран «Восстановить».','To restore the entire system, use Recover on the main screen.')}</small></div>{/if}
         <small>{fullSelected.name}</small>
         {#if fullSelected.format}<small>RFF v{fullSelected.format.version||2} · {fullSelected.format.encrypted?tr('Зашифрован','Encrypted'):tr('Без шифрования','Unencrypted')}</small>{:else}<label class="check"><input type="checkbox" bind:checked={fullVerifyEncrypted} onchange={clearKey}/>{tr('Архив зашифрован','Archive is encrypted')}</label>{/if}
         {#if fullVerifyEncrypted}<label>{tr('Файл ключа восстановления','Recovery key file')}<input type="file" accept=".txt" disabled={disabled} onchange={readFullKey}/></label><details><summary>{tr('Ввести ключ вручную','Enter key manually')}</summary><input aria-label={tr('Ключ восстановления','Recovery key')} type="password" autocomplete="off" bind:value={key} maxlength="64" disabled={disabled}/></details>{/if}
         {#if fullExporting}
         <label>{tr('Хранилище','Storage')}<select bind:value={fullDestination} disabled={disabled}><option value="">{tr('Выберите подключённый USB или SMB','Select a mounted USB or SMB destination')}</option>{#each mounts.filter(m=>m.same_filesystem===false) as m}<option value={m.id}>{mountTitle(m)} · {m.label||m.point}</option>{/each}{#each nativeProfiles as p (p.id)}<option value={'nas:'+p.id}>{p.name} · SMB</option>{/each}</select></label>
         <button class="button primary" disabled={disabled||!fullDestination||(fullVerifyEncrypted&&!validKey)} onclick={fullExport}>{tr('Скопировать','Copy')}</button>
         {:else}
         <div class="actions ubr-restore-actions"><button class="button" disabled={disabled||(fullVerifyEncrypted&&!validKey)} onclick={()=>fullVerify()}>{tr('Только проверить','Verify only')}</button><button class="button primary" disabled={disabled||(fullVerifyEncrypted&&!validKey)} onclick={()=>fullVerify(true)}>{tr('Проверить и открыть содержимое','Verify and view contents')}</button></div>{/if}
       </div>
     {/if}
    {#if selectedArchive}<div class="wizard ubr-flow"><div class="head"><strong>{archiveAction==='export'?tr('Копировать на USB/SMB','Copy to USB/SMB'):archiveAction==='inspect'?tr('Восстановить файлы из копии','Recover files from backup'):tr('Проверка архива','Verify archive')}</strong><button class="button" disabled={loading} onclick={()=>{selectedArchive=null;archiveAction='';clearKey()}}>{tr('Закрыть','Close')}</button></div><code>{selectedArchive.name}</code>{#if isEncrypted(selectedArchive)}<label>{tr('Ключ восстановления','Recovery key')}<input type="password" autocomplete="off" bind:value={key} maxlength="64" disabled={disabled}/></label>{/if}{#if archiveAction==='export'}<label>{tr('Куда сохранить копию','Copy destination')}<select bind:value={mountId} disabled={disabled}><option value="">—</option>{#each mounts as m}<option value={m.id} disabled={m.same_filesystem===true}>{mountTitle(m)} · {m.point}</option>{/each}{#each nativeProfiles as p (p.id)}<option value={'nas:'+p.id}>{p.name} · SMB</option>{/each}</select></label>{#if selectedMountSame}<p class="warning">{tr('Этот том совпадает с Entware. Выберите другой.','This is the Entware filesystem. Choose another.')}</p>{/if}<small>{tr('Отдельный подключённый том с hardlink и fsync. Исходная копия сохраняется.','Separate mounted volume supporting hardlinks and fsync. The original remains.')}</small>{/if}<button class="button primary" disabled={disabled||(isEncrypted(selectedArchive)&&!validKey)||(archiveAction==='export'&&(!mountId||selectedMountSame))} onclick={archiveSubmit}>{archiveAction==='inspect'?tr('Проверить и выбрать файлы','Verify and select files'):archiveAction==='export'?tr('Сохранить копию','Save copy'):tr('Проверить','Verify')}</button></div>{/if}
  {:else if view==='profiles'}
    <div class="head"><strong>{tr('Сохранённые наборы файлов','Saved file sets')}</strong><button class="button" onclick={()=>switchView('storage')}>{tr('Назад к настройкам','Back to settings')}</button></div>
    {#each profiles as p (p.id)}<div class="archive"><div><strong>{p.name}</strong><small>{p.paths.length} {tr('путей','paths')}</small></div><div class="actions"><button class="button" disabled={disabled} onclick={()=>newBackup(p,true)}>{tr('Использовать / изменить','Use / edit')}</button><button class="button" disabled={disabled} onclick={()=>removeProfile(p)}>{tr('Удалить','Delete')}</button></div></div>{:else}<div class="empty">{tr('Сохранённых профилей пока нет','No saved profiles yet')}</div>{/each}<button class="button" disabled={disabled} onclick={()=>newBackup()}>{tr('Новый профиль','New profile')}</button>
  {:else if view==='schedules'}
    <BackupSchedules {locale} {active} initialProfile={scheduleProfile} onCreateProfile={createScheduleProfile}/>
  {:else if view==='storage'}
    <div class="wizard ubr-flow ubr-settings"><div class="head"><div><strong class="ubr-flow-title">{tr('Хранилища и настройки','Storage and settings')}</strong><small>{tr('Локальные и сетевые хранилища, наборы и история','Local and network storage, selections and history')}</small></div></div>
      <div class="ubr-review-row"><BackupIcon name="drive" size={24}/><span><strong>{tr('Основной накопитель','Main drive')}</strong><small>{tr('Здесь сохраняются локальные копии. При поломке накопителя они могут быть потеряны.','Local backups are saved here and may be lost if the drive fails.')}</small></span></div>
      {#each otherMounts as m}<div class="ubr-review-row"><BackupIcon name="drive"/><span><strong>{tr('Подключённое хранилище','Connected storage')}</strong><small>{mountNote(m)}</small><details><summary>{tr('Сведения о накопителе','Drive details')}</summary><code>{m.point}</code><small>{mountTitle(m)}</small></details></span></div>{:else}{#if mountsError}<small>{mountsError}</small>{/if}{/each}
      <BackupStorageProfiles {locale} {mounts} {disabled} onchange={loadNativeProfiles}/>
      <button class="ubr-choice-card" onclick={()=>switchView('profiles')}><BackupIcon name="apps" size={22}/><span><strong>{tr('Сохранённые наборы','Saved selections')}</strong><small>{tr('Управляйте наборами приложений и файлов для повторного копирования.','Manage reusable application and file selections.')}</small></span><BackupIcon name="chevron" size={17}/></button>
      <button class="ubr-choice-card" onclick={()=>switchView('journal')}><BackupIcon name="restore" size={22}/><span><strong>{tr('История операций','Operation history')}</strong><small>{tr('Результаты, продолжение и отмена предыдущих операций.','Results, continuation and reversal of previous operations.')}</small></span><BackupIcon name="chevron" size={17}/></button>
      <details class="ubr-advanced"><summary>{tr('Дополнительные инструменты','Advanced tools')}</summary>
        <small>{tr('Системные точки и прежние копии DNS, NFQWS и настроек.','System restore points and legacy backups of DNS, NFQWS and settings.')}</small><button class="button" disabled={busy||loading||toolsDisabled} onclick={onOpenTools}>{tr('Открыть системные инструменты','Open system tools')}</button>
        <details><summary>{tr('Накопитель и форматы копий','Drive and backup formats')}</summary><code>/opt</code>{#each sameMounts as m}<small>{m.point} · {tr('тот же том','same filesystem')}</small>{/each}<small>{tr('RFUB / TAR.GZ: до 2 ГиБ данных, 8192 объектов и 16 локальных выборочных архивов. RFF использует отдельный формат; импорт и сетевой транспорт пока ограничены размером архива.','RFUB / TAR.GZ: up to 2 GiB of data, 8192 entries and 16 local selected-data archives. RFF is a separate format; imports and network transport still have an archive-size limit.')}</small></details>
      </details>
    </div>
  {:else}
  {#if job.kind==='inspect'&&!busy&&job.result}<div class="wizard"><div class="head"><strong>{tr('Выберите файлы для восстановления','Choose files to recover')}</strong><button class="button" disabled={disabled} onclick={()=>loadPreview(0)}>{tr('Открыть список файлов','Open file list')}</button></div>{#if previewID===job.id}<label class="check"><input type="checkbox" bind:checked={restoreAll} disabled={disabled}/>{tr('Извлечь все файлы архива','Extract all archive files')}</label><small>{tr('Выбрано путей','Selected paths')}: {restorePaths.length}/64 · {previewTotal} {tr('записей','entries')}</small><div class="scroll">{#each previewPage as entry}<label class="check"><input type="checkbox" checked={restorePaths.includes(entry.path)} disabled={disabled||restoreAll||entry.path==='opt'||(!restorePaths.includes(entry.path)&&restorePaths.length>=64)} onchange={()=>toggleRestore(entry.path)}/><span><code>{entry.path.startsWith('keeneticos/')?'KeeneticOS / '+entry.path.split('/').pop():'/'+entry.path}</code>{#if entry.path.startsWith('keeneticos/')}<small>{tr('Только извлечение; не применяется к живой системе','Extraction only; not applied to the live system')}</small>{/if}<small>{entry.directory?tr('Каталог','Directory'):bytes(entry.size)} · {Number(entry.mode).toString(8)}</small></span></label>{/each}</div><div class="actions"><button class="button" disabled={disabled||previewOffset===0} onclick={()=>loadPreview(Math.max(0,previewOffset-100))}>{tr('Назад','Previous')}</button><small>{previewOffset+1}–{Math.min(previewOffset+100,previewTotal)} / {previewTotal}</small><button class="button" disabled={disabled||previewOffset+100>=previewTotal} onclick={()=>loadPreview(previewOffset+100)}>{tr('Далее','Next')}</button></div>{#if job.result.archive.name.endsWith('.rfub')}<label>{tr('Ключ восстановления','Recovery key')}<input type="password" autocomplete="off" bind:value={key} maxlength="64" disabled={disabled}/></label>{/if}<p class="warning">{tr('Извлечение создаёт отдельный закрытый каталог с незашифрованными данными и манифестом. Действующие файлы, права и службы не изменяются. До четырёх каталогов извлечения; удаление старых каталогов выполняется вручную после проверки.','Extraction creates a separate private directory with plaintext data and a manifest. Live files, permissions and services are unchanged. Up to four extraction directories; remove old directories manually after inspection.')}</p><button class="button primary" disabled={disabled||!restoreReady} onclick={stageRestore}>{tr('Подготовить файлы к восстановлению','Prepare files for recovery')}</button>{/if}</div>{/if}
  {#if job.kind==='inspect'&&!busy&&job.result&&job.migration}
    <details class="ubr-advanced"><summary>{tr('Дополнительные сведения о составе и совместимости','Advanced coverage and compatibility details')}</summary><div class="stack">
      <div class="head"><strong>{tr('Миграция роутера','Router migration')}</strong><small>{tr('Только анализ','Read-only analysis')}</small></div>
      <div class="choice"><strong>{tr('Состав копии','Backup coverage')}</strong><small>{job.migration.root_included?tr('Корень Entware включён','Entware root included'):tr('Выборочная копия Entware или только KeeneticOS','Partial Entware or KeeneticOS-only backup')} · {tr('Пропущено','Skipped')}: {job.migration.skipped} · {tr('Исключено','Excluded')}: {job.migration.excluded}</small><small>{job.migration.running_config?tr('Содержит running-config KeeneticOS (только извлечение)','Contains KeeneticOS running-config (extraction only)'):tr('running-config отсутствует','running-config absent')} · {job.migration.startup_config_supplied?tr('startup-config из пользовательского файла','startup-config from supplied file'):tr('startup-config отсутствует','startup-config absent')}</small></div>
      <button class="button" disabled={disabled} onclick={downloadMigration}>{tr('Скачать отчёт миграции (JSON)','Download migration report (JSON)')}</button>
      <small>{tr('Штатное восстановление KeeneticOS выполняется через веб-интерфейс с сохранённым startup-config. Не загружайте running-config вместо него. Происхождение предоставленного startup-config не подтверждается автоматически. Перед миграцией проверьте модель, версию ОС, ABI и наличие ключей. Владельцы, ссылки и полнота восстановления не подтверждены.','Native KeeneticOS recovery uses the web UI and a saved startup-config. Do not upload running-config instead. The supplied startup-config provenance is not automatically certified. Check model, OS version, ABI and keys before migration. Ownership, links and recovery completeness are not certified.')}</small>
      {#if job.migration.source_inventory==='available'}
        <div class="choice"><strong>{tr('Пакеты из резервной копии','Packages from backup')} · {job.migration.source_packages}</strong><small>{job.migration.target_inventory==='available'?tr('Пакетов на текущем Entware','Packages on current Entware')+': '+job.migration.target_packages:tr('База пакетов целевого Entware недоступна','Target package database unavailable')}</small><small>{tr('Совпадают','Match')}: {job.migration.matched} · {tr('Отсутствуют','Missing')}: {job.migration.missing} · {tr('Другая версия','Version differs')}: {job.migration.version_different} · {tr('Другая архитектура','Architecture differs')}: {job.migration.architecture_different} · {tr('Неизвестно','Unknown')}: {job.migration.unknown+job.migration.architecture_unknown} · {tr('Только на цели','Target only')}: {job.migration.target_only}</small></div>
        {#if job.migration.source_pending||job.migration.target_pending}<p class="warning">{tr('Есть незавершённые пакетные операции. Состав или сравнение может быть неполным.','Incomplete package operations detected. Inventory or comparison may be incomplete.')}</p>{/if}
        <button class="button" disabled={disabled} onclick={()=>loadMigration(0)}>{tr('Сравнить пакеты','Compare packages')}</button>
        {#if migrationID===job.id}
          <div class="scroll">{#each migrationRows as row}<div class="choice"><strong>{row.name}</strong><small>{migrationState(row.state)}</small><small>{tr('Архив','Backup')}: {row.source_version||'—'} {row.source_architecture||''} → {tr('Текущий','Current')}: {row.target_version||'—'} {row.target_architecture||''}</small></div>{:else}<small>{tr('Нет записей','No rows')}</small>{/each}</div>
          <div class="actions"><button class="button" disabled={disabled||migrationOffset===0} onclick={()=>loadMigration(Math.max(0,migrationOffset-100))}>{tr('Назад','Back')}</button><small>{migrationOffset+1 > migrationTotal ? migrationTotal : migrationOffset+1}–{Math.min(migrationOffset+100,migrationTotal)} / {migrationTotal}</small><button class="button" disabled={disabled||migrationOffset+100>=migrationTotal} onclick={()=>loadMigration(migrationOffset+100)}>{tr('Далее','Next')}</button></div>
        {/if}
        <small>{tr('Список информационный. RouterForge не устанавливает пакеты автоматически и не применяет архивную базу opkg.','This list is informational. RouterForge does not install packages or apply the archived opkg database automatically.')}</small>
      {:else}<p class="warning">{job.migration.source_inventory==='absent'?tr('База opkg не вошла в архив. Для инвентаризации включите /opt/lib/opkg/status.','The opkg database was not included. Include /opt/lib/opkg/status to inventory packages.'):tr('Базу opkg из архива нельзя надёжно разобрать.','The archived opkg database cannot be reliably parsed.')}</p>{/if}
    </div></details>
  {/if}
  {#if job.recovery}<div class="choice"><strong>{tr('Файлы подготовлены, но ещё не восстановлены','Files prepared, not yet restored')}</strong><details><summary>{tr('Технические сведения','Technical details')}</summary><code>{job.recovery.directory}</code></details><small>{job.recovery.entries} · {bytes(job.recovery.bytes)} · {tr('Действующие файлы не изменены','Live files unchanged')}</small><button class="button" disabled={disabled} onclick={()=>previewApply(job.recovery.directory.split('/').pop())}>{tr('Продолжить восстановление файлов','Continue file recovery')}</button></div>{/if}
  {#if job.apply_plan&&['planned','blocked','directories_required'].includes(job.state)}<div class="wizard"><div class="head"><strong>{tr('План восстановления файлов','File restore plan')}</strong><small>{job.apply_plan.files.length} / 64</small></div><p class="warning">{tr('Восстанавливаются обычные неисполняемые файлы в существующих каталогах приложений /opt/etc и /opt/var/lib. При замене сохраняются текущие права и владелец. Новые файлы создаются с правами 0600 от имени Admin; исходный владелец неизвестен. Служебная ссылка сохраняется до удаления страховочной копии. Перед применением остановите приложения самостоятельно.','Ordinary non-executable files in existing application directories under /opt/etc and /opt/var/lib can be restored. Replacement preserves current owner and permissions. New files use mode 0600 and the Admin owner; original ownership is unknown. A private link remains until the safety copy is deleted. Stop affected applications before applying.')}</p><div class="scroll">{#each job.apply_plan.conflicts||[] as f}<div class="choice"><code>/{f.path}</code><small class:err={f.reason!=='MISSING_PARENT_PREPARATION'}>{conflictLabel(f.reason)}</small></div>{/each}{#each job.apply_plan.files as f}<div class="choice"><code>/{f.path}</code><small>{f.missing?tr('Создать · 0600','Create · 0600'):`${bytes(f.old_size)} → ${bytes(f.new_size)} · ${f.before===f.after?tr('Без изменений','Unchanged'):tr('Замена','Replace')}`}</small></div>{/each}</div>{#if job.state==='blocked'||job.state==='directories_required'}{#if job.state==='directories_required'&&job.apply_plan.digest&&job.apply_plan.directories?.length}<strong>{tr('Необходимо создать каталоги','Directories to create')}</strong><div class="scroll">{#each job.apply_plan.directories as dir}<div class="choice"><code>/{dir.path}</code><small>{tr('Создать · 0700','Create · 0700')}</small></div>{/each}</div><small>{tr('Каталоги создаются отдельным шагом и не удаляются при откате файлов. Существующие каталоги не меняются.','Directories are created separately and are not removed during file rollback. Existing directories stay unchanged.')}</small><label class="check"><input type="checkbox" bind:checked={quiescent} disabled={disabled}/>{tr('Приложения остановлены, посторонней записи нет','Applications stopped; no concurrent writers')}</label><button class="button primary" disabled={disabled||!quiescent} onclick={prepareDirectories}>{tr('Подготовить каталоги','Prepare directories')}</button>{:else}<p class="warning">{tr('Выберите только поддерживаемые файлы и извлеките их заново. Ничего не изменено.','Select only supported files and extract again. Nothing changed.')}</p>{/if}{:else}<label class="check"><input type="checkbox" bind:checked={quiescent} disabled={disabled}/>{tr('Приложения остановлены, посторонней записи нет','Applications stopped; no concurrent writers')}</label><button class="button primary" disabled={disabled||!quiescent} onclick={applyFiles}>{tr('Применить с возможностью отката','Apply with rollback')}</button>{/if}</div>{/if}
  {#if job.directory_preparation}<div class="choice"><strong>{tr('Подготовка каталогов','Directory preparation')} · {job.directory_preparation.created?.length||0}</strong>{#each job.directory_preparation.created||[] as p}<code>/{p}</code>{/each}<small>{tr('Созданные каталоги остаются, даже если операция прервана. Файлы ещё не применены.','Created directories remain even if the operation is interrupted. Files have not been applied.')}</small><button class="button primary" disabled={disabled} onclick={()=>previewApply(job.directory_preparation.stage)}>{tr('Обновить план восстановления','Refresh restore plan')}</button></div>{/if}
  {#if job.apply_receipt}<div class="choice"><strong>{stateName(job.apply_receipt.state)}</strong><code>{job.apply_receipt.id}</code><small>{tr('Страховочная копия находится в закрытом локальном хранилище. Для повторного восстановления созданных файлов удалите завершённую страховочную копию после проверки результата. Службы не запускались.','Safety copy is kept in private local storage. To restore newly created files again, delete the completed safety copy after checking the result. No services were started.')}</small></div>{/if}
  {#if view==='journal'}<div class="head"><div><strong class="ubr-flow-title">{tr('История операций','Operation history')}</strong><small>{tr('Последний результат и дополнительные операции','Latest result and advanced operations')}</small></div><button class="button" onclick={()=>switchView('overview')}>{tr('Назад','Back')}</button></div>{/if}

  {#if ['prepared','incomplete','activation_failed'].includes(currentRestoreState)}
    <div class="choice" role="status"><strong>{currentRestoreState==='prepared'?tr('Полная копия подготовлена','Full backup prepared'):currentRestoreState==='activation_failed'?tr('Восстановление не запущено','Recovery did not start'):tr('Подготовка не завершена','Preparation incomplete')}</strong>
      {#if currentRestoreState==='activation_failed'}<small class="err">{tr('Переключение не началось, прежнее дерево сохранено. Удалите подготовку перед повтором.','Switching did not begin; the previous tree is retained. Discard the stage before retrying.')}</small>{/if}
      {#if currentRestoreState==='prepared'}<button class="button primary" disabled={disabled} onclick={activateCurrentVolume}>{tr('Восстановить полную копию','Restore full backup')}</button>{/if}
      <button class="button" disabled={disabled} onclick={discardCurrentVolume}>{tr('Удалить подготовку','Discard stage')}</button>
    </div>
  {/if}
  {#if ['activation_pending','switching'].includes(currentRestoreState)}
    <div class="choice" role="status"><strong>{currentRestoreState==='switching'?tr('Переключение системы','Switching system'):tr('Запуск восстановления','Starting recovery')}</strong>
      <small>{tr('Веб-интерфейс может временно отключиться. Состояние обновится после переподключения.','The web interface may temporarily disconnect. Status will update after reconnection.')}</small>
      {#if currentRestoreState==='activation_pending'}<button class="button" disabled={disabled} onclick={activateCurrentVolume}>{tr('Повторить запуск','Retry activation')}</button>{/if}
    </div>
  {:else if currentRestoreState==='recovery_required'}
    <div class="choice" role="alert"><strong class="err">{tr('Восстановление прервано','Recovery interrupted')}</strong><small>{tr('Журнал и страховочные данные сохранены. Не удаляйте их и не запускайте повторное восстановление.','The journal and safety data are retained. Do not remove them or start another recovery.')}</small></div>
  {:else if ['restored','rolled_back','restored_unverified','rolled_back_unverified'].includes(currentRestoreState)}
    <BackupOperationProgress {locale} mode="restore" {job} restoreState={currentRestoreState} statusKnown={restoreStatusKnown}/>
    <div class="ubr-progress-actions"><button class="button" disabled={disabled} onclick={forgetCurrentVolume}>{tr('Удалить страховочную копию','Delete safety copy')}</button></div>
  {/if}

  {#if job.id&&job.kind?.startsWith('full-')}<div class="job" role="status">{#if busy||(job.kind==='full-capture'&&job.state==='full_verified')}<BackupOperationProgress {locale} mode={job.kind==='full-capture'?'capture':'job'} {job} {busy}/>{#if busy}<div class="ubr-progress-actions"><button class="button" disabled={loading||job.state==='cancelling'} onclick={cancel}>{tr('Отменить','Cancel')}</button></div>{/if}{:else}<div class="head"><strong>{stateName(job.state)}</strong></div><small>{job.entries||0} {tr('объектов','entries')} · {bytes(job.bytes)}</small>{/if}{#if job.error}<p class="err">{fullError(job.error)}</p>{/if}{#if job.error_detail}<details><summary>{tr('Техническая диагностика','Technical diagnostics')}</summary><code>{job.error_detail}</code></details>{/if}{#if job.full_preview}<div class="choice"><strong>{tr('Содержимое RFF','RFF contents')}</strong><small>{tr('Показано','Showing')} {job.full_preview.Sample.length} / {job.full_preview.Total} · /opt/tmp: {job.full_preview.ExcludedTmp?tr('исключён','excluded'):tr('нет записи об исключении','no omission record')}</small><details><summary>{tr('Пути и размеры','Paths and sizes')}</summary>{#each job.full_preview.Sample as entry}<div><code>{entry.Path}</code> · {entry.Kind==='excluded'?tr('исключён','excluded'):entry.Kind==='skipped'?tr('пропускается при извлечении','skipped during staging'):bytes(entry.Size)}</div>{/each}</details><small>{tr('RFF извлекает обычные файлы и каталоги в закрытый каталог на текущем томе Entware. Это не заменяет /opt и не активирует новую флешку. Для физического переноса используйте отдельный RFOM.','RFF extracts regular files and directories as plaintext on the current Entware volume. Use RFOM offline migration to replace the drive.')}</small>{#if job.full.format.encrypted}<label>{tr('Ключ восстановления','Recovery key')}<input type="password" maxlength="64" autocomplete="off" disabled={disabled} bind:value={key}/></label>{/if}<button class="button" disabled={disabled||(job.full.format.encrypted&&!validKey)} onclick={fullStage}>{tr('Подготовить извлечение','Prepare extraction')}</button><button class="button" disabled={disabled||(job.full.format.encrypted&&!validKey)} onclick={prepareCurrentVolume}>{tr('Подготовить для текущего тома','Prepare for the current volume')}</button></div>{/if}{#if job.state==='current_prepared'}<p class="warning">{tr('Дерево и пакеты управления проверены. Для переключения подтвердите восстановление.','The staged tree and management packages are verified. Confirm recovery to switch.')}</p>{/if}{#if job.full_stage}<small>{tr('Закрытый каталог','Private directory')}: <code>{job.full_stage}</code></small>{/if}{#if !busy&&job.external_copied}<p class="notice">{tr('Копия сохранена и проверена на внешнем хранилище.','Backup saved and verified on external storage.')}</p>{/if}{#if !busy&&job.full}<div class="choice ubr-result-card"><div class="ubr-review-row"><BackupIcon name="check" size={26}/><span><strong>{tr('Копия проверена','Backup verified')}</strong><small>{tr('Размер архива','Archive size')}: {bytes(job.full.archive.size)} · {job.full.format?.encrypted?tr('С шифрованием','Encrypted'):tr('Без шифрования','Unencrypted')}</small></span></div><small>{tr('Скачайте архив на компьютер. Если накопитель роутера выйдет из строя, локальная копия тоже может пропасть.','Download the archive to your computer. A local backup can be lost if the router drive fails.')}</small><div class="actions"><button class="button primary" disabled={disabled} onclick={()=>download({...job.full.archive,format:job.full.format})}><BackupIcon name="download" size={17}/>{tr('Скачать на компьютер','Download to computer')}</button><button class="button" disabled={disabled} onclick={()=>openFullRestore(job.full.archive,job.full.format?.encrypted)}>{tr('Восстановить файлы','Recover files')}</button></div><details><summary>{tr('Состав и технические сведения','Contents and technical details')}</summary>{#if job.full.format}<small>RFF v{job.full.format.version} · {job.full.format.compression} {job.full.format.profile||''}</small>{/if}<small>{tr('Исходные данные','Source data')}: {bytes(job.full.bytes)} · {tr('Пропуски и исключения','Omissions and exclusions')}: {job.full.omitted}</small>{#if job.full.duration_ms}<small>{tr('Время создания и проверки','Creation and verification time')}: {(job.full.duration_ms/1000).toFixed(1)} {tr('с','s')}</small>{/if}<code>{job.full.sha256}</code><small>{job.full.archive.name}</small>{#if job.full.native_config}<small>{tr('Архив содержит устаревшую запись конфигурации роутера.','This archive includes a legacy router configuration record.')}</small>{/if}</details></div>{/if}</div>{:else if job.id}<div class="job" role="status">{#if busy}<BackupOperationProgress {locale} {job} {busy}/><div class="ubr-progress-actions"><button class="button" disabled={loading||job.state==='cancelling'} onclick={cancel}>{tr('Отменить','Cancel')}</button></div>{:else}<div class="head"><strong>{stateName(job.state)} · {(job.kind==='capture'||job.kind==='scheduled-capture')?tr('Резервирование','Capture'):job.kind==='export'?tr('Копирование на хранилище','Copy to storage'):(job.kind==='import'||job.kind==='import-upload')?tr('Импорт','Import'):job.kind==='restore-stage'?tr('Извлечение','Extract'):job.kind==='apply-preview'?tr('План восстановления','Restore plan'):job.kind==='apply-prepare-dirs'?tr('Подготовка каталогов','Prepare directories'):job.kind==='apply'?tr('Восстановление','Restore'):job.kind==='apply-rollback'?tr('Откат','Rollback'):tr('Проверка','Verify')}</strong></div><div>{tr('Объектов','Entries')}: {job.entries||0} · {bytes(job.bytes)}</div>{/if}{#if job.error}<p class="err">{job.error==='BACKUP_KEENETICOS_CONFIG_UNAVAILABLE'?tr('Не удалось получить полную допустимую конфигурацию KeeneticOS (CLI). Архив не создан.','Could not read a valid bounded KeeneticOS CLI configuration. No archive created.'):fullError(job.error)} · {job.kind==='export'?tr('Проверьте внешнее хранилище перед повтором.','Inspect the external destination before retrying.'):job.kind.startsWith('apply')?tr('Проверьте план, ограничения и журнал восстановления. Не повторяйте применение при незавершённом журнале.','Inspect the plan, limits and restore journal. Do not retry application with an unfinished journal.'):tr('Проверьте список архивов перед повтором.','Inspect the archive list before retrying.')}</p>{/if}{#if !busy&&job.external_copied}<p class="notice">{tr('Копия сохранена и проверена на внешнем хранилище.','Backup saved and verified on external storage.')}</p>{/if}{#if !busy&&job.state==='failed'&&job.kind==='capture'&&job.result}<button class="button" disabled={disabled} onclick={()=>download(job.result.archive)}>{tr('Скачать локальную копию','Download local backup')}</button>{/if}{#if job.result}<details><summary>{tr('Сведения об архиве','Archive details')}</summary><small>{job.result.archive.name} · SHA256 <code>{job.result.sha256}</code></small></details>{#if !busy&&['verified','verified_partial'].includes(job.state)&&['capture','scheduled-capture','import','import-upload'].includes(job.kind)}<div class="choice"><strong>{job.state==='verified_partial'?tr('Копия сохранена с пропусками','Backup saved with omissions'):tr('Копия сохранена и проверена','Backup saved and verified')}</strong><small>{tr('Храните файл вне основного накопителя. При наличии ключа сохраните его отдельно.','Keep the file outside the main drive. If encrypted, keep its key separately.')}</small><div class="actions"><button class="button primary" disabled={disabled} onclick={()=>download(job.result.archive)}>{tr('Скачать копию','Download backup')}</button>{#if ['import','import-upload'].includes(job.kind)}<button class="button" disabled={disabled} onclick={()=>openArchive(job.result.archive,'inspect')}>{tr('Перейти к восстановлению','Continue to recovery')}</button>{/if}</div></div>{/if}<div>{tr('Пропуски','Skipped')}: {job.result.skipped} · {tr('Исключено хранилищ','Store exclusions')}: {job.result.excluded}</div>{#if job.result.skip_examples?.length}<details><summary>{tr('Примеры пропусков','Omission examples')}</summary>{#each job.result.skip_examples as example}<div>{example}</div>{/each}</details>{/if}{/if}</div>{/if}

  {#if view==='journal'}<details class="ubr-advanced"><summary>{tr('Дополнительные операции с отдельными файлами','Advanced individual file operations')}</summary><div class="stack"><div class="head"><strong>{tr('Журнал восстановления','Restore journal')}</strong><small>{applyJournals.length}/8</small></div><label>{tr('Ранее извлечённый каталог (имя recovery-…)','Previously extracted directory (recovery-… name)')}<select bind:value={stageName} disabled={disabled||recoveryStagesError}><option value="">—</option>{#each recoveryStages as stage}<option value={stage}>{stage}</option>{/each}</select></label><button class="button" disabled={disabled||!/^recovery-[0-9a-f]{32}$/.test(stageName)} onclick={()=>previewApply(stageName)}>{tr('Проверить возможность восстановления','Check recovery eligibility')}</button>{#if recoveryStagesError}<p class="err">{tr('Каталоги извлечения недоступны','Extraction directories unavailable')}</p>{/if}{#if applyJournalsError}<p class="err">{tr('Журнал недоступен','Restore journal unavailable')}</p>{/if}{#each applyJournals as j}<div class="choice"><code>{j.id}</code><small>{stateName(j.state)}</small><div class="actions">{#if ['committed','applying','recovery_required'].includes(j.state)}<button class="button" disabled={disabled} onclick={()=>rollbackFiles(j.id)}>{tr('Откатить','Rollback')}</button>{/if}{#if ['committed','rolled_back'].includes(j.state)}<button class="button" disabled={disabled} onclick={()=>forgetApply(j.id)}>{tr('Удалить страховочную копию','Delete safety copy')}</button>{/if}</div></div>{/each}<small>{tr('Незавершённый журнал блокирует новое применение. При конфликте сохраните страховочную копию и разберите его вручную.','An unfinished journal blocks new application. In case of conflict retain the safety copy and resolve it manually.')}</small></div></details>{/if}
    {#if !job.id&&currentRestoreState==='idle'}<div class="empty">{tr('Операций пока нет','No operation yet')}</div>{/if}<small>{tr('Последняя операция хранится в памяти; страховочные копии и журналы восстановления сохраняются на диске.','The last operation is kept in memory; restore journals and safety copies persist on disk.')}</small>
  {/if}
</section>
<style>
  .ubr-recovery-grid{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}
  .ubr-recovery-card{align-content:start;gap:9px}
  .ubr-recovery-card strong{font-size:14px}
  .ubr-recovery-card small{line-height:1.45}
  .ubr-guide-link{display:inline-flex;align-items:center;justify-content:center;min-height:38px;padding:8px 12px;border:1px solid var(--rf-border,#39414b);border-radius:6px;color:var(--rf-text,var(--text,#eee));text-decoration:none}
  .ubr-guide-link:hover{border-color:var(--rf-accent,#69d84f);color:var(--rf-accent,#69d84f)}
  .ubr-full-actions{justify-content:flex-end;align-items:center}
  .ubr-restore-actions{justify-content:flex-end}
  .ubr-actions{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}
  .ubr-cta{display:grid!important;gap:6px;min-width:0;text-align:left!important;white-space:normal!important;padding:16px!important;align-content:center;min-height:84px;justify-content:stretch!important}
  .ubr-cta small{white-space:normal;font-weight:400;line-height:1.35;color:var(--rf-muted,#8d98a4)}
  .ubr-summary{grid-template-columns:repeat(auto-fit,minmax(min(100%,190px),1fr))!important}
  .ubr-tabs{display:flex;flex-wrap:wrap;gap:7px}.ubr-tabs .button{flex:1 1 105px}
  .ubr-create{min-width:0}.ubr-create details>.button,.ubr-create details>details,.ubr-create details>div,.ubr-create details>label{margin-top:7px}
  .ubr-create .choice{display:grid;gap:8px}.ubr-create .scroll{max-height:300px}
  .ubr-more{min-width:0}.ubr-more .actions{margin-top:8px}.ubr-operation progress{width:100%}
  .ubr-intro{border-left:3px solid var(--rf-muted,#8d98a4)}
  @media(max-width:700px){.ubr-recovery-grid{grid-template-columns:1fr}.ubr-full-actions{display:grid;grid-template-columns:1fr 1fr}.ubr-full-actions>.button.primary{grid-column:1/-1}.ubr-restore-actions{display:grid;grid-template-columns:1fr}.ubr-restore-actions .button{width:100%}}
  @media(max-width:520px){.ubr-actions{grid-template-columns:1fr}.ubr-cta{min-height:68px}.ubr-create .head{align-items:flex-start}}

  .universal,.stack,.job,.wizard,.picker{display:grid;gap:12px;min-width:0}.universal{padding:14px}.section-title{font-size:16px}.head,.actions,.line,.archive,.source-row,.tabs{display:flex;align-items:center;gap:8px;flex-wrap:wrap}.head,.archive,.source-row{justify-content:space-between}.head>div:first-child,.archive>div:first-child,.source-row>div:first-child,.choice{display:grid;gap:4px;min-width:0}.universal small,.muted{color:var(--rf-muted,#8d98a4);overflow-wrap:anywhere;display:block}.universal p{margin:0}.warning{border-left:2px solid #d6a64c;padding-left:9px}.err{color:var(--danger,#e66)}.notice{color:var(--rf-accent,#69d84f)}.columns,.stats,.steps{display:grid;gap:12px;grid-template-columns:repeat(2,minmax(0,1fr))}.stats,.steps{grid-template-columns:repeat(4,minmax(0,1fr))}.stats>div,.choice,.job,.archive,.wizard,.picker,details{border:1px solid var(--rf-border,#29313a);border-radius:8px;padding:12px;overflow-wrap:anywhere}.stats>div{display:grid;gap:6px}.stats strong{font-size:18px}.tabs{border-bottom:1px solid var(--rf-border,#29313a);padding-bottom:8px}.tabs .active{border-color:var(--rf-accent,#69d84f)!important;color:var(--rf-accent,#69d84f)!important}.steps>div{padding:8px 0;border-bottom:3px solid var(--rf-border,#29313a);color:var(--rf-muted,#8d98a4);font-size:12px}.steps .current,.steps .passed{border-color:var(--rf-accent,#69d84f)}.steps .current{color:var(--rf-accent,#69d84f);font-weight:600}.steps span{font-weight:700}.stack{align-content:start}.universal label{display:grid;gap:5px}.universal .check{display:flex;align-items:center;gap:10px}.universal .check input{width:16px!important;height:16px!important;flex:0 0 16px;accent-color:var(--rf-accent,#69d84f)}.universal input:not([type=checkbox]),.universal textarea,.universal select{width:100%;min-width:0;box-sizing:border-box;background:var(--rf-surface,var(--panel,#1c1f23));color:var(--rf-text,var(--text,#eee));border:1px solid var(--rf-border,#39414b);border-radius:5px;padding:8px;box-shadow:none}.source{display:flex;justify-content:space-between;text-align:left;overflow-wrap:anywhere}.source-row{border-bottom:1px solid var(--rf-border,#29313a);padding:7px 0;flex-wrap:nowrap}.source-row code,.source-row>span{min-width:0;overflow-wrap:anywhere}.source-row .button{flex:none}.browse{flex:1!important;min-width:0;text-align:left;overflow-wrap:anywhere}.scroll{max-height:300px;overflow:auto;display:grid;gap:3px}.empty{padding:28px 12px;text-align:center;display:grid;gap:8px}.wizard-footer{border-top:1px solid var(--rf-border,#29313a);padding-top:10px}.job progress{width:100%}.archive strong{font-size:12px;overflow-wrap:anywhere}.universal code{overflow-wrap:anywhere}details>*+*{margin-top:8px}summary{cursor:pointer}@media(max-width:800px){.columns{grid-template-columns:1fr}.stats{grid-template-columns:repeat(2,minmax(0,1fr))}}
  .ubr-flow{width:100%;max-width:920px;margin:0 auto;padding:16px;gap:14px;min-width:0}.ubr-flow h3{margin:0;font-size:16px;font-weight:650}.ubr-flow-title{font-size:16px}.ubr-flow-steps{grid-template-columns:repeat(4,minmax(0,1fr));gap:7px}.ubr-flow-steps>div{line-height:1.35;overflow-wrap:anywhere;min-width:0}.ubr-flow-steps span{margin-right:3px}.ubr-choice-grid{display:grid;gap:9px}.ubr-choice-card,.ubr-review-row,.ubr-key-card,.ubr-check{display:grid;grid-template-columns:auto minmax(0,1fr) auto;align-items:center;gap:12px;padding:13px;border:1px solid var(--rf-border,#30353a);border-radius:8px;min-width:0;background:var(--rf-surface-2,#1b1e22);color:var(--rf-text,var(--text,#eee))}.ubr-choice-card{font:inherit;text-align:left;cursor:pointer;width:100%}.ubr-choice-card:hover:not(:disabled){border-color:var(--rf-accent,#69d84f);background:var(--rf-accent-soft,#1b2920)}.ubr-choice-card:disabled{opacity:.5;cursor:not-allowed}.ubr-choice-card>span,.ubr-review-row>span:last-child,.ubr-check>span,.ubr-key-card{display:grid;gap:4px;min-width:0}.ubr-choice-card strong,.ubr-review-row strong{font-size:14px}.ubr-choice-card>svg:first-child,.ubr-review-row>svg{color:var(--rf-accent,#69d84f)}.ubr-review-row{grid-template-columns:auto minmax(0,1fr)}.ubr-key-card{grid-template-columns:1fr;gap:9px}.ubr-flow .ubr-check{display:flex;align-items:flex-start;line-height:1.4;padding:13px}.ubr-review{margin:0;border:1px solid var(--rf-border,#30353a);border-radius:8px;padding:0 12px}.ubr-review>div{display:grid;grid-template-columns:minmax(0,1fr) minmax(0,1.4fr);gap:10px;padding:10px 0;border-bottom:1px solid var(--rf-border,#30353a)}.ubr-review>div:last-child{border-bottom:0}.ubr-review dt{color:var(--rf-muted,#a0a9b0)}.ubr-review dd{margin:0;font-weight:600;overflow-wrap:anywhere;text-align:right}.ubr-flow-footer{display:flex;justify-content:space-between;align-items:center;gap:8px;flex-wrap:wrap}.ubr-flow .button{min-height:36px;padding:7px 12px;white-space:normal;line-height:1.3}.ubr-advanced{padding:10px!important}.ubr-step-num{display:grid;place-items:center;width:30px;height:30px;border-radius:50%;border:1px solid var(--rf-accent-border,#397b30);background:var(--rf-accent-soft,#1a2d1b);color:var(--rf-accent,#69d84f);font-weight:600}.ubr-step-num.pending{color:var(--rf-muted,#a0a9b0);border-color:var(--rf-border,#30353a);background:transparent}.ubr-flow code{display:block;overflow-wrap:anywhere}.ubr-flow button:focus-visible{outline:2px solid var(--rf-accent,#69d84f);outline-offset:2px}.ubr-tabs .button{min-height:36px;flex:1 1 100px;white-space:normal;padding:7px 10px}.ubr-flow small{line-height:1.45}
  @media(max-width:520px){.universal{padding:10px!important}.ubr-flow{padding:11px;gap:12px}.ubr-flow-steps{grid-template-columns:repeat(2,minmax(0,1fr))}.ubr-choice-card{padding:11px;gap:8px}.ubr-flow-footer>.button:last-child{flex:1}.ubr-review>div{grid-template-columns:1fr;gap:3px}.ubr-review dd{text-align:left}.ubr-tabs .button{flex:1 1 40%}}

  .ubr-progress-actions{display:flex;justify-content:flex-end;align-items:center;gap:8px;flex-wrap:wrap;min-width:0}
  .ubr-progress-actions>.button{width:auto;flex:0 1 auto;min-width:110px}
  .ubr-progress-context{display:grid;gap:6px;padding:0 3px;min-width:0}
  @media(max-width:520px){.ubr-progress-actions{gap:6px}.ubr-progress-actions>.button{min-width:0;max-width:100%;flex:0 1 auto}}
</style>
