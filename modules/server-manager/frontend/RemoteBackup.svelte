<script>
  import {compatibilityMessage} from './migration-view.js';
  import SettingsDialog from '$lib/components/SettingsDialog.svelte';
  import {featureAvailability,featureReason} from '$lib/feature-availability.js';
  import {onMount,onDestroy} from 'svelte';
  import {replaceState} from '$app/navigation';
  import {portableTransfer} from '$lib/files/portable-backup.js';
  export let connectionId;
  export let native=false;
  export let active=true;
  export let locale='ru';
  export let allowed=false;
  export let generation;
  export let req;
  export let close;
  let tr; $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
  const activeStates=['queued','running'];
  const idPattern=/^[A-Za-z0-9][A-Za-z0-9_-]{0,47}$/;
  const runPattern=/^[a-f0-9]{32}$/;
  const snapshotPattern=/^[a-f0-9]{64}$/;
  const retentionKeys=['last','hourly','daily','weekly','monthly'];
  let mounted=false,destroyed=false,controller=null,timer=null,seenGeneration=generation;
  // Polling, explicit actions and cancellation have independent lifecycles.
  let pollController=null,stopController=null,runEpoch=0,pollProblem='';
  let cancelTarget=null,stoppingId='',stopProblem='',stopUncertainId='';
  let caps=null,profiles=[],tasks=[],runs=[],inventory=[],snapshots=[],scheduler=null,selected='',runDetail=null,preview=null;
  let sharedForm=null;
  let retryHint='',reviewed=false,deployAdded='',deployStageId='',deployForm=null,deploySelected=[],deployMode='environment';
  $: preparedStages=runs.filter(r=>r.operation==='recovery-stage'&&r.state==='success'&&r.recovery?.stage&&r.recovery.live_apply===false);
  $: deployStage=preparedStages.find(r=>r.id===deployStageId)||preparedStages[0];
  $: stageRuns=runs.filter(r=>r.operation==='recovery-deploy'&&deployStage&&r.snapshot===deployStage.id);
  $: latestDeploy=stageRuns[0];
  $: migratedCount=new Set(stageRuns.flatMap(r=>(r.deployment?.items||[]).filter(x=>x.state==='success'&&x.id).map(x=>x.id))).size;
  function recoveryNotice(item){
    if(item.stats_repair)return tr('Текущую статистику AntiScan сохраним отдельно, восстановим JSON из копии и проверим запуск службы.','We will save the current AntiScan statistics separately, restore JSON from the backup and test the service.');
    const notes=[];
    if(item.awg_adapted)notes.push(tr('AmneziaWG будет использовать модуль VPS и NET_ADMIN без привилегированного режима Docker.','AmneziaWG will use the VPS module and NET_ADMIN without Docker privileged mode.'));
    if(item.network_defaults)notes.push(tr('В копии нет параметров моста. Сохраним подсеть и шлюз, остальные параметры задаст Docker.','Bridge options are missing from the backup. Docker will use defaults while keeping the subnet and gateway.'));
    return notes.join(' ');
  }
  function existingTargets(r){return (r?.deployment?.unavailable||[]).filter(x=>x.reason==='TARGET_EXISTS');}
  function tunnelResult(x){
    if(x.awg_interface==='up')return tr('Интерфейс AmneziaWG поднят','AmneziaWG interface is up');
    if(x.awg_interface==='not-up')return tr('Контейнер запущен, но интерфейс AmneziaWG не поднялся','Container started but the AmneziaWG interface did not come up');
    if(x.awg_interface==='unverified')return tr('Не удалось проверить интерфейс AmneziaWG','Could not check the AmneziaWG interface');
    return '';
  }
  function serviceNotices(h){
    if(!h?.monitored)return [];
    if(!Array.isArray(h.current))return [tr('Не удалось проверить сбои служб на сервере','Could not check failed services on the server')];
    return h.current.map(name=>{
      const notes=[];
      if(h.source?.includes(name))notes.push(tr('Сбой был и на исходном сервере','Also failed on the source server'));
      if(h.before?.includes(name))notes.push(tr('Уже был сбой до запуска','Already failed before this run'));
      else if(Array.isArray(h.before))notes.push(tr('Сбой появился за время операции','Failure observed during this run'));
      if(!notes.length)notes.push(tr('Сбой на целевом сервере','Failed on the target server'));
      if(!Array.isArray(h.source))notes.push(tr('В архиве нет статуса службы','Source status unavailable'));
      return name+' · '+notes.join(' · ');
    });
  }
  function recoveryWarnings(r){
    const d=r?.deployment;
    if(!d)return [];
    const warnings=new Set(serviceNotices(d.service_health));
    for(const x of d.items||[])if(x.network_defaults&&x.state==='success')warnings.add(x.name+' · '+tr('Сеть восстановлена с параметрами моста Docker по умолчанию','Network restored with Docker bridge defaults'));
    for(const name of d.prior_timer_warnings||[])if(!d.service_health?.current?.includes(name))warnings.add(name+' · '+tr('Ошибка службы таймера','Timer service failed'));
    for(const x of d.items||[])if(x.awg_interface==='unverified')warnings.add(x.name+' · '+tunnelResult(x));
    for(const x of d.unavailable||[])if(x.reason!=='TARGET_EXISTS')warnings.add(x.name+' · '+deployStateLabel(x.reason)+(x.host_option?' · '+x.host_option:''));
    if(d.unavailable_count>d.unavailable?.length)warnings.add(tr('Ещё недоступно','More unavailable')+' · '+(d.unavailable_count-d.unavailable.length));
    const notes=d.not_migrated||[];
    const missing=notes.filter(x=>x.endsWith(' / DEPLOY_CLI_SOURCE_MISSING'));
    if(missing.length)warnings.add(tr('Ссылки без файла в архиве','Links without a target in the archive')+' · '+missing.length);
    for(const note of notes)if(!missing.includes(note))warnings.add(note.replace('RFF / live_changes / ',tr('Изменились во время копирования · ','Changed during backup · ')).replace('RFF / sparse_excluded / ',tr('Большие разреженные файлы без индивидуального хеша · ','Large sparse files without individual hashes · ')));
    if(d.not_migrated_count>notes.length)warnings.add(tr('Ещё пропущено','More skipped')+' · '+(d.not_migrated_count-notes.length));
    return [...warnings];
  }
  function resultState(r){return r?.state==='success'&&(recoveryWarnings(r).length||existingTargets(r).length)?'warning': r?.state==='failed'&&/^DEPLOY_PARTIAL \/ [1-9]/.test(r.error||'')?'partial':r?.state;}
  let cleanupId='';
  async function cleanupStage(stage){
    if(!stage||!native||!allowed||busy||activeRun||stage.id!==cleanupId)return;
    cleanupId='';
    await transaction(async signal=>{
      const row=await rpc({action:'recovery-cleanup-start',stage:stage.id},signal);
      if(!validRun(row)||row.operation!=='recovery-cleanup'||row.snapshot!==stage.id)throw Error('BACKUP_RUN_INVALID');
      if(!signal.aborted){mergeRun(row,true);await loadRuns(signal);}
    },true);
  }
  function readableLog(raw){
    return String(raw||'').split(/\r?\n/).filter(line=>{
      if(line.includes('"rff_progress"')||/^(?:[,{"]|[a-z_]+":).*(?:phase_started|bytes_done|rate_bytes|total_bytes|archive_bytes|durations|files_done|phases)"/.test(line.trim()))return false;
      return true;
    }).join('\n').trim()||'—';
  }
  $: deployReady=allowed&&native&&caps?.recovery_deploy===1&&!busy&&!activeRun&&!uncertain&&!!deployStage;
  function deployStateLabel(v){const labels={
    DEPLOY_DKMS_VERSION_AMBIGUOUS:tr('Несколько версий AmneziaWG. Нужна новая копия с версией ядра.','Multiple AmneziaWG versions. Create a new backup with kernel metadata.'),
    DEPLOY_DKMS_SOURCE_MISSING:tr('В копии нет исходников установленного модуля','Module sources missing from backup'),
    DEPLOY_DKMS_SOURCE_INCOMPLETE:tr('Исходники модуля неполные','Incomplete module sources'),
    DEPLOY_DKMS_PLATFORM_MISMATCH:tr('Дистрибутив или архитектура отличаются','Distribution or architecture differs'),
    DEPLOY_AWG_MODULE_REQUIRED:tr('Нужен модуль AmneziaWG. Проверьте заголовки ядра и доступность amneziawg-dkms','AmneziaWG required. Check kernel headers and amneziawg-dkms availability'),
    DEPLOY_BIND_SOURCE_MISSING:tr('Не найден файл для подключения. Проверьте путь в исходной копии','Mount source is missing from the backup'),
    IPSET_INPUT_MISSING:tr('Нет /etc/ipset.conf на сервере и в копии','Missing /etc/ipset.conf on server and in backup'),
    IPSET_INPUT_INVALID:tr('Проверьте файл и права /etc/ipset.conf','Check /etc/ipset.conf and permissions'),
    DEPLOY_CONTAINER_BIND_LINK:tr('Ссылка выходит за каталог приложения','Link leaves the application directory'),
    DEPLOY_TARGET_MODULES_MISSING:tr('Нет модулей для работающего ядра на целевом сервере','Target kernel modules are missing'),
    DEPLOY_CONTAINER_METADATA_INVALID:tr('Не удалось прочитать параметры контейнера','Cannot read container settings'),
    DEPLOY_CONTAINER_NETWORK_METADATA_INVALID:tr('Недостаточно данных о сети контейнера','Incomplete network settings'),
    DEPLOY_BRIDGE_OPTIONS_UNSUPPORTED:tr('В копии есть неподдерживаемые параметры сетевого моста','The backup contains unsupported network bridge options'),
    DEPLOY_CONTAINER_NETWORK_MODE_CONFLICT:tr('Несовместимый режим сети','Network mode conflict'),DEPLOY_CONTAINER_NETWORK_MODE_UNSUPPORTED:tr('Режим сети не поддерживается','Unsupported network mode'),DEPLOY_CONTAINER_NETWORK_DRIVER_UNSUPPORTED:tr('Драйвер сети не поддерживается','Unsupported network driver'),DEPLOY_CONTAINER_NETWORK_IPAM_UNSUPPORTED:tr('Не удалось восстановить IPAM','IPAM cannot be restored'),DEPLOY_CONTAINER_NETWORK_ENDPOINT_UNSUPPORTED:tr('Непереносимые параметры подключения','Unsupported endpoint settings'),DEPLOY_CONTAINER_HOST_NETWORK_PRIVILEGES_UNSUPPORTED:tr('Host network с дополнительными правами требует отдельной настройки','Host network with extra privileges requires separate configuration'),DEPLOY_CONTAINER_IMAGE_METADATA_MISSING:tr('В архиве отсутствуют метаданные образа','Image metadata missing in archive'),DEPLOY_CONTAINER_LAYER_DATA_MISSING:tr('В архиве отсутствуют слои образа','Image layers missing in archive'),DEPLOY_CONTAINER_IMAGE_METADATA_DIGEST:tr('Метаданные образа не совпадают','Image metadata digest mismatch'),DEPLOY_CONTAINER_LAYER_CHAIN_INVALID:tr('Повреждена цепочка слоёв образа','Image layer chain invalid'),CERTIFICATE_TARGET_CONFLICT:tr('Конфликт сертификатов на целевом сервере','Target certificate conflict'),NGINX_CONFIG_CONFLICT:tr('Конфликт конфигурации Nginx','Nginx configuration conflict'),UNIT_ASSET_CONFLICT:tr('Проверьте связанный файл службы','Service file conflict'),UNIT_ACTIVATION_REVIEW_REQUIRED:tr('Активация требует проверки','Activation requires review'),UNIT_NETWORK_REVIEW_REQUIRED:tr('Служба может изменить сеть или firewall','Service may change networking or firewall'),DEPLOY_CONTAINER_METADATA_MISSING_OR_AMBIGUOUS:tr('Не найдены однозначные метаданные контейнера','Container metadata missing or ambiguous'),DEPLOY_CONTAINER_NETWORK_UNSUPPORTED:tr('Сеть контейнера требует отдельного восстановления','Container network requires separate recovery'),DEPLOY_CONTAINER_HOST_OPTION_UNSUPPORTED:tr('Не поддерживаются параметры Docker','Unsupported Docker settings'),DEPLOY_CONTAINER_WRITABLE_LAYER_REVIEW:tr('Есть изменения в записываемом слое','Writable layer contains changes'),DEPLOY_CONTAINER_WRITABLE_LAYER_UNKNOWN:tr('Не подтверждён записываемый слой','Writable layer not verified'),DEPLOY_CONTAINER_BIND_NOT_PORTABLE:tr('Каталог монтирования не готов к переносу','Bind source is not portable'),DEPLOY_CONTAINER_SHARED_VOLUME_REVIEW:tr('Общий volume требует отдельного восстановления','Shared volume requires separate recovery'),ready:tr('Готово к переносу','Ready to migrate'),restored:tr('Уже перенесено','Already migrated'),PACKAGE_REPOSITORY_REQUIRED:tr('Нет пакета в репозиториях целевой ОС','Package unavailable in target repositories'),TARGET_EXISTS:tr('Объект уже существует на сервере','Target already exists'),ACCOUNT_CONFLICT:tr('Конфликт учётной записи','Account conflict'),ACCOUNT_UID_CONFLICT:tr('Конфликт UID','UID conflict'),ACCOUNT_GID_CONFLICT:tr('Конфликт GID','GID conflict'),ACCOUNT_NOT_PORTABLE:tr('Нет переносимой учётной записи','No portable account'),TARGET_PARENT_MISSING:tr('Нет родительского каталога','Parent directory missing'),TARGET_PATH_LINK:tr('Целевой путь содержит ссылку','Target path contains a link'),COMPOSE_CONFIG_NOT_PORTABLE:tr('Compose-конфигурация вне переносимых каталогов','Compose configuration is outside portable directories'),COMPOSE_CONFIG_AMBIGUOUS:tr('Неоднозначная конфигурация Compose','Ambiguous Compose configuration')};return labels[v]||tr('Требуется проверка параметров','Review configuration');}
  let waiting='',waitSecs=0,waitTimer=null,watchId='',restoreOpen=false,restoreLast=null;
  function waitForRestore(kind){
    stopWaiting();waiting=kind;waitSecs=0;
    const start=Date.now();
    waitTimer=setInterval(()=>waitSecs=Math.floor((Date.now()-start)/1000),1000);
  }
  function stopWaiting(){clearInterval(waitTimer);waitTimer=null;waiting='';}
  function followRestore(row){
    if(row&&['recovery-stage','recovery-deploy'].includes(row.operation)&&row.id!==watchId){
      watchId=row.id;restoreOpen=true;restoreLast=row;
    }
  }
  $: if(activeRun)followRestore(activeRun);
  $: watched=runs.find(x=>x.id===watchId);
  $: if(watched)restoreLast=watched;
  $: restoreRow=watched||restoreLast;
  function awgLabel(action){return action==='archive-dkms'?tr('Собрать и загрузить AmneziaWG для текущего ядра. Сценарий сборки из копии выполнится от root.','Build and load AmneziaWG for this kernel. The backup build script runs as root.'):action==='amneziawg-dkms'?tr('Установить amneziawg-dkms и загрузить модуль','Install amneziawg-dkms and load module'):tr('Загрузить модуль AmneziaWG','Load AmneziaWG module');}
  function dismissRestore(){restoreOpen=false;}
  function preparedFor(item,stages){
    return stages.find(r=>r.storage===item.storage&&r.snapshot===item.id&&r.recovery.archive===item.id&&(!item.sha256||r.recovery.archive_sha256===item.sha256));
  }
  function showSelection(stage){
    if(!deployReady||waiting||busy)return;
    cleanupId='';
    restoreOpen=false;
    deployStageId=stage;
    void openDeploy(false,stage);
  }
  $: if(active&&tab==='recovery'&&restoreOpen&&restoreRow?.operation==='recovery-stage'&&resultState(restoreRow)==='success'&&deployReady&&!waiting&&!deployForm&&preparedStages.some(r=>r.id===restoreRow.id)){
    showSelection(restoreRow.id);
  }
  async function openDeploy(retry=false,requested=''){
    if(!deployReady||busy||waiting)return;
    const stage=requested||deployStage.id;
    waitForRestore('plan');
    await transaction(async signal=>{
      const p=await rpc({action:'recovery-deploy-plan',stage},signal);
      if(p?.schema!==1||p.stage!==stage||p.whole_system!==false||!snapshotPattern.test(p.digest)||!Array.isArray(p.items)||p.items.length>256||!Array.isArray(p.not_migrated)||p.items.some(x=>!x||!(/^[a-f0-9]{24}$/).test(x.id)||!['data','merge','compose','container','package','postgresql','mysql','unit','certificates','nginx','unit-definition','unit-activate','schedule','apt-source','grants'].includes(x.kind)||typeof x.name!=='string'||typeof x.state!=='string'))throw Error('DEPLOY_PLAN_INVALID');
      if(!signal.aborted&&waiting&&deployStage?.id!==stage)throw Error('DEPLOY_STAGE_CHANGED');
      if(!signal.aborted&&waiting){stopWaiting();reviewed=false;deployAdded='';retryHint='';deployForm=p;deployMode='environment';deploySelected=deployDefaultItems(p.items);
        if(retry===true){
          const ids=new Set((latestDeploy?.deployment?.items||[]).filter(x=>x.state==='failed').map(x=>x.id));
          changeDeployMode('selective');
          for(const item of p.items)if(ids.has(item.id)&&item.state==='ready')toggleDeploy(item,true);
          if(!deploySelected.length)retryHint=tr('Повтор недоступен. Проверьте причины пропуска.','Retry unavailable. Review skipped items.');
        }
      }
    });
  }
  function deployDefaultItems(items){const next=new Set(items.filter(x=>x.state==='ready'&&x.default_select!==false).map(x=>x.id));let changed=true;while(changed){changed=false;for(const x of items){if(next.has(x.id)&&(x.depends||[]).some(id=>!next.has(id)&&items.find(y=>y.id===id)?.state!=='restored')){next.delete(x.id);changed=true;}}}return [...next];}
  function changeDeployMode(value){reviewed=false;deployAdded='';deployMode=value;if(value==='all'){selectAllReady();return;}deploySelected=value==='environment'?deployDefaultItems(deployForm.items):[];}
  function restoreAction(x){
    if(x.timer)return x.enabled?tr('Восстановить и включить таймер','Restore and enable timer'):tr('Восстановить отключённый таймер','Restore disabled timer');
    if(x.standalone_file)return tr('Добавить отсутствующий файл','Add missing file');
    if(x.start_only)return tr('Запустить без изменения автозапуска','Start without changing autostart');
    return deployKindLabel(x.kind);
  }
  function deployKindLabel(v){return ({data:tr('Данные и настройки','Data and settings'),merge:tr('Добавить отсутствующие файлы','Add missing files'),container:tr('Docker-контейнер','Docker container'),compose:'Docker Compose',package:tr('APT-пакет','APT package'),postgresql:'PostgreSQL',mysql:'MySQL / MariaDB',unit:'systemd',certificates:tr('Сертификаты','Certificates'),nginx:tr('Настройки Nginx','Nginx configuration'),'unit-definition':tr('Файлы службы (без запуска)','Service files (no start)'),'unit-activate':tr('Запустить и включить автозапуск','Activate service'),schedule:'Cron','apt-source':tr('Репозиторий APT','APT repository'),grants:tr('Права на базу · новые роли без входа','Database grants · new locked roles')})[v]||v;}
  function deployGroups(items){
    const types=[['data',tr('Данные и настройки','Data and settings'),['data']],['merge',tr('Объединение каталогов','Merge directories'),['merge']],['packages',tr('Программы и зависимости','Packages and dependencies'),['package','apt-source']],['databases',tr('Базы данных','Databases'),['postgresql','mysql','grants']],['docker','Docker',['compose','container']],['settings',tr('Веб-сервер и сертификаты','Web server and certificates'),['certificates','nginx']],['units',tr('Системные службы','System services'),['unit','unit-definition','unit-activate']],['schedules',tr('Расписания','Schedules'),['schedule']]];
    return types.map(([key,title,kinds])=>({key,title,items:items.filter(x=>kinds.includes(x.kind))})).filter(g=>g.items.length);
  }
  function deployReplaces(item){return !!item.replace_hash||Object.keys(item.replace_assets||{}).length>0;}
  function deployRisk(item){return deployReplaces(item)||item.network_review||item.host_access_review||['apt-source','grants','schedule','unit-activate','container'].includes(item.kind);}
  function selectAllReady(){
    reviewed=false;
    deploySelected=deployDefaultItems(deployForm.items.map(x=>({...x,default_select:true})));
    deployMode='all';deployAdded='';
  }
  function selectAvailable(items){
    for(const item of items)if(item.state==='ready'&&!deployRisk(item))toggleDeploy(item,true);
  }
  function toggleDeploy(item,value){
    const next=new Set(deploySelected),items=deployForm.items;
    if(value){
      const add=x=>{
        if(!x)return false;
        if(x.state==='restored'||next.has(x.id))return true;
        if(x.state!=='ready'||(x!==item&&deployRisk(x)))return false;
        next.add(x.id);
        return (x.depends||[]).every(id=>add(items.find(y=>y.id===id)));
      };
      if(!add(item))return;
    }else{
      next.delete(item.id);let changed=true;
      while(changed){changed=false;for(const x of items){if(next.has(x.id)&&(x.depends||[]).some(id=>!next.has(id)&&items.find(y=>y.id===id)?.state!=='restored')){next.delete(x.id);changed=true;}}}
    }
    const extra=items.filter(x=>value&&x!==item&&next.has(x.id)&&!deploySelected.includes(x.id));
    deployAdded=extra.map(x=>x.name).join(', ');
    reviewed=false;deployMode='selective';deploySelected=[...next];
  }
  function deployPending(item,items,selected){
    return items.filter(x=>(item.depends||[]).includes(x.id)&&x.state!=='restored'&&!selected.includes(x.id)&&(deployRisk(x)||x.state!=='ready')).map(x=>x.name);
  }
  function toggleDeployGroup(group,value){for(const item of group.items)if(item.state==='ready'&&(!value||item.default_select!==false))toggleDeploy(item,value);}
  async function startDeploy(){
    if(busy||waiting||!deployForm||!deployReady||!deploySelected.length)return;
    if(deployForm.items.some(x=>deploySelected.includes(x.id)&&deployRisk(x))&&!reviewed)return;
    const request={action:'recovery-deploy-start',stage:deployForm.stage,digest:deployForm.digest,items:[...deploySelected]};
    waitForRestore('start');deployForm=null;deploySelected=[];
    await transaction(async signal=>{
      const row=await rpc(request,signal);if(signal.aborted)return;if(!validRun(row)||row.operation!=='recovery-deploy'||row.snapshot!==request.stage)throw Error('BACKUP_RUN_INVALID');
      stopWaiting();followRestore(row);mergeRun(row,true);notice=tr('Перенос запущен в фоне','Migration started in background');deployForm=null;deploySelected=[];
    },true);
  }

  let busy=false,problem='',notice='',tab='tasks',taskForm=null,profileForm=null,labelForm=null,pending=null,uncertain=false;
  $: if(mounted&&(!allowed||seenGeneration!==generation)){seenGeneration=generation;reset();}
  $: activeRun=runs.find(x=>activeStates.includes(x.state));
  $: configurable=caps?.configuration===1;
  $: canAct=allowed&&!busy&&!uncertain&&(caps?.restic_available===true||caps?.direct_rff===1&&caps?.portable_ready===true);
  $: lifecycleAvailable=caps?.backup_lifecycle===1;
  $: recoveryAvailable=caps?.recovery_jobs===1;
  $: recoveryState=featureAvailability({...mutationState,supported:recoveryAvailable,dependency:caps?.portable_ready===true});
  $: recoveryRun=runs.find(r=>r.operation==='recovery-stage'&&r.storage===portableStorage&&(r.state!=='success'||!!r.recovery?.stage));
  $: mutationState={allowed,supported:true,dependency:caps?.restic_available===true||caps?.direct_rff===1&&caps?.portable_ready===true,busy,uncertain,conflict:!!activeRun};
  $: lifecycleState=featureAvailability({...mutationState,supported:lifecycleAvailable});
  $: configState=featureAvailability({...mutationState,supported:configurable});
  $: taskCreateState=featureAvailability({...mutationState,supported:configurable,blocked:!profiles.length,blockedReason:'no-storage'});
  $: tabs=[['tasks',tr('Задания','Tasks')],['snapshots',tr('Снимки','Snapshots')],['profiles',tr('Хранилища','Storage')],['runs',tr('Операции','Operations')],['portable',tr('Архивы RFF','RFF archives')],['recovery',tr('Восстановление','Recovery')]];
  function clearTimer(){if(timer!==null){clearTimeout(timer);timer=null;}}
  function pausePoll(){clearTimer();pollController?.abort();pollController=null;}
  function reset(){cleanupId='';stopWaiting();watchId='';restoreOpen=false;restoreLast=null;clearPortable();pausePoll();controller?.abort();stopController?.abort();stopController=null;runEpoch++;cancelTarget=null;stoppingId='';stopProblem='';stopUncertainId='';pollProblem='';deferredTab=null;caps=null;profiles=[];tasks=[];runs=[];snapshots=[];inventory=[];scheduler=null;runDetail=null;taskForm=null;profileForm=null;sharedForm=null;deployForm=null;deploySelected=[];deployStageId='';labelForm=null;pending=null;preview=null;selected='';problem='';notice='';uncertain=false;}
  function rememberBackupView(section,storage){
    const u=new URL(location.href);if(u.searchParams.get('section')!=='backup')return;
    u.searchParams.set('backupSection',section);u.searchParams.set('backupStorage',storage);
    if(u.href!==location.href)replaceState(u,{});
  }
  $: if(mounted&&allowed&&caps&&active&&typeof window!=='undefined')rememberBackupView(tab,portableStorage);
  onMount(()=>{
    const p=new URLSearchParams(location.search);
    if(p.get('section')==='backup'){
      const section=p.get('backupSection'),storage=p.get('backupStorage');
      if(['tasks','snapshots','profiles','runs','portable','recovery'].includes(section))tab=section;
      if(storage==='server'||/^nas:[A-Za-z0-9][A-Za-z0-9_-]{0,47}$/.test(storage||''))portableStorage=storage;
    }
    mounted=true;if(allowed)void refresh();
  });
  onDestroy(()=>{destroyed=true;reset();});
  async function nativeRPC(a,signal){
    if(signal.aborted||destroyed||!allowed)throw Error('BACKUP_ACCESS_CHANGED');
    const cat=await req('/api/platform/foundation/catalog',{signal});
    if(signal.aborted||destroyed||!allowed||cat.current.generation!==undefined&&cat.current.generation!==generation)throw Error('CATALOG_CHANGED');
    const body=JSON.stringify(a);if(new TextEncoder().encode(body).length>32768)throw Error('BACKUP_REQUEST_LIMIT');
    const reply=await req('/api/modules/server-manager/management-backup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({connectionId,etag:cat.current.etag,request:a}),signal});
    if(typeof reply.ok!=='boolean'||(reply.ok&&!Object.hasOwn(reply,'result'))||(!reply.ok&&typeof reply.error!=='string'))throw Error('BACKUP_RESPONSE_INVALID');
    if(!reply.ok){const e=Error(reply.error);e.remote=!reply.uncertain;throw e;}
    return reply.result;
  }
  function rpc(a,signal){
    if(native)return nativeRPC(a,signal);
    return new Promise((resolve,reject)=>{
      let socket=null,clock=null,settled=false,connected=false,chunks=[],size=0;
      function finish(err,value){if(settled)return;settled=true;clearTimeout(clock);signal.removeEventListener('abort',cancel);if(socket&&socket.readyState<WebSocket.CLOSING)socket.close();err?reject(err):resolve(value);}
      function cancel(){finish(Error('BACKUP_ACCESS_CHANGED'));}
      if(signal.aborted){cancel();return;}
      signal.addEventListener('abort',cancel,{once:true});clock=setTimeout(()=>finish(Error('BACKUP_CONNECT_TIMEOUT')),25000);
      (async()=>{try{
        const body=JSON.stringify(a);if(new TextEncoder().encode(body).length>32768)throw Error('BACKUP_REQUEST_LIMIT');
        const cat=await req('/api/platform/foundation/catalog',{signal});
        if(settled||signal.aborted||destroyed||!allowed||cat.current.generation!==undefined&&cat.current.generation!==generation)throw Error('CATALOG_CHANGED');
        const credentials=['profile-add','profile-update','portable-export-start','sftp-browse'].includes(a.action)||a.action==='task-save'&&a.spec?.key!=null||a.action==='recovery-stage-start'&&a.key!=null;
        const q=new URLSearchParams({connectionId,etag:cat.current.etag,cols:'80',rows:'24'});
        socket=new WebSocket(`${location.protocol==='https:'?'wss:':'ws:'}//${location.host}/api/modules/server-manager/${credentials?'backup-credentials':'backup'}/ws?${q}`);socket.binaryType='arraybuffer';
        socket.onmessage=({data})=>{try{
          if(typeof data==='string'){
            const msg=JSON.parse(data);
            if(msg.state==='connected'&&!connected&&!msg.error){connected=true;clearTimeout(clock);clock=setTimeout(()=>finish(Error('BACKUP_OPERATION_TIMEOUT')),110000);socket.send(body);return;}
            if(msg.state==='error'){finish(Error(typeof msg.error==='string'?msg.error:'BACKUP_REMOTE_FAILED'));return;}
            if(msg.state==='closed'&&connected&&!msg.error&&size){const raw=new Uint8Array(size);let offset=0;for(const c of chunks){raw.set(c,offset);offset+=c.byteLength;}const reply=JSON.parse(new TextDecoder('utf-8',{fatal:true}).decode(raw));if(typeof reply.ok!=='boolean'||(reply.ok&&!Object.hasOwn(reply,'result'))||(!reply.ok&&typeof reply.error!=='string'))throw Error('BACKUP_RESPONSE_INVALID');if(!reply.ok){const e=Error(reply.error);e.remote=true;finish(e);return;}finish(null,reply.result);return;}
            throw Error('BACKUP_PROTOCOL_INVALID');
          }
          if(!connected||!(data instanceof ArrayBuffer)||!data.byteLength||size+data.byteLength>262144)throw Error('BACKUP_RESPONSE_LIMIT');chunks.push(new Uint8Array(data));size+=data.byteLength;
        }catch(e){finish(e);}};
        socket.onerror=()=>finish(Error('BACKUP_TRANSPORT_FAILED'));socket.onclose=()=>finish(Error('BACKUP_CONNECTION_CLOSED'));
      }catch(e){finish(e);}})();
    });
  }
  let portable=[],portableForm=null,portableKey='',portableEncrypted=true,portableCompression='balanced',portableProgress=null;
  let portableStorage='server',portableDestination='server',recoveryItem=null,recoveryKey='';
  $: portableAvailable=caps?.portable_rff===2&&caps?.portable_storage===1;
  function directStore(p){return !!p&&((p.backend||'local')==='local'||p.backend==='sftp'&&!!p.sftp);}
  $: portableStores=[{id:'server',label:tr('На сервере','On server')},...profiles.filter(p=>caps?.direct_rff===1?directStore(p):p.mount&&(p.backend||'local')==='local').map(p=>({id:'nas:'+p.id,label:profileName(p)+' · '+backendLabel(p)}))];
  function clearPortable(){portable=[];portableForm=null;portableKey='';portableProgress=null;portableStorage='server';portableDestination='server';recoveryItem=null;recoveryKey='';}
  async function loadPortable(signal){const storage=portableStorage;const rows=list(await rpc({action:'portable-list',storage},signal),x=>x&&runPattern.test(x.id)&&Number.isSafeInteger(x.bytes)&&x.bytes>0&&x.snapshot&&x.format&&x.storage===storage);if(!signal.aborted&&storage===portableStorage)portable=rows;}
  function choosePortableStorage(value){portableStorage=value;portable=[];if(portableAvailable)void transaction(loadPortable);}
  function fullRecoveryArchive(item){return item?.snapshot?.type==='server-direct-backup-v1'&&Array.isArray(item.snapshot.paths)&&item.snapshot.paths.includes('/');}
  function openRecovery(item){if(!recoveryState.enabled||!fullRecoveryArchive(item)||item.storage!==portableStorage)return;problem='';
    const prepared=preparedFor(item,preparedStages);
    if(prepared&&native&&caps?.recovery_deploy===1){showSelection(prepared.id);return;}
    recoveryItem=item;recoveryKey='';
    if(!item.format.encrypted&&native&&caps?.recovery_deploy===1)void submitRecovery();
  }
  function closeRecovery(){recoveryItem=null;recoveryKey='';}
  async function submitRecovery(){
    if(busy||waiting||!recoveryItem||!recoveryState.enabled||recoveryItem.storage!==portableStorage||!fullRecoveryArchive(recoveryItem))return;
    if(recoveryItem.format.encrypted&&!/^[a-fA-F0-9]{64}$/.test(recoveryKey)){problem=tr('Введите ключ RFF из 64 шестнадцатеричных символов.','Enter the 64-character hexadecimal RFF key.');return;}
    const request={action:'recovery-stage-start',id:recoveryItem.id,storage:recoveryItem.storage,key:recoveryItem.format.encrypted?recoveryKey:null};
    closeRecovery();waitForRestore('stage');
    try{await transaction(async signal=>{const run=await rpc(request,signal);if(!validRun(run)||run.operation!=='recovery-stage'||run.snapshot!==request.id||run.storage!==request.storage)throw Error('BACKUP_RUN_INVALID');if(signal.aborted)return;stopWaiting();followRestore(run);mergeRun(run,true);notice=tr('Подготовка восстановления запущена в фоне','Recovery preparation started in background');await loadRuns(signal);},true);}
    finally{request.key=null;}
  }
  function recoveryOS(value){return [value?.ID,value?.VERSION_ID].filter(Boolean).join(' ')||'—';}

  function openPortable(snapshot=null){problem='';portableForm=snapshot?{snapshot,profile:selected}:{};portableKey='';portableEncrypted=!!snapshot;portableCompression='balanced';portableDestination=snapshot&&portableStores.some(p=>p.id==='nas:'+selected)?'nas:'+selected:portableStorage;}
  function generatePortableKey(){portableKey=Array.from(crypto.getRandomValues(new Uint8Array(32)),b=>b.toString(16).padStart(2,'0')).join('');}
  function keyValue(form){if(!form.has('encrypted'))return null;const key=String(form.get('key')||'');if(!/^[a-fA-F0-9]{64}$/.test(key))throw Error('RFF_KEY_INVALID');return key.toLowerCase();}
  async function portableQuery(signal){
    if(!allowed)throw Error('BACKUP_ACCESS_CHANGED');
    const cat=await req('/api/platform/foundation/catalog',{signal});
    if(signal.aborted||destroyed||!allowed||cat.current.generation!==undefined&&cat.current.generation!==generation)throw Error('CATALOG_CHANGED');
    return new URLSearchParams({connectionId,etag:cat.current.etag,cols:'80',rows:'24'});
  }
  async function transferPortable(request,file,sink,signal){
    const q=await portableQuery(signal);
    if(native){
      q.delete('cols');q.delete('rows');
      return new Promise((resolve,reject)=>{
        const xhr=new XMLHttpRequest();let done=false;
        function finish(err){if(done)return;done=true;signal.removeEventListener('abort',cancel);err?reject(err):resolve();}
        function cancel(){xhr.abort();finish(Error('BACKUP_ACCESS_CHANGED'));}
        if(signal.aborted){cancel();return;}
        xhr.open('POST',`/api/modules/server-manager/management-import?${q}`);xhr.responseType='json';xhr.setRequestHeader('Content-Type','application/octet-stream');xhr.setRequestHeader('X-RFS-RFF-Storage',request.storage);if(request.key)xhr.setRequestHeader('X-RFS-RFF-Key',request.key);
        xhr.upload.onprogress=e=>{portableProgress={done:e.loaded,total:file.size,phase:'upload'};};
        xhr.upload.onload=()=>{portableProgress={done:file.size,total:file.size,phase:'verify'};};
        xhr.onload=()=>{const r=xhr.response;if(xhr.status===200&&r?.ok===true&&r.result?.id){finish();return;}const e=Error(r?.error||'RFF_TRANSFER_FAILED');e.remote=!!r?.error&&!r.uncertain&&xhr.status<500;finish(e);};
        xhr.onerror=()=>finish(Error('RFF_TRANSFER_FAILED'));xhr.onabort=()=>finish(Error('BACKUP_ACCESS_CHANGED'));signal.addEventListener('abort',cancel,{once:true});xhr.send(file);
      });
    }
    await portableTransfer({url:`${location.protocol==='https:'?'wss:':'ws:'}//${location.host}/api/modules/server-manager/backup-credentials/ws?${q}`,request,signal,file,sink,progress:(done,total,phase)=>portableProgress={done,total,phase}});
  }
  async function submitPortable(form){
    if(!portableForm||!allowed||busy||uncertain||activeRun||!caps?.portable_ready)return;
    let request;const values=new FormData(form),file=values.get('archive');
    try{const key=keyValue(values),storage=String(values.get('storage'));if(!portableStores.some(p=>p.id===storage))throw Error('RFF_STORAGE_INVALID');request=portableForm.snapshot?{action:'portable-export-start',profile:portableForm.profile,snapshot:portableForm.snapshot.id,compression:String(values.get('compression')),key,storage}:{action:'portable-import',size:file?.size,key,storage};if(request.action==='portable-import'&&(!file||!file.size))throw Error('RFF_FILE_REQUIRED');}
    catch(e){problem=e.message;return;}
    portableForm=null;portableKey='';portableStorage=request.storage;portable=[];tab='portable';
    try{
      if(request.action==='portable-export-start'){
        await transaction(async signal=>{const run=await rpc(request,signal);if(!validRun(run)||run.operation!=='portable-export')throw Error('RFF_RUN_INVALID');runs=[run,...runs.filter(r=>r.id!==run.id)];notice=tr('Создание архива запущено в фоне','Archive creation started in background');await loadRuns(signal);await loadPortable(signal);},true);
      }else{
        portableProgress={done:0,total:0,phase:'connect'};
        const ok=await transaction(signal=>transferPortable(request,file,null,signal),true);if(ok){notice=tr('Архив импортирован','Archive imported');await transaction(loadPortable);}
      }
    }finally{portableProgress=null;request.key=null;}
  }
  async function savePortable(item){
    if(busy||!allowed)return;
    await transaction(async signal=>{
      const q=await portableQuery(signal);
      // A regular same-origin POST with Content-Disposition uses the native
      // download manager in every browser; no full-file Blob or browser API.
      if(native){q.delete('cols');q.delete('rows');}
      const form=document.createElement('form');form.method='POST';form.action=`/api/modules/server-manager/${native?'management-download':'backup/download'}?${q}`;form.style.display='none';
      for(const [name,value] of Object.entries({id:item.id,storage:item.storage})){const input=document.createElement('input');input.type='hidden';input.name=name;input.value=value;form.appendChild(input);}
      document.body.appendChild(form);try{form.submit();}finally{form.remove();}
      notice=tr('Скачивание передано браузеру. Прогресс — в списке загрузок.','Download handed to the browser. See progress in Downloads.');
    });
  }
  function list(value,check){if(!Array.isArray(value)||!value.every(check))throw Error('BACKUP_RESPONSE_INVALID');return value;}
  function validRun(r){return r&&typeof r.id==='string'&&runPattern.test(r.id)&&['queued','running','success','failed','cancelled','interrupted'].includes(r.state)&&typeof r.profile==='string';}
  function validProfile(p){return p&&typeof p.id==='string'&&idPattern.test(p.id)&&typeof p.repository==='string'&&['local','s3','sftp'].includes(p.backend||'local');}
  function validTask(t){return t&&typeof t.id==='string'&&typeof t.profile==='string'&&idPattern.test(t.id)&&idPattern.test(t.profile)&&['files','config','system','applications','full'].includes(t.mode);}
  function validSnapshot(s){return s&&typeof s.id==='string'&&snapshotPattern.test(s.id)&&Array.isArray(s.paths)&&typeof s.time==='string';}
  function backupError(message){
    if(compatibilityMessage(message,tr))return compatibilityMessage(message,tr);
    const space=/^RECOVERY_INSUFFICIENT_SPACE \/ (\d+) \/ (\d+)$/.exec(message);
    if(space)return tr('Не хватает места. Нужно ','Not enough space. Need ')+bytes(Number(space[1]))+tr(', доступно ',', available ')+bytes(Number(space[2]))+tr('. Проверьте ранее извлечённые копии.','. Review previously extracted copies.');
    const labels={
      BACKUP_ENGINE_BUSY:tr('Резервирование уже выполняется. Дождитесь окончания или остановите текущее задание.','A backup is already running. Wait for it to finish or stop the current operation.'),
      RUN_ALREADY_FINISHED:tr('Операция уже завершилась.','The operation has already finished.'),
      RUN_NOT_ACTIVE:tr('Операция больше не активна.','The operation is no longer active.'),
      BACKUP_ENGINE_BUSY:tr('Дождитесь завершения текущей операции.','Wait for the current operation to finish.'),
      TASK_PAUSED:tr('Задание приостановлено.','Task is paused.'),
      STORAGE_PAUSED:tr('Хранилище приостановлено.','Storage is paused.'),
      STORAGE_USED_BY_TASKS:tr('Сначала переназначьте или удалите связанные задания. Архивы останутся на NAS.','Reassign or delete linked tasks first. Archives stay on NAS.'),
      SFTP_NEW_CREDENTIAL_REQUIRED:tr('При смене адреса, пользователя, способа входа или ключа укажите новый пароль или ключ.','Enter a new password or key after changing the endpoint, user, authentication or host key.'),
      SHARED_STORAGE_SOURCE_UNAVAILABLE:tr('Исходный сервер недоступен. Выберите сохранённый общий профиль или другой сервер.','Source server unavailable. Choose a saved common profile or another server.'),
      SHARED_STORAGE_VAULT_UNAVAILABLE:tr('Не удалось открыть хранилище общих профилей на роутере.','Could not open the common profile vault on the router.'),
      SHARED_STORAGE_EXPORT_FAILED:tr('Не удалось импортировать профиль. Проверьте исходное хранилище и версию RFS.','Could not import profile. Check the source storage and RFS version.'),
      SHARED_STORAGE_SOURCE_UPDATE_REQUIRED:tr('Обновите RFS на исходном сервере для импорта сохранённого профиля.','Update RFS on the source server to import the saved profile.'),
      RFS_FULL_ACCESS_DISABLED:tr('Для переноса сохранённых учётных данных требуется полный доступ на исходном RFS.','Full access on the source RFS is required to transfer saved credentials.'),
      RFS_MANAGEMENT_TOKEN_REQUIRED:tr('Сохраните управляющий токен RFS.','Save the RFS management token.'),
      RFS_MANAGEMENT_AUTH_FAILED:tr('RFS не принял управляющий токен.','RFS rejected the management token.'),
      RFS_MANAGEMENT_UPDATE_REQUIRED:tr('Обновите RFS и включите управление API.','Update RFS and enable API management.'),
      RFS_MANAGEMENT_OUTCOME_UNKNOWN:tr('Ответ сервера потерян. Обновите список операций перед повтором.','Server response lost. Refresh operations before retrying.'),
      SFTP_HOST_UNREACHABLE_OR_NO_HOST_KEY:tr('SFTP-сервер недоступен или не предоставил ключ. Проверьте адрес и порт.','SFTP server is unreachable or returned no host key. Check the host and port.'),
      SFTP_CONNECTION_TIMEOUT:tr('Истекло время подключения к SFTP.','SFTP connection timed out.'),
      SFTP_CONNECTION_REFUSED:tr('SFTP-сервер отклонил подключение.','SFTP server refused the connection.'),
      SFTP_HOST_KEY_CHANGED:tr('Ключ SFTP-сервера изменился. Получите и сверьте отпечаток заново.','SFTP host key changed. Retrieve and verify the fingerprint again.'),
      SFTP_AUTH_FAILED:tr('SFTP не принял пароль или ключ. Проверьте учётные данные.','SFTP rejected the password or key. Check your credentials.'),
      INVALID_SFTP_PATH:tr('Некорректный путь SFTP. Укажите абсолютный путь.','Invalid SFTP path. Enter an absolute path.'),
      SFTP_DIRECTORY_NOT_FOUND:tr('Каталог SFTP не найден. Для создания укажите путь, включите создание папок и нажмите «Подключить».','SFTP directory not found. To create it, enable folder creation and click Connect.'),
      SFTP_PATH_PERMISSION_DENIED:tr('Нет прав доступа к каталогу SFTP.','Permission denied for the SFTP directory.'),
      SFTP_OPENSSH_CLIENT_REQUIRED:tr('На VPS необходим OpenSSH client.','OpenSSH client is required on the VPS.'),
      SFTP_PRIVATE_KEY_INVALID_OR_ENCRYPTED:tr('Приватный ключ некорректен или защищён парольной фразой.','Private key is invalid or encrypted with a passphrase.'),
      INIT_REQUIRES_EMPTY_DIRECTORY:tr('Для нового репозитория выберите пустой каталог. Существующие файлы не изменены.','Choose an empty directory for a new repository. Existing files were not changed.')
    };return labels[message]||message;
  }
  async function transaction(fn,mutation=false){
    if(busy||!allowed||destroyed)return false;
    busy=true;problem='';pausePoll();const c=new AbortController();controller=c;
    try{await fn(c.signal);return !c.signal.aborted;}
    catch(e){if(!destroyed&&!c.signal.aborted){problem=backupError(e?.message||'BACKUP_RPC_FAILED');if(mutation&&!e.remote)uncertain=true;}return false;}
    finally{if(controller===c){if(waiting&&problem){clearInterval(waitTimer);waitTimer=null;}controller=null;busy=false;if(deferredTab!==null&&!destroyed&&allowed){const next=deferredTab;deferredTab=null;loadTab(next);}}schedulePoll();}
  }
  function mergeRun(row,select=false){
    runs=[row,...runs.filter(r=>r.id!==row.id)].sort((a,b)=>String(b.created||'').localeCompare(String(a.created||'')));
    if(select||!runDetail||runDetail.id===row.id)runDetail=row;
    if(stopUncertainId===row.id)stopUncertainId='';
  }
  async function loadRuns(signal,detail=true){
    const epoch=runEpoch;
    if(stopController)return;
    const next=list(await rpc({action:'runs'},signal),validRun);if(signal.aborted||epoch!==runEpoch||stopController)return;
    const previous=runs;
    // Keep last measured progress while the detailed status request is in flight.
    runs=next.map(row=>{const old=previous.find(x=>x.id===row.id&&x.state===row.state);return old?{...old,...row}:row;});
    if(runDetail&&!next.some(x=>x.id===runDetail.id))runDetail=null;
    const id=next.find(r=>activeStates.includes(r.state))?.id||(next.some(r=>r.id===runDetail?.id)?runDetail.id:next[0]?.id);
    if(detail&&id){const row=await rpc({action:'run',id},signal);if(!validRun(row)||row.id!==id)throw Error('BACKUP_RUN_CHANGED');if(signal.aborted||epoch!==runEpoch||stopController)return;mergeRun(row);}
    if(stopUncertainId&&!next.some(x=>x.id===stopUncertainId&&activeStates.includes(x.state)))stopUncertainId='';
    pollProblem='';
    if(runs.some(r=>r.operation==='dependency-install'&&r.state==='success'&&previous.some(old=>old.id===r.id&&activeStates.includes(old.state)))){
      const c=await rpc({action:'capabilities'},signal);if(c?.schema===1&&!signal.aborted){caps=c;notice=tr('Зависимость установлена','Dependency installed');}
    }
    const cleaned=runs.find(r=>r.operation==='recovery-cleanup'&&previous.some(old=>old.id===r.id&&activeStates.includes(old.state))&&!activeStates.includes(r.state));
    if(cleaned){
      cleanupId='';
      if(cleaned.state==='success'){
        notice=tr('Распакованная копия удалена. Освобождено ','Extracted copy removed. Freed ')+bytes(cleaned.freed_bytes);
        if(deployStageId===cleaned.snapshot)deployStageId='';
      }else problem=backupError(cleaned.error||'RECOVERY_CLEANUP_FAILED');
    }
    const finished=runs.some(r=>(r.operation==='portable-export'||r.task?.format==='rff')&&r.state==='success'&&r.storage===portableStorage&&previous.some(old=>old.id===r.id&&activeStates.includes(old.state)));
    if(finished&&tab==='portable'&&!signal.aborted){notice=tr('Архив готов','Archive ready');await loadPortable(signal);}
  }
  async function pollRuns(){
    if(destroyed||!allowed||busy||stopController||pollController)return;
    const c=new AbortController();pollController=c;
    const timeout=setTimeout(()=>c.abort(),20000);
    try{
      const current=runs.find(x=>x.id===watchId&&activeStates.includes(x.state));
      if(current){
        const row=await rpc({action:'run',id:current.id},c.signal);
        if(c.signal.aborted||pollController!==c)return;
        if(!validRun(row)||row.id!==current.id)throw Error('BACKUP_RUN_CHANGED');
        mergeRun(row);
      }else await loadRuns(c.signal);if(!c.signal.aborted&&pollController===c)pollProblem='';}
    catch(e){if(!destroyed&&!c.signal.aborted&&pollController===c)pollProblem=backupError(e?.message||'BACKUP_RPC_FAILED');}
    finally{clearTimeout(timeout);if(pollController===c){pollController=null;if(c.signal.aborted)pollProblem=tr('Истекло время получения статуса','Status request timed out');schedulePoll();}}
  }
  function schedulePoll(){clearTimer();if(!destroyed&&allowed&&caps&&!busy&&!stopController&&!pollController&&runs.some(r=>activeStates.includes(r.state)))timer=setTimeout(()=>{timer=null;void pollRuns();},2500);}
  function requestStop(row){if(['dependency-install','recovery-deploy','recovery-cleanup'].includes(row.operation)||!allowed||stoppingId||stopUncertainId===row.id||!activeStates.includes(row.state))return;cancelTarget={id:row.id,name:row.task?.id||row.profile};stopProblem='';}
  function closeStop(){if(!stoppingId){cancelTarget=null;stopProblem='';}}
  function finishStop(row){
    mergeRun(row,true);cancelTarget=null;stopProblem='';pollProblem='';
    notice=row.state==='cancelled'?tr('Операция остановлена.','Operation stopped.'):tr('Операция уже завершилась: ','Operation already finished: ')+stateLabel(row.state);
  }
  async function confirmStop(){
    if(!cancelTarget||!allowed||stoppingId||stopUncertainId===cancelTarget.id)return;
    const id=cancelTarget.id,c=new AbortController();stopController=c;stoppingId=id;stopProblem='';pausePoll();runEpoch++;
    try{
      const row=await rpc({action:'cancel',id},c.signal);
      if(c.signal.aborted||stopController!==c)return;
      if(!validRun(row)||row.id!==id||activeStates.includes(row.state))throw Error('BACKUP_RUN_INVALID');
      finishStop(row);
    }catch(e){
      if(c.signal.aborted||stopController!==c)return;
      stopProblem=backupError(e?.message||'BACKUP_RPC_FAILED');stopUncertainId=id;
      // A lost response is not proof of failure; reconcile the exact job, never retry stop automatically.
      try{const row=await rpc({action:'run',id},c.signal);if(c.signal.aborted||stopController!==c)return;if(!validRun(row)||row.id!==id)throw Error('BACKUP_RUN_INVALID');if(!activeStates.includes(row.state))finishStop(row);else mergeRun(row);}
      catch(_){if(!c.signal.aborted&&stopController===c)stopProblem+=tr(' · Обновите статус операции перед повтором.',' · Refresh the operation status before retrying.');}
    }finally{if(stopController===c){stopController=null;stoppingId='';runEpoch++;schedulePoll();}}
  }
  async function refresh(){
    await transaction(async signal=>{
      const c=await rpc({action:'capabilities'},signal);if(!c||c.schema!==1||typeof c.restic_available!=='boolean')throw Error('BACKUP_RFS_UPDATE_REQUIRED');caps=c;
      if(tab==='portable'&&!(c.portable_rff===2&&c.portable_storage===1))tab='tasks';
      profiles=list(await rpc({action:'profiles'},signal),validProfile);tasks=list(await rpc({action:'tasks'},signal),validTask);
      if(!profiles.some(p=>p.id===selected&&p.format!=='rff')){selected=profiles.find(p=>p.format!=='rff')?.id||'';snapshots=[];}
      if(c.configuration===1)scheduler=await rpc({action:'scheduler-status'},signal);else scheduler=null;
      await loadRuns(signal);if(['portable','recovery'].includes(tab)&&c.portable_rff===2&&c.portable_storage===1){if(portableStorage!=='server'&&!profiles.some(p=>(c.direct_rff===1?directStore(p):p.mount)&&'nas:'+p.id===portableStorage))portableStorage='server';await loadPortable(signal);}if(tab==='snapshots'&&selected&&!runs.some(r=>activeStates.includes(r.state)))await loadSnapshots(signal);uncertain=false;
    });
  }
  async function loadSnapshots(signal){const id=selected;const data=list(await rpc({action:'snapshots',profile:id},signal),validSnapshot);if(!signal.aborted&&id===selected)snapshots=data.slice().sort((a,b)=>b.time.localeCompare(a.time));}
  let deferredTab=null;
  function loadTab(next){if(next!==tab)return;if(next==='snapshots'&&selected&&!runs.some(r=>activeStates.includes(r.state)))void transaction(loadSnapshots);if(next==='runs')void transaction(s=>loadRuns(s));if(['portable','recovery'].includes(next)&&portableAvailable)void transaction(loadPortable);}
  function chooseTab(next){if(next==='portable'&&!portableAvailable)return;tab=next;preview=null;if(busy){deferredTab=next;return;}loadTab(next);}
  function chooseProfile(id){selected=id;snapshots=[];if(id&&!activeRun)void transaction(loadSnapshots);}
  function lines(v){return [...new Set(v.split(/\r?\n/).map(x=>x.trim()).filter(Boolean))];}
  function modeLabel(v){return ({files:tr('Файлы и каталоги','Files and folders'),config:tr('Конфигурация ОС','OS configuration'),system:tr('Системный снимок (выбор дисков)','System snapshot (selected mounts)'),full:tr('Весь сервер (RFF)','Whole server (RFF)'),applications:tr('Приложения и базы данных','Applications and databases')})[v]||v;}
  function scheduleLabel(v){return ({manual:tr('Вручную','Manual'),hourly:tr('Каждый час','Hourly'),daily:tr('Ежедневно','Daily'),weekly:tr('Еженедельно','Weekly')})[v]||v;}
  function stateLabel(v){return ({warning:tr('Готово с предупреждениями','Completed with warnings'),partial:tr('Восстановлено частично','Partially restored'),queued:tr('В очереди','Queued'),running:tr('Выполняется','Running'),success:tr('Готово','Completed'),failed:tr('Ошибка','Failed'),cancelled:tr('Отменено','Cancelled'),interrupted:tr('Прервано','Interrupted')})[v]||v;}
  function operationLabel(v){return ({backup:tr('Резервная копия','Backup'),check:tr('Проверка','Check'),restore:tr('Восстановление','Restore'),'portable-export':tr('Создание RFF','Create RFF'),'recovery-cleanup':tr('Удаление распакованной копии','Removing extracted copy'),'recovery-stage':tr('Подготовка восстановления','Prepare recovery'),'dependency-install':tr('Установка зависимости','Install dependency'),'recovery-deploy':tr('Восстановление приложений','Restore applications')})[v]||v;}
  function backendLabel(p){return p.nas?.backend==='smb'?'SMB':p.nas?.backend==='nfs'?'NFS':p.mount?'NAS':({local:tr('Локальное','Local'),s3:'S3',sftp:'SFTP'})[p.backend||'local'];}
  function date(v){if(!v)return '—';const d=new Date(v);return Number.isFinite(d.getTime())?d.toLocaleString(locale):'—';}
  function bytes(v){if(!Number.isFinite(v)||v<0)return '—';let n=v,i=0;const units=['B','KiB','MiB','GiB','TiB'];while(n>=1024&&i<units.length-1){n/=1024;i++;}return `${n.toFixed(i?1:0)} ${units[i]}`;}
  function percent(p){return Number.isFinite(p?.percent_done)?Math.max(0,Math.min(100,p.percent_done*100)):null;}
  const rffPhaseNames={'recovery-check-files':['Проверка извлечённых файлов','Verifying extracted files'],'recovery-finish':['Подготовка баз данных и завершение','Preparing databases and finishing'],prepare:['Подготовка системы','Preparing system'],scan:['Поиск файлов','Scanning files'],pack:['Создание и сжатие RFF','Creating and compressing RFF'],verify:['Проверка архива RFF','Verifying RFF archive'],upload:['Передача на NAS','Uploading to NAS'],readback:['Чтение архива с NAS','Reading archive back from NAS'],hash:['Сверка SHA-256','Checking SHA-256'],publish:['Сохранение архива','Publishing archive'],rotate:['Ротация копий','Rotating backups'],'recovery-download':['Получение архива','Downloading archive'],'recovery-hash':['Проверка SHA-256','Checking SHA-256'],'recovery-inspect':['Анализ содержимого','Inspecting archive'],'recovery-extract':['Извлечение файлов','Extracting files'],'deploy-preflight':['Проверка подготовленной копии','Checking prepared copy'],'deploy-dependencies':['Установка зависимостей','Installing dependencies'],'deploy-data':['Восстановление данных','Restoring data'],'deploy-databases':['Восстановление баз данных','Restoring databases'],'deploy-services':['Запуск служб','Starting services'],'deploy-applications':['Запуск приложений','Starting applications'],'deploy-verify':['Проверка результата','Verifying migration']};
  function rffPhaseLabel(phase){const label=rffPhaseNames[phase];return label?tr(...label):tr('Операция','Operation');}
  function rffRunProgress(run){
    const p=run?.progress;
    if(p?.message_type==='rff_progress'&&Array.isArray(p.phases)&&p.phases.length>0&&p.phases.every(x=>Object.hasOwn(rffPhaseNames,x))&&p.phases.includes(p.phase)){
      const phases=p.detail_steps?[...p.phases,'recovery-check-files','recovery-finish']:p.phases;
      return {...p,phases,phase:phases.includes(p.step)?p.step:p.phase,runId:run.id,op:run.operation,profile:run.profile,taskId:run.task?.id,storage:run.storage};
    }
    if(run?.task?.format!=='rff')return null;
    // Older workers emit phase names but no reliable counters. Do not invent them.
    const lines=String(run.log_tail||'').split(/\r?\n/).filter(x=>x.startsWith('PHASE: '));
    const line=lines[lines.length-1]||'';
    const phase=line.startsWith('PHASE: SFTP VERIFY')?'readback':line.startsWith('PHASE: SFTP UPLOAD')?'upload':line.startsWith('PHASE: VERIFY RFF')?'verify':line.startsWith('PHASE: DIRECT RFF CAPTURE')?'pack':line?'prepare':null;
    return phase?{phase,phases:[],legacy:true}:null;
  }
  function elapsed(v){if(!Number.isFinite(v)||v<0)return '';let n=Math.floor(v),h=Math.floor(n/3600),m=Math.floor(n%3600/60),sec=n%60;return `${h?String(h)+':':''}${String(m).padStart(2,'0')}:${String(sec).padStart(2,'0')}`;}
  function measuredPercent(p){
    const file=p.phase==='recovery-check-files';
    const done=file?p.files_done:p.bytes_done,total=file?p.total_files:p.total_bytes;
    return Number.isFinite(total)&&total>0&&Number.isFinite(done)?Math.max(0,Math.min(99.9,100*done/total)):null;
  }
  function estimateTime(p,history){
    const index=p.phases.indexOf(p.phase);
    const samples=history.filter(r=>r.state==='success'&&r.phase_times&&r.id!==p.runId&&r.operation===p.op&&r.profile===p.profile&&r.task?.id===p.taskId&&(!p.storage||r.storage===p.storage)).slice(0,5);
    function usual(phase){
      const seconds=samples.map(r=>r.phase_times[phase]).filter(v=>Number.isFinite(v)&&v>=0).sort((a,b)=>a-b);
      return seconds.length?seconds[Math.floor(seconds.length/2)]:null;
    }
    const files=p.phase==='recovery-check-files';
    const count=files?p.files_done:p.bytes_done,limit=files?p.total_files:p.total_bytes;
    const past=p.phase_seconds||0,typical=usual(p.phase);
    let stage=null;
    if(count>0&&limit>count&&past>=3)stage=past*(limit-count)/count;
    else if(typical>past)stage=typical-past;
    const future=p.phases.slice(index+1).map(usual);
    const remaining=stage===null||future.includes(null)?null:stage+future.reduce((a,b)=>a+b,0);
    const percent=remaining>0&&p.run_seconds>0?Math.min(99,Math.floor(100*p.run_seconds/(p.run_seconds+remaining))):null;
    return {stage,remaining,percent};
  }
  function etaClock(seconds,lang){
    return new Date(Date.now()+seconds*1000).toLocaleTimeString(lang==='en'?'en-GB':'ru-RU',{hour:'2-digit',minute:'2-digit'});
  }
  function openTask(t=null){problem='';const p=profiles.find(p=>p.id===t?.profile)||profiles[0];const fmt=t?(t.format||'restic'):(caps?.direct_rff===1&&directStore(p)?'rff':'restic');taskForm={format:fmt,compression:t?.compression||'balanced',encrypted:!!t?.encrypted,key:'',maxAge:t?.max_age_days||0,keep:t?.retention?.last??7,id:t?.id||'',profile:t?.profile||profiles[0]?.id||'',mode:t?.mode||(fmt==='rff'&&caps?.full_server_capture===1?'full':'applications'),paths:(t?.paths||[]).join('\n'),sqlite:(t?.sqlite||[]).join('\n'),postgresql:(t?.postgresql||[]).join('\n'),mysql:(t?.mysql||[]).join('\n'),schedule:t?.schedule||'manual',retention:Object.fromEntries(retentionKeys.map(k=>[k,t?.retention?.[k]??(k==='last'?1:0)])),editing:!!t};profileForm=null;preview=null;}
  function taskStorageChanged(id){taskForm.profile=id;const p=profiles.find(p=>p.id===id);if(p?.format==='rff')taskForm.format='rff';else if(!directStore(p)){taskForm.format='restic';if(taskForm.mode==='full')taskForm.mode='system';}taskForm=taskForm;}
  function generateTaskKey(){taskForm.key=Array.from(crypto.getRandomValues(new Uint8Array(32)),b=>b.toString(16).padStart(2,'0')).join('');taskForm=taskForm;}
  function taskRequest(form,editingId){
    const data=new FormData(form),value=k=>String(data.get(k)??'');
    const id=editingId||value('id').trim(),profile=value('profile'),mode=value('mode'),schedule=value('schedule');
    const invalid=message=>{throw Error(message);};
    if(!idPattern.test(id))invalid(tr('Имя задания: 1–48 латинских букв, цифр, дефисов или подчёркиваний.','Task ID: 1–48 ASCII letters, digits, hyphens or underscores.'));
    if(!profiles.some(p=>p.id===profile))invalid(tr('Выберите хранилище.','Select a repository.'));
    if(!['applications','files','config','system','full'].includes(mode)||!['manual','hourly','daily','weekly'].includes(schedule))invalid(tr('Проверьте тип задания и расписание.','Check task scope and schedule.'));
    const fmt=caps?.direct_rff===1?taskForm.format:'restic';const store=profiles.find(p=>p.id===profile);
    if(fmt==='rff'&&!directStore(store)||fmt==='restic'&&store?.format==='rff')invalid(tr('Формат не поддерживается хранилищем.','Storage does not support this format.'));
    if(mode==='full'&&(fmt!=='rff'||caps?.full_server_capture!==1))invalid(tr('Для полного бэкапа нужен RFF и обновлённый RFS.','Whole-server backup requires RFF and a compatible RFS.'));
    const retention={};if(fmt==='rff'){const n=Number(value('keep'));if(!/^\d+$/.test(value('keep'))||n>10000)invalid(tr('Число копий: от 0 до 10000.','Keep count: 0 to 10000.'));retention.last=n;}else for(const k of retentionKeys){const raw=value('retention-'+k);const n=Number(raw);if(!/^\d+$/.test(raw)||!Number.isInteger(n)||n<(k==='last'?1:0)||n>10000)invalid(tr('Проверьте числа в политике хранения (последние: от 1, остальные: от 0, максимум 10000).','Check retention counts (last: at least 1, others: at least 0, maximum 10000).'));retention[k]=n;}
    const spec={id,profile,mode,paths:['config','full'].includes(mode)?[]:lines(value('paths')),sqlite:lines(value('sqlite')),postgresql:lines(value('postgresql')),mysql:lines(value('mysql')),schedule,retention};
    if(['files','applications'].includes(mode)&&![spec.paths,spec.sqlite,spec.postgresql,spec.mysql].some(a=>a.length))invalid(tr('Добавьте хотя бы один путь или базу данных.','Add at least one path or database.'));
    if(fmt==='rff'){const days=Number(value('max-age'));if(!/^\d+$/.test(value('max-age'))||days>36500)invalid(tr('Возраст: от 0 до 36500 дней.','Age: 0 to 36500 days.'));const key=taskForm.encrypted?value('rff-key').trim()||null:null;if(key&&!/^[a-fA-F0-9]{64}$/.test(key)||taskForm.encrypted&&!key&&!taskForm.editing)invalid(tr('Укажите ключ из 64 hex-символов.','Enter a 64-digit hex key.'));Object.assign(spec,{format:'rff',compression:value('compression'),encrypted:taskForm.encrypted,key,max_age_days:days});}
    return spec;
  }
  async function saveTask(form){if(!taskForm||!canAct||activeRun)return;let spec;
    try{spec=taskRequest(form,taskForm.editing?taskForm.id:null);}catch(e){problem=e.message;return;}
    if(await transaction(async signal=>{const t=await rpc({action:'task-save',spec},signal);if(!validTask(t)||t.id!==spec.id)throw Error('BACKUP_TASK_INVALID');tasks=[...tasks.filter(x=>x.id!==t.id),t].sort((a,b)=>a.id.localeCompare(b.id));taskForm=null;notice=tr('Задание сохранено','Task saved');},true))preview=null;
  }
  async function discover(){await transaction(async signal=>{inventory=list(await rpc({action:'inventory'},signal),x=>x&&typeof x.id==='string'&&Array.isArray(x.paths));});}
  function useApp(a){if(taskForm){taskForm={...taskForm,mode:'applications',paths:[...new Set([...lines(taskForm.paths),...a.paths])].join('\n')};}}
  async function openShared(){
    if(!native||busy||!allowed||activeRun||uncertain)return;
    await transaction(async signal=>{const r=await rpc({action:'shared-storage-list'},signal);if(!Array.isArray(r?.profiles)||!Array.isArray(r?.sources))throw Error('SHARED_STORAGE_RESPONSE_INVALID');sharedForm={profiles:r.profiles,sources:r.sources,source:'',remote:[],choice:'',id:'',path:'',initialize:false};});
  }
  async function sharedSourceChanged(source){
    if(!sharedForm||busy)return;sharedForm={...sharedForm,source,remote:[]};if(!source)return;
    await transaction(async signal=>{const r=await rpc({action:'shared-storage-source',source},signal);if(!Array.isArray(r))throw Error('SHARED_STORAGE_RESPONSE_INVALID');if(sharedForm?.source===source)sharedForm={...sharedForm,remote:r};});
  }
  function selectShared(id){const p=sharedForm?.profiles.find(x=>x.id===id);if(!p)return;sharedForm={...sharedForm,choice:id,id:p.profile,path:p.path,initialize:false};}
  async function importShared(p){
    if(!sharedForm||busy)return;const source=sharedForm.source;
    await transaction(async signal=>{const r=await rpc({action:'shared-storage-import',source,profile:p.profile},signal);if(!r?.id||!r?.profile||!r?.path)throw Error('SHARED_STORAGE_RESPONSE_INVALID');if(sharedForm){sharedForm={...sharedForm,profiles:[...sharedForm.profiles.filter(x=>x.id!==r.id),r]};selectShared(r.id);}});
  }
  async function connectShared(){
    const f=sharedForm;if(!f||!idPattern.test(f.id)||!f.choice||!f.path.startsWith('/')||busy||activeRun||uncertain)return;
    if(await transaction(async signal=>{const p=await rpc({action:'shared-storage-connect',id:f.choice,profile:f.id,path:f.path,initialize:f.initialize},signal);if(!validProfile(p)||p.id!==f.id)throw Error('BACKUP_PROFILE_INVALID');profiles=[...profiles.filter(x=>x.id!==p.id),p];notice=tr('Хранилище подключено','Storage connected');},true))sharedForm=null;
  }
  async function removeShared(){
    const f=sharedForm;if(!f?.choice||busy)return;
    await transaction(async signal=>{const r=await rpc({action:'shared-storage-remove',id:f.choice},signal);if(r?.removed!==true)throw Error('SHARED_STORAGE_RESPONSE_INVALID');if(sharedForm)sharedForm={...sharedForm,profiles:sharedForm.profiles.filter(x=>x.id!==f.choice),choice:'',id:'',path:''};});
  }
  const legacyDependencies=['restic','rff','smb','nfs','sftp'];
  function dependencyLabel(n){return ({restic:tr('Хранилище снимков','Snapshot storage'),rff:'RFF',smb:'SMB / CIFS',nfs:'NFS',sftp:'SFTP'})[n]||n;}
  async function installDependency(name){
    if(!(name==='suite'||legacyDependencies.includes(name))||caps?.dependency_install!==1||!allowed||busy||activeRun||uncertain)return;
    await transaction(async signal=>{const r=await rpc({action:'dependency-install',name},signal);if(!validRun(r)||r.operation!=='dependency-install'||r.profile!==name)throw Error('BACKUP_RUN_INVALID');mergeRun(r,true);tab='runs';notice=tr('Установка запущена','Installation started');},true);
  }

  function openProfile(){problem='';profileForm={format:caps?.direct_rff===1?'rff':'restic',id:'',backend:'local',repository:'',mount:'',password:'',repeat:'',initialize:false,key:'',secret:'',token:'',region:'',nasUsername:'',nasPassword:'',nasDomain:'',sftpHost:'',sftpPort:22,sftpUser:'',sftpAuth:'password',sftpSecret:'',sftpKeys:[],sftpFingerprint:'',sftpDirs:[],sftpBrowsed:'',sftpLegacy:false};taskForm=null;}
  function profileName(p){return p?.label||p?.id||'—';}
  function editableSftp(p){return p?.format==='rff'&&p?.backend==='sftp'&&!!p.sftp;}
  function profileEnabled(rows,id){return rows.find(p=>p.id===id)?.enabled!==false;}
  function editProfile(p){
    if(!lifecycleState.enabled)return;problem='';if(!editableSftp(p)){labelForm={id:p.id,label:profileName(p)};return;}
    openProfile();const a=p.sftp;
    profileForm={...profileForm,editing:true,id:p.id,label:profileName(p),format:'rff',backend:'sftp',repository:p.repository.split(':').slice(2).join(':'),sftpHost:a.host,sftpPort:a.port,sftpUser:a.username,sftpAuth:a.auth,sftpFingerprint:a.fingerprint,sftpKeys:[{algorithm:tr('Сохранённый ключ','Saved key'),fingerprint:a.fingerprint}],original:a};
  }
  async function saveLabel(){
    const form=labelForm;if(!form||!form.label.trim()||!lifecycleState.enabled)return;
    if(await transaction(async signal=>{const p=await rpc({action:'profile-label',id:form.id,label:form.label.trim()},signal);if(!validProfile(p)||p.id!==form.id)throw Error('BACKUP_PROFILE_INVALID');profiles=profiles.map(x=>x.id===p.id?p:x);notice=tr('Хранилище обновлено','Storage updated');},true))labelForm=null;
  }
  function managedSftp(f){return f?.backend==='sftp'&&caps?.sftp_management===1&&!f.sftpLegacy;}
  function clearSftpTrust(){if(profileForm){profileForm.sftpKeys=[];profileForm.sftpFingerprint='';profileForm.sftpDirs=[];profileForm.sftpBrowsed='';}}
  function sftpEndpoint(f){
    const host=String(f.sftpHost||'').trim(),port=Number(f.sftpPort);
    if(!/^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$/.test(host)||!Number.isInteger(port)||port<1||port>65535)throw Error(tr('Укажите адрес SFTP и порт (1–65535).','Enter an SFTP host and port (1–65535).'));
    return {host,port};
  }
  function sftpCredentials(f){
    const endpoint=sftpEndpoint(f),username=String(f.sftpUser||'').trim(),secret=f.sftpSecret;
    if(!username||!secret&&(!f.editing||!f.original||f.original.host!==endpoint.host||f.original.port!==endpoint.port||f.original.username!==username||f.original.auth!==f.sftpAuth||f.original.fingerprint!==f.sftpFingerprint))throw Error(tr('Укажите пользователя и новый пароль или приватный ключ SFTP.','Enter the SFTP username and new password or private key.'));
    if(!f.sftpKeys.some(k=>k.fingerprint===f.sftpFingerprint))throw Error(tr('Проверьте и подтвердите отпечаток ключа NAS.','Verify and confirm the NAS host key fingerprint.'));
    return {...endpoint,username,auth:f.sftpAuth,secret,fingerprint:f.sftpFingerprint};
  }
  async function probeSftp(){
    const f=profileForm;if(!managedSftp(f)||!canAct)return;
    let spec;try{spec=sftpEndpoint(f);}catch(e){problem=e.message;return;}
    clearSftpTrust();
    await transaction(async signal=>{
      const keys=list(await rpc({action:'sftp-probe',spec},signal),x=>x&&typeof x.algorithm==='string'&&/^SHA256:[A-Za-z0-9+/]{43}$/.test(x.fingerprint));
      if(!keys.length)throw Error('SFTP_HOST_UNREACHABLE_OR_NO_HOST_KEY');
      if(profileForm===f&&!signal.aborted&&String(f.sftpHost).trim()===spec.host&&Number(f.sftpPort)===spec.port){profileForm.sftpKeys=[...keys].sort((a,b)=>Number(b.algorithm==='ssh-ed25519')-Number(a.algorithm==='ssh-ed25519'));profileForm.sftpFingerprint='';}
    });
  }
  function normalizeSftpPath(value){
    const path=String(value||'').trim();
    if(!/^\/[A-Za-z0-9_./-]*$/.test(path)||path.length>1024||path.split('/').includes('..'))throw Error(tr('Укажите абсолютный путь SFTP без переходов .. и спецсимволов.','Enter an absolute SFTP path without .. or special characters.'));
    return '/'+path.split('/').filter(p=>p&&p!=='.').join('/');
  }
  async function browseSftp(path){
    const f=profileForm;if(!managedSftp(f)||!canAct)return;
    let credentials;try{credentials=sftpCredentials(f);if(!credentials.secret)throw Error(tr('Для просмотра введите пароль или ключ. Для сохранения прежних данных оставьте поле пустым.','Enter a password or key to browse. Leave blank to retain existing credentials when saving.'));path=normalizeSftpPath(path||'/');}catch(e){problem=e.message;return;}
    await transaction(async signal=>{
      const result=await rpc({action:'sftp-browse',spec:{credentials,path}},signal);
      if(result?.path!==path||!Array.isArray(result.directories)||!result.directories.every(x=>typeof x==='string'&&/^[A-Za-z0-9_.-]+$/.test(x)&&x!=='.'&&x!=='..'))throw Error('SFTP_DIRECTORY_RESPONSE_INVALID');
      if(profileForm===f&&!signal.aborted){profileForm.repository=path;profileForm.sftpBrowsed=path;profileForm.sftpDirs=result.directories;notice=tr('SFTP: подключение успешно','SFTP: connection successful');}
    });
    credentials.secret='';
  }
  function sftpParent(path){return path==='/'?'/':path.slice(0,path.lastIndexOf('/'))||'/';}
  function sftpChild(path,name){return (path==='/'?'':path)+'/'+name;}
  function profileRequest(form){
    const data=new FormData(form),value=k=>String(data.get(k)??'');
    if(profileForm.editing){const repository=normalizeSftpPath(value('repository')),label=String(profileForm.label||'').trim();if(!label||repository==='/')throw Error(tr('Укажите имя и отдельную папку для резервных копий.','Enter a name and a dedicated backup folder.'));return {id:profileForm.id,label,repository,initialize:data.has('initialize'),credentials:sftpCredentials(profileForm)};}
    const id=value('id').trim(),backend=value('backend'),mount=value('mount').trim(),password=value('password'),repeat=value('repeat');
    const repository=managedSftp(profileForm)?normalizeSftpPath(value('repository')):value('repository').trim();
    const invalid=(ru,en)=>{throw Error(tr(ru,en));};
    const managedNas=['smb','nfs'].includes(backend);
    if(!idPattern.test(id))invalid('Проверьте имя хранилища (1–48 латинских букв, цифр, дефисов или подчёркиваний).','Check repository ID (1–48 ASCII letters, digits, hyphens or underscores).');
    if(!['local','sftp','s3','smb','nfs'].includes(backend)||managedNas&&caps?.nas_management!==1)invalid('Тип хранилища не поддерживается.','Storage backend is unsupported.');
    if(!repository||managedNas&&!mount)invalid('Укажите адрес и каталог хранилища.','Enter the repository address and directory.');
    if(managedSftp(profileForm)&&repository==='/')invalid('Выберите отдельную папку для резервных копий.','Choose a separate backup directory.');
    const fmt=caps?.direct_rff===1&&backend!=='s3'&&!(backend==='sftp'&&!managedSftp(profileForm))?profileForm.format:'restic';
    if(fmt==='restic'&&(!password||password!==repeat))invalid('Укажите совпадающие пароли хранилища.','Enter matching Storage passwords.');
    let credentials=null;
    if(backend==='smb'){
      const username=value('nasUsername').trim(),secret=value('nasPassword');
      if(!username||!secret)invalid('Укажите пользователя и пароль SMB.','Enter SMB username and password.');
      credentials={username,password:secret,domain:value('nasDomain').trim()};
    }else if(managedSftp(profileForm)){
      credentials=sftpCredentials(profileForm);
    }else if(backend==='s3'){
      const key=value('key'),secret=value('secret'),token=value('token'),region=value('region');
      if(!key||!secret)invalid('Укажите ключи S3.','Enter S3 access and secret keys.');
      credentials={AWS_ACCESS_KEY_ID:key,AWS_SECRET_ACCESS_KEY:secret,...(token?{AWS_SESSION_TOKEN:token}:{}),...(region?{AWS_DEFAULT_REGION:region}:{})};
    }
    return {id,backend,repository,mount:managedNas?mount:backend==='local'?mount||null:null,password:fmt==='rff'?'':password,initialize:data.has('initialize'),credentials,...(fmt==='rff'?{format:'rff'}:{})};
  }
  async function saveProfile(form){
    if(!profileForm||!canAct||activeRun)return;
    let spec;try{spec=profileRequest(form);}catch(e){problem=e.message;return;}
    const editing=!!profileForm.editing;if(editing&&!lifecycleAvailable)return;
    if(await transaction(async signal=>{const p=await rpc({action:editing?'profile-update':'profile-add',spec},signal);if(!validProfile(p)||p.id!==spec.id)throw Error('BACKUP_PROFILE_INVALID');profiles=editing?profiles.map(x=>x.id===p.id?p:x):[...profiles,p];if(!selected&&p.format!=='rff')selected=p.id;notice=editing?tr('Хранилище обновлено','Storage updated'):tr('Хранилище подключено','Storage connected');if(p.sharedStorageSaved===false)notice+=' · '+tr('Общий профиль не сохранён. Его можно импортировать повторно.','Common profile was not saved. Import it again from the source server.');},true))profileForm=null;
  }
  async function executePending(){if(!pending||!canAct)return;const op=pending,a=op.request;if(['profile-enable','profile-remove','profile-check','task-enable','task-delete'].includes(a.action)&&!lifecycleState.enabled)return;
    const ok=await transaction(async signal=>{const value=await rpc(a,signal);
      if(['profile-enable','profile-remove','profile-check','task-enable','task-delete'].includes(a.action)){
        if(value?.id!==a.id)throw Error('BACKUP_RESPONSE_INVALID');
        if(a.action==='profile-enable'){if(!validProfile(value)||value.enabled!==a.enabled)throw Error('BACKUP_PROFILE_INVALID');profiles=profiles.map(p=>p.id===value.id?value:p);}
        if(a.action==='profile-remove'){if(value.removed!==true)throw Error('BACKUP_RESPONSE_INVALID');profiles=profiles.filter(p=>p.id!==a.id);if(portableStorage==='nas:'+a.id)portableStorage='server';}
        if(a.action==='profile-check'&&value.checked!==true)throw Error('BACKUP_RESPONSE_INVALID');
        if(a.action==='task-enable'){if(!validTask(value)||value.enabled!==a.enabled)throw Error('BACKUP_RESPONSE_INVALID');tasks=tasks.map(t=>t.id===value.id?value:t);}
        if(a.action==='task-delete'){if(value.deleted!==true)throw Error('BACKUP_RESPONSE_INVALID');tasks=tasks.filter(t=>t.id!==a.id);}
        notice=a.action==='profile-check'?tr('Подключение и запись проверены','Connection and write access verified'):tr('Изменения сохранены','Changes saved');return;
      }
      if(['rff-pin','rff-unpin','rff-delete'].includes(a.action)){await loadPortable(signal);notice=tr('Каталог обновлён','Catalogue updated');return;}if(a.action==='scheduler-set'){scheduler=value;notice=tr('Планировщик обновлён','Scheduler updated');return;}if(!validRun(value))throw Error('BACKUP_RUN_INVALID');runDetail=value;runs=[value,...runs.filter(r=>r.id!==value.id)];tab='runs';notice='';},true);
    if(ok&&pending===op)pending=null;
  }
  function confirmAction(request,label){if(['profile-update','profile-label','profile-enable','profile-remove','profile-check','task-enable','task-delete'].includes(request.action)&&!lifecycleState.enabled)return;problem='';pending={request,label};}
  async function retentionPreview(t){preview=null;await transaction(async signal=>{const v=await rpc({action:'retention-preview',task:t.id},signal);if(v?.applied!==false||typeof v.preview!=='string')throw Error('BACKUP_PREVIEW_INVALID');preview={id:t.id,text:v.preview};});}
  async function inspectRun(r){await transaction(async signal=>{const epoch=runEpoch;const value=await rpc({action:'run',id:r.id},signal);if(!validRun(value)||value.id!==r.id)throw Error('BACKUP_RUN_INVALID');if(!signal.aborted&&epoch===runEpoch&&!stopController)mergeRun(value,true);});}
</script>

{#snippet rffProgress(p,state)}
  <div class="rb-rff-progress" data-testid="rff-phase-progress">
    <div class="rb-head"><strong>{p.phases.length?`${p.phases.indexOf(p.phase)+1}/${p.phases.length} · `:''}{rffPhaseLabel(p.phase)}</strong>{#if Number.isFinite(p.phase_seconds)}<small>{tr('Время этапа','Stage time')}: {elapsed(p.phase_seconds)}{#if Number.isFinite(p.run_seconds)} · {tr('Всего','Total')}: {elapsed(p.run_seconds)}{/if}</small>{/if}</div>
    {#if activeStates.includes(state)&&p.phases.length}
      {@const eta=estimateTime(p,runs)}
      <div class="rb-eta" data-testid="rff-estimate">
        <div class="rb-head"><strong>{tr('Осталось на этапе','Stage remaining')}</strong><span>{eta.stage===null?tr('Уточняем…','Estimating…'):'≈ '+elapsed(Math.ceil(eta.stage))}</span></div>
        <div class="rb-head"><strong>{tr('До конца операции','Operation remaining')}</strong><span>{eta.remaining===null?tr('Пока мало данных','Collecting data'):'≈ '+elapsed(Math.ceil(eta.remaining))+' · '+tr('к ','by ')+etaClock(eta.remaining,locale)}</span></div>
        {#if eta.percent!==null}<div class="rb-head"><small>{tr('Общий прогресс · оценка','Overall progress · estimate')}</small><strong>{eta.percent}%</strong></div><progress max="100" value={eta.percent} aria-label={tr('Общий прогресс','Overall progress')}></progress>{/if}
      </div>
      {#if p.item}<small class="rb-current-item">{p.item}</small>{/if}
    {/if}
    {#if p.integrity_warnings>0}<small class="rb-warning">{tr('Без подтверждённого совпадения с исходником','Source match unconfirmed')} · {p.integrity_warnings}</small>{/if}
    {#if p.phases.length}
      <ol class="rb-stage-list" aria-label={tr('Этапы резервного копирования','Backup stages')}>
        {#each p.phases as phase,i}
          {@const done=state==='success'||state==='warning'||i<p.phases.indexOf(p.phase)}
          {@const current=!done&&phase===p.phase}
                    {@const warned=(phase==='rotate'&&p.rotation_warnings>0)||(phase==='deploy-verify'&&state==='warning')}
          <li class:rb-stage-done={done&&!warned} class:rb-stage-current={current} class:rb-stage-warn={warned} aria-current={current?'step':undefined}><span aria-hidden="true">{warned?'!':done?'✓':current?(activeStates.includes(state)?'●':'!'):'○'}</span><span>{rffPhaseLabel(phase)}</span><small>{#if done&&Number.isFinite(p.durations?.[phase])}{elapsed(p.durations[phase])} · {/if}{warned?tr('Предупреждение','Warning'):done?tr('Готово','Done'):current?stateLabel(state):tr('Ожидает','Pending')}</small></li>
        {/each}
      </ol>
    {/if}
    {#if state==='warning'}<strong class="rb-warning">{tr('Проверьте пропущенные объекты и службы','Review skipped items and services')}</strong>
    {:else if state==='success'}<strong class="rb-good">{p.phases.includes('deploy-verify')?tr('Выбранные объекты перенесены','Selected items migrated'):p.phases.includes('recovery-extract')?tr('Архив проверен, файлы извлечены','Archive verified and files extracted'):tr('Архив сохранён и проверен','Archive saved and verified')}{#if Number.isFinite(p.archive_size)} · {bytes(p.archive_size)}{/if}</strong>{#if p.rotation_warnings>0}<small class="rb-warning">{tr('Есть предупреждения. Проверьте журнал перед удалением старых копий.','Review the warnings in the log before removing old backups.')}</small>{/if}
    {:else if activeStates.includes(state)}
      {#if measuredPercent(p)!==null}<progress max="100" value={measuredPercent(p)} aria-label={tr('Прогресс текущего этапа','Current stage progress')}></progress><small>{#if p.phase==='upload'}{tr('Размер файла на NAS','File size on NAS')}: {/if}{measuredPercent(p).toFixed(1)}% · {#if p.phase==='recovery-check-files'}{tr('Проверено файлов','Files checked')} {p.files_done} / {p.total_files}{:else}{bytes(p.bytes_done)} / {bytes(p.total_bytes)}{/if}{#if p.rate_bytes>0} · {tr('средняя скорость','average speed')}: {bytes(p.rate_bytes)}/s{/if}</small>
      {:else}<progress aria-label={tr('Текущий этап выполняется','Current stage running')}></progress>
        {#if p.phase?.startsWith('deploy-')&&Number.isFinite(p.entries)}<small>{tr('Обработано объектов','Processed items')} · {p.entries}{#if p.items_total} / {p.items_total}{/if}{#if Number.isFinite(p.bytes_done)} · {tr('За этап','This phase')} {bytes(p.bytes_done)} · {bytes(p.rate_bytes||0)}/s · {tr('Файлов','Files')} {p.copy_files||0}{/if}</small>{/if}
        {#if p.phase==='scan'&&Number.isFinite(p.entries)}<small>{tr('Найдено объектов','Entries found')}: {p.entries.toLocaleString(locale==='en'?'en':'ru')}</small>{/if}
        {#if p.phase==='pack'&&Number.isFinite(p.archive_bytes)}<small>{tr('Создано данных RFF','RFF data written')}: {bytes(p.archive_bytes)}{#if Number.isFinite(p.entries)} · {tr('Объектов в списке','Entries in file list')}: {p.entries.toLocaleString(locale==='en'?'en':'ru')}{/if}</small>{/if}
        {#if p.phase==='upload'&&Number.isFinite(p.archive_size)}<small>{tr('Размер отправляемого архива','Archive size')}: {bytes(p.archive_size)} · {tr('Ожидаем данные о размере на NAS','Waiting for NAS size telemetry')}</small>{/if}
        {#if p.legacy}<small>{tr('Этап получен из журнала старого RFS; точные счётчики недоступны.','Stage from older RFS log; exact counters unavailable.')}</small>{/if}
      {/if}
    {/if}
  </div>
{/snippet}
<section class="rf-remote-backup" aria-label={tr('Резервное копирование','Backup Center')}>
  {#if waiting}
    <SettingsDialog title={tr('Восстановление из RFF','Restore from RFF')} {locale} busy={busy&&waiting!=='plan'} close={()=>{if(waiting==='plan'&&busy)controller?.abort();stopWaiting();}}>
      <div class="rb-panel" data-testid="restore-wait" role="status">
        {#if problem}<strong class="rb-warning">{problem}</strong>
        {:else}
          <strong>{waiting==='plan'?tr('Проверяем копию и зависимости на сервере…','Checking backup and server dependencies…'):waiting==='stage'?tr('Открываем архив…','Opening backup…'):tr('Запускаем восстановление…','Starting recovery…')}</strong>
          <progress aria-label={tr('Ожидание сервера','Waiting for server')}></progress>
          <small>{elapsed(waitSecs)}</small>
        {/if}
        {#if !busy}<button class="button" type="button" onclick={stopWaiting}>{tr('Закрыть','Close')}</button>{/if}
      </div>
    </SettingsDialog>
  {:else if restoreOpen&&restoreRow&&active}
    {@const running=activeStates.includes(restoreRow.state)}
    <SettingsDialog title={operationLabel(restoreRow.operation)} {locale} close={dismissRestore}>
      <div class="rb-panel rb-restore-window" data-testid="restore-overlay">
        <div data-testid={running?'backup-active-run':'restore-finished'}>
          <div class="rb-head" role="status"><strong class:rb-good={resultState(restoreRow)==='success'} class:rb-warning={!running&&resultState(restoreRow)!=='success'}>{stateLabel(resultState(restoreRow))}</strong><small>#{restoreRow.id.slice(0,8)}</small></div>
          {#if rffRunProgress(restoreRow)}{@render rffProgress(rffRunProgress(restoreRow),resultState(restoreRow))}
          {:else if running}<progress aria-label={tr('Прогресс','Progress')}></progress>{/if}
          {#if running&&pollProblem}<small class="rb-warning">{pollProblem}</small>{/if}
          {#if restoreRow.error}<p class="rb-warning">{backupError(restoreRow.error)}</p>{/if}
          {#if !running&&restoreRow.deployment?.items}
            <p>{tr('Перенесено за этот запуск','Migrated this run')} · {restoreRow.deployment.items.filter(x=>x.state==='success').length} / {restoreRow.deployment.items.length}</p>
            {#each restoreRow.deployment.items.filter(x=>x.stats_backup) as x}
              <small>{#if x.execution_verified&&x.state==='success'}{tr('Служба AntiScan запущена и проверена.','AntiScan service execution verified.')} {/if}{tr('Предыдущая статистика','Previous statistics')} · <code>{x.stats_backup}</code></small>
            {/each}
            {#each restoreRow.deployment.items.filter(x=>x.awg_interface==='up'&&x.state==='success') as x}
              <small class="rb-good">{x.name} · {tunnelResult(x)}</small>
            {/each}
            {#each restoreRow.deployment.items.filter(x=>x.state==='failed') as x}<small>{x.name} · {x.awg_interface==='not-up'?tunnelResult(x):compatibilityMessage(x.error,tr)||x.error||stateLabel(x.state)}</small>{/each}
          {/if}
          {#if !running&&recoveryWarnings(restoreRow).length}
            <details open data-testid="recovery-warnings"><summary>{tr('Требуют внимания','Needs attention')}</summary>
              {#each recoveryWarnings(restoreRow) as warning}<div class="rb-warning">{warning}</div>{/each}
            </details>
          {/if}
          {#if !running&&restoreRow.deployment?.matching_content?.length}
            <details data-testid="matching-targets"><summary>{tr('Содержимое совпало с архивом, оставлено без замены','Content matched the archive and was kept')} · {restoreRow.deployment.matching_content.length}</summary>
              {#each restoreRow.deployment.matching_content as name}<div>{name}</div>{/each}
            </details>
          {/if}
          {#if !running&&existingTargets(restoreRow).length}
            <details data-testid="existing-targets"><summary>{tr('Уже есть на сервере, оставлены без замены','Already on the server, kept unchanged')} · {existingTargets(restoreRow).length}</summary>
              <small>{tr('Совпадение с копией не подтверждено.','A match with the backup has not been confirmed.')}</small>
              {#each existingTargets(restoreRow) as x}<div>{x.name}</div>{/each}
            </details>
          {/if}
          {#if restoreRow.log_tail}<details><summary>{tr('Журнал','Log')}</summary><pre>{readableLog(restoreRow.log_tail)}</pre></details>{/if}
          {#if running&&restoreRow.operation==='recovery-stage'}<button class="button rb-stop" type="button" disabled={!!stoppingId||!allowed||stopUncertainId===restoreRow.id} onclick={()=>requestStop(restoreRow)}>{tr('Остановить операцию','Stop operation')}</button>{/if}
        </div>
        <div class="rb-actions"><button data-testid="restore-dismiss" type="button" class="button primary" onclick={dismissRestore}>{running?tr('Свернуть','Minimize'):tr('Закрыть','Close')}</button></div>
      </div>
    </SettingsDialog>
  {/if}
  <header class="rb-head"><div><h3>{tr('Резервное копирование','Backup Center')}</h3><small>{tr('RFF · данные остаются на сервере и в хранилище','RFF · data stays on the server and in storage')}</small></div><div class="rb-actions"><button class="button" type="button" disabled={!allowed||busy} onclick={refresh}>{tr('Обновить','Refresh')}</button><button class="button" type="button" onclick={close}>{tr('Закрыть бэкапы','Close backups')}</button></div></header>
  {#if !allowed}<p class="rb-muted">{native?tr('Настройте доступ к RFS API и управляющий токен.','Configure RFS API access and the management token.'):tr('Требуется доверенное SSH-подключение.','A trusted SSH connection is required.')}</p>
  {:else}
    {#if problem&&!profileForm&&!labelForm&&!pending&&!taskForm&&!portableForm&&!recoveryItem}<div role="alert" class="rb-warning">{tr('Операция не подтверждена','Operation not confirmed')}: {problem}{#if uncertain}<p>{tr('Обновите состояние перед повторным запуском: задание могло быть принято сервером.','Refresh state before retrying: the server may have accepted the operation.')}</p>{/if}</div>{/if}
    {#if notice}<p role="status" class="rb-good">{notice}</p>{/if}
    {#if portableProgress}<div class="rb-panel"><strong>{tr('Переносимый архив RFF','Portable RFF archive')}</strong>{#if portableProgress.total>0}<progress max={portableProgress.total} value={portableProgress.done}></progress><small>{bytes(portableProgress.done)} / {bytes(portableProgress.total)}</small>{:else}<progress></progress>{/if}<button class="button" type="button" onclick={()=>{controller?.abort();notice=tr('Передача отменена. Обновите каталог архивов.','Transfer cancelled. Refresh the archive catalogue.');}}>{tr('Отменить','Cancel')}</button></div>{/if}
    {#if portableForm}<SettingsDialog title={portableForm.snapshot?tr('Создать переносимый архив','Create portable archive'):tr('Импортировать архив','Import archive')} {locale} {busy} close={()=>{portableForm=null;portableKey='';}} error={problem+(uncertain?' · '+tr('Обновите состояние перед повторным запуском.','Refresh state before retrying.'):'')}><form class="rb-panel rb-form" method="post" autocomplete="off" onsubmit={e=>{e.preventDefault();void submitPortable(e.currentTarget);}}>
      <label>{tr('Куда сохранить архив','Archive storage')}<select class="rfu-control" name="storage" bind:value={portableDestination}>{#each portableStores as store}<option value={store.id}>{store.label}</option>{/each}</select></label>
      {#if portableForm.snapshot}<label>{tr('Сжатие','Compression')}<select class="rfu-control" name="compression" bind:value={portableCompression}><option value="fast">Fast</option><option value="balanced">Balanced</option><option value="maximum">Maximum</option></select></label>{:else}<label>{tr('Архив с компьютера','Archive from computer')}<input type="file" name="archive" accept=".rff"/></label>{/if}
      <label class="rb-check"><input type="checkbox" name="encrypted" bind:checked={portableEncrypted}/>{tr('Шифрование AES-256-GCM','AES-256-GCM encryption')}</label>
      {#if portableEncrypted}<label>{tr('Ключ (64 шестнадцатеричных символа)','Key (64 hexadecimal characters)')}<input class="rfu-control" type="text" name="key" autocomplete="off" spellcheck="false" bind:value={portableKey}/></label>{#if portableForm.snapshot}<button class="button" type="button" onclick={generatePortableKey}>{tr('Создать ключ','Generate key')}</button><small>{tr('Скопируйте ключ в безопасное место до создания архива.','Save the key securely before creating the archive.')}</small>{/if}{/if}
      <div class="rb-actions"><button class="button primary" type="submit" disabled={busy} onclick={e=>{e.preventDefault();void submitPortable(e.currentTarget.form);}}>{tr('Продолжить','Continue')}</button><button class="button" type="button" onclick={()=>{portableForm=null;portableKey='';}}>{tr('Отмена','Cancel')}</button></div></form></SettingsDialog>{/if}
    {#if recoveryItem}<SettingsDialog title={tr('Восстановление из RFF','Restore from RFF')} {locale} {busy} close={closeRecovery} error={problem}>
      <form class="rb-panel rb-form" autocomplete="off" onsubmit={e=>{e.preventDefault();void submitRecovery();}}>
        <strong>{recoveryItem.task_id||'FULL'} · {date(recoveryItem.snapshot.time)} · {bytes(recoveryItem.bytes)}</strong>
        <small>{recoveryItem.id} · {portableStores.find(p=>p.id===recoveryItem.storage)?.label||recoveryItem.storage}</small>
        <p>{tr('Архив будет проверен и извлечён на выбранном VPS в отдельный каталог. Работающая ОС, сеть, загрузчик и архив на NAS не изменяются.','The archive will be verified and extracted into a separate directory on the selected VPS. The running OS, network, bootloader and NAS archive are not changed.')}</p>
        {#if recoveryItem.format.encrypted}<label>{tr('Ключ RFF','RFF key')}<input class="rfu-control" type="password" autocomplete="off" spellcheck="false" bind:value={recoveryKey} required/></label>{/if}
        <div class="rb-actions"><button class="button primary" type="submit" disabled={!recoveryState.enabled}>{tr('Продолжить','Continue')}</button><button class="button" type="button" onclick={closeRecovery}>{tr('Отмена','Cancel')}</button></div>
      </form>
    </SettingsDialog>{/if}
    {#if !caps}<p class="rb-muted">{busy?tr('Проверяем возможности сервера…','Checking server capabilities…'):tr('Backup Engine недоступен. Требуется совместимая версия RouterForge Server.','Backup Engine unavailable. A compatible RouterForge Server is required.')}</p>
    {:else}
      {#if caps.dependency_install===1}
        <details class="rb-panel" data-testid="backup-dependencies" open={!caps.portable_ready||caps.dependency_available?.suite===false}>
          <summary>{tr('Компоненты резервирования','Backup components')}{#if !caps.portable_ready||caps.dependency_available?.suite===false} · {tr('Требуется установка','Installation required')}{/if}</summary>
          {#if typeof caps.dependency_available?.suite==='boolean'}
            {#if caps.dependency_available.suite}<small>{tr('Система RFF готова','RFF is ready')}</small>
            {:else}<button type="button" class="button primary" data-testid="dependency-install-suite" disabled={busy||!allowed||!!activeRun||uncertain} onclick={()=>installDependency('suite')}>{tr('Установить систему RFF','Install RFF backup system')}</button>{/if}
          {:else}
          {#each legacyDependencies as name}<div class="rb-head"><span>{dependencyLabel(name)}</span>{#if caps.dependency_available?.[name]===true}<small>{tr('Установлено','Installed')}</small>{:else}<button type="button" class="button" data-testid={'dependency-install-'+name} disabled={busy||!allowed||!!activeRun||uncertain} onclick={()=>installDependency(name)}>{tr('Установить','Install')} {dependencyLabel(name)}</button>{/if}</div>{/each}
          {/if}
        </details>
      {:else if !caps.restic_available&&!caps.portable_ready}<small class="rb-muted">{tr('Для установки компонентов из панели обновите RFS.','Update RFS to install components from this panel.')}</small>{/if}
      {#if !configurable}<p class="rb-muted">{tr('Сервер поддерживает запуск и восстановление. Для настройки хранилищ и заданий обновите RFS.','This server supports running tasks and restores. Update RFS to configure storage and tasks.')}</p>{/if}
      <div class="rb-stats"><div><small>{tr('Хранилища','Storage')}</small><strong>{profiles.length}</strong></div><div><small>{tr('Задания','Tasks')}</small><strong>{tasks.length}</strong></div><div><small>{tr('Активные операции','Active operations')}</small><strong>{runs.filter(x=>activeStates.includes(x.state)).length}</strong></div></div>
      {#if pollProblem}<small class="rb-warning" role="status">{tr('Не удалось обновить прогресс. Последние полученные данные сохранены.','Progress refresh failed. Last received data is retained.')} · {pollProblem}</small>{/if}
      {#if cancelTarget}<SettingsDialog title={tr('Остановить операцию','Stop operation')} {locale} busy={!!stoppingId} close={closeStop} error={stopProblem}><div class="rb-panel"><strong>{cancelTarget.name}</strong><p>{tr('Остановить текущее задание? Если архив уже опубликован, он может остаться в хранилище.','Stop the current job? If the archive has already been published, it may remain in storage.')}</p><small>{tr('Остановка не удаляет само задание.','Stopping does not delete the task.')}</small><div class="rb-actions"><button class="button rb-stop" type="button" disabled={!!stoppingId||stopUncertainId===cancelTarget.id} onclick={confirmStop}>{stoppingId?tr('Останавливается…','Stopping…'):tr('Остановить','Stop')}</button><button class="button" type="button" disabled={!!stoppingId} onclick={closeStop}>{tr('Продолжить выполнение','Keep running')}</button></div></div></SettingsDialog>{/if}
      {#if activeRun&&activeRun.id===watchId}
        <button class="button" type="button" onclick={()=>restoreOpen=true}>{tr('Ход восстановления','Recovery progress')}</button>
      {:else if activeRun}<div class="rb-panel" data-testid="backup-active-run"><div class="rb-head"><strong>{operationLabel(activeRun.operation)} · {activeRun.operation==='dependency-install'?'RFF':activeRun.task?.id||activeRun.profile}</strong><span>{stoppingId===activeRun.id?tr('Останавливается…','Stopping…'):stateLabel(activeRun.state)}</span></div>{#if rffRunProgress(runDetail?.id===activeRun.id?runDetail:activeRun)}{@render rffProgress(rffRunProgress(runDetail?.id===activeRun.id?runDetail:activeRun),activeRun.state)}{:else if percent(runDetail?.id===activeRun.id?runDetail.progress:null)!==null}<progress max="100" value={percent(runDetail.progress)} aria-label={tr('Прогресс','Progress')}></progress><small>{percent(runDetail.progress).toFixed(1)}% · {bytes(runDetail.progress.bytes_done)} / {bytes(runDetail.progress.total_bytes)}{#if Number.isFinite(runDetail.progress.seconds_elapsed)&&runDetail.progress.seconds_elapsed>0} · {bytes(runDetail.progress.bytes_done/runDetail.progress.seconds_elapsed)}/s{/if}</small>{:else}<progress aria-label={tr('Прогресс','Progress')}></progress>{/if}{#if ['dependency-install','recovery-deploy','recovery-cleanup'].includes(activeRun.operation)&&runDetail?.id===activeRun.id}<pre>{readableLog(runDetail.log_tail).split('\n').slice(-6).join('\n')}</pre>{/if}<small>{tr('Выполнение продолжится после закрытия панели.','The operation continues after closing this panel.')}</small><div class="rb-actions"><button class="button rb-stop" type="button" disabled={['dependency-install','recovery-deploy','recovery-cleanup'].includes(activeRun.operation)||!allowed||!!stoppingId||stopUncertainId===activeRun.id} onclick={()=>requestStop(activeRun)}>{tr('Остановить операцию','Stop operation')}</button></div><small>{tr('Просмотр и другие инструменты доступны. Новое задание, изменение хранилища и восстановление — после завершения текущей операции.','Browsing and other tools are available. Start, storage changes and restore are available after the current operation finishes.')}</small></div>{/if}
      {#if pending}<SettingsDialog title={tr('Подтверждение','Confirmation')} {locale} {busy} close={()=>pending=null} error={problem}><div class="rb-panel rb-confirm"><strong>{pending.label}</strong><div class="rb-actions"><button class="button primary" type="button" disabled={!canAct} onclick={executePending}>{tr('Подтвердить','Confirm')}</button><button class="button" type="button" disabled={busy} onclick={()=>pending=null}>{tr('Отмена','Cancel')}</button></div></div></SettingsDialog>{/if}
      <nav class="rb-tabs" aria-label={tr('Разделы резервирования','Backup sections')}>{#each tabs as item}<button type="button" class:current={tab===item[0]} aria-pressed={tab===item[0]} disabled={item[0]==='portable'&&!portableAvailable} title={item[0]==='portable'&&!portableAvailable?featureReason('update-rfs',tr):undefined} onclick={()=>chooseTab(item[0])}>{item[1]}</button>{/each}</nav>
      {#if !portableAvailable}<small class="rb-muted">{tr('Архивы RFF недоступны:','RFF archives unavailable:')} {featureReason('update-rfs',tr)}</small>{/if}
      {#if ['tasks','profiles'].includes(tab)&&!lifecycleAvailable}<div class="rb-availability" role="status" data-testid="backup-lifecycle-unavailable"><div><strong>{tr('Требуется обновление RouterForge Server','RouterForge Server update required')}</strong><small>{tr('Для управления хранилищами и заданиями выполните на VPS','To manage storage and tasks, run on the VPS')} <code>rfs self-update</code>{tr(' после завершения активных операций.',' after active operations finish.')}</small></div><button type="button" class="button" disabled={busy} onclick={refresh}>{tr('Проверить после обновления','Check after update')}</button></div>{:else if ['tasks','profiles'].includes(tab)&&!lifecycleState.enabled&&!activeRun}<small role="status" class="rb-muted">{featureReason(lifecycleState.reason,tr)}</small>{/if}
      {#if tab==='tasks'}
        {#if !profiles.length}<small class="rb-muted">{featureReason('no-storage',tr)}</small>{/if}
        <div class="rb-head"><strong>{tr('Задания резервирования','Backup tasks')}</strong><button class="button primary" type="button" disabled={!taskCreateState.enabled} title={featureReason(taskCreateState.reason,tr)} onclick={()=>openTask()}>{tr('Новое задание','New task')}</button></div>
        {#if !profiles.length}<p class="rb-muted">{tr('Сначала подключите хранилище.','Connect a storage repository first.')}</p><button class="button" type="button" onclick={()=>chooseTab('profiles')}>{tr('Хранилища','Storage')}</button>{/if}
        {#each tasks as t (t.id)}<div class="rb-panel"><div class="rb-head"><div><strong>{t.id}</strong><small>{modeLabel(t.mode)} · {profileName(profiles.find(p=>p.id===t.profile)||{id:t.profile})} · {scheduleLabel(t.schedule)} · {t.format==='rff'?'RFF':tr('Снимок','Snapshot')}</small>{#if caps?.backup_lifecycle===1}<small class:rb-good={t.enabled!==false&&profileEnabled(profiles,t.profile)}>{t.enabled===false?tr('Приостановлено','Paused'):!profileEnabled(profiles,t.profile)?tr('Хранилище приостановлено','Storage paused'):tr('Включено','Enabled')}</small>{/if}</div><button class="button primary" type="button" disabled={!canAct||!!activeRun||t.enabled===false||!profileEnabled(profiles,t.profile)} title={featureReason(featureAvailability({...mutationState,blocked:t.enabled===false||!profileEnabled(profiles,t.profile),blockedReason:'paused'}).reason,tr)} onclick={()=>confirmAction({action:'start',task:t.id},tr('Запустить задание','Run task')+' '+t.id)}>{tr('Создать копию','Create backup')}</button></div><div class="rb-actions"><button class="button" type="button" disabled={!configState.enabled} title={featureReason(configState.reason,tr)} onclick={()=>openTask(t)}>{tr('Настроить','Configure')}</button><button class="button" type="button" disabled={!configState.enabled} title={featureReason(configState.reason,tr)} onclick={()=>retentionPreview(t)}>{tr('Политика хранения','Retention preview')}</button><button class="button" type="button" disabled={!lifecycleState.enabled} title={featureReason(lifecycleState.reason,tr)} onclick={()=>confirmAction({action:'task-enable',id:t.id,enabled:t.enabled===false},(t.enabled===false?tr('Возобновить задание','Resume task'):tr('Приостановить задание','Pause task'))+' '+t.id)}>{t.enabled===false?tr('Возобновить','Resume'):tr('Приостановить','Pause')}</button><button class="button" type="button" disabled={!lifecycleState.enabled} title={featureReason(lifecycleState.reason,tr)} onclick={()=>confirmAction({action:'task-delete',id:t.id},tr('Удалить задание? Архивы сохранятся.','Delete task? Archives will be retained.')+' '+t.id)}>{tr('Удалить задание','Delete task')}</button></div></div>{:else}<p class="rb-muted">{tr('Нет заданий.','No tasks yet.')}</p>{/each}
        {#if preview}<div class="rb-panel"><strong>{tr('Предварительный просмотр','Preview')} · {preview.id}</strong><p>{tr('Снимки не удалены. Для подтверждённого удаления используйте CLI RFS.','No snapshots have been removed. Use RFS CLI for confirmed removal.')}</p><pre>{preview.text||tr('Нет вывода','No output')}</pre><button class="button" type="button" onclick={()=>preview=null}>{tr('Закрыть','Close')}</button></div>{/if}
        {#if taskForm}<SettingsDialog title={taskForm.editing?tr('Настройка задания','Edit task'):tr('Новое задание','New task')} {locale} {busy} close={()=>taskForm=null} error={problem+(uncertain?' · '+tr('Обновите состояние перед повторным запуском.','Refresh state before retrying.'):'')}><form class="rb-panel rb-form" method="post" novalidate onsubmit={e=>{e.preventDefault();void saveTask(e.currentTarget);}}><div class="rb-grid"><label>{tr('Имя задания','Task ID')}<input class="rfu-control" name="id" bind:value={taskForm.id} disabled={taskForm.editing||busy} required aria-invalid={!!taskForm.id.trim()&&!idPattern.test(taskForm.id.trim())}/></label><label>{tr('Хранилище','Storage')}<select class="rfu-control" aria-label={tr('Хранилище','Storage')} name="profile" bind:value={taskForm.profile} onchange={e=>taskStorageChanged(e.currentTarget.value)} required>{#each profiles as p}<option value={p.id}>{profileName(p)}</option>{/each}</select></label><label>{tr('Что сохраняем','Backup scope')}<select class="rfu-control" aria-label={tr('Что сохраняем','Backup scope')} name="mode" bind:value={taskForm.mode}>{#each [...(taskForm.format==='rff'?['full']:[]),'applications','files','config','system'] as mode}<option value={mode} disabled={mode==='full'&&caps?.full_server_capture!==1}>{modeLabel(mode)}{mode==='full'&&caps?.full_server_capture!==1?' · '+tr('Обновите RFS','Update RFS'):''}</option>{/each}</select></label><label>{tr('Расписание','Schedule')}<select class="rfu-control" aria-label={tr('Расписание','Schedule')} name="schedule" bind:value={taskForm.schedule}>{#each ['manual','hourly','daily','weekly'] as schedule}<option value={schedule}>{scheduleLabel(schedule)}</option>{/each}</select></label></div>
        {#if caps?.direct_rff===1}<label>{tr('Формат резервной копии','Backup format')}<select class="rfu-control" name="format" bind:value={taskForm.format}><option value="rff" disabled={!directStore(profiles.find(p=>p.id===taskForm.profile))}>RFF V2</option><option value="restic" disabled={taskForm.mode==='full'||profiles.find(p=>p.id===taskForm.profile)?.format==='rff'||!caps.restic_available}>{tr('Снимки хранилища','Storage snapshots')}</option></select></label>{/if}
        {#if taskForm.mode==='full'}<div class="rb-panel"><strong>{tr('Весь сервер — автоматически','Whole server — automatically')}</strong><p>{tr('RFF сохранит корневую файловую систему, отдельные локальные диски, приложения и конфигурацию. NAS, временные и виртуальные ФС не включаются.','RFF captures the root filesystem, separate local disks, applications and configuration. NAS, temporary and virtual filesystems are excluded.')}</p><small>{tr('RFS ищет локальные базы SQLite, PostgreSQL и MySQL/MariaDB. Дополнительные базы можно указать ниже. Файлы копируются во время работы сервера.','RFS looks for local SQLite, PostgreSQL and MySQL/MariaDB databases. Specify additional databases below. Files are copied while the server is running.')}</small></div>{/if}
        {#if taskForm.mode==='system'}<p class="rb-warning">{tr('Файловая копия корневого раздела и выбранных точек монтирования. Не образ диска и не атомарный снимок.','File-level copy of the root filesystem and selected mount points. Not a disk image or an atomic snapshot.')}</p>{/if}
        {#if !['config','full'].includes(taskForm.mode)}<label>{taskForm.mode==='system'?tr('Дополнительные точки монтирования, по одной на строку','Additional mount points, one per line'):tr('Абсолютные пути, по одному на строку','Absolute paths, one per line')}<textarea class="rfu-control" rows="3" name="paths" bind:value={taskForm.paths}></textarea></label>{/if}
        {#if taskForm.mode==='applications'}<button class="button" type="button" disabled={busy||!!activeRun} onclick={discover}>{tr('Найти приложения','Discover applications')}</button>{#each inventory as a}<div class="rb-line"><span>{a.id} · {a.paths.join(', ')}</span><button class="button" type="button" disabled={!a.paths.length} onclick={()=>useApp(a)}>{tr('Добавить пути','Add paths')}</button></div>{/each}<small>{tr('Обнаружение каталогов не гарантирует согласованность работающих приложений. Укажите базы отдельно.','Directory discovery does not guarantee application consistency. Specify databases separately.')}</small>{/if}
        <details><summary>{tr('Базы данных','Databases')}</summary><div class="rb-grid"><label>SQLite ({tr('пути','paths')})<textarea class="rfu-control" rows="2" name="sqlite" bind:value={taskForm.sqlite}></textarea></label><label>PostgreSQL ({tr('имена БД','database names')})<textarea class="rfu-control" rows="2" name="postgresql" bind:value={taskForm.postgresql}></textarea></label><label>MySQL / MariaDB ({tr('имена БД','database names')})<textarea class="rfu-control" rows="2" name="mysql" bind:value={taskForm.mysql}></textarea></label></div></details>
        {#if taskForm.format==='rff'}<label>{tr('Сжатие','Compression')}<select class="rfu-control" name="compression" bind:value={taskForm.compression}><option value="fast">Fast</option><option value="balanced">Balanced</option><option value="maximum">Maximum</option></select></label><label class="rb-check"><input type="checkbox" name="rff-encrypted" bind:checked={taskForm.encrypted}/>{tr('Шифрование архива AES-256-GCM','Archive encryption AES-256-GCM')}</label>{#if taskForm.encrypted}<label>{tr('Ключ RFF (64 hex-символа)','RFF key (64 hex digits)')}<input class="rfu-control" type="password" name="rff-key" autocomplete="new-password" bind:value={taskForm.key}/></label><button class="button" type="button" onclick={generateTaskKey}>{tr('Создать ключ','Generate key')}</button>{#if taskForm.key}<input class="rfu-control" readonly value={taskForm.key} aria-label={tr('Ключ для сохранения','Key to save')}/>{/if}<small>{tr('Сохраните ключ отдельно. При редактировании без изменения источника пустое поле сохраняет прежний ключ.','Keep the key separately. An empty field retains the old key when editing the same source.')}</small>{/if}<div class="rb-grid"><label>{tr('Количество копий (0 — без лимита)','Copies to keep (0 — unlimited)')}<input class="rfu-control" type="number" name="keep" min="0" max="10000" step="1" bind:value={taskForm.keep}/></label><label>{tr('Максимальный возраст, дней (0 — без лимита)','Maximum age, days (0 — unlimited)')}<input class="rfu-control" type="number" name="max-age" min="0" max="36500" step="1" bind:value={taskForm.maxAge}/></label></div><small>{tr('Ротация только после успешной записи и проверки новой копии. Закреплённые копии не учитываются в лимите.','Rotation only after successful storage and verification. Pinned copies are exempt from the limit.')}</small>{:else}<details><summary>{tr('Политика хранения','Retention policy')}</summary><div class="rb-grid">{#each retentionKeys as k}<label>{({last:tr('Последние','Last'),hourly:tr('Почасовые','Hourly'),daily:tr('Ежедневные','Daily'),weekly:tr('Еженедельные','Weekly'),monthly:tr('Ежемесячные','Monthly')})[k]}<input class="rfu-control" type="number" min={k==='last'?1:0} max="10000" step="1" required name={'retention-'+k} bind:value={taskForm.retention[k]}/></label>{/each}</div></details>{/if}
        <div class="rb-actions"><button class="button primary" type="submit" disabled={!canAct||!!activeRun} onclick={e=>{e.preventDefault();void saveTask(e.currentTarget.form);}}>{tr('Сохранить задание','Save task')}</button><button class="button" type="button" onclick={()=>taskForm=null}>{tr('Отмена','Cancel')}</button></div></form></SettingsDialog>{/if}
        {#if configurable&&scheduler}<div class="rb-panel"><div class="rb-head"><div><strong>{tr('Планировщик','Scheduler')}</strong><small>{scheduler.enabled&&scheduler.active?tr('Включён и активен','Enabled and active'):tr('Не активен','Not active')}</small></div><button class="button" type="button" disabled={!canAct||!!activeRun} onclick={()=>confirmAction({action:'scheduler-set',enabled:!(scheduler.enabled&&scheduler.active)},scheduler.enabled&&scheduler.active?tr('Отключить планировщик','Disable scheduler'):tr('Включить планировщик','Enable scheduler'))}>{scheduler.enabled&&scheduler.active?tr('Отключить','Disable'):tr('Включить','Enable')}</button></div><small>{tr('Расписание работает на сервере независимо от роутера.','The schedule runs on the server independently of the router.')}</small></div>{/if}
      {:else if tab==='profiles'}
        <div class="rb-head"><strong>{tr('Хранилища','Storage repositories')}</strong>{#if native&&caps?.shared_storage===1}<button class="button" type="button" data-testid="shared-storage-open" disabled={busy||!allowed||!!activeRun||uncertain} onclick={openShared}>{tr('Выбрать существующее','Choose existing')}</button>{/if}<button class="button primary" type="button" disabled={!configState.enabled} title={featureReason(configState.reason,tr)} onclick={openProfile}>{tr('Подключить хранилище','Connect storage')}</button></div>
        {#each profiles as p (p.id)}<div class="rb-panel"><div class="rb-head"><div><strong>{profileName(p)} · {backendLabel(p)}</strong><small>{p.nas?`${p.nas.source} · ${p.nas.folder}`:p.sftp?`${p.sftp.username}@${p.sftp.host}:${p.sftp.port} · ${p.repository.split(':').slice(2).join(':')}`:p.repository}</small>{#if p.mount}<small>{p.mount}</small>{/if}{#if p.format==='rff'}<small>RFF V2</small>{/if}{#if caps?.backup_lifecycle===1}<small class:rb-good={p.enabled!==false}>{p.enabled===false?tr('Приостановлено','Paused'):tr('Включено','Enabled')}</small>{/if}</div>{#if p.format==='rff'}<button class="button" type="button" disabled={busy||!portableAvailable} title={!portableAvailable?featureReason('update-rfs',tr):featureReason(busy?'busy':'',tr)} onclick={()=>{tab='portable';choosePortableStorage('nas:'+p.id);}}>{tr('Архивы','Archives')}</button>{:else}<button class="button" type="button" disabled={!canAct||!!activeRun} onclick={()=>confirmAction({action:'check',profile:p.id},tr('Проверить хранилище','Check storage')+' '+p.id)}>{tr('Проверить','Check')}</button>{/if}</div><div class="rb-actions"><button class="button" type="button" disabled={!lifecycleState.enabled} title={featureReason(lifecycleState.reason,tr)} onclick={()=>editProfile(p)}>{editableSftp(p)?tr('Настроить','Configure'):tr('Переименовать','Rename')}</button>{#if p.format==='rff'}<button class="button" type="button" disabled={!lifecycleState.enabled} title={featureReason(lifecycleState.reason,tr)} onclick={()=>confirmAction({action:'profile-check',id:p.id},tr('Проверить подключение и возможность записи','Check connection and write access')+' '+profileName(p))}>{tr('Проверить подключение','Check connection')}</button>{/if}<button class="button" type="button" disabled={!lifecycleState.enabled} title={featureReason(lifecycleState.reason,tr)} onclick={()=>confirmAction({action:'profile-enable',id:p.id,enabled:p.enabled===false},(p.enabled===false?tr('Возобновить хранилище','Resume storage'):tr('Приостановить хранилище и связанные задания','Pause storage and linked tasks'))+' '+profileName(p))}>{p.enabled===false?tr('Возобновить','Resume'):tr('Приостановить','Pause')}</button>{#if editableSftp(p)}<button class="button" type="button" disabled={!lifecycleState.enabled||tasks.some(t=>t.profile===p.id)} title={featureReason(featureAvailability({...mutationState,supported:lifecycleAvailable,blocked:tasks.some(t=>t.profile===p.id),blockedReason:'linked'}).reason,tr)} onclick={()=>confirmAction({action:'profile-remove',id:p.id},tr('Отключить хранилище? Архивы на NAS останутся.','Disconnect storage? Archives on NAS will remain.')+' '+profileName(p))}>{tr('Отключить','Disconnect')}</button>{#if tasks.some(t=>t.profile===p.id)}<small>{tr('Для отключения переназначьте или удалите связанные задания.','Reassign or delete linked tasks to disconnect.')}</small>{/if}{/if}</div></div>{:else}<p class="rb-muted">{tr('Нет хранилищ.','No repositories.')}</p>{/each}
        {#if labelForm}<SettingsDialog title={tr('Имя хранилища','Storage name')} {locale} {busy} close={()=>labelForm=null} error={problem}><form class="rb-form" onsubmit={e=>{e.preventDefault();void saveLabel();}}><label>{tr('Отображаемое имя','Display name')}<input class="rfu-control" maxlength="80" bind:value={labelForm.label} required/></label><small>{tr('ID подключения и привязка заданий не меняются.','The connection ID and task bindings remain unchanged.')}</small><div class="rb-actions"><button class="button primary" type="submit" disabled={!canAct||!!activeRun}>{tr('Сохранить','Save')}</button></div></form></SettingsDialog>{/if}
        {#if sharedForm}<SettingsDialog title={tr('Выбрать существующее хранилище','Choose existing storage')} {locale} {busy} close={()=>sharedForm=null} error={problem}>
          <div class="rb-panel rb-form" data-testid="shared-storage-dialog">
            <label>{tr('Общие хранилища','Common storage')}<select class="rfu-control" value={sharedForm.choice} disabled={busy} onchange={e=>selectShared(e.currentTarget.value)}><option value="">{tr('Выберите профиль','Choose a profile')}</option>{#each sharedForm.profiles as p}<option value={p.id}>{p.label} · {p.sourceName} · {p.path}</option>{/each}</select></label>
            <label>{tr('Импорт с подключённого сервера','Import from connected server')}<select class="rfu-control" value={sharedForm.source} disabled={busy} onchange={e=>sharedSourceChanged(e.currentTarget.value)}><option value="">{tr('Выберите сервер','Choose a server')}</option>{#each sharedForm.sources as source}<option value={source.id}>{source.name}</option>{/each}</select></label>
            {#each sharedForm.remote as p}<div class="rb-head"><small>{p.label} · {p.path}</small><button class="button" type="button" disabled={busy} onclick={()=>importShared(p)}>{tr('Использовать','Use')} {p.label}</button></div>{/each}
            {#if sharedForm.choice}<label>{tr('Имя профиля на этом сервере','Profile ID on this server')}<input class="rfu-control" bind:value={sharedForm.id} disabled={busy}/></label><label>{tr('Каталог на NAS','NAS directory')}<input class="rfu-control" bind:value={sharedForm.path} disabled={busy}/></label><label class="rb-check"><input type="checkbox" bind:checked={sharedForm.initialize} disabled={busy}/>{tr('Создать каталог, если его нет','Create directory if missing')}</label><small>{tr('Задания и архивы исходного сервера не изменяются. Для своих резервных копий выберите отдельный каталог.','Source tasks and archives are unchanged. Choose a separate directory for new server backups.')}</small><div class="rb-actions"><button class="button primary" type="button" data-testid="shared-storage-connect" disabled={busy||!!activeRun||uncertain||!idPattern.test(sharedForm.id)||!sharedForm.path.startsWith('/')} onclick={connectShared}>{tr('Подключить к этому серверу','Connect to this server')}</button><button class="button" type="button" disabled={busy} onclick={removeShared}>{tr('Убрать из общих','Remove from common storage')}</button></div>{/if}
          </div>
        </SettingsDialog>{/if}

        {#if profileForm}<SettingsDialog title={profileForm.editing?tr('Настройка хранилища','Storage settings'):tr('Подключение хранилища','Connect storage')} {locale} {busy} close={()=>profileForm=null} error={problem+(uncertain?' · '+tr('Обновите состояние перед повторным запуском.','Refresh state before retrying.'):'')}><form class="rb-panel rb-form" method="post" autocomplete="off" novalidate onsubmit={e=>{e.preventDefault();void saveProfile(e.currentTarget);}}>{#if profileForm.editing}<label>{tr('Имя хранилища','Storage name')}<input class="rfu-control" maxlength="80" bind:value={profileForm.label} required/></label><small>{tr('ID:', 'ID:')} {profileForm.id} · SFTP · RFF V2</small><p class="rb-muted">{tr('Задания сохраняют привязку. При смене каталога старые архивы остаются на прежнем месте.','Tasks keep their binding. When the folder changes, old archives remain in their original location.')}</p>{:else}<div class="rb-grid"><label>{tr('Имя хранилища','Repository ID')}<input class="rfu-control" required name="id" bind:value={profileForm.id} aria-invalid={!!profileForm.id.trim()&&!idPattern.test(profileForm.id.trim())}/></label><label>{tr('Тип','Backend')}<select class="rfu-control" aria-label={tr('Тип','Backend')} name="backend" bind:value={profileForm.backend}><option value="local">{tr('Локальное / смонтированный NAS','Local / mounted NAS')}</option><option value="smb" disabled={caps?.nas_management!==1}>SMB / CIFS{caps?.nas_management!==1?' · '+tr('Обновите RFS','Update RFS'):''}</option><option value="nfs" disabled={caps?.nas_management!==1}>NFS{caps?.nas_management!==1?' · '+tr('Обновите RFS','Update RFS'):''}</option><option value="sftp">SFTP</option><option value="s3">S3</option></select></label></div>{#if caps?.direct_rff===1&&profileForm.backend!=='s3'&&!(profileForm.backend==='sftp'&&profileForm.sftpLegacy)}<label>{tr('Назначение хранилища','Storage purpose')}<select class="rfu-control" name="profile-format" bind:value={profileForm.format}><option value="rff">RFF V2</option><option value="restic">{tr('Снимки хранилища','Storage snapshots')}</option></select></label>{/if}{#if profileForm.backend==='sftp'&&caps?.sftp_management===1}<label class="rb-check"><input type="checkbox" bind:checked={profileForm.sftpLegacy}/>{tr('Использовать существующий SSH alias (расширенный режим)','Use an existing SSH alias (advanced)')}</label>{/if}{/if}
{#if managedSftp(profileForm)}
<div class="rb-grid"><label>{tr('Сервер SFTP','SFTP host')}<input class="rfu-control" name="sftpHost" bind:value={profileForm.sftpHost} oninput={clearSftpTrust} placeholder="nas.example"/></label><label>{tr('Порт SFTP','SFTP port')}<input class="rfu-control" type="number" min="1" max="65535" name="sftpPort" bind:value={profileForm.sftpPort} oninput={clearSftpTrust}/></label></div>
<div class="rb-grid"><label>{tr('Пользователь SFTP','SFTP username')}<input class="rfu-control" name="sftpUser" autocomplete="off" bind:value={profileForm.sftpUser}/></label><label>{tr('Авторизация','Authentication')}<select class="rfu-control" name="sftpAuth" bind:value={profileForm.sftpAuth} onchange={()=>{profileForm.sftpSecret='';profileForm.sftpDirs=[];}}><option value="password">{tr('Пароль','Password')}</option><option value="key">{tr('Приватный SSH-ключ','Private SSH key')}</option></select></label></div>
{#if profileForm.sftpAuth==='password'}<label>{tr('Пароль SFTP','SFTP password')}<input class="rfu-control" type="password" name="sftpSecret" autocomplete="new-password" bind:value={profileForm.sftpSecret}/></label>{:else}<label>{tr('Приватный SSH-ключ без парольной фразы','Private SSH key without passphrase')}<textarea class="rfu-control" name="sftpSecret" autocomplete="off" rows="4" bind:value={profileForm.sftpSecret}></textarea></label>{/if}
{#if profileForm.editing}<small>{tr('Оставьте пароль или ключ пустым, чтобы сохранить прежние учётные данные. При смене сервера или пользователя введите новые.','Leave password or key blank to retain credentials. Enter new ones when changing the server or user.')}</small>{/if}<small>{tr('Учётные данные хранятся на VPS в закрытом профиле root для автоматических бэкапов. Используйте отдельного пользователя NAS с доступом только к резервным копиям.','Credentials are stored on the VPS in a private root-owned profile for scheduled backups. Use a dedicated NAS user with access only to backups.')}</small>
<div class="rb-actions"><button class="button" type="button" disabled={!canAct||!!activeRun} onclick={probeSftp}>{tr('Проверить сервер','Check server')}</button></div>
{#if profileForm.sftpKeys.length}<div class="rb-panel"><strong>{tr('Сервер доступен','Server reachable')}</strong><p>{tr('Подтвердите доверие к этому серверу. Сверьте ключ с NAS при первом подключении.','Confirm that you trust this server. Verify its key with the NAS on first connection.')}</p><details><summary>{tr('Отпечаток ключа сервера','Server key fingerprint')}</summary><small>{profileForm.sftpKeys[0].algorithm} · {profileForm.sftpKeys[0].fingerprint}</small></details><label class="rb-check"><input type="checkbox" name="sftpTrust" checked={!!profileForm.sftpFingerprint} onchange={e=>profileForm.sftpFingerprint=e.currentTarget.checked?profileForm.sftpKeys[0].fingerprint:''}/>{tr('Доверять этому серверу','Trust this server')}</label></div>{/if}
<label>{tr('Каталог репозитория SFTP','SFTP repository directory')}<input class="rfu-control" required name="repository" bind:value={profileForm.repository} placeholder="/backups/server/snapshots"/></label>
<div class="rb-actions"><button class="button" type="button" disabled={!canAct||!!activeRun||!profileForm.sftpFingerprint} onclick={()=>browseSftp(profileForm.repository||'/')}>{tr('Проверить и открыть каталог','Test connection and browse')}</button></div>
{#if profileForm.sftpBrowsed}<div class="rb-panel"><small>{profileForm.sftpBrowsed}</small><div class="rb-actions"><button class="button" type="button" disabled={!canAct||profileForm.sftpBrowsed==='/'} onclick={()=>browseSftp(sftpParent(profileForm.sftpBrowsed))}>↑ {tr('Выше','Up')}</button>{#each profileForm.sftpDirs as dir}<button class="button" type="button" disabled={!canAct} onclick={()=>browseSftp(sftpChild(profileForm.sftpBrowsed,dir))}>{dir}</button>{/each}</div></div>{/if}
<small>{tr('Укажите конечный путь. При подключении будут созданы все недостающие папки, если включено создание.','Enter the final path. Connecting creates all missing folders when creation is enabled.')}</small>
{:else}<label>{tr('Адрес репозитория','Repository address')}<input class="rfu-control" required name="repository" bind:value={profileForm.repository} placeholder={profileForm.backend==='s3'?'s3:https://storage.example/bucket':profileForm.backend==='sftp'?'sftp:storage:/repo':profileForm.backend==='smb'?'//nas/backups':profileForm.backend==='nfs'?'nas:/export/backups':'/srv/backups/repo'}/></label>{/if}{#if profileForm.backend==='local'}<label>{tr('Точка монтирования NAS (если используется)','NAS mount point (if used)')}<input class="rfu-control" name="mount" bind:value={profileForm.mount} placeholder="/mnt/nas"/></label><small>{tr('Каталог должен существовать на сервере. NAS должен быть смонтирован.','The directory must exist on the server. NAS must be mounted.')}</small>{:else if ['smb','nfs'].includes(profileForm.backend)}<label>{tr('Каталог репозитория внутри NAS','Repository directory within NAS')}<input class="rfu-control" required name="mount" bind:value={profileForm.mount} placeholder="routerforge-backups"/></label>{#if caps?.nas_tools?.[profileForm.backend]===false}<p class="rb-warning">{tr('Не установлена поддержка выбранного протокола. Закройте форму и установите зависимость в разделе «Компоненты».','The selected protocol is not installed. Close the form and install its dependency in Components.')}</p>{/if}{#if profileForm.backend==='smb'}<div class="rb-grid"><label>{tr('Пользователь SMB','SMB username')}<input class="rfu-control" required autocomplete="off" name="nasUsername" bind:value={profileForm.nasUsername}/></label><label>{tr('Пароль SMB','SMB password')}<input class="rfu-control" type="password" required autocomplete="new-password" name="nasPassword" bind:value={profileForm.nasPassword}/></label><label>{tr('Домен SMB (необязательно)','SMB domain (optional)')}<input class="rfu-control" name="nasDomain" bind:value={profileForm.nasDomain}/></label></div>{/if}<small>{tr('RouterForge Server подключает NAS самостоятельно. Для нового репозитория можно создать каталог. SMB 3.0 или NFS 4; не требуется изменение fstab.','RouterForge Server mounts the NAS itself. A directory can be created for a new repository. SMB 3.0 or NFS 4; no fstab modification.')}</small>{:else if profileForm.backend==='sftp'}{#if !managedSftp(profileForm)}<small>{tr('Используется заранее настроенный SSH alias с ключом и проверенным known_hosts на сервере.','Use a preconfigured SSH alias with key and verified known_hosts on the server.')}</small>{/if}{:else}<div class="rb-grid"><label>Access key<input class="rfu-control" required name="key" bind:value={profileForm.key}/></label><label>Secret key<input class="rfu-control" type="password" required name="secret" bind:value={profileForm.secret}/></label><label>Session token<input class="rfu-control" type="password" name="token" bind:value={profileForm.token}/></label><label>Region<input class="rfu-control" name="region" bind:value={profileForm.region}/></label></div>{/if}{#if caps?.direct_rff===1&&profileForm.format==='rff'&&profileForm.backend!=='s3'&&!(profileForm.backend==='sftp'&&profileForm.sftpLegacy)}<label class="rb-check"><input type="checkbox" name="initialize" bind:checked={profileForm.initialize}/>{tr('Создавать недостающие папки','Create missing directories')}</label><small>{tr('Шифрование RFF задаётся отдельно в задании.','RFF encryption is configured in the task.')}</small>{:else}<div class="rb-grid"><label>{tr('Пароль хранилища','Storage password')}<input class="rfu-control" type="password" required autocomplete="new-password" name="password" bind:value={profileForm.password}/></label><label>{tr('Повтор пароля','Repeat password')}<input class="rfu-control" type="password" required autocomplete="new-password" name="repeat" bind:value={profileForm.repeat}/></label></div><label class="rb-check"><input type="checkbox" name="initialize" bind:checked={profileForm.initialize}/>{tr('Инициализировать новый пустой репозиторий (иначе подключить существующий)','Initialize a new empty repository (otherwise attach existing)')}</label><small>{tr('Сохраните пароль отдельно: он необходим для восстановления при потере сервера.','Keep the password separately: it is required to recover after server loss.')}</small>{/if}<div class="rb-actions"><button class="button primary" type="submit" disabled={!canAct||!!activeRun} onclick={e=>{e.preventDefault();void saveProfile(e.currentTarget.form);}}>{profileForm.editing?tr('Сохранить изменения','Save changes'):tr('Подключить','Connect')}</button><button class="button" type="button" onclick={()=>profileForm=null}>{tr('Отмена','Cancel')}</button></div></form></SettingsDialog>{/if}
      {:else if tab==='snapshots'}
        {#if activeRun}<p class="rb-muted">{tr('Загрузка снимков и восстановление доступны после текущей операции. Сохранённые архивы RFF можно просматривать в соседней вкладке.','Snapshot loading and restore are available after the current operation. Saved RFF archives can be browsed in the adjacent tab.')}</p>{/if}
        <div class="rb-head"><label>{tr('Хранилище','Storage')} <select class="rfu-control" aria-label={tr('Хранилище','Storage')} value={selected} disabled={busy||!!activeRun} onchange={e=>chooseProfile(e.currentTarget.value)}>{#each profiles.filter(p=>p.format!=='rff') as p}<option value={p.id}>{profileName(p)}</option>{/each}</select></label><button class="button" type="button" disabled={!canAct||!selected||!!activeRun} onclick={()=>transaction(loadSnapshots)}>{tr('Загрузить снимки','Load snapshots')}</button></div><p class="rb-muted">{tr('Восстановление выполняется в новый закрытый каталог на сервере, не поверх работающей ОС.','Restore extracts to a new private directory on the server, not over the running OS.')}</p>
        {#each snapshots as s (s.id)}<div class="rb-panel"><div class="rb-head"><div><strong>{date(s.time)}</strong><small>{s.hostname||'—'} · {s.id.slice(0,12)}</small><small>{s.paths.join(', ')}</small></div><button class="button" type="button" disabled={!canAct||!!activeRun} onclick={()=>confirmAction({action:'restore',profile:selected,snapshot:s.id},tr('Извлечь снимок в отдельный каталог','Extract snapshot to a separate directory')+' '+s.id.slice(0,12))}>{tr('Восстановить','Restore')}</button>{#if portableAvailable}<button class="button" type="button" disabled={!allowed||busy||uncertain||!!activeRun||!caps.portable_ready} onclick={()=>openPortable(s)}>{tr('Создать RFF','Create RFF')}</button>{/if}</div></div>{:else}<p class="rb-muted">{tr('Нет загруженных снимков.','No snapshots loaded.')}</p>{/each}
      {:else if tab==='portable'}
        <div class="rb-head"><strong>{tr('Переносимые архивы','Portable archives')}</strong><div class="rb-actions"><button class="button" type="button" disabled={busy} onclick={()=>transaction(loadPortable)}>{tr('Обновить','Refresh')}</button><button class="button primary" type="button" disabled={!allowed||busy||uncertain||!!activeRun||!caps.portable_ready} onclick={()=>openPortable()}>{tr('Импортировать RFF','Import RFF')}</button></div></div>
        <label>{tr('Хранилище архивов','Archive storage')} <select class="rfu-control" aria-label={tr('Хранилище архивов','Archive storage')} value={portableStorage} disabled={busy} onchange={e=>choosePortableStorage(e.currentTarget.value)}>{#each portableStores as store}<option value={store.id}>{store.label}</option>{/each}</select></label>
        {#if !caps.portable_ready}<p class="rb-warning">{tr('Установите зависимости в RFS → Резервное копирование → RFF.','Install dependencies in RFS → Backup Center → RFF.')}</p>{/if}
        {#each portable as item (item.id)}<div class="rb-panel"><div class="rb-head"><div><strong>{date(item.snapshot.time)} · RFF V2</strong><small>{bytes(item.bytes)} · {item.format.profile} · {item.format.encrypted?'AES-256-GCM':'SHA256'}</small><small>{item.id}</small></div><button class="button" type="button" disabled={busy||!allowed} onclick={()=>savePortable(item)}>{tr('Скачать на компьютер','Download to computer')}</button>{#if fullRecoveryArchive(item)}<button class="button" type="button" disabled={!recoveryState.enabled} title={featureReason(recoveryState.reason,tr)} onclick={()=>{tab='recovery';openRecovery(item);}}>{native&&caps?.recovery_deploy===1?tr('Восстановить','Restore'):tr('Подготовить восстановление','Prepare recovery')}</button>{/if}{#if item.owned}<button class="button" type="button" disabled={!canAct||!!activeRun} onclick={()=>confirmAction({action:item.pinned?'rff-unpin':'rff-pin',storage:item.storage,id:item.id},item.pinned?tr('Снять закрепление','Unpin archive'):tr('Закрепить архив','Pin archive'))}>{item.pinned?tr('Снять закрепление','Unpin'):tr('Закрепить','Pin')}</button><button class="button" type="button" disabled={!canAct||!!activeRun||item.pinned} onclick={()=>confirmAction({action:'rff-delete',storage:item.storage,id:item.id},tr('Удалить архив','Delete archive')+' '+item.id)}>{tr('Удалить','Delete')}</button>{/if}</div></div>{:else}<p class="rb-muted">{tr('Нет архивов. Создайте RFF из снимка или импортируйте файл.','No archives. Create an RFF from a snapshot or import a file.')}</p>{/each}
      {:else if tab==='recovery'}
        <div class="rb-head"><div><strong>{tr('Восстановление сервера','Server recovery')}</strong><small>{tr('Выберите архив. Перед восстановлением можно выбрать приложения и данные.','Choose a backup, then select the applications and data to restore.')}</small></div><div class="rb-actions"><button class="button" type="button" disabled={busy} onclick={()=>chooseTab('profiles')}>{tr('Хранилища','Storage')}</button><button class="button" type="button" disabled={busy||!portableAvailable} onclick={()=>transaction(loadPortable)}>{tr('Обновить архивы','Refresh archives')}</button></div></div>
        {#if !recoveryAvailable}<div class="rb-availability" role="status" data-testid="recovery-update-required"><div><strong>{tr('Требуется обновление RouterForge Server','RouterForge Server update required')}</strong><small>{tr('Для фонового восстановления через интерфейс обновите RFS.','Update RFS for background recovery from the UI.')}</small><code>rfs self-update</code></div><button class="button" type="button" disabled={busy} onclick={refresh}>{tr('Проверить после обновления','Check after update')}</button></div>{/if}
        {#if recoveryAvailable&&!caps.portable_ready}<p class="rb-warning">{tr('Для RFF необходимы zstd и python3-cryptography на сервере.','RFF requires zstd and python3-cryptography on the server.')}</p>{/if}
        <label>{tr('Хранилище архивов','Archive storage')} <select class="rfu-control" aria-label={tr('Хранилище архивов','Archive storage')} value={portableStorage} disabled={busy||!portableAvailable} onchange={e=>choosePortableStorage(e.currentTarget.value)}>{#each portableStores as store}<option value={store.id}>{store.label}</option>{/each}</select></label>
        {#if recoveryRun}
          <details class="rb-panel" data-testid="recovery-result"><summary>{tr('Сведения об архиве','Archive details')}</summary>
            <div class="rb-head"><strong>{tr('Подготовка восстановления','Prepare recovery')}</strong><span class:rb-good={recoveryRun.state==='success'}>{stateLabel(recoveryRun.state)}</span></div>
            <small>{recoveryRun.snapshot} · {date(recoveryRun.created)}</small>
            {#if recoveryRun.state==='success'&&recoveryRun.recovery}
              <div class="rb-grid"><div><small>{tr('Исходная ОС','Source OS')}</small><strong>{recoveryOS(recoveryRun.recovery.source_os)}</strong></div><div><small>{tr('Целевая ОС','Target OS')}</small><strong>{recoveryOS(recoveryRun.recovery.target_os)}</strong></div><div><small>{tr('Объектов','Entries')}</small><strong>{recoveryRun.recovery.entries}</strong></div><div><small>{tr('Данные','Data')}</small><strong>{bytes(recoveryRun.recovery.logical_bytes)}</strong></div><div><small>{tr('Копий баз данных','Database dumps')}</small><strong>{recoveryRun.recovery.database_dumps}</strong></div><div><small>{tr('Источник','Source')}</small><strong>{recoveryRun.recovery.source_host||'—'}</strong></div></div>
              <p class:rb-warning={!recoveryRun.recovery.os_compatible} class:rb-good={recoveryRun.recovery.os_compatible}>{recoveryRun.recovery.os_compatible?tr('Платформа подходит для проверки компонентов.','Platform eligible for component checks.'):tr('Совместимость платформы не подтверждена. Проверь ОС и архитектуру.','Platform compatibility unconfirmed. Check OS and architecture.')}</p>
              <p class="rb-good">{tr('Архив проверен, файлы извлечены. Работающая ОС не изменена.','Archive verified and files extracted. The running OS has not been changed.')}</p>
              <details><summary>{tr('Подробности','Details')}</summary><small>SHA-256: {recoveryRun.recovery.archive_sha256}</small><small>{tr('Каталог подготовки','Staging directory')}: {recoveryRun.recovery.stage}</small></details>
            {:else if recoveryRun.error}<p class="rb-warning">{backupError(recoveryRun.error)}</p>{/if}
            <button class="button" type="button" disabled={busy} onclick={()=>{tab='runs';void inspectRun(recoveryRun);}}>{tr('Журнал операции','Operation log')}</button>
          </details>
        {/if}
        {#each portable.filter(fullRecoveryArchive) as item (item.id)}
          <div class="rb-panel" data-testid="recovery-archive"><div class="rb-head"><div><strong>{item.task_id||'FULL'} · {date(item.snapshot.time)}</strong><small>{bytes(item.bytes)} · RFF V2 · {item.format.encrypted?'AES-256-GCM':'SHA256'}</small><small>{item.id}{#if item.source_kernel} · {tr('Ядро','Kernel')} {item.source_kernel}{/if}</small>{#if item.required_stage_bytes>0}<small>{tr('Для распаковки ≈ ','Extraction needs ≈ ')}{bytes(item.required_stage_bytes)} · {tr('с архивом ≈ ','including archive ≈ ')}{bytes(item.required_stage_bytes+item.bytes)}</small>{:else}<small>{tr('Размер распаковки уточним при анализе','Extraction size calculated during analysis')}</small>{/if}</div><button class="button primary" type="button" disabled={!recoveryState.enabled} title={featureReason(recoveryState.reason,tr)} onclick={()=>openRecovery(item)}>{native&&caps?.recovery_deploy===1?tr('Восстановить','Restore'):tr('Подготовить восстановление','Prepare recovery')}</button></div></div>
        {:else}<p class="rb-muted">{tr('Нет полных архивов. Подключите NAS в разделе «Хранилища» или выберите другое хранилище.','No whole-server archives. Connect NAS in Storage or select another storage.')}</p>{/each}
        {#if caps?.recovery_deploy===1&&native}
          {#if preparedStages.length}
          <div class="rb-panel" data-testid="recovery-deployment">
            <details><summary>{tr('Ранее извлечённые копии','Previously extracted backups')}</summary>
            <div class="rb-head"><div><strong>{tr('Восстановление приложений и данных','Restore applications and data')}</strong><small>{tr('Из готовой копии, без повторного скачивания. Целевая ОС и доступ RFS сохраняются.','From the prepared copy, without downloading again. Keep the target OS and RFS access.')}</small></div></div>
            {#if preparedStages.length}<label>{tr('Подготовленная копия','Prepared copy')}<select class="rfu-control" aria-label={tr('Подготовленная копия','Prepared copy')} value={deployStage?.id||''} disabled={busy||!!activeRun} onchange={e=>{cleanupId='';deployStageId=e.currentTarget.value;}}>{#each preparedStages as row}<option value={row.id}>{date(row.recovery.archive_time||row.created)} · {row.recovery.source_host||row.id.slice(0,8)} · {row.recovery.archive?.slice(0,8)}</option>{/each}</select></label>{/if}
            <small>{caps?.recovery_environment===1?tr('Восстанавливаются поддерживаемые программы, данные, базы и службы. Целевая ОС не заменяется.','Restore supported applications, data, databases and services. Keep the target OS.'):tr('Переносятся выбранные каталоги и поддерживаемые Compose-проекты.','Selected directories and supported Compose projects are migrated.')}</small>
            {#if deployStage}
              <small>{deployStage.storage} · {deployStage.recovery.archive} · {recoveryOS(deployStage.recovery.source_os)} · {tr('Данные','Data')} {bytes(deployStage.recovery.logical_bytes)}</small>
              {#if caps?.recovery_cleanup===1}
                {#if cleanupId===deployStage.id}
                  <p>{tr('Удалить только распакованную копию? Архив и приложения останутся. Для повторного восстановления потребуется распаковка.','Remove only the extracted copy? The archive and applications will remain. Future recovery will require extraction again.')}</p>
                  <div class="rb-actions"><button type="button" class="button rb-stop" disabled={busy||!!activeRun} onclick={()=>cleanupStage(deployStage)}>{tr('Удалить распаковку','Remove extracted files')}</button>
                  <button type="button" class="button" onclick={()=>cleanupId=''}>{tr('Отмена','Cancel')}</button></div>
                {:else}
                  <button type="button" class="button" disabled={busy||!!activeRun||!allowed} onclick={()=>cleanupId=deployStage.id}>{tr('Освободить место на VPS','Free space on VPS')}</button>
                {/if}
              {/if}
            {/if}
            <button type="button" class="button primary" data-testid="deploy-open" disabled={!deployReady||!!cleanupId} onclick={()=>openDeploy()}>{tr('Восстановить приложения и данные','Restore applications and data')}</button>
            </details>
            {#if latestDeploy?.deployment}<div data-testid="deployment-result"><strong class:rb-warning={resultState(latestDeploy)==='warning'}>{stateLabel(resultState(latestDeploy))}</strong><small>{tr('Перенесено по истории этой копии','Migrated in this recovery history')}: {migratedCount}</small>{#each latestDeploy.deployment.items||[] as item}<small>{item.name} · {stateLabel(item.state)}{item.error?' · '+(compatibilityMessage(item.error,tr)||item.error):''}{#if item.activation_pending} · {tr('Установлено, запуск не проверен','Installed, activation not verified')}{/if}{#if item.image_rebuilt} · {tr('Образ восстановлен из слоёв','Image rebuilt from layers')}{/if}{#if tunnelResult(item)} · {tunnelResult(item)}{/if}{#if item.health_verified} · {tr('Состояние проверено','Status verified')}{/if}{#if item.schedule_installed} · {item.execution_verified?tr('Запуск службы проверен','Service run verified'):tr('Расписание установлено, выполнение не проверено','Schedule installed, execution not verified')}{/if}{#if item.kind==='certificates'&&item.state==='success'} · {tr('Проверено пар ключ/сертификат','Verified key/certificate pairs')}: {item.certificate_pairs_verified??0}{/if}{#if item.kind==='merge'&&item.state==='success'} · {tr('Добавлено объектов','Added entries')}: {item.added_entries??0} · {tr('Сохранено существующих','Existing preserved')}: {item.preserved_entries??0}{/if}</small>{#if item.kind==='merge'&&item.preserved_paths?.length}<details><summary>{tr('Сохранённые пути (первые 20)','Preserved paths (first 20)')}</summary>{#each item.preserved_paths as path}<small>{path}</small>{/each}</details>{/if}{/each}{#if latestDeploy.state==='failed'&&latestDeploy.deployment.items?.some(x=>x.state==='failed')}<button class="button" type="button" disabled={!deployReady} onclick={()=>openDeploy(true)}>{tr('Повторить неудачные','Retry failed items')}</button>{/if}{#if latestDeploy.error&&resultState(latestDeploy)!=='partial'}<p class="rb-warning">{backupError(latestDeploy.error)}</p>{/if}<small>{tr('Не является восстановлением всей ОС.','This is not whole-OS recovery.')}</small><button class="button" type="button" disabled={busy} onclick={()=>{tab='runs';void inspectRun(latestDeploy);}}>{tr('Журнал операции','Operation log')}</button></div>{/if}
          </div>
          {/if}
          {#if deployForm}<SettingsDialog title={tr('Восстановление из RFF','Restore from RFF')} {locale} {busy} close={()=>{deployForm=null;deploySelected=[];}} error={problem}>
            <div class="rb-panel" data-testid="deployment-dialog">
              <small>{recoveryOS(deployForm.source_os)} → {recoveryOS(deployForm.target_os)}</small>
              {#if caps?.recovery_environment===1}<label>{tr('Режим восстановления','Recovery mode')}<select class="rfu-control" aria-label={tr('Режим восстановления','Recovery mode')} value={deployMode} onchange={e=>changeDeployMode(e.currentTarget.value)} disabled={busy}><option value="environment">{tr('Рекомендуемое','Recommended')}</option><option value="all">{tr('Всё доступное','All available')}</option><option value="selective">{tr('Выборочное восстановление','Selective recovery')}</option></select></label>{/if}
              <p>{tr('Целевая ОС сохраняется. Зависимости выбираются автоматически. Новые учётные записи создаются без паролей и SSH-ключей.','The target OS stays in place. Dependencies are selected automatically. New accounts have no passwords or SSH keys.')}</p>
              <small>{tr('Выбрано','Selected')}: {deploySelected.length} / {deployForm.items.filter(x=>x.state==='ready').length} · {tr('Уже перенесено','Already restored')}: {deployForm.items.filter(x=>x.state==='restored').length} · {tr('Недоступно','Unavailable')}: {deployForm.items.filter(x=>!['ready','restored'].includes(x.state)).length}</small>
              {#each serviceNotices(deployForm.service_health) as notice}<small class="rb-warning">{notice}</small>{/each}
              {#if deployForm.service_health?.source?.length}
                <details><summary>{tr('Службы со сбоем при создании копии','Failed services at backup time')} · {deployForm.service_health.source.length}</summary>
                  {#each deployForm.service_health.source as name}<small>{name}</small>{/each}
                </details>
              {/if}
              {#if deployForm.items.some(x=>!['ready','restored'].includes(x.state))}
                <details data-testid="deploy-skipped"><summary>{tr('Что будет пропущено и почему','What will be skipped and why')}</summary>
                  {#each deployForm.items.filter(x=>!['ready','restored'].includes(x.state)) as skipped}
                    <p><strong>{skipped.name}</strong> · {deployKindLabel(skipped.kind)} · {deployStateLabel(skipped.state)} {skipped.host_option||''}</p>
                    {#each [...(skipped.conflicts||[]),...(skipped.bind_paths||[]),...(skipped.review_directives||[])] as reason}<small>{reason}</small>{/each}
                  {/each}
                </details>
              {/if}
              {#if retryHint&&!deploySelected.length}<small>{retryHint}</small>{/if}
              {#if deployAdded}<small aria-live="polite">{tr('Добавлены зависимости','Dependencies added')} · {deployAdded}</small>{/if}
              {#each deployGroups(deployForm.items) as group (group.key)}
                <details data-testid="deployment-group">
                  <summary><strong>{group.title}</strong> · {group.items.filter(x=>deploySelected.includes(x.id)).length}/{group.items.filter(x=>x.state==='ready').length}{#if group.items.some(x=>x.state==='restored')} · {tr('перенесено','restored')} {group.items.filter(x=>x.state==='restored').length}{/if}{#if group.items.some(x=>!['ready','restored'].includes(x.state))} · {tr('недоступно','unavailable')} {group.items.filter(x=>!['ready','restored'].includes(x.state)).length}{/if}</summary>
                  <div class="rb-panel">
                    <div class="rb-actions"><button type="button" class="button" disabled={busy||!group.items.some(x=>x.state==='ready'&&!deployRisk(x))} onclick={()=>selectAvailable(group.items)}>{tr('Без запуска и замены','Without activation or replacement')}</button><button type="button" class="button" disabled={busy||!group.items.some(x=>deploySelected.includes(x.id))} onclick={()=>toggleDeployGroup(group,false)}>{tr('Снять группу','Clear group')}</button></div>
                    {#each group.items.filter(x=>x.kind!=='unit-activate'||!group.items.some(d=>d.kind==='unit-definition'&&d.name===x.name)) as row (row.id)}
                      <div class="rff-object">
                        {#each [row,...group.items.filter(x=>row.kind==='unit-definition'&&x.kind==='unit-activate'&&x.name===row.name)] as item (item.id)}
                          {@const replacing=deployReplaces(item)}
                          {@const pending=deployPending(item,deployForm.items,deploySelected)}
                          <label data-testid="deployment-item">
                            <input type="checkbox" checked={deploySelected.includes(item.id)} disabled={busy||item.state!=='ready'||pending.length>0} onchange={e=>toggleDeploy(item,e.currentTarget.checked)}/>
                             {#if item===row}<strong>{item.name}</strong> · {/if}{restoreAction(item)}{#if item.kind==='container'&&item.source_running===false} · {tr('Был остановлен. Без запуска','Was stopped. Restore without starting')}{/if}
                            {#if item.ipset_input==='backup'} · {tr('Добавить /etc/ipset.conf из копии','Add /etc/ipset.conf from backup')}{:else if item.ipset_input==='target'} · {tr('Использовать /etc/ipset.conf сервера','Use server /etc/ipset.conf')}{/if}
                            {#if item.host_option} · {item.host_option}{/if}
                            {#if item.awg_action&&item.awg_action!=='loaded'} · {item.awg_action==='archive-dkms'?tr('Сборка модуля AmneziaWG','Build AmneziaWG module'):awgLabel(item.awg_action)}{:else if item.target_module} · {tr('Используется загруженный модуль сервера','Using the loaded host module')}{/if}
                            {#if item.state!=='ready'} · {deployStateLabel(item.state)}{/if}
                            {#if item.source_version} · {item.source_version}{/if}
                            {#if item.kind==='merge'} · {tr('Текущие файлы сохраняются','Current files are preserved')}{/if}
                            {#if item.kind==='unit'&&!item.enabled} · {tr('Без автозапуска','No autostart')}{/if}
                            {#if item.network_mode} · {tr('Сеть','Network')} {item.network_mode}{/if}
                            {#if item.network_reconstructed} · {tr('Сеть будет воссоздана как bridge. Проверьте адреса','Network will be reconstructed as a bridge. Review addresses')}{/if}
                            {#if item.state==='ready'&&item.stats_repair} · {recoveryNotice(item)}{/if}
                            {#if item.host_access_review} · {tr('Дополнительные сетевые права','Additional network privileges')}{/if}
                            {#if item.network_review&&item.state==='ready'} · {tr('Возможен разрыв SSH','SSH may disconnect')}{/if}
                            {#if replacing&&item.state==='ready'} · {deploySelected.includes(item.id)?tr('Замена с резервной копией','Replace with backup'):tr('Отметьте для замены','Check to replace')}{/if}
                            {#if pending.length&&item.state==='ready'} · {tr('Сначала подтвердите','Confirm first')} {pending.join(', ')}{/if}
                          </label>
                          {#if item.bind_paths?.includes('/lib/modules')}<small>{tr('Модули ядра целевого сервера доступны только для чтения','Target kernel modules are read-only')}</small>{/if}
                          {#if item.state!=='ready'&&item.state!=='restored'||item.bind_paths?.length||item.conflicts?.length||item.body||item.grants||item.network_profiles?.length||item.depends?.length||item.image_mode==='overlay-rebuild'}
                            <details><summary>{tr('Подробности','Details')}</summary>
                              {#if item.state!=='ready'&&item.state!=='restored'}<code>{item.state}</code>{/if}
                              {#each [...(item.bind_paths||[]),...(item.conflicts||[]),...(item.review_directives||[])] as path}<small>{path}</small>{/each}
                              {#if item.image_mode==='overlay-rebuild'}<small>{tr('Слои образа из резервной копии','Image layers from backup')}</small>{/if}
                              {#each item.network_profiles||[] as net}<small>{net.name} · {net.dynamic?tr('Адрес выбирает Docker','Address assigned by Docker'):net.subnet+' / '+net.gateway}</small>{/each}
                              {#each deployForm.items.filter(x=>item.depends?.includes(x.id)) as dep}<small>{deployKindLabel(dep.kind)} · {dep.name}</small>{/each}
                              {#if item.body}<small>{item.body}</small>{/if}
                              {#each item.grants||[] as grant}<small>{grant.join(' ')}</small>{/each}
                            </details>
                          {/if}
                        {/each}
                      </div>
                    {/each}

                  </div>
                </details>
              {:else}<p class="rb-muted">{tr('Нет доступных объектов переноса.','No migration items available.')}</p>{/each}
              <small>{tr('Замены файлов и запуск приложений подтверждаются перед восстановлением.','Complex service activation, Cron and containers with additional privileges require explicit selection. This may change target server operation.')}</small>
              {#if deployForm.not_migrated_count}<details><summary>{tr('Требуют отдельного восстановления','Require separate recovery')} ({deployForm.not_migrated_count})</summary>{#each deployForm.not_migrated as name}<small>{name.replace('Settings / manual review: ',tr('Настройки · ','Settings · '))}</small>{/each}</details>{/if}
              {#if caps?.recovery_environment===1}<small>{tr('Сторонние репозитории требуют ключа на целевой ОС. Права SQL доступны при наличии в копии. Пароли не переносятся.','Third-party repositories require a target key. SQL grants depend on backup metadata. Passwords are excluded.')}</small>{/if}
              <small>{tr('При ошибке часть объектов может остаться на сервере. Исходная копия сохраняется.','Some items may remain on the server after a failure. The backup is preserved.')}</small>
              {#if deployForm.items.some(x=>deploySelected.includes(x.id)&&deployRisk(x))}
                <div class="rb-panel">
                  <strong>{tr('Проверьте перед запуском','Review before starting')}</strong>
                  {#each deployForm.items.filter(x=>deploySelected.includes(x.id)&&deployRisk(x)) as change (change.id)}
                    <small>{restoreAction(change)}{#if change.kind==='container'&&change.source_running===false} · {tr('Без запуска','Without starting')}{/if} · {change.name}{#if change.awg_action&&change.awg_action!=='loaded'} · {awgLabel(change.awg_action)}{/if}
                    {#if recoveryNotice(change)}<span data-testid="recovery-change-notice"> · {recoveryNotice(change)}</span>{/if}
                    {#each change.resolved_binds||[] as resolved}<span> · {tr('Источник в копии','Source in backup')} · {resolved}</span>{/each}{#if deployReplaces(change)} · {tr('замена с сохранением копии','replace with backup')}{/if}{#if change.network_review||change.host_access_review} · {tr('возможно изменение сети','may affect networking')}{/if}</small>
                  {/each}
                  <label><input type="checkbox" bind:checked={reviewed} disabled={busy}/> {tr('Подтверждаю перечисленные действия','Confirm the listed actions')}</label>
                </div>
              {/if}
              <div class="rb-actions"><button class="button primary" type="button" data-testid="deploy-start" disabled={!deployReady||!deploySelected.length||(!reviewed&&deployForm.items.some(x=>deploySelected.includes(x.id)&&deployRisk(x)))} onclick={startDeploy}>{deployMode==='all'?tr('Восстановить всё доступное','Restore all available'):tr('Восстановить','Restore')} ({deploySelected.length})</button><button type="button" class="button" disabled={busy} onclick={()=>{deployForm=null;deploySelected=[];}}>{tr('Отмена','Cancel')}</button></div>
            </div>
          </SettingsDialog>{/if}
        {:else}
        <div class="rb-panel"><div class="rb-head"><div><strong>{tr('Развёртывание системы','System deployment')}</strong><small>{tr('Развёртывание ОС пока не реализовано. Подготовка архива не заменяет восстановление работающего сервера.','OS deployment is not implemented yet. Archive preparation is not a running-server recovery.')}</small></div><button class="button" type="button" disabled>{tr('Восстановить сервер','Restore server')}</button></div></div>
        {/if}
      {:else}
        <div class="rb-head"><strong>{tr('История операций','Operation history')}</strong><button class="button" type="button" disabled={busy} onclick={()=>transaction(s=>loadRuns(s))}>{tr('Обновить операции','Refresh operations')}</button></div>
        {#each runs as r (r.id)}<div class="rb-panel"><div class="rb-head"><div><strong>{operationLabel(r.operation)} · {r.operation==='dependency-install'?'RFF':r.task?.id||r.profile}</strong><small>{date(r.created)} · {r.id.slice(0,8)}</small></div><span class:rb-good={resultState(r)==='success'} class:rb-warning={['failed','interrupted','partial','warning'].includes(resultState(r))}>{stateLabel(resultState(r))}</span></div><div class="rb-actions"><button class="button" type="button" disabled={busy} onclick={()=>inspectRun(r)}>{tr('Сведения','Details')}</button>{#if activeStates.includes(r.state)}<button class="button" type="button" disabled={['dependency-install','recovery-deploy','recovery-cleanup'].includes(r.operation)||!allowed||!!stoppingId||stopUncertainId===r.id} onclick={()=>requestStop(r)}>{tr('Отменить','Cancel')}</button>{/if}</div></div>{:else}<p class="rb-muted">{tr('Нет операций.','No operations.')}</p>{/each}
        {#if runDetail}<div class="rb-panel"><div class="rb-head"><strong>{tr('Сведения об операции','Operation details')} · {runDetail.id.slice(0,8)}</strong><span>{stateLabel(resultState(runDetail))}</span></div>{#if rffRunProgress(runDetail)}{#if runDetail.id!==activeRun?.id}{@render rffProgress(rffRunProgress(runDetail),resultState(runDetail))}{/if}{:else if runDetail.progress}<small>{bytes(runDetail.progress.bytes_done)} / {bytes(runDetail.progress.total_bytes)} · {runDetail.progress.files_done??'—'} / {runDetail.progress.total_files??'—'}</small>{/if}{#if runDetail.result_snapshot}<small>{tr('Снимок','Snapshot')}: {runDetail.result_snapshot}</small>{/if}{#if runDetail.result_archive}<small>RFF: {runDetail.result_archive} · {runDetail.storage}</small>{/if}{#if runDetail.result_target}<small>{runDetail.operation==='recovery-stage'?tr('Извлечено в','Extracted to'):tr('Восстановлено в','Restored to')}: {runDetail.result_target}</small>{/if}{#if runDetail.log_tail?.includes('DATABASE CAPTURE INCOMPLETE')}<p class="rb-warning">{tr('Часть баз могла остаться без отдельной копии. Предыдущие архивы сохранены.','Some databases may lack a dedicated backup. Previous archives retained.')}</p>{/if}{#if runDetail.error}<p class="rb-warning">{backupError(runDetail.error)}</p>{/if}<details><summary>{tr('Журнал','Log')}</summary><pre>{readableLog(runDetail.log_tail)}</pre></details></div>{/if}
      {/if}
    {/if}
  {/if}
</section>
<style>
  .rb-restore-window pre{max-height:24dvh;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere}
  .rb-restore-window .rb-actions{justify-content:flex-end}
  .rb-restore-window .rb-head{margin-bottom:10px}
  .rb-restore-window .rb-stage-list li{padding:5px 0}

  .rff-object{padding:.55rem 0;border-bottom:1px solid #8883;overflow-wrap:anywhere}
  .rff-object label,.rff-object small{display:block;margin:.2rem 0}
  .rff-object details{padding-left:1.55rem;font-size:.88em}
  .rff-object summary{cursor:pointer;opacity:.8}
  .rf-remote-backup{display:grid;gap:12px;min-width:0;max-width:100%;padding:12px;overflow-wrap:anywhere;color:var(--rf-text,inherit)}
  .rb-head,.rb-actions,.rb-line{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;min-width:0}.rb-head>div:first-child{min-width:0}.rb-head h3{margin:0 0 4px}.rb-head small,.rb-panel small{display:block;color:var(--rf-muted,var(--rf-d2-muted));font-size:.8rem;margin-top:3px}.rb-actions{justify-content:flex-start}.rb-stats,.rb-grid{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:8px}.rb-grid{grid-template-columns:repeat(2,minmax(0,1fr))}.rb-stats>div,.rb-panel{border:1px solid var(--rf-border,var(--rf-d2-border));border-radius:var(--rf-radius-card,10px);padding:12px;background:var(--rf-surface,var(--rf-panel,transparent));min-width:0}.rb-stats strong{display:block;font-size:1.35rem;margin-top:4px}.rb-stats small,.rb-muted,.rb-form label{color:var(--rf-muted,var(--rf-d2-muted))}.rb-panel{display:grid;gap:8px}.rb-tabs{display:flex;gap:4px;flex-wrap:wrap;border-bottom:1px solid var(--rf-border,var(--rf-d2-border))}.rb-tabs button{font:inherit;color:inherit;background:transparent;border:0;border-bottom:2px solid transparent;padding:8px;cursor:pointer}.rb-tabs button.current{border-bottom-color:var(--rf-accent);color:var(--rf-accent)}.rb-tabs button:disabled{opacity:.5}.rb-warning{color:var(--warn,var(--rf-muted))}.rb-good{color:var(--good,var(--rf-success))}.rb-confirm{border-color:var(--rf-accent)}.rb-form label{display:grid;gap:4px;font-size:.85rem;min-width:0}.rb-form label.rb-check{display:flex;align-items:center;gap:8px}.rb-form input:not([type=checkbox]),.rb-form textarea,.rb-form select{min-width:0;width:100%;max-width:100%;box-sizing:border-box}.rb-form textarea{resize:vertical}.rb-form details>div{margin-top:8px}.rb-panel pre{white-space:pre-wrap;overflow-wrap:anywhere;max-height:240px;overflow:auto;max-width:100%;margin:0;font-size:.78rem}.rb-panel progress{width:100%;accent-color:var(--rf-accent)}.rb-line{padding:5px 0;border-bottom:1px solid var(--rf-border,var(--rf-d2-border))}.rb-line span{min-width:0;flex:1}.rb-panel p{margin:0}.rb-panel summary{cursor:pointer}.rb-head select{max-width:100%}
  .rb-stop{color:var(--bad,#f85149);border-color:var(--bad,#f85149)}
  .rb-eta{display:grid;gap:6px;padding:10px 12px;border:1px solid #8794a336;border-radius:10px;font-variant-numeric:tabular-nums}.rb-current-item{overflow-wrap:anywhere}
  .rb-rff-progress{display:grid;gap:8px}.rb-stage-list{list-style:none;padding:0;margin:0;display:grid;gap:4px}.rb-stage-list li{display:grid;grid-template-columns:16px minmax(0,1fr) auto;align-items:center;gap:8px;color:var(--rf-muted,var(--rf-d2-muted));font-size:.85rem;padding:4px 0}.rb-stage-list li.rb-stage-done{color:var(--good,var(--rf-success))}.rb-stage-list li.rb-stage-warn{color:var(--warn,var(--rf-muted))}.rb-stage-list li.rb-stage-current{color:var(--rf-text,inherit);font-weight:600}.rb-stage-list li.rb-stage-current>span:first-child{color:var(--rf-accent)}.rb-stage-list li small{margin:0;text-align:right}
  @media(max-width:600px){.rb-grid{grid-template-columns:minmax(0,1fr)}.rb-stats{grid-template-columns:repeat(3,minmax(0,1fr))}.rf-remote-backup{padding:8px}.rb-stats>div{padding:8px}.rb-stats small{font-size:.72rem}.rb-panel{padding:9px}}
  .rb-availability{display:flex;align-items:center;justify-content:space-between;flex-wrap:wrap;gap:8px;padding:10px 12px;border:1px solid var(--rf-border,var(--rf-d2-border));border-radius:8px;color:var(--warn,#e6a14b)}
  .rb-availability small{display:block;color:var(--rf-muted,var(--rf-d2-muted));margin-top:4px}
  .rb-actions button:disabled,.rb-tabs button:disabled{opacity:.5;cursor:not-allowed}
</style>


