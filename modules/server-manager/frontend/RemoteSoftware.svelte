<script>
  import {onMount,onDestroy} from 'svelte';
  import {MAX_REQUEST,MAX_RESPONSE,parseReply} from '$lib/proxy-profile.js';
  export let connectionId;
  export let native=false;
  export let locale='ru';
  export let allowed=false;
  export let generation;
  export let req;
  export let close;
  export let summary=()=>{};
  let tr; $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
  let inventory=null,busy=false,problem='',destroyed=false,controller=null,query='',onlyUpdates=false,category='application';
  let aptCatalog=null,aptSearch='',aptQuery='';
  let generationSeen=generation,detail=null,confirmed=false,mutating=false,uncertain=false,result=null;
  $: if(!allowed||generationSeen!==generation){generationSeen=generation;inventory=null;aptCatalog=null;aptSearch='';aptQuery='';resetDetail();resetUpdate();resetPackage();result=null;uncertain=false;controller?.abort();}
  $: rows=inventory?.rows||[];
  function hasUpdate(r){return r.packages.some(p=>p.update==='available_cache')||r.releaseCheck?.state==='available';}
  function running(r){return r.services.some(s=>s.state==='active'&&(!s.substate||s.substate==='running'))||r.containers.some(c=>c.state==='running');}
  function failed(r){return r.services.some(s=>s.state==='failed')||r.containers.some(c=>c.state==='dead');}
  function completed(r){return r.services.some(s=>s.state==='active'&&s.substate==='exited');}
  function serviceText(s){return s.state==='active'&&s.substate==='exited'?tr('Завершено (oneshot)','Completed (oneshot)'):s.state==='active'&&s.substate&&s.substate!=='running'?tr('Активно','Active'):stateText(s.state);}
  $: categories=[{id:'application',label:tr('Приложения','Applications')},{id:'container',label:tr('Контейнеры','Containers')},{id:'service',label:tr('Системные службы','System services')},{id:'all',label:tr('Все','All')}];
  $: containerRows=rows.flatMap(r=>r.containers.map(c=>({name:'Container: '+c.name,kind:'container',services:[],packages:[],containers:[c],evidence:['docker'],parent:r.kind==='application'?r.name:null})));
  $: scoped=category==='container'?containerRows:rows.filter(r=>category==='all'||r.kind===category);
  $: visible=scoped.filter(r=>(!onlyUpdates||hasUpdate(r))&&[r.name,r.parent||'',...r.services.map(s=>s.name),...r.packages.map(p=>p.name),...r.containers.flatMap(c=>[c.name,c.image])].join(' ').toLowerCase().includes(query.trim().toLowerCase()));
  $: lastOperation=inventory?.lastOperation||null;
  $: needsReview=!!lastOperation&&['pending','outcome_unknown','verification_failed'].includes(lastOperation.state);
  let updatePlan=null,updateConfirmed=false,updateJob=null,updateUnknown=false,updateTimer=null,updatePreviousId=null,updateExpectedTarget=null;
  const activePhases=['queued','download','backup','activating','verify'];
  const terminalPhases=['applied','failed','rolled_back','recovery_required'];
  const updateFiles=['software_inventory.py','proxy_rpc.py'];
  function validSha(s){return typeof s==='string'&&/^[a-f0-9]{40}$/.test(s);}
  function validChanges(c){return Array.isArray(c)&&c.length<=2&&new Set(c).size===c.length&&c.every(f=>updateFiles.includes(f));}
  function validUpdate(u){return u===null||(u&&typeof u.id==='string'&&/^[a-f0-9]{32}$/.test(u.id)&&[...activePhases,...terminalPhases].includes(u.phase)&&validSha(u.base)&&validSha(u.target)&&validChanges(u.changed)&&Number.isFinite(u.startedAt)&&Number.isFinite(u.updatedAt)&&(u.error===null||typeof u.error==='string'));}
  function validUpdatePlan(p){return p&&validSha(p.base)&&validSha(p.target)&&p.base!==p.target&&validChanges(p.changed)&&Number.isSafeInteger(p.ciRunId)&&p.ciRunId>0&&Number.isSafeInteger(p.expiresAt)&&typeof p.token==='string'&&/^[a-f0-9]{64}$/.test(p.token);}
  $: updateActive=!!updateJob&&activePhases.includes(updateJob.phase);
  $: updateBlocked=updateActive||updateUnknown||updateJob?.phase==='recovery_required'||packageBlocked;
  function clearUpdateTimer(){if(updateTimer!==null){clearTimeout(updateTimer);updateTimer=null;}}
  function clearUpdatePlan(){updatePlan=null;updateConfirmed=false;}
  function resetUpdate(){clearUpdateTimer();clearUpdatePlan();updateJob=null;updateUnknown=false;updatePreviousId=null;updateExpectedTarget=null;}
  function updatePhaseText(p){return ({queued:tr('В очереди','Queued'),download:tr('Загрузка и проверка','Download and verification'),backup:tr('Резервная копия','Backup'),activating:tr('Активация исходников','Source activation'),verify:tr('Проверка RPC','RPC verification'),applied:tr('Обновлено','Updated'),failed:tr('Операция не выполнена','Not applied'),rolled_back:tr('Выполнен откат','Rolled back'),recovery_required:tr('Требуется восстановление','Recovery required')})[p]||p;}
  function scheduleUpdate(){clearUpdateTimer();if(!destroyed&&allowed&&updateJob&&activePhases.includes(updateJob.phase)&&!updateUnknown)updateTimer=setTimeout(()=>{updateTimer=null;void updateRequest('status',true);},3000);}
  function syncUpdate(i){
    if(i.updateEngineVersion!==1){resetUpdate();return;}
    if(!validUpdate(i.rfsUpdate))throw Error('UPDATE_CONTRACT');
    if(updateUnknown&&(!i.rfsUpdate||(updateExpectedTarget&&(i.rfsUpdate.id===updatePreviousId||i.rfsUpdate.target!==updateExpectedTarget)))){clearUpdateTimer();return;}
    updateJob=i.rfsUpdate;updateUnknown=false;updateExpectedTarget=null;updatePreviousId=null;scheduleUpdate();
  }
  async function updateRequest(kind,poll=false){
    if(destroyed||!allowed||(!inventory&&kind!=='status'))return;
    if(busy){if(poll)scheduleUpdate();return;}
    if(kind==='plan'&&(updateBlocked||uncertain||needsReview))return;
    if(kind==='start'&&(!updatePlan||!updateConfirmed||updateBlocked||uncertain||needsReview))return;
    if(kind==='start'&&Date.now()/1000>=updatePlan.expiresAt){clearUpdatePlan();problem='UPDATE_PLAN_STALE';return;}
    if(kind==='start'){updateExpectedTarget=updatePlan.target;updatePreviousId=updateJob?.id||null;}
    const a=kind==='plan'?{op:'software-update-plan'}:kind==='start'?{op:'software-update-start',token:updatePlan.token,confirm:true}:{op:'software-update-status'};
    clearUpdatePlan();clearPackagePlan();resetDetail();clearUpdateTimer();problem='';const c=new AbortController();controller=c;busy=true;mutating=kind==='start';
    let completed=false;
    try{
      const r=await rpc(a,c.signal);if(c.signal.aborted||destroyed||!allowed)return;
      if(!r.ok)throw Error(r.error);
      if(kind==='plan'){
        if(!validUpdatePlan(r.data?.updatePlan))throw Error('UPDATE_CONTRACT');
        const local=inventory.rows.find(x=>x.name==='RouterForge Server');if(!local||r.data.updatePlan.base!==local.revision||r.data.updatePlan.target!==local.releaseCheck?.candidate)throw Error('UPDATE_PLAN_CHANGED_REFRESH_REQUIRED');
        updatePlan=r.data.updatePlan;
      }else{
        const u=r.data?.update;if(!validUpdate(u)||(kind==='start'&&(!u||u.phase!=='queued')))throw Error('UPDATE_CONTRACT');
        if(updateJob&&u&&updateJob.id!==u.id&&kind==='status'&&updateActive)throw Error('UPDATE_JOB_CHANGED');
        // A missing job after an ambiguous launch is not proof of failure.
        if(updateUnknown&&(!u||(updateExpectedTarget&&(u.id===updatePreviousId||u.target!==updateExpectedTarget))))throw Error('UPDATE_OUTCOME_UNCONFIRMED');
        if(kind==='start'&&u.target!==updateExpectedTarget)throw Error('UPDATE_JOB_CHANGED');
        updateJob=u;updateUnknown=false;updateExpectedTarget=null;updatePreviousId=null;completed=!!u&&terminalPhases.includes(u.phase)&&u.phase!=='recovery_required';
      }
    }catch(e){if(!destroyed&&!c.signal.aborted){problem=e?.message||'UPDATE_RPC_FAILED';if(kind!=='plan')updateUnknown=true;}}
    finally{if(controller===c){controller=null;busy=false;mutating=false;}}
    if(completed&&!destroyed&&!c.signal.aborted&&allowed)await scan();else scheduleUpdate();
  }
  const packageNames=['nginx','nginx-common','nginx-core','nginx-full','caddy','haproxy','restic'];
  const packageActivePhases=['queued','download','backup','installing','verify'];
  const packageEndPhases=['applied','failed','recovery_required','acknowledged'];
  let packagePlan=null,packageJob=null,packageConfirmed=false,packageUnknown=false,packageTimer=null,packageExpected=null,packagePreviousId=null;
  $: packageActive=!!packageJob&&packageActivePhases.includes(packageJob.phase);
  $: packageBlocked=packageActive||packageUnknown||packageJob?.phase==='recovery_required';
  $: rfsBlocked=updateActive||updateUnknown||updateJob?.phase==='recovery_required';
  function validPackageJob(j){return j===null||(j&&/^[a-f0-9]{32}$/.test(j.id)&&packageNames.includes(j.name)&&typeof j.installed==='string'&&typeof j.candidate==='string'&&[...packageActivePhases,...packageEndPhases].includes(j.phase)&&Number.isFinite(j.startedAt)&&Number.isFinite(j.updatedAt)&&(j.error===null||typeof j.error==='string')&&typeof j.backupPrepared==='boolean');}
  function validPackagePlan(p,name){return p&&p.name===name&&packageNames.includes(name)&&typeof p.installed==='string'&&typeof p.candidate==='string'&&typeof p.architecture==='string'&&typeof p.service==='string'&&['active','inactive'].includes(p.serviceState)&&p.disruptive===true&&p.rollbackAutomatic===false&&Number.isSafeInteger(p.expiresAt)&&/^[a-f0-9]{64}$/.test(p.token)&&Array.isArray(p.changes)&&p.changes.length<=100&&p.changes.every(x=>['Inst','Conf'].includes(x.operation)&&(x.package===name||x.package===name+':'+p.architecture));}
  function packagePhaseText(v){return ({queued:tr('В очереди','Queued'),download:tr('Загрузка пакетов','Downloading packages'),backup:tr('Резервная копия','Backup'),installing:tr('Установка','Installing'),verify:tr('Проверка','Verifying'),applied:tr('Обновлено','Updated'),failed:tr('Не установлено','Not installed'),recovery_required:tr('Требуется восстановление','Recovery required'),acknowledged:tr('Состояние принято','State acknowledged')})[v]||v;}
  function clearPackageTimer(){if(packageTimer!==null){clearTimeout(packageTimer);packageTimer=null;}}
  function clearPackagePlan(){packagePlan=null;packageConfirmed=false;}
  function resetPackage(){clearPackageTimer();clearPackagePlan();packageJob=null;packageUnknown=false;packageExpected=null;packagePreviousId=null;}
  function schedulePackage(){clearPackageTimer();if(!destroyed&&allowed&&packageJob&&packageActivePhases.includes(packageJob.phase)&&!packageUnknown)packageTimer=setTimeout(()=>{packageTimer=null;void packageRequest('status',null,true);},3000);}
  function syncPackage(i){
    if(i.packageEngineVersion!==1){resetPackage();return;}
    if(!validPackageJob(i.packageJob))throw Error('PACKAGE_CONTRACT');
    if(packageUnknown&&(!i.packageJob||(packageExpected&&(i.packageJob.id===packagePreviousId||i.packageJob.name!==packageExpected.name||i.packageJob.candidate!==packageExpected.candidate)))){clearPackageTimer();return;}
    packageJob=i.packageJob;packageUnknown=false;packageExpected=null;packagePreviousId=null;schedulePackage();
  }
  async function packageRequest(kind,name=null,poll=false){
    if(destroyed||!allowed||(!inventory&&kind!=='status'))return;
    if(busy){if(poll)schedulePackage();return;}
    if((kind==='plan'||kind==='start')&&(!inventory?.packageInstallEnabled||!inventory?.packageAvailable||packageBlocked||rfsBlocked||needsReview||uncertain))return;
    if(kind==='start'&&(!packagePlan||!packageConfirmed||packageBlocked||rfsBlocked||needsReview||uncertain))return;
    if(kind==='start'&&Date.now()/1000>=packagePlan.expiresAt){clearPackagePlan();problem='PACKAGE_PLAN_STALE';return;}
    if(kind==='reconcile'&&(!packageConfirmed||packageJob?.phase!=='recovery_required'||rfsBlocked))return;
    if(kind==='start'){packageExpected={name:packagePlan.name,candidate:packagePlan.candidate};packagePreviousId=packageJob?.id||null;}
    const a=kind==='plan'?{op:'software-package-plan',name}:kind==='start'?{op:'software-package-start',name:packagePlan.name,token:packagePlan.token,confirm:true}:kind==='reconcile'?{op:'software-package-reconcile',confirm:true}:{op:'software-package-status'};
    clearPackagePlan();clearUpdatePlan();resetDetail();clearPackageTimer();problem='';const c=new AbortController();controller=c;busy=true;mutating=kind==='start'||kind==='reconcile';let completed=false;
    try{
      const r=await rpc(a,c.signal);if(c.signal.aborted||destroyed||!allowed)return;if(!r.ok)throw Error(r.error);
      if(kind==='plan'){
        const p=r.data?.packagePlan;const local=[...inventory.rows.flatMap(x=>x.packages),...(aptCatalog?.rows||[])].find(x=>x.name===name&&x.installSupported===true);
        if(!validPackagePlan(p,name)||!local||p.installed!==local.installed||p.candidate!==local.candidate)throw Error('PACKAGE_PLAN_CHANGED_REFRESH_REQUIRED');packagePlan=p;
      }else{
        const j=r.data?.packageJob;if(!validPackageJob(j)||(kind==='start'&&(!j||j.phase!=='queued')))throw Error('PACKAGE_CONTRACT');
        if(packageJob&&j&&packageJob.id!==j.id&&kind==='status'&&packageActive)throw Error('PACKAGE_JOB_CHANGED');
        if((kind==='start'||packageUnknown)&&(!j||(packageExpected&&(j.id===packagePreviousId||j.name!==packageExpected.name||j.candidate!==packageExpected.candidate))))throw Error('PACKAGE_OUTCOME_UNCONFIRMED');
        packageJob=j;packageUnknown=false;packageExpected=null;packagePreviousId=null;completed=!!j&&['applied','failed','acknowledged'].includes(j.phase);
      }
    }catch(e){if(!destroyed&&!c.signal.aborted){problem=e?.message||'PACKAGE_RPC_FAILED';if(kind!=='plan')packageUnknown=true;}}
    finally{if(controller===c){controller=null;busy=false;mutating=false;}}
    if(completed&&!destroyed&&!c.signal.aborted&&allowed)await scan();else schedulePackage();
  }
  function safeHistory(i){return Array.isArray(i?.rfsUpdateHistory)?i.rfsUpdateHistory.filter(x=>validUpdate(x)&&x).slice(0,16):[];}
  function adapterMethod(m){return ({apt:'APT / dpkg',docker:'Docker',rfs:'RFS',binary:tr('Метаданные бинарника','Binary metadata'),unconfirmed:tr('Способ установки не подтверждён','Install method unconfirmed')})[m]||tr('Не определён','Unknown');}
  function adapterSource(m){return ({go_build_metadata:tr('Go build info (метаданные)','Go build info (metadata)'),oci_label:tr('OCI-метка (заявленная версия)','OCI label (declared version)'),docker_image_id:tr('Идентификатор образа','Image ID')})[m]||tr('Метаданные','Metadata');}
  function publishSummary(i){summary({scannedAt:i.scannedAt,applications:i.rows.filter(x=>x.kind==='application').length,updates:i.rows.filter(hasUpdate).map(x=>({name:displayName(x),packages:x.packages.filter(p=>p.update==='available_cache').map(p=>({name:p.name,installed:p.installed,candidate:p.candidate})),rfs:x.releaseCheck?.state==='available'?x.releaseCheck.candidate:null})),truncated:i.truncated});}
  function rpc(a,signal){
    return new Promise((resolve,reject)=>{
      let socket=null,timer,settled=false,connected=false,chunks=[],size=0;
      function finish(err,result){if(settled)return;settled=true;clearTimeout(timer);signal.removeEventListener('abort',cancel);if(socket&&socket.readyState<WebSocket.CLOSING)socket.close();err?reject(err):resolve(result);}
      function cancel(){finish(Error('PROXY_CANCELLED_OR_CONNECTION_CHANGED'));}
      if(signal.aborted){cancel();return;}
      signal.addEventListener('abort',cancel,{once:true});timer=setTimeout(()=>finish(Error('PROXY_CONNECT_TIMEOUT')),25000);
      (async()=>{
        try{
          const body=JSON.stringify(a);if(new TextEncoder().encode(body).length>MAX_REQUEST)throw Error('PROXY_REQUEST_LIMIT');
          const cat=await req('/api/platform/foundation/catalog',{signal});if(settled||signal.aborted||destroyed||!allowed)throw Error('PROXY_ACCESS_CHANGED');
          if(cat.current.generation!==undefined&&cat.current.generation!==generation)throw Error('CATALOG_CHANGED');
          const q=new URLSearchParams({connectionId,etag:cat.current.etag,cols:'80',rows:'24'});
          socket=new WebSocket(`${location.protocol==='https:'?'wss:':'ws:'}//${location.host}/api/modules/server-manager/${native?'management-proxy':'proxy'}/ws?${q}`);socket.binaryType='arraybuffer';
          socket.onmessage=({data})=>{try{
            if(typeof data==='string'){
              const m=JSON.parse(data);
              if(m.state==='connected'&&!connected&&!m.error){connected=true;clearTimeout(timer);timer=setTimeout(()=>finish(Error('PROXY_OPERATION_TIMEOUT')),['software-service-apply','software-update-plan','software-update-start','software-package-plan','software-package-start','software-package-reconcile'].includes(a.op)?100000:50000);socket.send(body);return;}
              if(m.state==='error'){finish(Error(typeof m.error==='string'?m.error:'PROXY_REMOTE_FAILED'));return;}
              if(m.state==='closed'&&connected&&!m.error&&size){const raw=new Uint8Array(size);let offset=0;for(const c of chunks){raw.set(c,offset);offset+=c.byteLength;}finish(null,parseReply(new TextDecoder('utf-8',{fatal:true}).decode(raw)));return;}
              throw Error('PROXY_PROTOCOL_INVALID');
            }
            if(!connected||!(data instanceof ArrayBuffer)||data.byteLength===0||size+data.byteLength>MAX_RESPONSE)throw Error('PROXY_RESPONSE_LIMIT');chunks.push(new Uint8Array(data));size+=data.byteLength;
          }catch(e){finish(e);}};
          socket.onerror=()=>finish(Error('PROXY_TRANSPORT_FAILED'));
          socket.onclose=()=>finish(Error('PROXY_CONNECTION_CLOSED'));
        }catch(e){finish(e);}
      })();
    });
  }
  function valid(d){return d&&d.schemaVersion===1&&d.mode==='read_only'&&d.mutationsSupported===false&&typeof d.scannedAt==='string'&&d.updateSource==='local_apt_cache'&&typeof d.truncated==='boolean'&&(d.managementVersion===undefined||d.managementVersion===1)&&(d.lastOperation===undefined||d.lastOperation===null||validOperation(d.lastOperation))&&Array.isArray(d.warnings)&&d.warnings.every(x=>typeof x==='string')&&Array.isArray(d.rows)&&d.rows.length<=100&&d.rows.every(r=>typeof r.name==='string'&&typeof r.kind==='string'&&(r.identityConfirmed===undefined||typeof r.identityConfirmed==='boolean')&&(r.revision===undefined||(typeof r.revision==='string'&&/^[a-f0-9]{40}$/.test(r.revision)&&['dev','main','local'].includes(r.channel)))&&(r.releaseCheck===undefined||(r.releaseCheck&&['unknown','current','available','different'].includes(r.releaseCheck.state)&&typeof r.releaseCheck.checkedAt==='string'&&(r.releaseCheck.candidate===null||(typeof r.releaseCheck.candidate==='string'&&/^[a-f0-9]{40}$/.test(r.releaseCheck.candidate)))))&&Array.isArray(r.services)&&r.services.every(s=>typeof s.name==='string'&&typeof s.state==='string'&&typeof s.enablement==='string'&&(s.substate===undefined||typeof s.substate==='string')&&(s.journal===undefined||typeof s.journal==='boolean')&&(s.actions===undefined||(Array.isArray(s.actions)&&s.actions.length<=3&&s.actions.every(a=>['start','stop','restart'].includes(a)))))&&Array.isArray(r.packages)&&r.packages.every(p=>typeof p.name==='string'&&typeof p.installed==='string'&&(p.candidate===null||typeof p.candidate==='string')&&['unknown','current_cache','available_cache','not_newer_cache'].includes(p.update)&&(p.preview===undefined||typeof p.preview==='boolean'))&&Array.isArray(r.containers)&&r.containers.every(c=>typeof c.name==='string'&&typeof c.image==='string'&&typeof c.state==='string')&&Array.isArray(r.evidence)&&r.evidence.every(x=>typeof x==='string'));}
  async function scan(online=false){
    if(busy||!allowed||destroyed)return;const c=new AbortController();controller=c;busy=true;problem='';resetDetail();clearUpdatePlan();clearPackagePlan();aptCatalog=null;if(!online)inventory=null;
    try{const r=await rpc({op:online?'software-check-updates':'software-inventory'},c.signal);if(c.signal.aborted||destroyed||!allowed)return;if(!r.ok)throw Error(r.error);if(!valid(r.data.inventory))throw Error('SOFTWARE_CONTRACT');syncUpdate(r.data.inventory);syncPackage(r.data.inventory);inventory=r.data.inventory;uncertain=false;publishSummary(inventory);}
    catch(e){if(!destroyed&&!c.signal.aborted)problem=e.message||'SOFTWARE_RPC_FAILED';}
    finally{if(controller===c){controller=null;busy=false;}}
  }
  async function fetchAptCatalog(page=0,search=aptSearch){
    if(busy||!allowed||destroyed||inventory?.aptCatalogVersion!==1)return;
    const q=search.trim().toLowerCase();if(!/^[a-z0-9+.:\-]{0,64}$/.test(q)){problem=tr('Некорректный поиск пакета','Invalid package search');return;}
    const c=new AbortController();controller=c;busy=true;problem='';resetDetail();clearPackagePlan();
    try{
      const a={op:'software-apt-catalog',action:String(page),...(q?{name:q}:{})};const r=await rpc(a,c.signal);if(c.signal.aborted||destroyed||!allowed)return;
      if(!r.ok)throw Error(r.error);const v=r.data?.aptCatalog;
      if(!v||v.schemaVersion!==1||v.page!==page||v.pageSize!==40||!Number.isSafeInteger(v.total)||v.total<0||!Number.isSafeInteger(v.skipped)||v.skipped<0||typeof v.cacheAvailable!=='boolean'||v.updateSource!=='local_apt_cache'||!Array.isArray(v.rows)||v.rows.length>40||!v.rows.every(p=>p&&typeof p.name==='string'&&/^[a-z0-9][a-z0-9+.-]*(?::[a-z0-9][a-z0-9-]*)?$/.test(p.name)&&p.name.length<=120&&typeof p.architecture==='string'&&typeof p.installed==='string'&&(typeof p.candidate==='string'||p.candidate===null)&&['unknown','current_cache','available_cache','not_newer_cache'].includes(p.update)&&typeof p.preview==='boolean'&&typeof p.installSupported==='boolean'))throw Error('APT_CATALOG_CONTRACT');
      aptCatalog=v;aptQuery=q;
    }catch(e){if(!destroyed&&!c.signal.aborted)problem=e?.message||'APT_CATALOG_FAILED';}
    finally{if(controller===c){controller=null;busy=false;}}
  }
  function aptStatus(p){return ({available_cache:tr('Доступно обновление','Update available'),current_cache:tr('Актуально по кэшу','Current in cache'),not_newer_cache:tr('Нет более новой версии','No newer version'),unknown:tr('Не подтверждено','Unconfirmed')})[p.update]||p.update;}
  function evidenceText(e){return ({systemd:tr('Служба','Service'),dpkg:tr('Пакет APT','APT package'),docker:'Docker',known_path:tr('Путь установки','Install path'),revision_marker:tr('Ревизия RFS','RFS revision')})[e]||e;}
  function enableText(e){return ({enabled:tr('Автозапуск','Autostart'),disabled:tr('Без автозапуска','No autostart'),static:tr('Статическая','Static'),masked:tr('Заблокирована','Masked'),unknown:tr('Неизвестно','Unknown'),'enabled-runtime':tr('До перезагрузки','Until reboot')})[e]||e;}
  function displayName(r){return r.name==='3x-ui'&&r.identityConfirmed===false?'x-ui':r.name;}
  function actionText(a){return ({start:tr('Запустить','Start'),stop:tr('Остановить','Stop'),restart:tr('Перезапустить','Restart')})[a]||a;}
  function operationText(a){return ({pending:tr('Операция не завершена','Operation pending'),outcome_unknown:tr('Результат не подтверждён','Outcome unknown'),verification_failed:tr('Проверка результата не прошла','Verification failed'),applied:tr('Выполнено, состояние проверено','Applied, state verified'),acknowledged:tr('Состояние принято','State acknowledged')})[a]||a;}
  function resetDetail(){detail=null;confirmed=false;}
  function validOperation(d){return d&&d.name==='nginx.service'&&['start','stop','restart'].includes(d.action)&&['applied','pending','outcome_unknown','verification_failed','acknowledged'].includes(d.state)&&(d.observedState===null||d.observedState===undefined||typeof d.observedState==='string');}
  function validPlan(p,a){return p&&p.name===a.name&&p.action===a.action&&['start','stop','restart'].includes(p.action)&&typeof p.state==='string'&&typeof p.substate==='string'&&Number.isSafeInteger(p.expiresAt)&&/^[a-f0-9]{64}$/.test(p.token)&&p.disruptive===true&&typeof p.configCheck==='boolean'&&p.applied===false;}
  async function requestDetail(a){
    if(busy||!allowed||destroyed||!inventory)return;
    resetDetail();clearPackagePlan();clearUpdatePlan();problem='';const c=new AbortController();controller=c;busy=true;
    try{
      const r=await rpc(a,c.signal);if(c.signal.aborted||destroyed||!allowed)return;
      if(!r.ok)throw Error(r.error);const d=r.data;
      if(a.op==='software-journal'){
        const j=d?.journal;if(!j||j.name!==a.name||typeof j.text!=='string'||j.text.length>12000||j.limited!==true||j.sensitive!==true)throw Error('SOFTWARE_CONTRACT');detail={kind:'journal',data:j};
      }else if(a.op==='software-apt-plan'){
        const p=d?.aptPlan;if(!p||p.name!==a.name||typeof p.installed!=='string'||typeof p.candidate!=='string'||p.simulationOnly!==true||!Array.isArray(p.changes)||p.changes.length>100||!p.changes.every(x=>['Inst','Conf'].includes(x.operation)&&typeof x.package==='string'))throw Error('SOFTWARE_CONTRACT');detail={kind:'apt',data:p};
      }else if(a.op==='software-service-plan'){
        if(!validPlan(d?.servicePlan,a))throw Error('SOFTWARE_CONTRACT');detail={kind:'service',data:d.servicePlan};
      }
    }catch(e){if(!destroyed&&!c.signal.aborted)problem=e?.message||'SOFTWARE_RPC_FAILED';}
    finally{if(controller===c){controller=null;busy=false;}}
  }
  async function applyOperation(reconcile=false){
    if(busy||!allowed||destroyed||!confirmed||!inventory||updateBlocked)return;
    const p=detail?.kind==='service'?detail.data:null;
    if(reconcile?!needsReview:(!p||needsReview||uncertain))return;
    const a=reconcile?{op:'software-service-reconcile',name:'nginx.service',confirm:true}:{op:'software-service-apply',name:p.name,action:p.action,token:p.token,confirm:true};
    resetDetail();const c=new AbortController();controller=c;busy=true;mutating=true;problem='';result=null;
    let completed=false;
    try{
      const r=await rpc(a,c.signal);if(c.signal.aborted||destroyed||!allowed)return;
      if(!r.ok)throw Error(r.error);if(!validOperation(r.data?.operation))throw Error('SOFTWARE_CONTRACT');result=r.data.operation;completed=true;
    }catch(e){if(!destroyed&&!c.signal.aborted){problem=e?.message||'SOFTWARE_RPC_FAILED';uncertain=true;inventory=null;}}
    finally{if(controller===c){controller=null;busy=false;mutating=false;}}
    // Never replay the action. Only fetch an independent current snapshot.
    if(completed&&!destroyed&&!c.signal.aborted&&allowed){inventory=null;await scan();}
  }
  onMount(()=>{void scan();});onDestroy(()=>{destroyed=true;clearUpdateTimer();clearPackageTimer();controller?.abort();});
  function stateText(s){return ({active:tr('Работает','Active'),inactive:tr('Остановлено','Inactive'),failed:tr('Ошибка','Failed'),running:tr('Работает','Running'),exited:tr('Остановлено','Exited'),unknown:tr('Неизвестно','Unknown')})[s]||s;}
