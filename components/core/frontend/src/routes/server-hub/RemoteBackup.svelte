<script>
  import {onMount,onDestroy} from 'svelte';
  import {portableTransfer} from '$lib/files/portable-backup.js';
  export let connectionId;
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
  let caps=null,profiles=[],tasks=[],runs=[],inventory=[],snapshots=[],scheduler=null,selected='',runDetail=null,preview=null;
  let busy=false,problem='',notice='',tab='tasks',taskForm=null,profileForm=null,pending=null,uncertain=false;
  $: if(mounted&&(!allowed||seenGeneration!==generation)){seenGeneration=generation;reset();}
  $: activeRun=runs.find(x=>activeStates.includes(x.state));
  $: configurable=caps?.configuration===1;
  $: canAct=allowed&&!busy&&!uncertain&&caps?.restic_available===true;
  $: https=typeof window!=='undefined'&&window.location.protocol==='https:';
  $: tabs=[['tasks',tr('Задания','Tasks')],['snapshots',tr('Снимки','Snapshots')],['profiles',tr('Хранилища','Storage')],['runs',tr('Операции','Operations')],...(portableAvailable?[['portable',tr('Архивы RFF','RFF archives')]]:[])];
  function clearTimer(){if(timer!==null){clearTimeout(timer);timer=null;}}
  function reset(){clearPortable();clearTimer();controller?.abort();caps=null;profiles=[];tasks=[];runs=[];snapshots=[];inventory=[];scheduler=null;runDetail=null;taskForm=null;profileForm=null;pending=null;preview=null;selected='';problem='';notice='';uncertain=false;}
  onMount(()=>{mounted=true;if(allowed)void refresh();});
  onDestroy(()=>{destroyed=true;reset();});
  function rpc(a,signal){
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
        const credentials=['profile-add','portable-export-start'].includes(a.action);if(credentials&&!https)throw Error('BACKUP_CREDENTIALS_HTTPS_REQUIRED');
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
  let portableStorage='server',portableDestination='server';
  $: portableAvailable=caps?.portable_rff===2&&caps?.portable_storage===1;
  $: portableStores=[{id:'server',label:tr('На сервере','On server')},...profiles.filter(p=>p.mount&&(p.backend||'local')==='local').map(p=>({id:'nas:'+p.id,label:p.id+' · '+backendLabel(p)}))];
  function clearPortable(){portable=[];portableForm=null;portableKey='';portableProgress=null;portableStorage='server';portableDestination='server';}
  async function loadPortable(signal){const storage=portableStorage;const rows=list(await rpc({action:'portable-list',storage},signal),x=>x&&runPattern.test(x.id)&&Number.isSafeInteger(x.bytes)&&x.bytes>0&&x.snapshot&&x.format&&x.storage===storage);if(!signal.aborted&&storage===portableStorage)portable=rows;}
  function choosePortableStorage(value){portableStorage=value;portable=[];void transaction(loadPortable);}
  function openPortable(snapshot=null){portableForm=snapshot?{snapshot,profile:selected}:{};portableKey='';portableEncrypted=!!snapshot;portableCompression='balanced';portableDestination=snapshot&&portableStores.some(p=>p.id==='nas:'+selected)?'nas:'+selected:portableStorage;}
  function generatePortableKey(){portableKey=Array.from(crypto.getRandomValues(new Uint8Array(32)),b=>b.toString(16).padStart(2,'0')).join('');}
  function keyValue(form){if(!form.has('encrypted'))return null;const key=String(form.get('key')||'');if(!/^[a-fA-F0-9]{64}$/.test(key))throw Error('RFF_KEY_INVALID');return key.toLowerCase();}
  async function portableQuery(signal){
    if(!https)throw Error('BACKUP_CREDENTIALS_HTTPS_REQUIRED');
    const cat=await req('/api/platform/foundation/catalog',{signal});
    if(signal.aborted||destroyed||!allowed||cat.current.generation!==undefined&&cat.current.generation!==generation)throw Error('CATALOG_CHANGED');
    return new URLSearchParams({connectionId,etag:cat.current.etag,cols:'80',rows:'24'});
  }
  async function transferPortable(request,file,sink,signal){
    const q=await portableQuery(signal);
    await portableTransfer({url:`wss://${location.host}/api/modules/server-manager/backup-credentials/ws?${q}`,request,signal,file,sink,progress:(done,total,phase)=>portableProgress={done,total,phase}});
  }
  async function submitPortable(form){
    if(!portableForm||busy||uncertain||activeRun||!https||!caps?.portable_ready)return;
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
    if(busy||!https||!allowed)return;
    await transaction(async signal=>{
      const q=await portableQuery(signal);
      // A regular same-origin POST with Content-Disposition uses the native
      // download manager in every browser; no full-file Blob or browser API.
      const form=document.createElement('form');form.method='POST';form.action=`/api/modules/server-manager/backup/download?${q}`;form.style.display='none';
      for(const [name,value] of Object.entries({id:item.id,storage:item.storage})){const input=document.createElement('input');input.type='hidden';input.name=name;input.value=value;form.appendChild(input);}
      document.body.appendChild(form);try{form.submit();}finally{form.remove();}
      notice=tr('Скачивание передано браузеру. Прогресс — в списке загрузок.','Download handed to the browser. See progress in Downloads.');
    });
  }
  function list(value,check){if(!Array.isArray(value)||!value.every(check))throw Error('BACKUP_RESPONSE_INVALID');return value;}
  function validRun(r){return r&&typeof r.id==='string'&&runPattern.test(r.id)&&['queued','running','success','failed','cancelled','interrupted'].includes(r.state)&&typeof r.profile==='string';}
  function validProfile(p){return p&&typeof p.id==='string'&&idPattern.test(p.id)&&typeof p.repository==='string'&&['local','s3','sftp'].includes(p.backend||'local');}
  function validTask(t){return t&&typeof t.id==='string'&&typeof t.profile==='string'&&idPattern.test(t.id)&&idPattern.test(t.profile)&&['files','config','system','applications'].includes(t.mode);}
  function validSnapshot(s){return s&&typeof s.id==='string'&&snapshotPattern.test(s.id)&&Array.isArray(s.paths)&&typeof s.time==='string';}
  async function transaction(fn,mutation=false){
    if(busy||!allowed||destroyed)return false;
    busy=true;problem='';clearTimer();const c=new AbortController();controller=c;
    try{await fn(c.signal);return !c.signal.aborted;}
    catch(e){if(!destroyed&&!c.signal.aborted){problem=e?.message||'BACKUP_RPC_FAILED';if(mutation&&!e.remote)uncertain=true;}return false;}
    finally{if(controller===c){controller=null;busy=false;}schedulePoll();}
  }
  async function loadRuns(signal,detail=true){
    const next=list(await rpc({action:'runs'},signal),validRun);if(signal.aborted)return;
    const previous=runs;
    runs=next;const id=next.find(r=>activeStates.includes(r.state))?.id||(next.some(r=>r.id===runDetail?.id)?runDetail.id:next[0]?.id);
    if(detail&&id){const row=await rpc({action:'run',id},signal);if(!validRun(row)||row.id!==id)throw Error('BACKUP_RUN_CHANGED');if(!signal.aborted){runDetail=row;runs=runs.map(x=>x.id===row.id?row:x);}}
    const finished=runs.some(r=>r.operation==='portable-export'&&r.state==='success'&&r.storage===portableStorage&&previous.some(old=>old.id===r.id&&activeStates.includes(old.state)));
    if(finished&&tab==='portable'&&!signal.aborted){notice=tr('Архив готов','Archive ready');await loadPortable(signal);}
  }
  function schedulePoll(){clearTimer();if(!destroyed&&allowed&&caps&&runs.some(r=>activeStates.includes(r.state)))timer=setTimeout(()=>{timer=null;void transaction(s=>loadRuns(s));},2500);}
  async function refresh(){
    await transaction(async signal=>{
      const c=await rpc({action:'capabilities'},signal);if(!c||c.schema!==1||typeof c.restic_available!=='boolean')throw Error('BACKUP_RFS_UPDATE_REQUIRED');caps=c;
      profiles=list(await rpc({action:'profiles'},signal),validProfile);tasks=list(await rpc({action:'tasks'},signal),validTask);
      if(!profiles.some(p=>p.id===selected)){selected=profiles[0]?.id||'';snapshots=[];}
      if(c.configuration===1)scheduler=await rpc({action:'scheduler-status'},signal);else scheduler=null;
      await loadRuns(signal);if(tab==='portable'&&c.portable_rff===2&&c.portable_storage===1){if(portableStorage!=='server'&&!profiles.some(p=>p.mount&&'nas:'+p.id===portableStorage))portableStorage='server';await loadPortable(signal);}if(tab==='snapshots'&&selected&&!runs.some(r=>activeStates.includes(r.state)))await loadSnapshots(signal);uncertain=false;
    });
  }
  async function loadSnapshots(signal){const id=selected;const data=list(await rpc({action:'snapshots',profile:id},signal),validSnapshot);if(!signal.aborted&&id===selected)snapshots=data.slice().sort((a,b)=>b.time.localeCompare(a.time));}
  function chooseTab(next){tab=next;preview=null;if(next==='snapshots'&&selected&&!activeRun)void transaction(loadSnapshots);if(next==='runs')void transaction(s=>loadRuns(s));if(next==='portable')void transaction(loadPortable);}
  function chooseProfile(id){selected=id;snapshots=[];if(id&&!activeRun)void transaction(loadSnapshots);}
  function lines(v){return [...new Set(v.split(/\r?\n/).map(x=>x.trim()).filter(Boolean))];}
  function modeLabel(v){return ({files:tr('Файлы и каталоги','Files and folders'),config:tr('Конфигурация ОС','OS configuration'),system:tr('Системный снимок (файлы)','System snapshot (files)'),applications:tr('Приложения и базы данных','Applications and databases')})[v]||v;}
  function scheduleLabel(v){return ({manual:tr('Вручную','Manual'),hourly:tr('Каждый час','Hourly'),daily:tr('Ежедневно','Daily'),weekly:tr('Еженедельно','Weekly')})[v]||v;}
  function stateLabel(v){return ({queued:tr('В очереди','Queued'),running:tr('Выполняется','Running'),success:tr('Готово','Completed'),failed:tr('Ошибка','Failed'),cancelled:tr('Отменено','Cancelled'),interrupted:tr('Прервано','Interrupted')})[v]||v;}
  function operationLabel(v){return ({backup:tr('Резервная копия','Backup'),check:tr('Проверка','Check'),restore:tr('Восстановление','Restore'),'portable-export':tr('Создание RFF','Create RFF')})[v]||v;}
  function backendLabel(p){return p.nas?.backend==='smb'?'SMB':p.nas?.backend==='nfs'?'NFS':p.mount?'NAS':({local:tr('Локальное','Local'),s3:'S3',sftp:'SFTP'})[p.backend||'local'];}
  function date(v){if(!v)return '—';const d=new Date(v);return Number.isFinite(d.getTime())?d.toLocaleString(locale):'—';}
  function bytes(v){if(!Number.isFinite(v)||v<0)return '—';let n=v,i=0;const units=['B','KiB','MiB','GiB','TiB'];while(n>=1024&&i<units.length-1){n/=1024;i++;}return `${n.toFixed(i?1:0)} ${units[i]}`;}
  function percent(p){return Number.isFinite(p?.percent_done)?Math.max(0,Math.min(100,p.percent_done*100)):null;}
  function openTask(t=null){taskForm={id:t?.id||'',profile:t?.profile||profiles[0]?.id||'',mode:t?.mode||'applications',paths:(t?.paths||[]).join('\n'),sqlite:(t?.sqlite||[]).join('\n'),postgresql:(t?.postgresql||[]).join('\n'),mysql:(t?.mysql||[]).join('\n'),schedule:t?.schedule||'manual',retention:Object.fromEntries(retentionKeys.map(k=>[k,t?.retention?.[k]??(k==='last'?1:0)])),editing:!!t};profileForm=null;preview=null;}
  function taskRequest(form,editingId){
    const data=new FormData(form),value=k=>String(data.get(k)??'');
    const id=editingId||value('id'),profile=value('profile'),mode=value('mode'),schedule=value('schedule');
    const invalid=message=>{throw Error(message);};
    if(!idPattern.test(id))invalid(tr('Имя задания: 1–48 латинских букв, цифр, дефисов или подчёркиваний.','Task ID: 1–48 ASCII letters, digits, hyphens or underscores.'));
    if(!profiles.some(p=>p.id===profile))invalid(tr('Выберите хранилище.','Select a repository.'));
    if(!['applications','files','config','system'].includes(mode)||!['manual','hourly','daily','weekly'].includes(schedule))invalid(tr('Проверьте тип задания и расписание.','Check task scope and schedule.'));
    const retention={};for(const k of retentionKeys){const raw=value('retention-'+k);const n=Number(raw);if(!/^\d+$/.test(raw)||!Number.isInteger(n)||n<(k==='last'?1:0)||n>10000)invalid(tr('Проверьте числа в политике хранения (последние: от 1, остальные: от 0, максимум 10000).','Check retention counts (last: at least 1, others: at least 0, maximum 10000).'));retention[k]=n;}
    const spec={id,profile,mode,paths:mode==='config'?[]:lines(value('paths')),sqlite:lines(value('sqlite')),postgresql:lines(value('postgresql')),mysql:lines(value('mysql')),schedule,retention};
    if(['files','applications'].includes(mode)&&![spec.paths,spec.sqlite,spec.postgresql,spec.mysql].some(a=>a.length))invalid(tr('Добавьте хотя бы один путь или базу данных.','Add at least one path or database.'));
    return spec;
  }
  async function saveTask(form){if(!taskForm||!canAct||activeRun)return;let spec;
    try{spec=taskRequest(form,taskForm.editing?taskForm.id:null);}catch(e){problem=e.message;return;}
    if(await transaction(async signal=>{const t=await rpc({action:'task-save',spec},signal);if(!validTask(t)||t.id!==spec.id)throw Error('BACKUP_TASK_INVALID');tasks=[...tasks.filter(x=>x.id!==t.id),t].sort((a,b)=>a.id.localeCompare(b.id));taskForm=null;notice=tr('Задание сохранено','Task saved');},true))preview=null;
  }
  async function discover(){await transaction(async signal=>{inventory=list(await rpc({action:'inventory'},signal),x=>x&&typeof x.id==='string'&&Array.isArray(x.paths));});}
  function useApp(a){if(taskForm){taskForm={...taskForm,mode:'applications',paths:[...new Set([...lines(taskForm.paths),...a.paths])].join('\n')};}}
  function openProfile(){profileForm={id:'',backend:'local',repository:'',mount:'',password:'',repeat:'',initialize:false,key:'',secret:'',token:'',region:'',nasUsername:'',nasPassword:'',nasDomain:''};taskForm=null;}
  function profileRequest(form){
    const data=new FormData(form),value=k=>String(data.get(k)??'');
    const id=value('id'),backend=value('backend'),repository=value('repository').trim(),mount=value('mount').trim(),password=value('password'),repeat=value('repeat');
    const invalid=(ru,en)=>{throw Error(tr(ru,en));};
    const managedNas=['smb','nfs'].includes(backend);
    if(!idPattern.test(id))invalid('Проверьте имя хранилища (1–48 латинских букв, цифр, дефисов или подчёркиваний).','Check repository ID (1–48 ASCII letters, digits, hyphens or underscores).');
    if(!['local','sftp','s3','smb','nfs'].includes(backend)||managedNas&&caps?.nas_management!==1)invalid('Тип хранилища не поддерживается.','Storage backend is unsupported.');
    if(!repository||managedNas&&!mount)invalid('Укажите адрес и каталог хранилища.','Enter the repository address and directory.');
    if(!password||password!==repeat)invalid('Укажите совпадающие пароли Restic.','Enter matching Restic passwords.');
    let credentials=null;
    if(backend==='smb'){
      const username=value('nasUsername').trim(),secret=value('nasPassword');
      if(!username||!secret)invalid('Укажите пользователя и пароль SMB.','Enter SMB username and password.');
      credentials={username,password:secret,domain:value('nasDomain').trim()};
    }else if(backend==='s3'){
      const key=value('key'),secret=value('secret'),token=value('token'),region=value('region');
      if(!key||!secret)invalid('Укажите ключи S3.','Enter S3 access and secret keys.');
      credentials={AWS_ACCESS_KEY_ID:key,AWS_SECRET_ACCESS_KEY:secret,...(token?{AWS_SESSION_TOKEN:token}:{}),...(region?{AWS_DEFAULT_REGION:region}:{})};
    }
    return {id,backend,repository,mount:managedNas?mount:backend==='local'?mount||null:null,password,initialize:data.has('initialize'),credentials};
  }
  async function saveProfile(form){
    if(!profileForm||!canAct||!https||activeRun)return;
    let spec;try{spec=profileRequest(form);}catch(e){problem=e.message;return;}
    profileForm=null;
    await transaction(async signal=>{const p=await rpc({action:'profile-add',spec},signal);if(!validProfile(p)||p.id!==spec.id)throw Error('BACKUP_PROFILE_INVALID');profiles=[...profiles,p];if(!selected)selected=p.id;notice=tr('Хранилище подключено','Storage connected');},true);
  }
  async function executePending(){if(!pending||!canAct)return;const a=pending.request;pending=null;
    await transaction(async signal=>{const value=await rpc(a,signal);if(a.action==='scheduler-set'){scheduler=value;notice=tr('Планировщик обновлён','Scheduler updated');return;}if(!validRun(value))throw Error('BACKUP_RUN_INVALID');runDetail=value;runs=[value,...runs.filter(r=>r.id!==value.id)];tab='runs';notice='';},true);
  }
  function confirmAction(request,label){pending={request,label};}
  async function retentionPreview(t){preview=null;await transaction(async signal=>{const v=await rpc({action:'retention-preview',task:t.id},signal);if(v?.applied!==false||typeof v.preview!=='string')throw Error('BACKUP_PREVIEW_INVALID');preview={id:t.id,text:v.preview};});}
  async function inspectRun(r){await transaction(async signal=>{const value=await rpc({action:'run',id:r.id},signal);if(!validRun(value)||value.id!==r.id)throw Error('BACKUP_RUN_INVALID');runDetail=value;});}
</script>

<section class="rf-remote-backup" aria-label={tr('Резервное копирование','Backup Center')}>
  <header class="rb-head"><div><h3>{tr('Резервное копирование','Backup Center')}</h3><small>{tr('Restic · данные остаются на сервере и в хранилище','Restic · data stays on the server and in storage')}</small></div><div class="rb-actions"><button class="button" type="button" disabled={!allowed||busy} onclick={refresh}>{tr('Обновить','Refresh')}</button><button class="button" type="button" onclick={close}>{tr('Закрыть бэкапы','Close backups')}</button></div></header>
  {#if !allowed}<p class="rb-muted">{tr('Требуется доверенное SSH-подключение.','A trusted SSH connection is required.')}</p>
  {:else}
    {#if problem}<div role="alert" class="rb-warning">{tr('Операция не подтверждена','Operation not confirmed')}: {problem}{#if uncertain}<p>{tr('Обновите состояние перед повторным запуском: задание могло быть принято сервером.','Refresh state before retrying: the server may have accepted the operation.')}</p>{/if}</div>{/if}
    {#if notice}<p role="status" class="rb-good">{notice}</p>{/if}
    {#if portableProgress}<div class="rb-panel"><strong>{tr('Переносимый архив RFF','Portable RFF archive')}</strong>{#if portableProgress.total>0}<progress max={portableProgress.total} value={portableProgress.done}></progress><small>{bytes(portableProgress.done)} / {bytes(portableProgress.total)}</small>{:else}<progress></progress>{/if}<button class="button" type="button" onclick={()=>{controller?.abort();notice=tr('Передача отменена. Обновите каталог архивов.','Transfer cancelled. Refresh the archive catalogue.');}}>{tr('Отменить','Cancel')}</button></div>{/if}
    {#if portableForm}<form class="rb-panel rb-form" method="post" autocomplete="off" onsubmit={e=>{e.preventDefault();void submitPortable(e.currentTarget);}}><strong>{portableForm.snapshot?tr('Создать переносимый архив','Create portable archive'):tr('Импортировать архив','Import archive')}</strong>
      <label>{tr('Куда сохранить архив','Archive storage')}<select class="rfu-control" name="storage" bind:value={portableDestination}>{#each portableStores as store}<option value={store.id}>{store.label}</option>{/each}</select></label>
      {#if portableForm.snapshot}<label>{tr('Сжатие','Compression')}<select class="rfu-control" name="compression" bind:value={portableCompression}><option value="fast">Fast</option><option value="balanced">Balanced</option><option value="maximum">Maximum</option></select></label>{:else}<label>{tr('Архив с компьютера','Archive from computer')}<input type="file" name="archive" accept=".rff"/></label>{/if}
      <label class="rb-check"><input type="checkbox" name="encrypted" bind:checked={portableEncrypted}/>{tr('Шифрование AES-256-GCM','AES-256-GCM encryption')}</label>
      {#if portableEncrypted}<label>{tr('Ключ (64 шестнадцатеричных символа)','Key (64 hexadecimal characters)')}<input class="rfu-control" type="text" name="key" autocomplete="off" spellcheck="false" bind:value={portableKey}/></label>{#if portableForm.snapshot}<button class="button" type="button" onclick={generatePortableKey}>{tr('Создать ключ','Generate key')}</button><small>{tr('Скопируйте ключ в безопасное место до создания архива.','Save the key securely before creating the archive.')}</small>{/if}{/if}
      <div class="rb-actions"><button class="button primary" type="submit" disabled={busy} onclick={e=>{e.preventDefault();void submitPortable(e.currentTarget.form);}}>{tr('Продолжить','Continue')}</button><button class="button" type="button" onclick={()=>{portableForm=null;portableKey='';}}>{tr('Отмена','Cancel')}</button></div></form>{/if}
    {#if !caps}<p class="rb-muted">{busy?tr('Проверяем возможности сервера…','Checking server capabilities…'):tr('Backup Engine недоступен. Требуется совместимая версия RouterForge Server.','Backup Engine unavailable. A compatible RouterForge Server is required.')}</p>
    {:else}
      {#if !caps.restic_available}<p class="rb-warning">{tr('Restic не установлен. Установите его на сервере через APT.','Restic is not installed. Install it on the server using APT.')}</p>{/if}
      {#if !configurable}<p class="rb-muted">{tr('Сервер поддерживает запуск и восстановление. Для настройки хранилищ и заданий обновите RFS.','This server supports running tasks and restores. Update RFS to configure storage and tasks.')}</p>{/if}
      <div class="rb-stats"><div><small>{tr('Хранилища','Storage')}</small><strong>{profiles.length}</strong></div><div><small>{tr('Задания','Tasks')}</small><strong>{tasks.length}</strong></div><div><small>{tr('Активные операции','Active operations')}</small><strong>{runs.filter(x=>activeStates.includes(x.state)).length}</strong></div></div>
      {#if activeRun}<div class="rb-panel"><div class="rb-head"><strong>{operationLabel(activeRun.operation)} · {activeRun.task?.id||activeRun.profile}</strong><span>{stateLabel(activeRun.state)}</span></div>{#if percent(runDetail?.id===activeRun.id?runDetail.progress:null)!==null}<progress max="100" value={percent(runDetail.progress)} aria-label={tr('Прогресс','Progress')}></progress><small>{percent(runDetail.progress).toFixed(1)}% · {bytes(runDetail.progress.bytes_done)} / {bytes(runDetail.progress.total_bytes)}{#if Number.isFinite(runDetail.progress.seconds_elapsed)&&runDetail.progress.seconds_elapsed>0} · {bytes(runDetail.progress.bytes_done/runDetail.progress.seconds_elapsed)}/s{/if}</small>{:else}<progress aria-label={tr('Прогресс','Progress')}></progress>{/if}<small>{tr('Выполнение продолжится после закрытия панели.','The operation continues after closing this panel.')}</small></div>{/if}
      {#if pending}<div class="rb-panel rb-confirm" role="region" aria-label={tr('Подтверждение','Confirmation')}><strong>{pending.label}</strong><div class="rb-actions"><button class="button primary" type="button" disabled={!canAct} onclick={executePending}>{tr('Подтвердить','Confirm')}</button><button class="button" type="button" onclick={()=>pending=null}>{tr('Отмена','Cancel')}</button></div></div>{/if}
      <nav class="rb-tabs" aria-label={tr('Разделы резервирования','Backup sections')}>{#each tabs as item}<button type="button" class:current={tab===item[0]} aria-pressed={tab===item[0]} disabled={busy} onclick={()=>chooseTab(item[0])}>{item[1]}</button>{/each}</nav>
      {#if tab==='tasks'}
        <div class="rb-head"><strong>{tr('Задания резервирования','Backup tasks')}</strong><button class="button primary" type="button" disabled={!canAct||!!activeRun||!configurable||!profiles.length} onclick={()=>openTask()}>{tr('Новое задание','New task')}</button></div>
        {#if !profiles.length}<p class="rb-muted">{tr('Сначала подключите хранилище.','Connect a storage repository first.')}</p><button class="button" type="button" onclick={()=>chooseTab('profiles')}>{tr('Хранилища','Storage')}</button>{/if}
        {#each tasks as t (t.id)}<div class="rb-panel"><div class="rb-head"><div><strong>{t.id}</strong><small>{modeLabel(t.mode)} · {t.profile} · {scheduleLabel(t.schedule)}</small></div><button class="button primary" type="button" disabled={!canAct||!!activeRun} onclick={()=>confirmAction({action:'start',task:t.id},tr('Запустить задание','Run task')+' '+t.id)}>{tr('Создать копию','Create backup')}</button></div><div class="rb-actions"><button class="button" type="button" disabled={!canAct||!!activeRun||!configurable} onclick={()=>openTask(t)}>{tr('Настроить','Configure')}</button><button class="button" type="button" disabled={!canAct||!!activeRun||!configurable} onclick={()=>retentionPreview(t)}>{tr('Политика хранения','Retention preview')}</button></div></div>{:else}<p class="rb-muted">{tr('Нет заданий.','No tasks yet.')}</p>{/each}
        {#if preview}<div class="rb-panel"><strong>{tr('Предварительный просмотр','Preview')} · {preview.id}</strong><p>{tr('Снимки не удалены. Для подтверждённого удаления используйте CLI RFS.','No snapshots have been removed. Use RFS CLI for confirmed removal.')}</p><pre>{preview.text||tr('Нет вывода','No output')}</pre><button class="button" type="button" onclick={()=>preview=null}>{tr('Закрыть','Close')}</button></div>{/if}
        {#if taskForm}<form class="rb-panel rb-form" method="post" novalidate onsubmit={e=>{e.preventDefault();void saveTask(e.currentTarget);}}><strong>{taskForm.editing?tr('Настройка задания','Edit task'):tr('Новое задание','New task')}</strong><div class="rb-grid"><label>{tr('Имя задания','Task ID')}<input class="rfu-control" name="id" bind:value={taskForm.id} disabled={taskForm.editing||busy} required pattern="[A-Za-z0-9][A-Za-z0-9_\-]{0,47}"/></label><label>{tr('Хранилище','Storage')}<select class="rfu-control" aria-label={tr('Хранилище','Storage')} name="profile" bind:value={taskForm.profile} required>{#each profiles as p}<option value={p.id}>{p.id}</option>{/each}</select></label><label>{tr('Что сохраняем','Backup scope')}<select class="rfu-control" aria-label={tr('Что сохраняем','Backup scope')} name="mode" bind:value={taskForm.mode}>{#each ['applications','files','config','system'] as mode}<option value={mode}>{modeLabel(mode)}</option>{/each}</select></label><label>{tr('Расписание','Schedule')}<select class="rfu-control" aria-label={tr('Расписание','Schedule')} name="schedule" bind:value={taskForm.schedule}>{#each ['manual','hourly','daily','weekly'] as schedule}<option value={schedule}>{scheduleLabel(schedule)}</option>{/each}</select></label></div>
        {#if taskForm.mode==='system'}<p class="rb-warning">{tr('Файловая копия корневого раздела и выбранных точек монтирования. Не образ диска и не атомарный снимок.','File-level copy of the root filesystem and selected mount points. Not a disk image or an atomic snapshot.')}</p>{/if}
        {#if taskForm.mode!=='config'}<label>{taskForm.mode==='system'?tr('Дополнительные точки монтирования, по одной на строку','Additional mount points, one per line'):tr('Абсолютные пути, по одному на строку','Absolute paths, one per line')}<textarea class="rfu-control" rows="3" name="paths" bind:value={taskForm.paths}></textarea></label>{/if}
        {#if taskForm.mode==='applications'}<button class="button" type="button" disabled={busy||!!activeRun} onclick={discover}>{tr('Найти приложения','Discover applications')}</button>{#each inventory as a}<div class="rb-line"><span>{a.id} · {a.paths.join(', ')}</span><button class="button" type="button" disabled={!a.paths.length} onclick={()=>useApp(a)}>{tr('Добавить пути','Add paths')}</button></div>{/each}<small>{tr('Обнаружение каталогов не гарантирует согласованность работающих приложений. Укажите базы отдельно.','Directory discovery does not guarantee application consistency. Specify databases separately.')}</small>{/if}
        <details><summary>{tr('Базы данных','Databases')}</summary><div class="rb-grid"><label>SQLite ({tr('пути','paths')})<textarea class="rfu-control" rows="2" name="sqlite" bind:value={taskForm.sqlite}></textarea></label><label>PostgreSQL ({tr('имена БД','database names')})<textarea class="rfu-control" rows="2" name="postgresql" bind:value={taskForm.postgresql}></textarea></label><label>MySQL / MariaDB ({tr('имена БД','database names')})<textarea class="rfu-control" rows="2" name="mysql" bind:value={taskForm.mysql}></textarea></label></div></details>
        <details><summary>{tr('Политика хранения','Retention policy')}</summary><div class="rb-grid">{#each retentionKeys as k}<label>{({last:tr('Последние','Last'),hourly:tr('Почасовые','Hourly'),daily:tr('Ежедневные','Daily'),weekly:tr('Еженедельные','Weekly'),monthly:tr('Ежемесячные','Monthly')})[k]}<input class="rfu-control" type="number" min={k==='last'?1:0} max="10000" step="1" required name={'retention-'+k} bind:value={taskForm.retention[k]}/></label>{/each}</div></details>
        <div class="rb-actions"><button class="button primary" type="submit" disabled={!canAct||!!activeRun} onclick={e=>{e.preventDefault();void saveTask(e.currentTarget.form);}}>{tr('Сохранить задание','Save task')}</button><button class="button" type="button" onclick={()=>taskForm=null}>{tr('Отмена','Cancel')}</button></div></form>{/if}
        {#if configurable&&scheduler}<div class="rb-panel"><div class="rb-head"><div><strong>{tr('Планировщик','Scheduler')}</strong><small>{scheduler.enabled&&scheduler.active?tr('Включён и активен','Enabled and active'):tr('Не активен','Not active')}</small></div><button class="button" type="button" disabled={!canAct||!!activeRun} onclick={()=>confirmAction({action:'scheduler-set',enabled:!(scheduler.enabled&&scheduler.active)},scheduler.enabled&&scheduler.active?tr('Отключить планировщик','Disable scheduler'):tr('Включить планировщик','Enable scheduler'))}>{scheduler.enabled&&scheduler.active?tr('Отключить','Disable'):tr('Включить','Enable')}</button></div><small>{tr('Расписание работает на сервере независимо от роутера.','The schedule runs on the server independently of the router.')}</small></div>{/if}
      {:else if tab==='profiles'}
        <div class="rb-head"><strong>{tr('Хранилища','Storage repositories')}</strong><button class="button primary" type="button" disabled={!canAct||!!activeRun||!configurable||!https} onclick={openProfile}>{tr('Подключить хранилище','Connect storage')}</button></div>
        {#if !https}<p class="rb-muted">{tr('Для ввода пароля нового хранилища откройте RouterForge через HTTPS. Существующими хранилищами можно управлять здесь.','Open RouterForge over HTTPS to enter a new repository password. Existing repositories can be managed here.')}</p>{/if}
        {#each profiles as p (p.id)}<div class="rb-panel"><div class="rb-head"><div><strong>{p.id} · {backendLabel(p)}</strong><small>{p.nas?`${p.nas.source} · ${p.nas.folder}`:p.repository}</small>{#if p.mount}<small>{p.mount}</small>{/if}</div><button class="button" type="button" disabled={!canAct||!!activeRun} onclick={()=>confirmAction({action:'check',profile:p.id},tr('Проверить хранилище','Check storage')+' '+p.id)}>{tr('Проверить','Check')}</button></div></div>{:else}<p class="rb-muted">{tr('Нет хранилищ.','No repositories.')}</p>{/each}
        {#if profileForm}<form class="rb-panel rb-form" method="post" autocomplete="off" novalidate onsubmit={e=>{e.preventDefault();void saveProfile(e.currentTarget);}}><strong>{tr('Подключение хранилища','Connect storage')}</strong><div class="rb-grid"><label>{tr('Имя хранилища','Repository ID')}<input class="rfu-control" required name="id" bind:value={profileForm.id} pattern="[A-Za-z0-9][A-Za-z0-9_\-]{0,47}"/></label><label>{tr('Тип','Backend')}<select class="rfu-control" aria-label={tr('Тип','Backend')} name="backend" bind:value={profileForm.backend}><option value="local">{tr('Локальное / смонтированный NAS','Local / mounted NAS')}</option>{#if caps?.nas_management===1}<option value="smb">SMB / CIFS</option><option value="nfs">NFS</option>{/if}<option value="sftp">SFTP</option><option value="s3">S3</option></select></label></div><label>{tr('Адрес репозитория','Repository address')}<input class="rfu-control" required name="repository" bind:value={profileForm.repository} placeholder={profileForm.backend==='s3'?'s3:https://storage.example/bucket':profileForm.backend==='sftp'?'sftp:storage:/repo':profileForm.backend==='smb'?'//nas/backups':profileForm.backend==='nfs'?'nas:/export/backups':'/srv/backups/repo'}/></label>{#if profileForm.backend==='local'}<label>{tr('Точка монтирования NAS (если используется)','NAS mount point (if used)')}<input class="rfu-control" name="mount" bind:value={profileForm.mount} placeholder="/mnt/nas"/></label><small>{tr('Каталог должен существовать на сервере. NAS должен быть смонтирован.','The directory must exist on the server. NAS must be mounted.')}</small>{:else if ['smb','nfs'].includes(profileForm.backend)}<label>{tr('Каталог репозитория внутри NAS','Repository directory within NAS')}<input class="rfu-control" required name="mount" bind:value={profileForm.mount} placeholder="routerforge-backups"/></label>{#if caps?.nas_tools?.[profileForm.backend]===false}<p class="rb-warning">{tr('Установите поддержку SMB / NFS через меню RFS → Резервное копирование.','Install SMB / NFS support in RFS → Backup Center.')}</p>{/if}{#if profileForm.backend==='smb'}<div class="rb-grid"><label>{tr('Пользователь SMB','SMB username')}<input class="rfu-control" required autocomplete="off" name="nasUsername" bind:value={profileForm.nasUsername}/></label><label>{tr('Пароль SMB','SMB password')}<input class="rfu-control" type="password" required autocomplete="new-password" name="nasPassword" bind:value={profileForm.nasPassword}/></label><label>{tr('Домен SMB (необязательно)','SMB domain (optional)')}<input class="rfu-control" name="nasDomain" bind:value={profileForm.nasDomain}/></label></div>{/if}<small>{tr('RouterForge Server подключает NAS самостоятельно. Для нового репозитория можно создать каталог. SMB 3.0 или NFS 4; не требуется изменение fstab.','RouterForge Server mounts the NAS itself. A directory can be created for a new repository. SMB 3.0 or NFS 4; no fstab modification.')}</small>{:else if profileForm.backend==='sftp'}<small>{tr('Используется заранее настроенный SSH alias с ключом и проверенным known_hosts на сервере.','Use a preconfigured SSH alias with key and verified known_hosts on the server.')}</small>{:else}<div class="rb-grid"><label>Access key<input class="rfu-control" required name="key" bind:value={profileForm.key}/></label><label>Secret key<input class="rfu-control" type="password" required name="secret" bind:value={profileForm.secret}/></label><label>Session token<input class="rfu-control" type="password" name="token" bind:value={profileForm.token}/></label><label>Region<input class="rfu-control" name="region" bind:value={profileForm.region}/></label></div>{/if}<div class="rb-grid"><label>{tr('Пароль Restic','Restic password')}<input class="rfu-control" type="password" required autocomplete="new-password" name="password" bind:value={profileForm.password}/></label><label>{tr('Повтор пароля','Repeat password')}<input class="rfu-control" type="password" required autocomplete="new-password" name="repeat" bind:value={profileForm.repeat}/></label></div><label class="rb-check"><input type="checkbox" name="initialize" bind:checked={profileForm.initialize}/>{tr('Инициализировать новый пустой репозиторий (иначе подключить существующий)','Initialize a new empty repository (otherwise attach existing)')}</label><small>{tr('Сохраните пароль отдельно: он необходим для восстановления при потере сервера.','Keep the password separately: it is required to recover after server loss.')}</small><div class="rb-actions"><button class="button primary" type="submit" disabled={!canAct||!!activeRun} onclick={e=>{e.preventDefault();void saveProfile(e.currentTarget.form);}}>{tr('Подключить','Connect')}</button><button class="button" type="button" onclick={()=>profileForm=null}>{tr('Отмена','Cancel')}</button></div></form>{/if}
      {:else if tab==='snapshots'}
        <div class="rb-head"><label>{tr('Хранилище','Storage')} <select class="rfu-control" aria-label={tr('Хранилище','Storage')} value={selected} disabled={busy||!!activeRun} onchange={e=>chooseProfile(e.currentTarget.value)}>{#each profiles as p}<option value={p.id}>{p.id}</option>{/each}</select></label><button class="button" type="button" disabled={!canAct||!selected||!!activeRun} onclick={()=>transaction(loadSnapshots)}>{tr('Загрузить снимки','Load snapshots')}</button></div><p class="rb-muted">{tr('Восстановление выполняется в новый закрытый каталог на сервере, не поверх работающей ОС.','Restore extracts to a new private directory on the server, not over the running OS.')}</p>
        {#each snapshots as s (s.id)}<div class="rb-panel"><div class="rb-head"><div><strong>{date(s.time)}</strong><small>{s.hostname||'—'} · {s.id.slice(0,12)}</small><small>{s.paths.join(', ')}</small></div><button class="button" type="button" disabled={!canAct||!!activeRun} onclick={()=>confirmAction({action:'restore',profile:selected,snapshot:s.id},tr('Извлечь снимок в отдельный каталог','Extract snapshot to a separate directory')+' '+s.id.slice(0,12))}>{tr('Восстановить','Restore')}</button>{#if portableAvailable}<button class="button" type="button" disabled={busy||uncertain||!!activeRun||!https||!caps.portable_ready} onclick={()=>openPortable(s)}>{tr('Создать RFF','Create RFF')}</button>{/if}</div></div>{:else}<p class="rb-muted">{tr('Нет загруженных снимков.','No snapshots loaded.')}</p>{/each}
      {:else if tab==='portable'}
        <div class="rb-head"><strong>{tr('Переносимые архивы','Portable archives')}</strong><div class="rb-actions"><button class="button" type="button" disabled={busy} onclick={()=>transaction(loadPortable)}>{tr('Обновить','Refresh')}</button><button class="button primary" type="button" disabled={busy||uncertain||!!activeRun||!https||!caps.portable_ready} onclick={()=>openPortable()}>{tr('Импортировать RFF','Import RFF')}</button></div></div>
        <label>{tr('Хранилище архивов','Archive storage')} <select class="rfu-control" aria-label={tr('Хранилище архивов','Archive storage')} value={portableStorage} disabled={busy} onchange={e=>choosePortableStorage(e.currentTarget.value)}>{#each portableStores as store}<option value={store.id}>{store.label}</option>{/each}</select></label>
        {#if !https}<p class="rb-warning">{tr('Для переноса архивов необходим HTTPS-доступ к RouterForge.','Archive transfers require HTTPS access to RouterForge.')}</p>{/if}
        {#if !caps.portable_ready}<p class="rb-warning">{tr('Установите зависимости в RFS → Резервное копирование → Restic.','Install dependencies in RFS → Backup Center → Restic.')}</p>{/if}
        {#each portable as item (item.id)}<div class="rb-panel"><div class="rb-head"><div><strong>{date(item.snapshot.time)} · RFF V2</strong><small>{bytes(item.bytes)} · {item.format.profile} · {item.format.encrypted?'AES-256-GCM':'SHA256'}</small><small>{item.id}</small></div><button class="button" type="button" disabled={busy||!https} onclick={()=>savePortable(item)}>{tr('Скачать на компьютер','Download to computer')}</button></div></div>{:else}<p class="rb-muted">{tr('Нет архивов. Создайте RFF из снимка или импортируйте файл.','No archives. Create an RFF from a snapshot or import a file.')}</p>{/each}
      {:else}
        <div class="rb-head"><strong>{tr('История операций','Operation history')}</strong><button class="button" type="button" disabled={busy} onclick={()=>transaction(s=>loadRuns(s))}>{tr('Обновить операции','Refresh operations')}</button></div>
        {#each runs as r (r.id)}<div class="rb-panel"><div class="rb-head"><div><strong>{operationLabel(r.operation)} · {r.task?.id||r.profile}</strong><small>{date(r.created)} · {r.id.slice(0,8)}</small></div><span class:rb-good={r.state==='success'} class:rb-warning={['failed','interrupted'].includes(r.state)}>{stateLabel(r.state)}</span></div><div class="rb-actions"><button class="button" type="button" disabled={busy} onclick={()=>inspectRun(r)}>{tr('Сведения','Details')}</button>{#if activeStates.includes(r.state)}<button class="button" type="button" disabled={!canAct} onclick={()=>confirmAction({action:'cancel',id:r.id},tr('Отменить операцию','Cancel operation')+' '+r.id.slice(0,8))}>{tr('Отменить','Cancel')}</button>{/if}</div></div>{:else}<p class="rb-muted">{tr('Нет операций.','No operations.')}</p>{/each}
        {#if runDetail}<div class="rb-panel"><div class="rb-head"><strong>{tr('Сведения об операции','Operation details')} · {runDetail.id.slice(0,8)}</strong><span>{stateLabel(runDetail.state)}</span></div>{#if runDetail.progress}<small>{bytes(runDetail.progress.bytes_done)} / {bytes(runDetail.progress.total_bytes)} · {runDetail.progress.files_done??'—'} / {runDetail.progress.total_files??'—'}</small>{/if}{#if runDetail.result_snapshot}<small>{tr('Снимок','Snapshot')}: {runDetail.result_snapshot}</small>{/if}{#if runDetail.result_archive}<small>RFF: {runDetail.result_archive} · {runDetail.storage}</small>{/if}{#if runDetail.result_target}<small>{tr('Восстановлено в','Restored to')}: {runDetail.result_target}</small>{/if}{#if runDetail.error}<p class="rb-warning">{runDetail.error}</p>{/if}<details><summary>{tr('Журнал','Log')}</summary><pre>{runDetail.log_tail||'—'}</pre></details></div>{/if}
      {/if}
    {/if}
  {/if}
</section>
<style>
  .rf-remote-backup{display:grid;gap:12px;min-width:0;max-width:100%;padding:12px;overflow-wrap:anywhere;color:var(--rf-text,inherit)}
  .rb-head,.rb-actions,.rb-line{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;min-width:0}.rb-head>div:first-child{min-width:0}.rb-head h3{margin:0 0 4px}.rb-head small,.rb-panel small{display:block;color:var(--rf-muted,var(--rf-d2-muted));font-size:.8rem;margin-top:3px}.rb-actions{justify-content:flex-start}.rb-stats,.rb-grid{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:8px}.rb-grid{grid-template-columns:repeat(2,minmax(0,1fr))}.rb-stats>div,.rb-panel{border:1px solid var(--rf-border,var(--rf-d2-border));border-radius:var(--rf-radius-card,10px);padding:12px;background:var(--rf-surface,var(--rf-panel,transparent));min-width:0}.rb-stats strong{display:block;font-size:1.35rem;margin-top:4px}.rb-stats small,.rb-muted,.rb-form label{color:var(--rf-muted,var(--rf-d2-muted))}.rb-panel{display:grid;gap:8px}.rb-tabs{display:flex;gap:4px;flex-wrap:wrap;border-bottom:1px solid var(--rf-border,var(--rf-d2-border))}.rb-tabs button{font:inherit;color:inherit;background:transparent;border:0;border-bottom:2px solid transparent;padding:8px;cursor:pointer}.rb-tabs button.current{border-bottom-color:var(--rf-accent);color:var(--rf-accent)}.rb-tabs button:disabled{opacity:.5}.rb-warning{color:var(--warn,var(--rf-muted))}.rb-good{color:var(--good,var(--rf-success))}.rb-confirm{border-color:var(--rf-accent)}.rb-form label{display:grid;gap:4px;font-size:.85rem;min-width:0}.rb-form label.rb-check{display:flex;align-items:center;gap:8px}.rb-form input:not([type=checkbox]),.rb-form textarea,.rb-form select{min-width:0;width:100%;max-width:100%;box-sizing:border-box}.rb-form textarea{resize:vertical}.rb-form details>div{margin-top:8px}.rb-panel pre{white-space:pre-wrap;overflow-wrap:anywhere;max-height:240px;overflow:auto;max-width:100%;margin:0;font-size:.78rem}.rb-panel progress{width:100%;accent-color:var(--rf-accent)}.rb-line{padding:5px 0;border-bottom:1px solid var(--rf-border,var(--rf-d2-border))}.rb-line span{min-width:0;flex:1}.rb-panel p{margin:0}.rb-panel summary{cursor:pointer}.rb-head select{max-width:100%}
  @media(max-width:600px){.rb-grid{grid-template-columns:minmax(0,1fr)}.rb-stats{grid-template-columns:repeat(3,minmax(0,1fr))}.rf-remote-backup{padding:8px}.rb-stats>div{padding:8px}.rb-stats small{font-size:.72rem}.rb-panel{padding:9px}}
</style>