</script>
<section class="rf-remote-software" aria-label="Software Manager">
  <header><div><h3>Software Manager</h3><small>{tr('Инвентаризация выполняется на сервере через RFS','Inventory runs on the server through RFS')}</small></div><div class="actions"><button class="button primary" disabled={busy||!allowed} onclick={()=>scan()}>{tr('Сканировать','Scan')}</button><button class="button" disabled={busy||!allowed||!inventory} onclick={()=>scan(true)}>{tr('Проверить обновления','Check updates')}</button><button class="button" disabled={mutating} onclick={()=>{controller?.abort();close();}}>{tr('Закрыть приложения','Close software')}</button></div></header>
  {#if busy}<p role="status">{mutating?tr('RFS выполняет операцию и проверяет результат…','RFS is executing and verifying the operation…'):tr('Запрос к RFS…','Requesting RFS…')}</p>{/if}
  {#if problem}<div class="warning" role="alert">{problem==='UNSUPPORTED_RPC_OPERATION'?tr('Обновите RFS на сервере для поддержки Software Manager.','Update RFS on the server to enable Software Manager.'):tr('Запрос не выполнен. Проверьте код ошибки.','Request failed. Check the error code.')}<small>{problem}</small></div>{/if}
  {#if uncertain}<div role="alert" class="warning">{tr('Результат операции не подтверждён. Выполните сканирование; не повторяйте действие вслепую.','Operation outcome is unconfirmed. Scan before taking further action.')}</div>{/if}
  {#if result}<div role="status" class="operation-result">{operationText(result.state)} · {result.name} · {result.observedState?stateText(result.observedState):'—'}</div>{/if}
  {#if updateJob||updateUnknown||updatePlan}
    <section class="operation-panel" aria-label={tr('Обновление RFS','RFS update')}>
      <div class="panel-head"><strong>{tr('Обновление RFS','RFS update')}</strong>{#if updatePlan}<button class="button" onclick={clearUpdatePlan}>{tr('Отменить план','Cancel plan')}</button>{:else}<button class="button" disabled={busy||!allowed} onclick={()=>updateRequest('status')}>{tr('Обновить статус','Refresh status')}</button>{/if}</div>
      {#if updateUnknown}<div role="alert" class="warning">{tr('Результат не подтверждён. Не повторяйте запуск; обновите статус.','Outcome unconfirmed. Do not retry the start; refresh status.')}</div>{/if}
      {#if updatePlan}<strong>{updatePlan.base.slice(0,12)} → {updatePlan.target.slice(0,12)}</strong><small>CI #{updatePlan.ciRunId} · {tr('Совместимая ревизия выбранного канала','Compatible revision of the selected channel')}</small><div class="plan-list">{#each updatePlan.changed as f}<div>{f}</div>{/each}</div><small>{tr('Исходники будут сохранены и проверены. Службы не перезапускаются. План действителен до','Sources are backed up and verified. Services are not restarted. Plan expires at')}: {new Date(updatePlan.expiresAt*1000).toLocaleTimeString(locale==='ru'?'ru-RU':'en-GB')}</small><label class="confirm"><input type="checkbox" bind:checked={updateConfirmed}/>{tr('Подтверждаю обновление RFS','I confirm the RFS update')}</label><button class="button primary" disabled={!updateConfirmed||busy||updateBlocked||!allowed||needsReview||uncertain} onclick={()=>updateRequest('start')}>{tr('Начать обновление RFS','Start RFS update')}</button>{/if}
      {#if updateJob}<strong role="status">{updatePhaseText(updateJob.phase)}</strong><small>{updateJob.base.slice(0,12)} → {updateJob.target.slice(0,12)} · {updateJob.id}</small><div class="update-steps">{#each activePhases as phase,idx}<span class:ok={updateJob.phase==='applied'||activePhases.indexOf(updateJob.phase)>idx} class:warn={updateJob.phase===phase}>{idx+1}. {updatePhaseText(phase)}</span>{/each}</div>{#if updateJob.error}<small class="warn">{updateJob.error}</small>{/if}{#if updateJob.phase==='recovery_required'}<small>{tr('Операция заблокирована. Требуется проверка и восстановление сохранённым worker через SSH.','Operation blocked. Inspect and recover using the saved worker over SSH.')}</small>{/if}{#if updateActive}<small>{tr('Задача выполняется на VPS, вкладку можно закрыть после получения статуса.','The job runs on the VPS; the tab can be closed after status is received.')}</small>{/if}{/if}
    </section>
  {/if}
  {#if packageJob||packageUnknown||packagePlan}
    <section class="operation-panel" aria-label={tr('Обновление пакета','Package update')}>
      <div class="panel-head"><strong>{tr('Обновление пакета','Package update')}</strong>{#if packagePlan}<button class="button" onclick={clearPackagePlan}>{tr('Отменить план','Cancel plan')}</button>{:else}<button class="button" disabled={busy||!allowed} onclick={()=>packageRequest('status')}>{tr('Обновить статус','Refresh status')}</button>{/if}</div>
      {#if packageUnknown}<div role="alert" class="warning">{tr('Результат не подтверждён. Не повторяйте запуск; обновите статус.','Outcome unconfirmed. Do not retry; refresh status.')}</div>{/if}
      {#if packagePlan}<strong>{packagePlan.name} · {packagePlan.installed} → {packagePlan.candidate}</strong><small>{tr('Один пакет, без удаления и установки зависимостей. Старый пакет и объявленные конфигурационные файлы будут сохранены.','One package, no dependency installation or removals. The old package and declared conffiles will be saved.')}</small><small class="warn">{tr('Скрипты пакета могут перезапустить службу. Автоматический откат не гарантируется.','Package scripts may restart the service. Automatic rollback is not supported.')}</small><label class="confirm"><input type="checkbox" bind:checked={packageConfirmed}/>{tr('Подтверждаю обновление пакета и возможный перерыв','I confirm the package update and possible interruption')}</label><button class="button primary" disabled={!packageConfirmed||busy||packageBlocked||rfsBlocked||needsReview||uncertain||!allowed} onclick={()=>packageRequest('start')}>{tr('Начать обновление пакета','Start package update')}</button>{/if}
      {#if packageJob}<strong role="status">{packagePhaseText(packageJob.phase)}</strong><small>{packageJob.name} · {packageJob.installed} → {packageJob.candidate} · {packageJob.id}</small><div class="update-steps">{#each packageActivePhases as phase,idx}<span class:ok={packageJob.phase==='applied'||packageActivePhases.indexOf(packageJob.phase)>idx} class:warn={packageJob.phase===phase}>{idx+1}. {packagePhaseText(phase)}</span>{/each}</div>{#if packageJob.backupPrepared}<small>{tr('Резервная копия подтверждена','Backup verified')}</small>{/if}{#if packageJob.error}<small class="warn">{packageJob.error}</small>{/if}{#if packageActive}<small>{tr('Задание выполняется на сервере.','The job runs on the server.')}</small>{/if}{#if packageJob.phase==='recovery_required'}<small class="warn">{tr('Проверьте dpkg и службу через SSH. Подтверждение лишь сверяет наблюдаемую версию и состояние; оно не выполняет откат.','Inspect dpkg and the service over SSH. Acknowledgement only verifies observed version and state; it does not roll back.')}</small><label class="confirm"><input type="checkbox" bind:checked={packageConfirmed}/>{tr('Состояние проверено','State reviewed')}</label><button class="button" disabled={!packageConfirmed||busy||rfsBlocked||!allowed} onclick={()=>packageRequest('reconcile')}>{tr('Принять состояние пакета','Acknowledge package state')}</button>{/if}{/if}
    </section>
  {/if}
  {#if inventory}
    {#if safeHistory(inventory).length}<details class="operation-panel" data-rfs-history><summary>{tr('История обновлений RFS','RFS update history')} ({safeHistory(inventory).length})</summary>{#each safeHistory(inventory) as item (item.id)}<div class="history-row"><strong>{updatePhaseText(item.phase)}</strong><small>{item.base.slice(0,12)} → {item.target.slice(0,12)}</small>{#if typeof item.recordedSeconds==='number'&&Number.isFinite(item.recordedSeconds)}<small>{item.recordedSeconds.toFixed(3)} s</small>{/if}{#if item.backupPrepared===true}<small>{tr('Резервная копия подтверждена','Backup verified')}</small>{/if}{#if Array.isArray(item.timeline)}<div class="update-steps">{#each item.timeline.slice(0,16) as event}{#if event&&typeof event.phase==='string'}<span>{updatePhaseText(event.phase)}{#if typeof event.recordedSeconds==='number'&&Number.isFinite(event.recordedSeconds)} · {event.recordedSeconds.toFixed(3)} s{/if}</span>{/if}{/each}</div>{/if}</div>{/each}</details>{/if}
    <div class="stats"><article><small>{tr('Обнаружено','Discovered')}</small><strong>{scoped.length}{inventory.truncated?'+':''}</strong></article><article><small>{tr('Работает','Running')}</small><strong class="ok">{scoped.filter(running).length}</strong></article><article><small>{tr('Обновления','Updates')}</small><strong class="warn">{scoped.filter(hasUpdate).length}</strong></article></div>
    <p class="hint">{tr('APT: локальный кэш. Поддерживаемые пакеты обновляются после проверки плана и подтверждения; остальные доступны для просмотра.','APT uses the local cache. Supported packages can be updated after plan review and confirmation; others are available for inspection.')}</p>
    {#if inventory.warnings.length||inventory.truncated}<div class="warning">{tr('Инвентаризация неполная','Inventory incomplete')} · {inventory.warnings.join(', ')} {inventory.truncated?tr('Лимит записей','Row limit'):''}</div>{/if}
    <div class="category-tabs" role="group" aria-label={tr('Категории ПО','Software categories')}>{#each categories as c}<button class="button" class:primary={category===c.id} aria-pressed={category===c.id} data-category={c.id} onclick={()=>{category=c.id;resetDetail();}}>{c.label} <small>{c.id==='container'?containerRows.length:rows.filter(r=>c.id==='all'||r.kind===c.id).length}</small></button>{/each}</div>
    <div class="filters"><input aria-label={tr('Поиск приложений','Search software')} placeholder={tr('Поиск приложений…','Search software…')} bind:value={query}/><label><input type="checkbox" aria-label={tr('Только обновления','Updates only')} bind:checked={onlyUpdates}/> {tr('Только обновления','Updates only')}</label></div>
    {#if needsReview}<section class="operation-panel warning"><strong>{operationText(lastOperation.state)} · {lastOperation.name}</strong><small>{tr('Сверьте состояние службы. Подтверждение фиксирует наблюдение, но не повторяет операцию.','Review the service state. Acknowledgement records the observation without replaying the operation.')}</small><label class="confirm"><input type="checkbox" bind:checked={confirmed}/>{tr('Состояние проверено','State reviewed')}</label><button class="button" disabled={!confirmed||busy||!allowed||updateBlocked} onclick={()=>applyOperation(true)}>{tr('Принять состояние','Acknowledge state')}</button></section>{/if}
    {#if detail}
      <section class="operation-panel" aria-label={tr('Операция приложения','Software operation')}>
        <div class="panel-head"><strong>{detail.kind==='journal'?tr('Журнал службы','Service journal'):detail.kind==='apt'?tr('План обновления APT','APT update plan'):tr('План операции','Operation plan')} · {detail.data.name}</strong><button class="button" onclick={resetDetail}>{tr('Закрыть сведения','Close details')}</button></div>
        {#if detail.kind==='journal'}<small>{tr('До 40 последних записей. Журнал может содержать конфиденциальные данные; не публикуйте его без проверки.','Up to 40 recent entries. Logs may contain sensitive data; review before sharing.')}</small><pre class="journal">{detail.data.text||tr('Записей нет','No entries')}</pre>
        {:else if detail.kind==='apt'}<strong>{detail.data.installed} → {detail.data.candidate}</strong><small>{tr('Только симуляция APT. Пакеты не скачаны и не установлены.','APT simulation only. No packages downloaded or installed.')}</small><div class="plan-list">{#each detail.data.changes as c}<div>{c.operation==='Inst'?tr('Установка / обновление','Install / upgrade'):tr('Настройка','Configure')} · {c.package}</div>{/each}</div>
        {:else}<strong>{actionText(detail.data.action)} · {stateText(detail.data.state)}</strong><small>{tr('Может прервать доступ к сайтам и API.','May interrupt websites and API access.')} {detail.data.configCheck?tr('Перед выполнением RFS проверит конфигурацию Nginx.','RFS will validate Nginx configuration before execution.'):''}</small><small>{tr('План действителен до','Plan expires at')}: {new Date(detail.data.expiresAt*1000).toLocaleTimeString(locale==='ru'?'ru-RU':'en-GB')}</small><label class="confirm"><input type="checkbox" bind:checked={confirmed}/>{tr('Подтверждаю операцию и возможный перерыв','I confirm the operation and possible interruption')}</label><button class="button primary" disabled={!confirmed||busy||needsReview||uncertain||!allowed||updateBlocked} onclick={()=>applyOperation()}>{tr('Выполнить операцию','Execute operation')}</button>{/if}
      </section>
    {/if}
    {#if inventory.aptCatalogVersion===1}
      <details class="operation-panel" data-apt-catalog>
        <summary>{tr('Все установленные пакеты APT','All installed APT packages')}</summary>
        <small>{tr('Список dpkg, версии и кандидаты из локального APT-кэша. Обновить индексы можно в RFS: rfs apt-refresh.','dpkg inventory, versions and candidates from the local APT cache. Refresh indices in RFS: rfs apt-refresh.')}</small>
        <div class="filters"><input aria-label={tr('Поиск пакетов APT','Search APT packages')} placeholder={tr('Например: restic','For example: restic')} maxlength="64" bind:value={aptSearch} onkeydown={e=>{if(e.key==='Enter'){e.preventDefault();void fetchAptCatalog();}}}/><button class="button primary" disabled={busy||!allowed} onclick={()=>fetchAptCatalog()}>{tr('Показать пакеты','Show packages')}</button></div>
        {#if aptCatalog}
          <small>{tr('Найдено','Found')}: {aptCatalog.total} · {tr('Страница','Page')} {aptCatalog.page+1} / {Math.max(1,Math.ceil(aptCatalog.total/aptCatalog.pageSize))}</small>
          {#if aptCatalog.skipped||!aptCatalog.cacheAvailable}<small class="warn">{tr('Часть данных недоступна; проверьте состояние dpkg и APT.','Some data is unavailable; check dpkg and APT state.')}</small>{/if}
          {#each aptCatalog.rows as p (p.name)}
            <div class="detail"><div><strong>{p.name}</strong><small class="image-tag">{p.architecture} · {p.installed}</small><small class:warn={p.update==='available_cache'}>{aptStatus(p)}{#if p.candidate} · {p.candidate}{/if}</small></div><div class="unit-actions">{#if p.preview}<button class="button" aria-label={tr('План APT ','APT plan ')+p.name} disabled={busy||!allowed} onclick={()=>requestDetail({op:'software-apt-plan',name:p.name})}>{tr('План обновления','Update plan')}</button>{/if}{#if p.installSupported&&inventory.packageAvailable&&inventory.packageInstallEnabled}<button class="button primary" aria-label={tr('Установить обновление ','Install update ')+p.name} disabled={busy||!allowed||updateBlocked||needsReview||uncertain} onclick={()=>packageRequest('plan',p.name)}>{tr('Обновить','Update')}</button>{:else if p.preview}<small>{tr('Только предварительный план','Preview only')}</small>{/if}</div></div>
          {:else}<p>{tr('Нет подходящих пакетов','No matching packages')}</p>{/each}
          <div class="actions"><button class="button" disabled={busy||aptCatalog.page===0} onclick={()=>fetchAptCatalog(aptCatalog.page-1,aptQuery)}>{tr('Назад','Previous')}</button><button class="button" disabled={busy||(aptCatalog.page+1)*aptCatalog.pageSize>=aptCatalog.total} onclick={()=>fetchAptCatalog(aptCatalog.page+1,aptQuery)}>{tr('Далее','Next')}</button></div>
        {/if}
      </details>
    {/if}
    <div class="software-list">{#each visible as r (r.name)}<article class="software-card"><div class="app-head"><span class="app-icon" aria-hidden="true"><svg viewBox="0 0 24 24">{#if ['Nginx','Caddy','HAProxy'].includes(r.name)}<circle cx="12" cy="5" r="3"/><path d="M12 8v5M5 19v-6h14v6"/><circle cx="5" cy="20" r="2"/><circle cx="19" cy="20" r="2"/>{:else if ['3x-ui','LucX-UI'].includes(r.name)}<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18M9 9v11"/>{:else if ['Fail2ban','CrowdSec','rkn-guard'].includes(r.name)}<path d="m12 2 9 4v6c0 5-5 9-9 10-4-1-9-5-9-10V6zM8 12l3 3 5-6"/>{:else if r.name==='RouterForge Server'}<rect x="3" y="3" width="18" height="7" rx="2"/><rect x="3" y="14" width="18" height="7" rx="2"/><path d="M7 6.5h2M7 17.5h2M14 6.5h3M14 17.5h3"/>{:else}<path d="m3 7 9-5 9 5v10l-9 5-9-5zM3 7l9 5 9-5M12 12v10"/>{/if}</svg></span><div class="app-title"><strong>{displayName(r)}</strong><small>{r.evidence.map(evidenceText).join(' · ')}{#if r.parent} · {r.parent}{/if}</small></div>{#if failed(r)}<span class="warn">● {tr('Ошибка службы','Service failure')}</span>{:else if running(r)}<span class="ok">● {tr('Работает','Running')}</span>{:else if completed(r)}<span>{tr('Завершено','Completed')}</span>{:else}<span>{tr('Обнаружено','Detected')}</span>{/if}</div>
      {#each r.services as s}<div class="detail"><span>{s.name}</span><small>{serviceText(s)} · {enableText(s.enablement)}</small>{#if s.journal||s.actions?.length}<div class="unit-actions">{#if s.journal}<button class="button" aria-label={tr('Журнал ','Journal ')+s.name} disabled={busy||!allowed} onclick={()=>requestDetail({op:'software-journal',name:s.name})}>{tr('Журнал','Journal')}</button>{/if}{#each s.actions||[] as action}<button class="button" aria-label={actionText(action)+' '+s.name} disabled={busy||!allowed||needsReview||uncertain||updateBlocked} onclick={()=>requestDetail({op:'software-service-plan',name:s.name,action})}>{actionText(action)}</button>{/each}</div>{/if}</div>{/each}
      {#each r.packages as p}<div class="detail"><span>{p.name} · {p.installed}</span><small class:warn={p.update==='available_cache'}>{p.update==='available_cache'?`${p.installed} → ${p.candidate}`:p.update==='current_cache'?tr('Совпадает с APT-кэшем','Matches APT cache'):tr('Обновление не подтверждено','Update unconfirmed')}</small>{#if p.preview}<button class="button" aria-label={tr('План APT ','APT plan ')+p.name} disabled={busy||!allowed} onclick={()=>requestDetail({op:'software-apt-plan',name:p.name})}>{tr('План обновления','Update plan')}</button>{/if}{#if p.installSupported===true&&inventory.packageInstallEnabled===true&&inventory.packageAvailable===true}<button class="button primary" aria-label={tr('Установить обновление ','Install update ')+p.name} disabled={busy||!allowed||updateBlocked||needsReview||uncertain} onclick={()=>packageRequest('plan',p.name)}>{tr('Обновить','Update')}</button>{:else if p.preview}<small>{inventory.packageInstallEnabled?tr('Для этого пакета доступен только план обновления.','Only an update plan is available for this package.'):tr('Установка APT отключена до аппаратной приёмки.','APT installation disabled pending live acceptance.')}</small>{/if}</div>{/each}
      {#each r.containers as c}<div class="detail"><span>{c.name}<small class="image-tag">{c.image}</small></span><small>{stateText(c.state)}</small></div>{/each}
      {#if typeof r.revision==='string'&&/^[a-f0-9]{40}$/.test(r.revision)}<div class="detail"><span>RFS · {r.channel||'—'}</span><small title={r.revision}>{r.revision.slice(0,12)}</small></div>{/if}
      {#if r.releaseCheck&&typeof r.releaseCheck.checkedAt==='string'}<div class="detail"><span>{tr('Проверка канала RFS','RFS channel check')}</span><small class:warn={r.releaseCheck.state==='available'}>{({available:tr('Доступна новая ревизия','New revision available'),current:tr('Ревизия актуальна','Revision current'),different:tr('Ревизии расходятся','Revisions diverged'),unknown:tr('Не подтверждено','Unconfirmed')})[r.releaseCheck.state]||tr('Не подтверждено','Unconfirmed')}{#if typeof r.releaseCheck.candidate==='string'} · {r.releaseCheck.candidate.slice(0,12)}{/if}</small></div><small>{r.releaseCheck.checkedAt}</small>{/if}
      {#if r.name==='RouterForge Server'&&inventory.updateEngineVersion===1&&inventory.updateAvailable===true&&['dev','main'].includes(r.channel)&&r.releaseCheck?.state==='available'}<button class="button primary" disabled={busy||!allowed||updateBlocked||needsReview||uncertain} onclick={()=>updateRequest('plan')}>{tr('План обновления RFS','RFS update plan')}</button>{/if}
      {#if r.kind==='application'&&r.adapter&&typeof r.adapter.method==='string'}<div class="detail"><span>{tr('Способ установки','Install method')}</span><small>{adapterMethod(r.adapter.method)}</small></div>{#if Array.isArray(r.adapter.components)}{#each r.adapter.components.slice(0,8) as a}{#if a&&typeof a.name==='string'}<div class="detail"><span>{a.name}{#if typeof a.module==='string'}<small class="image-tag">{a.module}</small>{/if}</span><small>{typeof a.version==='string'?a.version:tr('Версия неизвестна','Version unknown')} · {adapterSource(a.source)}{#if typeof a.imageId==='string'}<small class="image-tag" title={a.imageId}>{a.imageId.slice(0,19)}</small>{/if}{#if typeof a.revision==='string'}<small class="image-tag" title={a.revision}>{a.revision.slice(0,12)}</small>{/if}</small></div>{/if}{/each}{/if}{#if r.adapter.method==='docker'||r.adapter.method==='binary'||r.adapter.method==='unconfirmed'}<small>{tr('Автоматическое обновление этой установки не поддерживается.','Automatic update for this installation is not supported.')}</small>{/if}{/if}
      {#if r.kind==='application'&&r.identityConfirmed===false}<small>{tr('Обнаружены признаки установки; точный продукт или форк не подтверждён','Installation evidence found; exact product or fork unconfirmed')}</small>{/if}
      {#if r.kind==='application'&&!r.packages.length&&!r.revision}<small>{r.containers.length?tr('Тег образа ≠ версия приложения','Image tag ≠ application version'):tr('Версия приложения не определена','Application version unknown')}</small>{/if}
    </article>{:else}<p>{tr('Нет подходящих записей','No matching entries')}</p>{/each}</div>
    <small>{tr('Снимок','Snapshot')}: {inventory.scannedAt}</small>
  {/if}
</section>
<style>
.rf-remote-software{display:grid;gap:12px;min-width:0;padding:12px;background:var(--rf-bg,transparent);border:1px solid var(--rf-border,#343940);border-radius:10px;overflow-wrap:anywhere}header,.actions,.filters,.category-tabs,.app-head,.detail{display:flex;align-items:center;gap:8px;flex-wrap:wrap}header{justify-content:space-between}h3{margin:0 0 4px}small,.hint{color:var(--rf-d2-muted,#9099a5);font-size:.8rem}header small,.warning small{display:block}.stats{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:8px}.stats article,.software-card{border:1px solid var(--rf-border,#343940);border-radius:10px;padding:12px;background:var(--rf-panel,transparent);min-width:0;display:grid;gap:8px}.stats strong{font-size:1.55rem}.ok{color:var(--rf-success,#42bc88)}.warn,.warning{color:#e6a14b}.warning{border:1px solid #e6a14b70;padding:10px;border-radius:8px}.filters input:not([type=checkbox]){flex:1;min-width:100px;padding:8px;border:1px solid var(--rf-border,#343940);border-radius:7px;background:transparent;color:inherit}.software-list{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,290px),1fr));gap:9px}.app-icon{display:grid;place-items:center;width:37px;height:37px;border-radius:9px;background:#42bc881c;color:var(--rf-success,#42bc88)}.app-icon svg{width:22px;stroke:currentColor;fill:none;stroke-width:1.5}.app-title{flex:1;min-width:0;display:grid;gap:3px}.detail{justify-content:space-between;align-items:flex-start;border-top:1px solid var(--rf-border,#343940);padding-top:6px;font-size:.8rem}.app-head>span:last-child{font-size:.75rem}.hint{margin:0}@media(max-width:500px){.stats article{padding:7px}.stats strong{font-size:1.2rem}}
.operation-panel{display:grid;gap:8px;min-width:0;padding:12px;border:1px solid var(--rf-border,#343940);border-radius:8px}.panel-head,.unit-actions{display:flex;flex-wrap:wrap;gap:6px;align-items:center;justify-content:space-between}.unit-actions{width:100%;justify-content:flex-start}.unit-actions button,.detail button{font-size:.75rem;padding:5px 8px}.journal{white-space:pre-wrap;overflow-wrap:anywhere;max-height:300px;overflow:auto;background:var(--rf-panel,transparent);margin:0;padding:8px;font-size:.78rem}.plan-list{max-height:200px;overflow:auto;font-size:.8rem}.confirm{display:flex;align-items:center;gap:6px;font-size:.85rem}.image-tag{display:block}.operation-result{padding:9px;border:1px solid var(--rf-border,#343940);border-radius:8px}
.update-steps{display:flex;flex-wrap:wrap;gap:6px}.update-steps span{font-size:.75rem;padding:4px 6px;border:1px solid var(--rf-border,#343940);border-radius:5px}
.history-row{display:grid;gap:4px;padding-top:8px;border-top:1px solid var(--rf-border,#343940)}details summary{cursor:pointer;font-weight:600}
</style>


