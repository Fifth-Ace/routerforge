<script>
  import { onMount } from 'svelte';
  import SettingsDialog from '$lib/components/SettingsDialog.svelte';
  import ServerResourceChart from '$lib/components/ServerResourceChart.svelte';
  import SSHHostTrust from '$lib/components/SSHHostTrust.svelte';
  import SSHCredential from '$lib/components/SSHCredential.svelte';
  import ConnectionCheck from '$lib/components/ConnectionCheck.svelte';
  import RemoteTerminal from './RemoteTerminal.svelte';
  import RemoteFiles from './RemoteFiles.svelte';
  import RemoteProxy from './RemoteProxy.svelte';
  import RemoteSoftware from './RemoteSoftware.svelte';
  import RemoteBackup from './RemoteBackup.svelte';
  import ServerTransfer from './ServerTransfer.svelte';
  import { metricValues, latestMetrics, preferredInterface, historySeries, serverAvailability, evidenceFresh, chartWindow, chartCeiling } from '$lib/server-dashboard.js';
  import { settings } from '$lib/stores/settings.js';
  import { authState, markUnauthorized } from '$lib/stores/auth.js';
  let locale = 'ru', busy = false, state = 'loading', data = null, health = null, query = '', controller;
  let historyMinutes = 0, clockNow=Date.now();
  let settingsOpen = false, selectedId = '', detailTab = 'overview', interfaces = {}, checksError = false, checkSequence = 0;
  let credentialEditor = null, credentialToken = '', credentialBusy = false, dialogOpener = null;
  let localAccessAllowed = false, localHTTPAllowed = false;
  let manualResults={}, manualBusyId='', manualController, sshSignals={};
  let terminalId='', terminalState='closed', filesId='', proxyId='', softwareId='', backupId='', transferOpen=false, workspaceTabs={}, workspaceExpanded='';
  let softwareSummaries={},softwareSummaryGeneration;
  $: if(!secureCredentialUI||softwareSummaryGeneration!==data?.generation){softwareSummaryGeneration=data?.generation;softwareSummaries={};}
  $: softwareOverview=(data?.devices||[]).flatMap(d=>d.connections.filter(c=>toolAllowed(d,c,secureCredentialUI,manualResults[c.id])&&softwareSummaries[c.id]).map(c=>({id:c.id,deviceId:d.id,deviceName:d.name,...softwareSummaries[c.id]})));
  function rememberSoftware(deviceId,id,next){if(secureCredentialUI&&data?.devices.some(d=>d.id===deviceId&&d.connections.some(c=>c.id===id))&&next&&typeof next.scannedAt==='string'&&Array.isArray(next.updates))softwareSummaries={...softwareSummaries,[id]:next};}
  $: if(workspaceExpanded&&![terminalId,filesId,proxyId,softwareId,backupId].some(Boolean))workspaceExpanded='';
  $: secureCredentialUI = typeof window !== 'undefined' && $authState.ready && $authState.authenticated && ((localAccessAllowed && !$authState.required) || (window.location.protocol === 'https:' && $authState.required && $authState.user === 'root'));
  $: if(!secureCredentialUI) credentialToken='';
  let service = null, checks = [], limited = false, issue = '', notice = '', editor = null, revision = null;
  $: locale = $settings.locale === 'en' ? 'en' : 'ru';
  let noticeTimer;
  $: if(typeof window!=='undefined') scheduleNotice(notice);
  function scheduleNotice(text){clearTimeout(noticeTimer);if(text)noticeTimer=setTimeout(()=>{if(notice===text)notice='';},5000);}
  let tr;
  $: tr = locale === 'en' ? (ru,en)=>en : (ru,en)=>ru;
  const base = '/api/modules/server-manager', foundation = '/api/platform/foundation';
  const names = {linux:['Linux / VPS','Linux / VPS'],router:['Роутер','Router'],nas:['NAS','NAS'],web:['Веб-сервис','Web service'],other:['Другое','Other']};
  const clone = x=>JSON.parse(JSON.stringify(x));
  const protocols = ['icmp','tcp','http','https','ssh'];
  const adapters = ['http','https','3xui','lucx','routerforge','rfs-api'];
  const protocolAdapter = p=>p==='ssh'?'ssh-linux':p==='http'||p==='https'?'http':p;
  $: filtered = (data?.devices || []).filter(d=>`${d.name} ${d.kind} ${d.tags.join(' ')}`.toLowerCase().includes(query.trim().toLowerCase()));
  $: byConnection = Object.fromEntries(checks.map(c=>[c.connectionId,c.history]));
  $: freshness=Object.fromEntries(checks.map(c=>[c.connectionId,c.freshUntil]));
  $: deviceStates = Object.fromEntries((data?.devices || []).map(d=>[d.id,serverAvailability(d,byConnection,!!health?.polling_enabled,checksError,manualResults,freshness,clockNow)]));
  $: counts = Object.values(deviceStates).reduce((a,x)=>({...a,[x]:(a[x]||0)+1}),{});
  function statusLabel(s){return ({online:tr('Доступен','Online'),mixed:tr('Частично доступен','Mixed'),offline:tr('Недоступен','Offline'),attention:tr('Требует внимания','Needs attention'),paused:tr('Опрос выключен','Polling off'),unknown:tr('Нет данных','No data')})[s]||'—';}
  function adapterLabel(id){return ({'rfs-api':'RFS API','ssh-linux':'SSH',http:'HTTP(S)',https:'HTTPS',lucx:'LucX-UI','3xui':'3x-ui',routerforge:'RouterForge',icmp:'ICMP',tcp:'TCP'})[id]||id;}
  function numberPercent(x){return x==null?'—':x.toFixed(1)+'%';}
  function openDevice(id){closeRemoteViews();selectedId=id;detailTab='overview';settingsOpen=false;}
  function closeDevice(){closeRemoteViews();manualController?.abort();selectedId='';detailTab='overview';}
  function closeTerminal(){terminalId='';terminalState='closed';}
  function closeFiles(){filesId='';}
  function closeProxy(){proxyId='';}
  function closeSoftware(){softwareId='';}
  function closeBackup(){backupId='';}
  function closeRemoteViews(){closeTerminal();closeFiles();closeProxy();closeSoftware();closeBackup();transferOpen=false;workspaceTabs={};workspaceExpanded='';}
  function selectWorkspaceTool(id,tool){workspaceTabs={...workspaceTabs,[id]:tool};}
  function apiAllowed(d,c,secure){return !!(secure&&d.enabled&&c?.enabled&&c.adapterId==='rfs-api'&&c.managementConfigured);}
  function openWorkspaceTool(tool,d,c){
    if(busy||editor||credentialEditor||credentialBusy||!c)return;
    if(c.adapterId==='rfs-api'&&!apiAllowed(d,c,secureCredentialUI)){if(secureCredentialUI)void openCredential(c,true);return;}
    if(!toolAllowed(d,c,secureCredentialUI,manualResults[c?.id]))return;
    const current=tool==='terminal'?terminalId:tool==='files'?filesId:tool==='proxy'?proxyId:tool==='software'?softwareId:backupId;
    if(current&&current!==c.id){selectWorkspaceTool(d.id,tool);return;}
    if(!current){if(tool==='terminal')openTerminal(d,c);else if(tool==='files')openFiles(d,c);else if(tool==='proxy')proxyId=c.id;else if(tool==='software')softwareId=c.id;else if(tool==='backup')backupId=c.id;else return;}
    selectWorkspaceTool(d.id,tool);
  }
  function openTransfer(){if(!secureCredentialUI||busy||editor||credentialEditor||credentialBusy)return;closeRemoteViews();settingsOpen=false;transferOpen=true;}
  function closeTransfer(){transferOpen=false;}
  async function transferChanged(){transferOpen=false;await refresh();notice=tr('Каталог перенесён. Новые записи выключены.','Catalogue imported. New entries are disabled.');}
  function toolAllowed(d,c,secure,manual){return c?.adapterId==='rfs-api'?apiAllowed(d,c,secure):terminalAllowed(d,c,secure,manual);}
  function openFiles(d,c){if(!toolAllowed(d,c,secureCredentialUI,manualResults[c?.id]))return;filesId=c.id;}
  function sessionEvidence(id,source){manualResults={...manualResults,[id]:{status:'up',at:new Date().toISOString(),source,resolution:'ok',tcp:'ok',trust:'match',credentials:'stored',authentication:'ok'}};}
  function filesChanged(id,state,native=false){if(filesId===id&&state==='connected'&&!native)sessionEvidence(id,'sftp');}
  function terminalAllowed(d,c,secure,manual){return !!(secure&&d.enabled&&c?.enabled&&c.protocol==='ssh'&&c.adapterId==='ssh-linux'&&['trusted','match'].includes(manual?.trust||c.sshTrust)&&(manual?.credentials||c.sshProfile)==='stored');}
  function openTerminal(d,c){if(!toolAllowed(d,c,secureCredentialUI,manualResults[c?.id]))return;terminalState='loading';terminalId=c.id;}
  function terminalChanged(id,state,native=false){if(terminalId===id){terminalState=state;if(state==='connected'&&!native)sessionEvidence(id,'terminal');}}
  function gaugeColor(value){return value==null?'#9099a5':value>=90?'#e56b67':value>=75?'#e6a14b':'#42bc88';}
  function uptime(m){return m?.uptimeSec==null?'—':Math.floor(m.uptimeSec/86400)+' '+tr('д.','d')+' '+Math.floor(m.uptimeSec%86400/3600)+' '+tr('ч.','h');}
  $: selectedDevice = data?.devices.find(d=>d.id===selectedId);
  $: visibleDevices = selectedDevice ? [selectedDevice] : filtered;
  function setInterface(id,v){interfaces={...interfaces,[id]:v};}
  function uuid(){const bytes=crypto.getRandomValues(new Uint8Array(16));bytes[6]=(bytes[6]&15)|64;bytes[8]=(bytes[8]&63)|128;const h=Array.from(bytes,b=>b.toString(16).padStart(2,'0')).join('');return `${h.slice(0,8)}-${h.slice(8,12)}-${h.slice(12,16)}-${h.slice(16,20)}-${h.slice(20)}`;}
  async function req(path, opts={}){
    const r=await fetch(path,{cache:'no-store',credentials:'same-origin',...opts});
    if(r.status===401){markUnauthorized();throw Error('AUTH_REQUIRED');}
    const body=await r.json();if(!r.ok)throw Error(body.error||`HTTP_${r.status}`);return body;
  }
  function invalidateManual(id){const next={...manualResults};delete next[id];manualResults=next;const snaps={...softwareSummaries};delete snaps[id];softwareSummaries=snaps;}
  function updateSSH(id,kind,next,action){
    if(action==='trust'||action==='forget'||action==='save'||action==='remove'||next.state==='changed'||next.state==='binding-changed'){invalidateManual(id);if(terminalId===id)closeTerminal();if(filesId===id)closeFiles();if(proxyId===id)closeProxy();if(softwareId===id)closeSoftware();if(backupId===id)closeBackup();}
    if(data){data={...data,devices:data.devices.map(d=>({...d,connections:d.connections.map(c=>c.id!==id?c:{...c,...(kind==='trust'?{sshTrust:next.state,...(action==='forget'&&c.sshProfile==='stored'?{sshProfile:'binding-changed'}:{})}:{sshProfile:['empty','removed','trust-required'].includes(next.state)?'missing':next.state})})}))};}
    if(kind==='trust'&&action==='trust'&&next.state==='match')sshSignals={...sshSignals,[id]:(sshSignals[id]||0)+1};
  }
  async function manualCheck(rows){
    if(busy||editor||credentialEditor||credentialBusy||!secureCredentialUI||!health?.manual_checks)return;
    busy=true;const c=new AbortController();manualController=c;
    try{
      const cat=await req(foundation+'/catalog',{signal:c.signal});
      if(cat.current.generation!==undefined&&cat.current.generation!==data?.generation)throw Error('CATALOG_CHANGED');
      for(const row of rows.filter(x=>x.enabled)){
        if(c.signal.aborted)break;
        manualBusyId=row.id;let result;
        const single=new AbortController();const abort=()=>single.abort();c.signal.addEventListener('abort',abort,{once:true});const timer=setTimeout(abort,10000);
        try{result=await req(base+'/manual-check',{method:'POST',signal:single.signal,headers:{'Content-Type':'application/json'},body:JSON.stringify({connectionId:row.id,etag:cat.current.etag,confirm:row.id})});
          if(typeof result.status!=='string'||typeof result.at!=='string'||!Number.isFinite(result.latencyMs))throw Error('CHECK_CONTRACT');
        }catch(e){result={status:'attention',at:new Date().toISOString(),latencyMs:0,error:single.signal.aborted?'SSH_TIMEOUT':e.message};}
        finally{clearTimeout(timer);c.signal.removeEventListener('abort',abort);}
        if(!c.signal.aborted)manualResults={...manualResults,[row.id]:result};
      }
    }catch(e){if(!c.signal.aborted)issue=e.message;}finally{if(manualController===c){manualBusyId='';busy=false;manualController=null;}}
  }
  async function loadChecks(signal){
    if(!health?.monitoring||!health.polling_enabled){checks=[];checksError=false;return;}
    const ticket=++checkSequence;const generation=data?.generation;
    const c=await req(base+'/checks',{signal});
    if(ticket!==checkSequence||generation!==data?.generation||signal?.aborted)return;
    if(c.schemaVersion!==1||!Array.isArray(c.checks)||!c.checks.every(x=>typeof x.connectionId==='string'&&Array.isArray(x.history)))throw Error('CHECK_CONTRACT');
    if(c.generation!==data?.generation){checks=[];return;}
    checks=c.checks;limited=!!c.limited;checksError=false;
  }
  async function refresh(){
    if(busy)return;
    closeRemoteViews();busy=true;++checkSequence;manualResults={};sshSignals={};state='loading';data=null;health=null;checks=[];limited=false;checksError=false;localAccessAllowed=false;localHTTPAllowed=false;
    const c = new AbortController();controller=c;
    const timeout=setTimeout(()=>c.abort(),12000);
    let ready=false;
    try{
      try{const catalog=await req('/api/catalog',{signal:c.signal});if(!Array.isArray(catalog.modules))throw Error('CATALOG_CONTRACT');service=catalog.modules.find(x=>x.id==='server-manager')||{installed:false};}catch{service=null;}
      const h=await req(base+'/health',{signal:c.signal});
      if(h.id!=='server-manager'||h.api_version!==1||h.mode!=='catalog-read-only')throw Error('HEALTH_CONTRACT');
      ready=true;health=h;
      if(typeof window!=='undefined'){
        try{const access=await req(base+'/local-access',{signal:c.signal});localAccessAllowed=access.local_access===true;localHTTPAllowed=access.local_http===true && window.location.protocol==='http:';}catch{localAccessAllowed=false;localHTTPAllowed=false;}
      }
      const d=await req(base+'/devices',{signal:c.signal});
      if(d.schemaVersion!==1||!Array.isArray(d.devices)||!d.devices.every(x=>typeof x.name==='string'&&Array.isArray(x.tags)&&Array.isArray(x.connections)))throw Error('CATALOG_CONTRACT');
      data=d;state='ready';if(selectedId&&!d.devices.some(row=>row.id===selectedId))closeDevice();
      try{await loadChecks(c.signal);}catch{checksError=true;issue=tr('Не удалось прочитать результаты мониторинга.','Unable to read monitoring results.');}
    }catch{state=ready?'catalog-error':'unavailable';}
    finally{clearTimeout(timeout);busy=false;}
  }
  async function lifecycle(action){
    if(busy||!service?.installed||!service.lifecycle_managed)return;
    if(!confirm(action==='monitoring-on'?tr('Включить сетевой опрос всех разрешённых проверок общего каталога?','Enable network polling of all opted-in checks in the shared catalogue?'):tr('Подтвердить действие со службой: ','Confirm service action: ')+action))return;
    busy=true;issue='';notice='';
    try{const r=await req('/api/apps/modules/lifecycle',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:'server-manager',action,confirm_id:'server-manager'})});if(r.ok!==true)throw Error('LIFECYCLE_FAILED');notice=tr('Действие выполнено.','Action completed.');}catch(e){issue=e.message;}finally{busy=false;await refresh();}
  }
  async function openEditor(kind,deviceId='',connectionId=''){
    if(busy||editor||credentialEditor||credentialBusy)return;dialogOpener=document.activeElement;busy=true;issue='';notice='';
    try{
      revision=await req(foundation+'/catalog');const cat=revision.current.catalog;
      if(!Array.isArray(cat.devices)||!Array.isArray(cat.connections)||!Array.isArray(cat.checkPolicies)||!Array.isArray(cat.policyObjects))throw Error('CATALOG_CONTRACT');
      const d=cat.devices.find(x=>x.id===deviceId);
      if(deviceId&&!d)throw Error('DEVICE_NOT_FOUND');
      if(kind==='wizard'){const id=uuid(),connectionId=uuid();editor={kind,device:{id,name:'',kind:'linux',tags:[],enabled:true,revision:1},tags:'',withConnection:true,connection:{id:connectionId,deviceId:id,protocol:'https',adapterId:'rfs-api',transport:'direct',endpoints:[{id:uuid(),scope:'external',scheme:'https',host:'',port:2233,priority:0,trustProfileRef:null}],credentialRef:null,enabled:true,purpose:'monitor',timeoutMs:5000},policy:{connectionId,intervalSec:30,timeoutMs:3000,maxRetries:0,backoffSec:30,enabled:false}};}
      if(kind==='device')editor={kind,device:d?clone(d):{id:uuid(),name:'',kind:'linux',tags:[],enabled:true,revision:1},tags:d?d.tags.join(', '):''};
      if(kind==='connection'){
        const c=cat.connections.find(x=>x.id===connectionId&&x.deviceId===deviceId);
        if(connectionId&&!c)throw Error('CONNECTION_NOT_FOUND');
        if(c&&(c.endpoints.length!==1||!(c.purpose==='monitor'&&['icmp','tcp','http','https'].includes(c.protocol)||c.purpose==='terminal'&&c.protocol==='ssh'&&c.adapterId==='ssh-linux')||!protocols.includes(c.protocol)||c.credentialRef!==null||c.endpoints[0].trustProfileRef!==null))throw Error(tr('Сложное подключение редактируется в общем каталоге.','Edit this complex connection in the shared catalogue.'));
        const p=c?cat.checkPolicies.find(x=>x.connectionId===c.id):null;
        editor={kind,deviceId,connection:c?clone(c):{id:uuid(),deviceId,protocol:'https',adapterId:'http',transport:'direct',endpoints:[{id:uuid(),scope:'external',scheme:'https',host:'',port:443,priority:0,trustProfileRef:null}],credentialRef:null,enabled:true,purpose:'monitor',timeoutMs:5000},policy:p?clone(p):{connectionId:c?.id||'',intervalSec:60,timeoutMs:3000,maxRetries:0,backoffSec:30,enabled:false}};
      }
      if(kind==='delete-device'||kind==='delete-connection')editor={kind,deviceId,connectionId,name:d?.name||''};
    }catch(e){issue=e.message;editor=null;revision=null;}finally{busy=false;}
  }
  function cancelEdit(){editor=null;revision=null;issue='';}
  function changeProtocol(){
    const c=editor.connection,ep=c.endpoints[0];c.adapterId=protocolAdapter(c.protocol);ep.scheme=c.protocol;c.purpose=c.protocol==='ssh'?'terminal':'monitor';
    if(c.protocol==='icmp')delete ep.port;else ep.port=c.protocol==='ssh'?22:c.protocol==='http'?80:443;
    if(!['http','https'].includes(c.protocol)){c.transport='direct';delete ep.publicPath;}
    if(c.protocol==='ssh')editor.policy.enabled=false;
    editor={...editor};
  }
  async function saveEditor(){
    if(busy||!editor||!revision)return;busy=true;issue='';notice='';let bindAfter='';
    try{
      const draft=clone(revision.current.catalog), e=editor;
      const replace=(rows,item,key='id')=>rows.some(x=>x[key]===item[key])?rows.map(x=>x[key]===item[key]?item:x):[...rows,item];
      const savePolicy=(c,p)=>c.protocol==='ssh'?draft.checkPolicies.filter(x=>x.connectionId!==c.id):replace(draft.checkPolicies,{...p,connectionId:c.id},'connectionId');
      if(e.kind==='device'||e.kind==='wizard'){
        const d=clone(e.device);d.name=d.name.trim();d.tags=e.tags.split(',').map(t=>t.trim()).filter(Boolean);draft.devices=replace(draft.devices,d);
        if(e.kind==='wizard'&&e.withConnection){const c=clone(e.connection);c.endpoints[0].host=c.endpoints[0].host.trim();draft.connections=replace(draft.connections,c);draft.checkPolicies=savePolicy(c,e.policy);}
      }else if(e.kind==='connection'){
        const c=clone(e.connection);c.endpoints[0].host=c.endpoints[0].host.trim();const p={...e.policy,connectionId:c.id};draft.connections=replace(draft.connections,c);draft.checkPolicies=savePolicy(c,p);
      }else if(e.kind==='delete-device'){
        if(draft.policyObjects.some(g=>g.members.some(m=>m.kind==='device'&&m.value===e.deviceId)))throw Error(tr('Устройство используется в группе политик. Сначала удалите ссылку.','Device is referenced by a policy group. Remove the reference first.'));
        const ids=new Set(draft.connections.filter(c=>c.deviceId===e.deviceId).map(c=>c.id));draft.connections=draft.connections.filter(c=>!ids.has(c.id));draft.checkPolicies=draft.checkPolicies.filter(p=>!ids.has(p.connectionId));draft.devices=draft.devices.filter(d=>d.id!==e.deviceId);
      }else{
        draft.connections=draft.connections.filter(c=>!(c.id===e.connectionId&&c.deviceId===e.deviceId));draft.checkPolicies=draft.checkPolicies.filter(p=>p.connectionId!==e.connectionId);
      }
      const headers={'Content-Type':'application/json','X-RF-Foundation':'1','If-Match':`"${revision.current.etag}"`};
      const body=JSON.stringify(draft);const p=await req(foundation+'/preview',{method:'POST',headers,body});
      if(!p.candidate?.etag)throw Error('PREVIEW_CONTRACT');
      if(!confirm(tr('Сохранить проверенный каталог? Активные сетевые правила не изменяются. Включённые проверки будут опрашивать заданные адреса.','Save the validated catalogue? Active network rules are unchanged. Enabled checks will poll configured addresses.')))return;
      await req(foundation+'/save',{method:'POST',headers:{...headers,'X-RF-Confirm':'SAVE_DRAFT','X-RF-Preview':p.candidate.etag},body});if(e.kind==='wizard'&&e.withConnection&&e.connection.adapterId==='rfs-api')bindAfter=e.connection.id;editor=null;revision=null;notice=tr('Каталог сохранён.','Catalogue saved.');
    }catch(e){issue=e.message;}finally{busy=false;if(!editor){await refresh();if(bindAfter){const d=data?.devices.find(d=>d.connections.some(c=>c.id===bindAfter));const c=d?.connections.find(c=>c.id===bindAfter);if(c){openDevice(d.id);detailTab='connections';await openCredential(c);}}}}
  }
  async function openCredential(c,management=false){
    if (busy || editor || credentialEditor || credentialBusy) return;
    dialogOpener=document.activeElement;credentialBusy=true;issue='';notice='';credentialToken='';
    try {
      const r=await req(foundation+'/catalog');
      const row=r.current.catalog.connections.find(x=>x.id===c.id);
      if (!row || row.adapterId!=='rfs-api' || row.protocol!=='https' || row.endpoints.length!==1 || row.credentialRef!==null || row.endpoints[0].trustProfileRef!==null || !['','/','/api'].includes(row.endpoints[0].publicPath||'')) throw Error(tr('Нужно простое HTTPS-подключение RFS.','A simple RFS HTTPS connection is required.'));
      credentialEditor={id:c.id,etag:r.current.etag,host:row.endpoints[0].host,port:row.endpoints[0].port,configured:management?!!c.managementConfigured:!!c.credentialConfigured,management};
    }catch(e){issue=e.message;}finally{credentialBusy=false;}
  }
  function closeCredential(){credentialToken='';credentialEditor=null;issue='';}
  async function saveCredential(action){
    if (!credentialEditor || credentialBusy || !secureCredentialUI) return;
    if(action==='save'&&!/^[A-Za-z0-9_-]{43}$/.test(credentialToken)){issue=tr('Неверный формат токена RFS.','Invalid RFS token format.');return;}
    if(!confirm(tr('Подтвердить изменение токена для ','Confirm token change for ')+credentialEditor.host+':'+credentialEditor.port+'?'))return;
    const e=credentialEditor;credentialBusy=true;issue='';
    try{
      const r=await req(base+(e.management?'/management-credential':'/rfs-credential'),{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({connectionId:e.id,etag:e.etag,confirm:e.id,action,token:action==='save'?credentialToken:''})});
      if(r.ok!==true)throw Error('RFS_CREDENTIAL_NOT_CONFIRMED');
      closeCredential();notice=tr('Токен изменён.','Token changed.');if(e.management){if(terminalId===e.id)closeTerminal();if(filesId===e.id)closeFiles();if(proxyId===e.id)closeProxy();if(softwareId===e.id)closeSoftware();if(backupId===e.id)closeBackup();}
      const next=await req(base+'/devices');if(next.schemaVersion!==1||!Array.isArray(next.devices))throw Error('CATALOG_CONTRACT');data=next;
    }catch(e){issue=e.message;credentialToken='';}finally{credentialBusy=false;}
  }
  function gib(v){return Number.isFinite(v)?(v/1073741824).toFixed(2)+' '+tr('ГиБ','GiB'):'—';}
  function speed(v){return Number.isFinite(v)?(v/1024).toFixed(1)+' '+tr('КиБ/с','KiB/s'):'—';}
  function checkLabel(s){if(s==='auth-error')return tr('Ошибка авторизации','Authentication failed');if(s==='credentials-required')return tr('Требуется токен','Token required');if(s==='rate-limited')return tr('Лимит запросов','Rate limited');if(s==='invalid-response')return tr('Неверный ответ RFS','Invalid RFS response');return s==='up'?tr('Доступен','Reachable'):s==='http-error'?tr('HTTP ошибка','HTTP error'):s==='unsupported'?tr('Не поддерживается','Unsupported'):tr('Недоступен','Unreachable');}
  onMount(()=>{if(new URLSearchParams(location.search).get('view')==='doctor'){location.replace('/network-tools?view=distributed');return;}void refresh();const timer=setInterval(()=>{clockNow=Date.now();if(!busy&&!editor&&!credentialEditor&&!credentialBusy&&state==='ready'&&health?.monitoring&&health.polling_enabled){const c=new AbortController();const timeout=setTimeout(()=>c.abort(),5000);void loadChecks(c.signal).catch(()=>{if(!busy&&state==='ready')checksError=true;}).finally(()=>clearTimeout(timeout));}},15000);return ()=>{clearInterval(timer);clearTimeout(noticeTimer);controller?.abort();manualController?.abort();};});
</script>
<svelte:head><title>RouterForge Server</title></svelte:head>
<div class="page rf-server-hub-page">
  <div class="rf-dashboard-head"><div><a class="rf-back" href="/integrations">← {tr('Интеграции','Integrations')}</a><h1>{tr('Серверы','Servers')}</h1></div><div class="rf-actions rf-head-actions"><button class="button" type="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy||transferOpen} onclick={refresh}>{tr('Обновить','Refresh')}</button><button type="button" class="button" aria-expanded={settingsOpen} disabled={transferOpen} onclick={()=>settingsOpen=!settingsOpen}>{tr('Настройки','Settings')}</button>{#if state==='ready'&&!selectedDevice&&secureCredentialUI&&!transferOpen}<button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={openTransfer}>{tr('Перенос каталогов','Catalogue transfer')}</button>{/if}{#if state==='ready'&&!selectedDevice&&!transferOpen}<button type="button" class="button primary" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('wizard')}>{tr('Добавить сервер','Add server')}</button>{/if}</div></div>
  <section class="rf-service" class:rf-service-open={settingsOpen||!health}>
    <div class="rf-server-top"><div class="rf-service-status"><span class="rf-dot" class:live={!!health}></span><span aria-live="polite">{health?tr('Модуль отвечает','Module responding'):service?.installed?(service.disabled?tr('Модуль отключён','Module disabled'):service.service_running?tr('Процесс запущен, API недоступен','Process running, API unavailable'):tr('Модуль остановлен','Module stopped')):service?tr('Модуль не установлен','Module not installed'):tr('Состояние службы неизвестно','Service state unknown')}</span></div>{#if service?.installed}<small>{tr('Автозапуск','Autostart')}: {service.autostart===true?tr('Включён','On'):service.autostart===false?tr('Выключен','Off'):tr('Обновите модуль для независимого управления','Update module for independent control')}</small>{/if}</div>
    {#if settingsOpen || !health}
    {#if service?.installed && service.lifecycle_managed}<div class="rf-actions">
      {#if service.disabled}<button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>lifecycle('enable')}>{tr('Включить службу и автозапуск','Enable service and autostart')}</button>
      {:else if service.service_running||health}<button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>lifecycle('stop')}>{tr('Остановить','Stop')}</button><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>lifecycle('restart')}>{tr('Перезапустить','Restart')}</button>
      {:else}<button type="button" class="button primary" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>lifecycle('start')}>{tr('Запустить','Start')}</button>{/if}
      {#if !service.disabled&&service.autostart!==undefined}<button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>lifecycle(service.autostart?'autostart-off':'autostart-on')}>{service.autostart?tr('Выключить автозапуск','Disable autostart'):tr('Включить автозапуск','Enable autostart')}</button>{/if}
    </div>{/if}
    {#if health?.monitoring}<div class="rf-actions"><span>{tr('Сетевой опрос','Network polling')}: {health.polling_enabled?tr('Включён','On'):tr('Выключен','Off')}</span><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>lifecycle(health.polling_enabled?'monitoring-off':'monitoring-on')}>{health.polling_enabled?tr('Выключить опрос','Disable polling'):tr('Включить опрос','Enable polling')}</button></div>{/if}
    {/if}
    {#if health?.monitoring && !settingsOpen}<small>{tr('Сетевой опрос','Network polling')}: {health.polling_enabled?tr('Включён','On'):tr('Выключен','Off')}</small>{/if}
    {#if issue&&!editor&&!credentialEditor}<p class="rf-error" role="alert">{issue}</p>{/if}{#if notice&&!editor&&!credentialEditor}<div class="rf-save-notice" role="status"><span>{notice}</span><button class="button" type="button" aria-label={tr('Скрыть уведомление','Dismiss notification')} onclick={()=>notice=''}>×</button></div>{/if}
  </section>
  <section class="rf-server-block">
    <div class="rf-server-top rf-catalog-status" class:rf-catalog-ready={state==='ready'}><p aria-live="polite">{state==='loading'?tr('Проверяем модуль…','Checking module…'):state==='ready'?tr('Каталог доступен','Catalogue available'):state==='catalog-error'?tr('Модуль отвечает, каталог недоступен.','Module responds, catalogue unavailable.'):tr('Server Module не отвечает или не установлен.','Server Module is unavailable or not installed.')}</p></div>
    {#if state==='ready'}
      {#if transferOpen}<ServerTransfer {locale} allowed={secureCredentialUI} {req} close={closeTransfer} changed={transferChanged}/>{:else}
      {#if !selectedDevice}{#if secureCredentialUI}<details class="rf-server-block" data-software-overview><summary>{tr('Центр обновлений ПО','Software Update Center')} · {softwareOverview.length} {tr('снимков','snapshots')}</summary><p><small>{tr('Последние снимки открытых Software Manager. Неотсканированные серверы не считаются актуальными.','Last snapshots from opened Software Managers. Unscanned servers are not considered up to date.')}</small></p>{#each softwareOverview as snap (snap.id)}<div class="rf-connection"><strong>{snap.deviceName} · {snap.applications} {tr('приложений','apps')}</strong><small>{snap.scannedAt}{snap.truncated?' · '+tr('Неполный список','Truncated'):''}</small>{#each snap.updates as item}<div class="rf-network-row"><span>{item.name}</span><small>{item.packages.map(p=>p.name+' '+p.installed+' → '+p.candidate).join(' · ')}{item.rfs?' · RFS '+item.rfs.slice(0,12):''}</small></div>{:else}<small>{tr('Нет обнаруженных кандидатов в снимке','No candidates detected in snapshot')}</small>{/each}<button class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openDevice(snap.deviceId)}>{tr('Открыть сервер','Open server')}</button></div>{:else}<small>{tr('Откройте Software Manager нужных серверов для сбора снимков.','Open Software Manager on the desired servers to collect snapshots.')}</small>{/each}</details>{/if}<div class="rf-overview"><div><small>{tr('Всего','Total')}</small><strong>{data.devices.length}</strong></div><div><small>{tr('Доступно','Online')}</small><strong class="rf-online">{counts.online||0}</strong></div><div><small>{tr('Требуют внимания','Need attention')}</small><strong>{(counts.mixed||0)+(counts.offline||0)+(counts.attention||0)}</strong></div><div><small>{tr('Нет данных / выключено','No data / off')}</small><strong>{(counts.unknown||0)+(counts.paused||0)}</strong></div></div>
      <div class="rf-toolbar"><label class="rf-server-search"><span>{tr('Поиск','Search')}</span><input class="rfu-control" bind:value={query} placeholder={tr('Имя, тип, тег','Name, kind, tag')}/></label></div>{:else}<div class="rf-detail-nav"><button class="button" type="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={closeDevice}>← {tr('Все серверы','All servers')}</button></div>{/if}
      {#if editor}<SettingsDialog title={editor.kind==='wizard'?tr('Добавить сервер','Add server'):editor.kind==='device'?tr('Настройки сервера','Server settings'):editor.kind==='connection'?tr('Настройка подключения','Connection settings'):tr('Удаление','Remove')} {locale} {busy} close={cancelEdit} error={issue} returnFocus={dialogOpener}><div class="rf-editor rfu-form-grid">
        {#if editor.kind==='device'||editor.kind==='wizard'}<h3>{tr('Устройство','Device')}</h3><label class="rfu-half">{tr('Название','Name')} <input class="rfu-control" disabled={busy} bind:value={editor.device.name} required maxlength="160"/></label><label class="rfu-half">{tr('Тип','Kind')} <select class="rfu-control" disabled={busy} bind:value={editor.device.kind}>{#each Object.keys(names) as k}<option value={k}>{names[k][locale==='ru'?0:1]}</option>{/each}</select></label><label>{tr('Теги через запятую','Comma-separated tags')} <input class="rfu-control" disabled={busy} bind:value={editor.tags}/></label><label class="rf-check"><input class="rfu-switch" type="checkbox" disabled={busy} bind:checked={editor.device.enabled}/> {tr('Включено','Enabled')}</label>{#if editor.kind==='wizard'}<label class="rf-check"><input class="rfu-switch" type="checkbox" disabled={busy} bind:checked={editor.withConnection}/> {tr('Добавить подключение сразу','Add connection now')}</label>{/if}{/if}
        {#if editor.kind==='connection'||(editor.kind==='wizard'&&editor.withConnection)}<h3>{tr('Подключение и проверка','Connection and check')}</h3><label class="rfu-half" for="rf-server-protocol"><span id="rf-server-protocol-label">{tr('Протокол','Protocol')}</span> <select class="rfu-control" id="rf-server-protocol" aria-labelledby="rf-server-protocol-label" disabled={busy} bind:value={editor.connection.protocol} onchange={changeProtocol}>{#each protocols.filter(p=>p!=='ssh'||health?.ssh_host_trust||editor.connection.protocol==='ssh') as p}<option value={p}>{p.toUpperCase()}</option>{/each}</select></label>
          {#if ['http','https'].includes(editor.connection.protocol)}<label class="rfu-half" for="rf-server-service-type"><span id="rf-server-service-label">{tr('Тип сервиса','Service type')}</span> <select class="rfu-control" disabled={busy} id="rf-server-service-type" aria-labelledby="rf-server-service-label" bind:value={editor.connection.adapterId}>{#each adapters.filter(a=>a!=='rfs-api'||editor.connection.protocol==='https') as a}<option value={a}>{a}</option>{/each}</select></label>{/if}
          <label class:rfu-wide={editor.connection.protocol!=='icmp'}>{tr('Адрес или домен','Address or hostname')} <input class="rfu-control" disabled={busy} bind:value={editor.connection.endpoints[0].host} required maxlength="253" placeholder="server.example.org"/></label>
          {#if editor.connection.protocol!=='icmp'}<label class="rfu-narrow">{tr('Порт','Port')} <input class="rfu-control" disabled={busy} type="number" min="1" max="65535" bind:value={editor.connection.endpoints[0].port}/></label>{/if}
          <label class="rfu-half">{tr('Область','Scope')} <select class="rfu-control" disabled={busy} bind:value={editor.connection.endpoints[0].scope}><option value="external">{tr('Внешняя','External')}</option><option value="local">{tr('Локальная','Local')}</option></select></label>{#if editor.connection.protocol!=='ssh'}<label class="rfu-half">{tr('Интервал (сек.)','Interval (sec)')} <input class="rfu-control" disabled={busy} type="number" min="30" max="3600" bind:value={editor.policy.intervalSec}/></label>{/if}
          <label class="rf-check"><input class="rfu-switch" type="checkbox" disabled={busy} bind:checked={editor.connection.enabled}/> {tr('Подключение включено','Connection enabled')}</label>{#if editor.connection.protocol!=='ssh'}<label class="rf-check"><input class="rfu-switch" type="checkbox" disabled={busy} bind:checked={editor.policy.enabled}/> {tr('Разрешить автоматические проверки доступности','Allow automatic availability checks')}</label>{/if}<small>{editor.connection.protocol==='ssh'?tr('SSH: явная проверка ключа сервера, без входа и фонового опроса.','SSH: explicit host key verification, no login or background polling.'):editor.connection.adapterId==='rfs-api'?tr('RFS: доверенный HTTPS, путь /api/v1/status, отдельный токен после сохранения подключения.','RFS: trusted HTTPS, /api/v1/status, separate token after saving the connection.'):tr('Проверка панели без входа и токенов; HTTPS проверяет сертификат, перенаправления не выполняются.','Panel reachability only, without login or tokens; HTTPS verifies certificates and does not follow redirects.')}</small>
        {:else if editor.kind==='delete-device'||editor.kind==='delete-connection'}<h3>{editor.kind==='delete-device'?tr('Удалить устройство и его подключения?','Remove device and its connections?'):tr('Удалить подключение и проверку?','Remove connection and check?')}</h3><p>{editor.name}</p>{/if}
        <div class="rf-actions"><button type="button" class="button primary" disabled={busy} onclick={saveEditor}>{tr('Проверить и сохранить','Preview and save')}</button><button type="button" class="button" disabled={busy} onclick={cancelEdit}>{tr('Отмена','Cancel')}</button></div>
      </div></SettingsDialog>{/if}
      {#if credentialEditor}<SettingsDialog title={credentialEditor.management?tr('Управляющий токен RFS','RFS management token'):tr('Токен RFS','RFS token')} {locale} busy={credentialBusy} close={closeCredential} error={issue} returnFocus={dialogOpener}><div class="rf-editor">
        {#if credentialEditor.management}<p>{tr('Включите управление в меню RFS → API RouterForge. Вставьте выданный управляющий токен. Токен мониторинга не меняется.','Enable management in RFS → RouterForge API. Enter the issued management token. The monitoring token is unchanged.')}</p>{/if}<p>{credentialEditor.host}:{credentialEditor.port}</p>
        {#if secureCredentialUI}
          {#if localHTTPAllowed}<small>{tr('Локальный HTTP: данные передаются без транспортного шифрования.','Local HTTP: data is transmitted without transport encryption.')}</small>{/if}
          <label>{tr('Новый токен','New token')} <input class="rfu-control" disabled={credentialBusy} type="password" autocomplete="off" spellcheck="false" maxlength="43" bind:value={credentialToken}/></label>
          <div class="rf-actions"><button class="button primary" type="button" disabled={credentialBusy} onclick={()=>saveCredential('save')}>{tr('Сохранить токен','Save token')}</button><button class="button" type="button" disabled={credentialBusy} onclick={()=>saveCredential('remove')}>{tr('Удалить токен','Remove token')}</button></div>
        {:else}
          <p>{tr('Ввод токена доступен по внутреннему IP или через HTTPS с авторизацией root. Иначе используйте локальную команду через SSH.','Token entry is available on the private IP or over HTTPS with root authentication. Otherwise use the local SSH command.')}</p>
          {#if !credentialEditor.management}<code> /opt/bin/routerforge-server-manager --rfs-bind {credentialEditor.id}</code>{/if}
          <small>{tr('Передайте токен через stdin (скрытый ввод). Для удаления используйте --rfs-remove с тем же ID.','Pass the token on stdin (hidden input). To remove, use --rfs-remove with the same ID.')}</small>
        {/if}
        <button class="button" type="button" disabled={credentialBusy} onclick={closeCredential}>{tr('Закрыть','Close')}</button>
      </div></SettingsDialog>{/if}
      {#if limited}<p>{tr('Достигнут лимит: 32 активные проверки.','Limit reached: 32 active checks.')}</p>{/if}
      <div class="rf-server-grid" class:rf-detail-grid={!!selectedDevice}>
        {#each visibleDevices as d (d.id)}
          {@const active=selectedId===d.id}
          {@const primary=d.connections.find(c=>c.adapterId==='rfs-api'&&latestMetrics(byConnection[c.id]||[]))||d.connections.find(c=>c.adapterId==='rfs-api')||d.connections[0]}
          {@const history=primary?byConnection[primary.id]||[]:[]}
          {@const last=history.at(-1)}{@const lastFresh=!!health?.polling_enabled&&!checksError&&evidenceFresh(last,clockNow,freshness[primary?.id])}{@const reading=latestMetrics(history,clockNow,freshness[primary?.id])}{@const m=reading?.sample.metrics}{@const values=metricValues(m)}{@const net=preferredInterface(m,primary?interfaces[primary.id]:undefined)}{@const series=historySeries(history,net?.interface||'')}{@const windowSeries=chartWindow(series,historyMinutes)}
          <article class="rf-device" class:rf-device-detail={active}>
            <div class="rf-card-head rf-device-head"><div class="rf-device-identity"><span class="rf-server-icon" aria-hidden="true"><svg viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" stroke-width="1.6"><rect x="3" y="3" width="18" height="7" rx="2"/><rect x="3" y="14" width="18" height="7" rx="2"/><path d="M6 6.5h.01M6 17.5h.01M10 6.5h7M10 17.5h7" stroke-linecap="round"/></svg></span><div><h3>{d.name}</h3><small>{m?.system?.os||names[d.kind]?.[locale==='ru'?0:1]||d.kind}{#if d.tags.length} · {d.tags.join(' · ')}{/if}</small></div></div><span class="rf-status" class:good={deviceStates[d.id]==='online'} class:bad={['offline','attention','mixed'].includes(deviceStates[d.id])}><span class="rf-dot"></span>{statusLabel(deviceStates[d.id])}</span></div>
{#if active}
  {@const api=d.connections.find(c=>c.adapterId==='rfs-api'&&c.enabled&&c.managementConfigured)||d.connections.find(c=>c.adapterId==='rfs-api'&&c.enabled)}
  {@const usableSSH=d.connections.find(c=>terminalAllowed(d,c,secureCredentialUI,manualResults[c.id]))}
  {@const ssh=d.connections.find(c=>[terminalId,filesId,proxyId,softwareId].includes(c.id)&&c.protocol==='ssh')||usableSSH||d.connections.find(c=>c.protocol==='ssh'&&c.adapterId==='ssh-linux')}
  {@const backupConnection=d.connections.find(c=>c.id===backupId)}
  {@const backupTarget=backupConnection||(health?.rfs_management&&apiAllowed(d,api,secureCredentialUI)?api:usableSSH||(health?.rfs_management&&secureCredentialUI&&d.enabled?api:null))}
  {@const nativePreferred=health?.rfs_native_tools&&apiAllowed(d,api,secureCredentialUI)?api:usableSSH||(health?.rfs_native_tools&&secureCredentialUI&&d.enabled?api:null)}
  {@const terminalConnection=d.connections.find(c=>c.id===terminalId)}
  {@const filesConnection=d.connections.find(c=>c.id===filesId)}
  {@const proxyConnection=d.connections.find(c=>c.id===proxyId)}
  {@const softwareConnection=d.connections.find(c=>c.id===softwareId)}
  {@const targets={terminal:terminalConnection||nativePreferred,files:filesConnection||nativePreferred,proxy:proxyConnection||nativePreferred,software:softwareConnection||nativePreferred,backup:backupTarget}}
  {@const tools = [{id:'terminal',available:health?.ssh_terminal||health?.rfs_native_tools,title:tr('Терминал','Terminal'),label:tr('Открыть терминал','Open terminal'),desc:tr('Интерактивная консоль','Interactive console'),opened:!!terminalId},{id:'files',available:health?.sftp||health?.rfs_native_tools,title:tr('Файлы','Files'),label:tr('Открыть файлы','Open files'),desc:'Commander / Explorer',opened:!!filesId},{id:'proxy',available:health?.reverse_proxy||health?.rfs_native_tools,title:'Reverse Proxy',label:'Reverse Proxy Manager',desc:'Nginx · HTTP / HTTPS',opened:!!proxyId},{id:'software',available:health?.reverse_proxy||health?.rfs_native_tools,title:tr('Приложения','Software'),label:'Software Manager',desc:tr('ПО · Версии · Обновления','Apps · Versions · Updates'),opened:!!softwareId},{id:'backup',available:health?.backup_engine,title:tr('Бэкапы','Backups'),label:tr('Резервное копирование','Backup Center'),desc:tr('Снимки · Задания · Восстановление','Snapshots · Tasks · Restore'),opened:!!backupId}].filter(t=>t.available&&(t.id==='backup'?!!(api||ssh):!!(ssh||health?.rfs_native_tools&&api)))}
  {@const openTools = tools.filter(t=>t.opened)}
  {@const activeTool = openTools.find(t=>t.id===workspaceTabs[d.id])?.id || openTools[0]?.id || ''}
  {#if tools.length}
    <section class="rf-tool-shell" aria-label={tr('Инструменты сервера','Server tools')}>
      <div class="rf-tool-title"><span>{tr('Инструменты сервера','Server tools')}</span></div>
      <div class="rf-tool-strip">
        {#each tools as tool (tool.id)}
          <button type="button" class="rf-tool-card" class:is-open={tool.opened} aria-label={tool.label} aria-pressed={tool.opened&&activeTool===tool.id} disabled={busy||!!editor||!!credentialEditor||credentialBusy||!targets[tool.id]} onclick={()=>openWorkspaceTool(tool.id,d,targets[tool.id])}>
            <span class="rf-tool-icon" aria-hidden="true"><svg viewBox="0 0 24 24">
              {#if tool.id==='terminal'}<rect x="3" y="4" width="18" height="16" rx="2"/><path d="m7 9 3 3-3 3m6 0h4"/>
              {:else if tool.id==='files'}<path d="M3 7a2 2 0 0 1 2-2h4l2 2h8a2 2 0 0 1 2 2v10H3z"/><path d="M3 11h18"/>
              {:else if tool.id==='software'}<path d="m3 7 9-5 9 5v10l-9 5-9-5zM3 7l9 5 9-5M12 12v10"/>{:else if tool.id==='backup'}<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18m-12 5h6"/>{:else}<rect x="9" y="3" width="6" height="5" rx="1"/><rect x="3" y="16" width="6" height="5" rx="1"/><rect x="15" y="16" width="6" height="5" rx="1"/><path d="M12 8v4m-6 4v-4h12v4"/>{/if}
            </svg></span>
            <span class="rf-tool-copy"><strong>{tool.title}</strong><small>{tool.desc}</small>{#if targets[tool.id]}<small class="rf-tool-transport">{tr('Канал:','Channel:')} {targets[tool.id].adapterId==='rfs-api'?'RFS API':'SSH'}</small>{/if}</span>
            <span class="rf-tool-footer">{tool.opened?tr('Открыто','Open'):tr('Открыть','Launch')}{#if tool.opened}<span class="rf-dot" aria-hidden="true"></span>{:else}<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M7 17 17 7M7 7h10v10"/></svg>{/if}</span>
          </button>
        {/each}
      </div>
    </section>
  {/if}
  {#if openTools.length}
    <section class="rf-workspace" class:workspace-expanded={workspaceExpanded===d.id} aria-label={tr('Рабочая область','Workspace')}>
      <div class="rf-workspace-bar"><div class="rf-workspace-head"><div><strong>{d.name} · {tr('Рабочая область','Workspace')}</strong><small>{tr('Переключение сохраняет открытые инструменты','Switching preserves open tools')}</small></div><button type="button" class="rf-workspace-expand button" aria-pressed={workspaceExpanded===d.id} aria-label={workspaceExpanded===d.id?tr('Свернуть рабочую область','Restore workspace'):tr('Развернуть рабочую область','Expand workspace')} title={workspaceExpanded===d.id?tr('Свернуть рабочую область','Restore workspace'):tr('Развернуть рабочую область','Expand workspace')} onclick={()=>workspaceExpanded=workspaceExpanded===d.id?'':d.id}><svg viewBox="0 0 24 24" aria-hidden="true">{#if workspaceExpanded===d.id}<path d="M4 10h6V4m4 0v6h6M4 14h6v6m4 0v-6h6"/>{:else}<path d="M4 10V4h6m4 0h6v6M4 14v6h6m4 0h6v-6"/>{/if}</svg></button></div>
      <div class="rf-workspace-tabs" role="group" aria-label={tr('Открытые инструменты','Open tools')}>
        {#each openTools as tool (tool.id)}<button type="button" class:active={activeTool===tool.id} aria-pressed={activeTool===tool.id} data-tool={tool.id} onclick={()=>selectWorkspaceTool(d.id,tool.id)}><svg viewBox="0 0 24 24" aria-hidden="true">{#if tool.id==='terminal'}<path d="m4 7 5 5-5 5m9 0h7"/>{:else if tool.id==='files'}<path d="M3 7h6l2 2h10v11H3z"/>{:else if tool.id==='software'}<path d="m3 7 9-5 9 5v10l-9 5-9-5zM3 7l9 5 9-5M12 12v10"/>{:else if tool.id==='backup'}<rect x="3" y="4" width="18" height="16" rx="2"/><path d="M3 9h18m-12 5h6"/>{:else}<path d="M12 5v7m-6 7v-7h12v7"/><circle cx="12" cy="4" r="2"/><circle cx="6" cy="20" r="2"/><circle cx="18" cy="20" r="2"/>{/if}</svg>{tool.title}</button>{/each}
      </div></div>
      {#if terminalConnection}<div class="rf-tool-pane" data-pane="terminal" hidden={activeTool!=='terminal'}>{#if health?.rfs_native_tools&&api&&usableSSH}<div class="rf-card-head"><small>{terminalConnection.adapterId==='rfs-api'?'RFS API':'SSH'}</small><button type="button" class="button" onclick={()=>{if(terminalConnection.adapterId==='rfs-api')terminalId=usableSSH.id;else if(apiAllowed(d,api,secureCredentialUI))terminalId=api.id;else openCredential(api,true);}}>{terminalConnection.adapterId==='rfs-api'?tr('Перейти на SSH','Use SSH'):tr('Перейти на API','Use API')}</button></div>{/if}{#key terminalId}<RemoteTerminal connectionId={terminalId} native={terminalConnection.adapterId==='rfs-api'} {locale} allowed={toolAllowed(d,terminalConnection,secureCredentialUI,manualResults[terminalConnection.id])} generation={data?.generation} {req} change={(next)=>terminalChanged(terminalConnection.id,next,terminalConnection.adapterId==='rfs-api')} close={closeTerminal}/>{/key}</div>{/if}
      {#if filesConnection}<div class="rf-tool-pane" data-pane="files" hidden={activeTool!=='files'}>{#if health?.rfs_native_tools&&api&&usableSSH}<div class="rf-card-head"><small>{filesConnection.adapterId==='rfs-api'?'RFS API':'SSH'}</small><button type="button" class="button" onclick={()=>{if(filesConnection.adapterId==='rfs-api')filesId=usableSSH.id;else if(apiAllowed(d,api,secureCredentialUI))filesId=api.id;else openCredential(api,true);}}>{filesConnection.adapterId==='rfs-api'?tr('Перейти на SSH','Use SSH'):tr('Перейти на API','Use API')}</button></div>{/if}{#key filesId}<RemoteFiles connectionId={filesId} native={filesConnection.adapterId==='rfs-api'} {locale} allowed={toolAllowed(d,filesConnection,secureCredentialUI,manualResults[filesConnection.id])} generation={data?.generation} {req} change={(next)=>filesChanged(filesConnection.id,next,filesConnection.adapterId==='rfs-api')} close={closeFiles}/>{/key}</div>{/if}
      {#if proxyConnection}<div class="rf-tool-pane" data-pane="proxy" hidden={activeTool!=='proxy'}>{#if health?.rfs_native_tools&&api&&usableSSH}<div class="rf-card-head"><small>{proxyConnection.adapterId==='rfs-api'?'RFS API':'SSH'}</small><button type="button" class="button" onclick={()=>{if(!confirm(tr('Сменить канал управления? Если операция уже запущена, проверьте её состояние перед повтором.','Switch management channel? Check the state of any running operation before retrying.')))return;if(proxyConnection.adapterId==='rfs-api')proxyId=usableSSH.id;else if(apiAllowed(d,api,secureCredentialUI))proxyId=api.id;else openCredential(api,true);}}>{proxyConnection.adapterId==='rfs-api'?tr('Перейти на SSH','Use SSH'):tr('Перейти на API','Use API')}</button></div>{/if}{#key proxyId}<RemoteProxy connectionId={proxyId} native={proxyConnection.adapterId==='rfs-api'} {locale} allowed={toolAllowed(d,proxyConnection,secureCredentialUI,manualResults[proxyConnection.id])} generation={data?.generation} {req} close={closeProxy}/>{/key}</div>{/if}
      {#if softwareConnection}<div class="rf-tool-pane" data-pane="software" hidden={activeTool!=='software'}>{#if health?.rfs_native_tools&&api&&usableSSH}<div class="rf-card-head"><small>{softwareConnection.adapterId==='rfs-api'?'RFS API':'SSH'}</small><button type="button" class="button" onclick={()=>{if(!confirm(tr('Сменить канал управления? Если операция уже запущена, проверьте её состояние перед повтором.','Switch management channel? Check the state of any running operation before retrying.')))return;if(softwareConnection.adapterId==='rfs-api')softwareId=usableSSH.id;else if(apiAllowed(d,api,secureCredentialUI))softwareId=api.id;else openCredential(api,true);}}>{softwareConnection.adapterId==='rfs-api'?tr('Перейти на SSH','Use SSH'):tr('Перейти на API','Use API')}</button></div>{/if}{#key softwareId}<RemoteSoftware connectionId={softwareId} native={softwareConnection.adapterId==='rfs-api'} {locale} allowed={toolAllowed(d,softwareConnection,secureCredentialUI,manualResults[softwareConnection.id])} generation={data?.generation} {req} summary={(next)=>rememberSoftware(d.id,softwareConnection.id,next)} close={closeSoftware}/>{/key}</div>{/if}
      {#if health?.backup_engine&&backupId&&backupConnection}<div class="rf-tool-pane" data-pane="backup" hidden={activeTool!=='backup'}>
        <div class="rf-card-head"><small>{backupConnection.adapterId==='rfs-api'?tr('Управление через RFS API','Managed via RFS API'):tr('Управление через SSH','Managed via SSH')}</small>{#if api&&health?.rfs_management}<div class="rf-actions">{#if backupConnection.adapterId==='rfs-api'&&usableSSH}<button class="button" type="button" onclick={()=>backupId=usableSSH.id}>{tr('Перейти на SSH','Use SSH')}</button>{:else if backupConnection.adapterId==='ssh-linux'}<button class="button" type="button" onclick={()=>apiAllowed(d,api,secureCredentialUI)?backupId=api.id:openCredential(api,true)}>{tr('Перейти на API','Use API')}</button>{/if}</div>{/if}</div>
        {#key backupId}<RemoteBackup connectionId={backupId} native={backupConnection.adapterId==='rfs-api'} {locale} allowed={backupConnection.adapterId==='rfs-api'?apiAllowed(d,backupConnection,secureCredentialUI):terminalAllowed(d,backupConnection,secureCredentialUI,manualResults[backupId])} generation={data?.generation} {req} close={closeBackup}/>{/key}
      </div>{/if}
    </section>
  {/if}
{/if}
            {#if active}<nav class="rf-detail-tabs" aria-label={tr('Разделы сервера','Server sections')}>{#each [{id:'overview',label:tr('Обзор','Overview')},{id:'network',label:tr('Сеть','Network')},{id:'connections',label:tr('Подключения','Connections')},{id:'journal',label:tr('Проверки','Checks')}] as tab}<button type="button" class:current={detailTab===tab.id} aria-pressed={detailTab===tab.id} disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>{detailTab=tab.id;}}>{tab.label}</button>{/each}</nav>{/if}
            {#if !active||detailTab==='overview'}
              {#if primary}<div class="rf-card-head rf-meta"><strong>{adapterLabel(primary.adapterId)}</strong>{#if last}<span class="rf-check-result" class:good={last.status==='up'&&lastFresh}>{#if !lastFresh}{tr('Последняя проверка: ','Last check: ')}{/if}{checkLabel(last.status)} · {last.latencyMs} ms {#if !lastFresh}· {tr('Устарело','Stale')}{/if} {last.httpStatus?'· HTTP '+last.httpStatus:''}</span>{/if}</div>{/if}
              {#if !d.connections.some(c=>byConnection[c.id]?.length)}<small>{tr('Доступность не проверялась','Availability not checked')}</small>{/if}
              {#if m}
                <div class="rf-metrics">{#each [{label:'CPU',value:values.cpu},{label:'RAM',value:values.ram},{label:tr('Диск /','Disk /'),value:values.disk}] as item}<div class="rf-gauge"><svg viewBox="0 0 100 100" aria-hidden="true"><circle cx="50" cy="50" r="39" fill="none" stroke="currentColor" stroke-opacity=".14" stroke-width="8"/>{#if item.value!=null}<circle class="rf-gauge-fill" cx="50" cy="50" r="39" fill="none" stroke={gaugeColor(item.value)} stroke-width="8" stroke-linecap="round" stroke-dasharray={`${item.value*2.450442} 245.0442`} transform="rotate(-90 50 50)"/>{/if}<text x="50" y="55" text-anchor="middle" fill="currentColor" font-size="17" font-weight="650">{numberPercent(item.value)}</text></svg><small>{item.label}</small></div>{/each}</div>
                {#if reading.stale||checksError}<small class="rf-stale">{tr('Последний успешный снимок — данные могут быть устаревшими','Last successful snapshot — data may be stale')}</small>{/if}
                {#if net}<div class="rf-net-summary"><div class="rf-card-head"><small>{tr('Сеть','Network')} · {net.interface}</small></div><div class="rf-net-values"><div><small class="rf-rx">↓ {tr('Приём','RX')}</small><strong>{speed(net.rxBps)}</strong></div><div><small class="rf-tx">↑ {tr('Передача','TX')}</small><strong>{speed(net.txBps)}</strong></div></div></div>{/if}
                <div class="rf-card-head rf-meta"><small>{tr('Время работы','Uptime')}: {uptime(m)}</small><small>{reading.sample.partial?tr('Частичный снимок','Partial snapshot'):tr('Снимок','Snapshot')} · {new Date(reading.sample.observedAt||reading.sample.at).toLocaleTimeString(locale==='ru'?'ru-RU':'en-US')}</small></div>
                {#if active}<div class="rf-detail"><div class="rf-card-head"><small>{m.system?.os||'—'} · {m.system?.arch||'—'}</small><small>RAM {gib(m.memory?.usedBytes)} / {gib(m.memory?.totalBytes)}</small></div><h4>{tr('История нагрузки','Resource history')} ({series.filter(x=>['cpu','ram','rx','tx'].some(k=>x[k]!=null)).length}/{series.length})</h4>
                  <div class="rf-card-head rf-history-toolbar">{#if net}<label class="rf-interface-select">{tr('Основной интерфейс','Primary interface')} <select class="rfu-control" aria-label={tr('Основной интерфейс','Primary interface')} value={net.interface} onchange={e=>setInterface(primary.id,e.currentTarget.value)}>{#each m.network||[] as n}<option value={n.interface}>{n.interface}</option>{/each}</select></label>{/if}
                  <label class="rf-interface-select">{tr('Период','Period')} <select class="rfu-control" aria-label={tr('Период','Period')} bind:value={historyMinutes}>{#each [2,5,15,30,0] as min}<option value={min}>{min?min+' '+tr('мин','min'):tr('Вся история','All history')}</option>{/each}</select></label></div>
                  <div class="rf-charts">
                    <ServerResourceChart rows={windowSeries} label="CPU" {locale} ceiling={chartCeiling(windowSeries,['cpu'],true)} series={[{key:'cpu',label:'CPU',color:'#6398ec',current:values.cpu}]}/>
                    <ServerResourceChart rows={windowSeries} label="RAM" {locale} series={[{key:'ram',label:'RAM',color:'#42bc88',current:values.ram}]}/>
                    <ServerResourceChart rows={windowSeries} label={tr('Диск /','Disk /')} {locale} series={[{key:'disk',label:tr('Диск','Disk'),color:'#a795eb',current:values.disk}]}/>
                    <ServerResourceChart rows={windowSeries} label={tr('Подкачка','Swap')} {locale} series={[{key:'swap',label:tr('Подкачка','Swap'),color:'#e6a14b',current:metricValues(m).swap??null}]}/>
                    {#if net}<ServerResourceChart wide rows={windowSeries} label={tr('Скорость передачи трафика','Network throughput')+' · '+net.interface} {locale} kind="speed" ceiling={chartCeiling(windowSeries,['rx','tx'])} series={[{key:'rx',label:'↓ '+tr('Приём','RX'),color:'#42bc88',current:net.rxBps},{key:'tx',label:'↑ '+tr('Передача','TX'),color:'#6398ec',current:net.txBps}]} totals={{rx:net.rxBytes,tx:net.txBytes}}/>{/if}
                  </div><small>{tr('До 60 проверок в RAM. Период ограничен накопленными замерами; среднее — по доступным точкам, пропуски не заполняются.','Up to 60 checks in RAM. Period is limited to collected samples; averages use available points, gaps stay missing.')}</small></div>{/if}
              {:else}<div class="rf-empty-metrics">{tr('Метрики пока недоступны','Metrics not available yet')}</div>{/if}
              {#if !active}<button class="button rf-open-device" type="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openDevice(d.id)}>{tr('Подробнее','Details')} <span aria-hidden="true">→</span></button>{/if}
            {:else if detailTab==='network'}
              <div class="rf-detail"><h4>{tr('Сетевые интерфейсы','Network interfaces')}</h4>{#if reading?.stale||checksError}<small class="rf-stale">{tr('Данные могут быть устаревшими','Data may be stale')}</small>{/if}{#if m?.network?.length}<div class="rf-network-row rf-network-label"><strong>{tr('Интерфейс','Interface')}</strong><span>{tr('Приём','Receive')}</span><span>{tr('Передача','Transmit')}</span></div>{/if}{#each m?.network||[] as n}<div class="rf-network-row"><strong>{n.interface}</strong><span>↓ {speed(n.rxBps)}</span><span>↑ {speed(n.txBps)}</span></div>{:else}<small>{tr('Нет сетевых метрик','No network metrics')}</small>{/each}</div>
            {:else if detailTab==='connections'}
              <div class="rf-detail"><div class="rf-card-head"><h4>{tr('Подключения','Connections')} ({d.connections.length})</h4>{#if health?.manual_checks}<button class="button" type="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy||!secureCredentialUI||!d.enabled||!d.connections.some(c=>c.enabled)} onclick={()=>manualCheck(d.connections)}>{tr('Проверить все подключения','Check all connections')}</button>{/if}</div>{#each d.connections as c (c.id)}{@const check=byConnection[c.id]?.at(-1)}<div class="rf-connection"><div class="rf-card-head"><strong>{adapterLabel(c.adapterId)}</strong><small>{c.protocol.toUpperCase()} · {c.enabled?tr('Включено','Enabled'):tr('Выключено','Disabled')}</small></div>{#if health?.manual_checks}<ConnectionCheck connection={c} deviceEnabled={d.enabled} result={manualResults[c.id]||null} automatic={check||null} now={clockNow} freshUntil={freshness[c.id]} polling={!!health?.polling_enabled} readFailed={checksError} {locale} disabled={busy||!!editor||!!credentialEditor||credentialBusy||!secureCredentialUI} checking={manualBusyId===c.id} sessionState={terminalId===c.id?terminalState:'closed'} run={()=>manualCheck([c])}/>{:else if check}<small>{checkLabel(check.status)} · {check.latencyMs} ms {check.error||''}</small>{/if}{#if c.adapterId==='rfs-api'&&health?.rfs_api}<div class="rf-api-credential-grid"><div class="rf-card-head"><small>{c.credentialConfigured?tr('Токен привязан','Token bound'):tr('Токен не привязан','Token not bound')}</small><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openCredential(c)}>{tr('Настроить токен','Configure token')}</button></div>{#if health?.rfs_management}<div class="rf-card-head"><small>{c.managementConfigured?tr('Управление настроено','Management configured'):tr('Только мониторинг','Monitoring only')}</small><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy||!secureCredentialUI} onclick={()=>openCredential(c,true)}>{tr('Настроить управление','Configure management')}</button></div>{/if}</div>{/if}{#if c.protocol==='ssh'&&c.adapterId==='ssh-linux'&&health?.ssh_host_trust}<div class="rf-ssh-setup">{#if localHTTPAllowed}<small>{tr('Локальный HTTP: данные передаются без транспортного шифрования.','Local HTTP: data is transmitted without transport encryption.')}</small>{/if}<SSHHostTrust connectionId={c.id} {locale} secure={secureCredentialUI} disabled={busy||!!editor||!!credentialEditor||credentialBusy} change={(next,action)=>updateSSH(c.id,'trust',next,action)} {req}/>{#if health?.ssh_credentials}<SSHCredential connectionId={c.id} {locale} secure={secureCredentialUI} disabled={busy||!!editor||!!credentialEditor||credentialBusy} openSignal={sshSignals[c.id]||0} change={(next,action)=>updateSSH(c.id,'profile',next,action)} {req}/>{/if}</div>{/if}<div class="rf-actions"><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('connection',d.id,c.id)}>{tr('Изменить подключение','Edit connection')}</button><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('delete-connection',d.id,c.id)}>{tr('Удалить подключение','Delete connection')}</button></div></div>{:else}<small>{tr('Нет подключений','No connections')}</small>{/each}<div class="rf-actions"><button type="button" class="button primary" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('connection',d.id)}>{tr('Добавить подключение','Add connection')}</button><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('device',d.id)}>{tr('Изменить','Edit')}</button><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('delete-device',d.id)}>{tr('Удалить','Delete')}</button></div></div>
            {:else}<div class="rf-detail"><h4>{tr('Последние проверки','Recent checks')}</h4>{#each d.connections as c (c.id)}<div class="rf-connection"><strong>{adapterLabel(c.adapterId)}</strong>{#each [...(byConnection[c.id]||[])].reverse() as row}<div class="rf-network-row"><small>{new Date(row.at).toLocaleTimeString()}</small><span>{checkLabel(row.status)} · {row.latencyMs} ms</span><small>{row.error||''}</small></div>{:else}<small>{tr('Нет проверок','No checks')}</small>{/each}</div>{:else}<small>{tr('Нет подключений','No connections')}</small>{/each}</div>{/if}
          </article>
        {:else}<p class="rf-empty">{data.devices.length?tr('Ничего не найдено','No matching devices'):tr('Каталог пуст. Добавьте первый сервер.','Catalogue empty. Add your first server.')}</p>{/each}
      </div>
      {/if}
      {#if settingsOpen}<p><a class="button" href="/policy-objects">{tr('Открыть общий каталог','Open shared catalogue')}</a></p>{/if}
    {:else if state==='unavailable'}<a class="button" href="/apps?tab=routerforge">{tr('Центр приложений','App Center')}</a>{/if}
    {#if health}<small>Server Module · {health.version}</small>{/if}
  </section>

</div>
<style>
 .rf-server-hub-page{min-width:0;max-width:1680px;margin-inline:auto;--rf-d2-border:var(--rf-border,#343940);--rf-d2-muted:var(--rf-muted,#98a3b2)}
 .rf-dashboard-head,.rf-card-head,.rf-server-top,.rf-toolbar{display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;min-width:0}.rf-dashboard-head{margin-bottom:10px}.rf-dashboard-head h1{margin:4px 0;font-size:1.75rem}.rf-back{font-size:.8rem}.rf-service{display:flex;flex-wrap:wrap;align-items:center;gap:6px 16px;margin:0 0 16px;padding:8px 0;font-size:.82rem}.rf-service-open{padding:12px;border:1px solid var(--rf-d2-border);border-radius:10px}.rf-service .rf-server-top{gap:16px}.rf-service-status{display:flex;align-items:center;gap:7px}.rf-dot{width:7px;height:7px;border-radius:50%;background:#8993a1;display:inline-block;flex:none}.rf-dot.live,.rf-status.good .rf-dot{background:#42bc88}.rf-status.bad .rf-dot{background:#e6a14b}.rf-service-open .rf-actions{width:100%}.rf-service p{margin:0;width:100%}.rf-server-block{padding:0;min-width:0}.rf-catalog-status{font-size:.8rem;margin-bottom:8px}.rf-catalog-ready{color:var(--rf-d2-muted)}.rf-catalog-ready p{margin:0}.rf-overview{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:10px;max-width:860px;margin:0 0 15px}.rf-overview>div{display:grid;gap:5px;border:1px solid var(--rf-d2-border);border-radius:10px;padding:12px;min-width:0}.rf-overview strong{font-size:1.45rem;font-weight:650}.rf-online,.rf-status.good,.rf-check-result.good{color:#42bc88}.rf-status.bad,.rf-stale,.rf-error,.rf-check-result:not(.good){color:#e6a14b}.rf-toolbar{margin:0 0 16px}.rf-server-search{display:flex;gap:9px;align-items:center;width:min(100%,450px);min-width:0}.rf-server-search input{flex:1;min-width:0;width:100%}.rf-server-grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(min(100%,310px),440px));gap:14px;align-items:start;justify-content:start}.rf-detail-grid{display:block;max-width:1100px}.rf-device{display:grid;gap:12px;min-width:0;overflow-wrap:anywhere;border:1px solid var(--rf-d2-border);border-radius:13px;padding:16px;background:var(--rf-panel,var(--panel,transparent));box-shadow:0 2px 6px #0000000a}.rf-device-detail{padding:20px;gap:16px}.rf-device h3,.rf-device h4{margin:0}.rf-device h3{font-size:1.25rem}.rf-device-detail h3{font-size:1.5rem}.rf-device-identity{display:flex;align-items:center;gap:10px;min-width:0;flex:1}.rf-device-identity>div{min-width:0}.rf-server-icon{display:grid;place-items:center;flex:none;width:42px;height:42px;border-radius:10px;background:#42bc881c;color:#42bc88}.rf-device-head{align-items:flex-start;border-bottom:1px solid var(--rf-d2-border);padding-bottom:12px}.rf-status{display:inline-flex;align-items:center;gap:6px;font-size:.75rem;max-width:100%}.rf-meta{font-size:.78rem;gap:6px}.rf-metrics{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:8px}.rf-gauge{display:grid;justify-items:center;gap:3px;min-width:0}.rf-gauge svg{width:100%;max-width:105px;height:auto;display:block}.rf-device-detail .rf-gauge svg{max-width:135px}.rf-net-summary{border:1px solid var(--rf-d2-border);border-radius:9px;padding:10px;display:grid;gap:8px}.rf-net-values{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px}.rf-net-values>div{display:grid;gap:3px;min-width:0}.rf-net-values strong{font-size:1rem;font-variant-numeric:tabular-nums}.rf-net-values .rf-rx{color:#42bc88}.rf-net-values .rf-tx{color:#6398ec}.rf-open-device{display:flex;justify-content:space-between;width:100%;margin-top:3px}.rf-detail-nav{margin-bottom:12px}.rf-detail-tabs{display:flex;gap:4px;flex-wrap:wrap;border-bottom:1px solid var(--rf-d2-border)}.rf-detail-tabs button{font:inherit;color:inherit;background:transparent;border:0;border-bottom:2px solid transparent;padding:8px 12px;cursor:pointer}.rf-detail-tabs button.current{border-bottom-color:#42bc88;color:#42bc88}.rf-detail-tabs button:disabled{opacity:.5;cursor:default}.rf-detail{display:grid;gap:12px;min-width:0}.rf-charts{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px}.rf-interface-select{display:flex;align-items:center;gap:8px;flex-wrap:wrap;min-width:0}.rf-interface-select select{max-width:100%}.rf-connection{display:grid;gap:8px;padding:12px;border:1px solid var(--rf-d2-border);border-radius:9px}.rf-network-row{display:grid;grid-template-columns:minmax(0,1fr) repeat(2,minmax(0,1fr));gap:10px;align-items:center;border-bottom:1px solid var(--rf-d2-border);padding:10px 0;font-size:.86rem}.rf-actions{display:flex;flex-wrap:wrap;gap:8px;margin:0}.rf-editor{display:grid;gap:12px;min-width:0;max-width:100%;padding:0;margin:0}.rf-editor h3{margin:0}.rf-editor label{display:grid;gap:5px;min-width:0;font-size:.84rem;color:var(--rf-d2-muted)}.rf-editor input,.rf-editor select{max-width:100%;min-width:0}.rf-editor label.rf-check{display:flex;align-items:center;gap:10px;color:var(--rf-text,inherit);padding:3px 0}.rf-editor h3:not(:first-child){border-top:1px solid var(--rf-d2-border);padding-top:12px}.rf-interface-select select.rfu-control{width:auto;min-width:120px}.rf-editor .rf-actions{justify-content:flex-end}.rf-editor code{overflow-wrap:anywhere}.rf-device small,.rf-server-block small,.rf-service small{color:var(--rf-d2-muted)}.rf-device small.rf-stale{color:#e6a14b}.rf-empty,.rf-empty-metrics{padding:18px 8px;color:var(--rf-d2-muted);font-size:.88rem}.rf-server-block>small{display:block;margin-top:12px;font-size:.72rem}
 @media(max-width:600px){.rf-overview{grid-template-columns:repeat(2,minmax(0,1fr))}.rf-device,.rf-device-detail{padding:12px}.rf-server-grid{grid-template-columns:minmax(0,1fr)}.rf-charts{grid-template-columns:minmax(0,1fr)}.rf-card-head{align-items:start}.rf-network-row{grid-template-columns:minmax(0,1fr) minmax(0,1fr);gap:4px}.rf-network-row>strong{grid-column:1/-1}.rf-head-actions{width:100%}.rf-head-actions button{max-width:100%}}

  .rf-tool-shell{min-width:0;display:grid;gap:12px;padding:12px 0 4px}
  .rf-tool-title{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;font-size:.78rem;color:var(--rf-d2-muted);letter-spacing:.045em;text-transform:uppercase;font-weight:650}
  .rf-tool-title small{text-transform:none;letter-spacing:normal;font-weight:400}
  .rf-tool-strip{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,145px),1fr));gap:10px;min-width:0}
  .rf-tool-card{appearance:none;display:flex;flex-direction:column;align-items:flex-start;text-align:left;gap:10px;width:100%;min-width:0;padding:14px;border:1px solid var(--rf-d2-border);border-radius:11px;color:var(--rf-text,inherit);background:var(--rf-panel,var(--panel,transparent));font:inherit;cursor:pointer;transition:border-color .15s,background .15s;box-sizing:border-box}
  .rf-tool-card:hover:not(:disabled),.rf-tool-card:focus-visible{border-color:var(--rf-success,#42bc88);background:color-mix(in srgb,var(--rf-success,#42bc88) 6%,var(--rf-panel,transparent))}
  .rf-tool-card.is-open{border-color:color-mix(in srgb,var(--rf-success,#42bc88) 50%,var(--rf-d2-border))}
  .rf-tool-card:disabled{opacity:.55;cursor:not-allowed}.rf-tool-icon{display:grid;place-items:center;width:40px;height:40px;border-radius:10px;background:#42bc881c;color:var(--rf-success,#42bc88);flex:none}.rf-tool-icon svg{width:24px;height:24px;stroke:currentColor;fill:none;stroke-width:1.75;stroke-linecap:round;stroke-linejoin:round}
  .rf-tool-card strong{font-size:.98rem;font-weight:650;line-height:1.25;overflow-wrap:anywhere}.rf-tool-card small{font-size:.76rem;line-height:1.35;overflow-wrap:anywhere}.rf-tool-copy{display:grid;gap:4px;min-width:0}.rf-tool-footer{display:flex;align-items:center;justify-content:space-between;gap:6px;margin-top:auto;width:100%;font-size:.78rem;color:var(--rf-success,#42bc88)}
  .rf-tool-footer svg{width:16px;height:16px;flex:none;stroke:currentColor;stroke-width:1.8;fill:none;stroke-linecap:round;stroke-linejoin:round}.rf-tool-footer .rf-dot{background:var(--rf-success,#42bc88)}
  .rf-workspace{min-width:0;border:1px solid var(--rf-d2-border);border-radius:12px;background:var(--rf-bg,#0b0d10);padding:10px;display:grid;gap:10px;box-sizing:border-box}.rf-workspace-head{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;padding:4px 2px}.rf-workspace-head strong{font-size:.9rem}.rf-workspace-head small{font-size:.74rem;overflow-wrap:anywhere}
  .rf-workspace-tabs{display:flex;gap:4px;align-items:center;flex-wrap:wrap;border-bottom:1px solid var(--rf-d2-border);padding-bottom:5px;min-width:0}.rf-workspace-tabs button{font:inherit;font-size:.82rem;display:flex;align-items:center;gap:6px;min-width:0;max-width:100%;border:1px solid transparent;border-radius:7px;background:transparent;color:inherit;padding:8px 11px;cursor:pointer}.rf-workspace-tabs button.active{background:#42bc8818;color:var(--rf-success,#42bc88);border-color:#42bc884d}.rf-workspace-tabs button:hover:not(.active){border-color:var(--rf-d2-border)}.rf-workspace-tabs button:focus-visible{outline:2px solid var(--rf-success,#42bc88);outline-offset:1px}
  .rf-tool-pane{min-width:0;max-width:100%;width:100%}.rf-tool-pane[hidden]{display:none!important}.rf-tool-pane :global(.rf-remote-terminal),.rf-tool-pane :global(.rf-remote-files),.rf-tool-pane :global(.rf-remote-proxy){border-color:transparent;padding:4px;box-sizing:border-box}.rf-tool-pane :global(.expanded){border-color:var(--rf-d2-border)}
  .rf-ssh-setup{display:flex;flex-wrap:wrap;align-items:flex-start;gap:8px;width:100%;min-width:0;padding-top:10px;border-top:1px solid var(--rf-d2-border)}.rf-ssh-setup>small{width:100%;font-size:.76rem;color:var(--rf-d2-muted,#9099a5)}.rf-ssh-setup :global(.ssh-trust),.rf-ssh-setup :global(.ssh-credential){flex:1 1 270px;min-width:0;max-width:100%}
  .rf-connection{padding:14px;gap:10px;background:var(--rf-panel,var(--panel,transparent));border-radius:12px}.rf-connection>.rf-card-head:first-child{padding-bottom:8px;border-bottom:1px solid var(--rf-d2-border)}.rf-connection>.rf-actions{justify-content:flex-end;gap:6px}.rf-connection>.rf-actions>.button{font-size:.78rem}.rf-connection :global(.rf-check-summary){min-width:0;overflow-wrap:anywhere}
  @media(max-width:720px){.rf-tool-strip{grid-template-columns:repeat(2,minmax(0,1fr))}.rf-tool-card{padding:12px;gap:8px}.rf-workspace{padding:8px}}
  @media(max-width:420px){.rf-tool-strip{grid-template-columns:minmax(0,1fr)}.rf-tool-card{display:grid;grid-template-columns:36px minmax(0,1fr);align-items:center;padding:10px;gap:4px 10px}.rf-tool-icon{grid-row:1/3;width:36px;height:36px}.rf-tool-icon svg{width:21px;height:21px}.rf-tool-footer{grid-column:2;font-size:.72rem}.rf-tool-card strong{font-size:.9rem}.rf-workspace-tabs button{padding:7px 8px}.rf-connection{padding:10px}}
  @media(max-width:600px){.rf-workspace{padding:5px}.rf-tool-pane :global(.rf-remote-terminal),.rf-tool-pane :global(.rf-remote-files),.rf-tool-pane :global(.rf-remote-proxy){padding:2px}.rf-workspace-head{padding-inline:1px}}
  .rf-workspace-bar{min-width:0;display:grid;gap:7px}.rf-workspace-head>div{display:grid;gap:3px;min-width:0}.rf-workspace-expand.button{display:grid;place-items:center;padding:7px;min-width:34px;flex:none}.rf-workspace-expand svg,.rf-workspace-tabs svg{width:17px;height:17px;stroke:currentColor;fill:none;stroke-width:1.75;stroke-linecap:round;stroke-linejoin:round;flex:none}.rf-workspace.workspace-expanded{position:fixed;inset:12px;z-index:899;overflow:auto;align-content:start;width:auto;max-width:none;box-shadow:0 0 0 100vmax #0009;background:var(--rf-bg,#0b0d10)}.workspace-expanded .rf-workspace-bar{position:sticky;top:0;z-index:2;background:var(--rf-bg,#0b0d10);padding:4px 0}.workspace-expanded .rf-workspace-head{padding-top:2px}.workspace-expanded .rf-tool-pane :global(.rf-remote-terminal .terminal-canvas){height:clamp(22rem,65vh,75rem)}@media(max-width:600px){.rf-workspace.workspace-expanded{inset:4px;padding:8px}.workspace-expanded .rf-tool-pane :global(.rf-remote-terminal .terminal-canvas){height:60vh}}
  .rf-save-notice{position:fixed;right:16px;bottom:16px;z-index:1000;max-width:min(420px,calc(100vw - 32px));display:flex;align-items:center;gap:12px;padding:10px 14px;border:1px solid var(--rf-d2-border);border-radius:10px;background:var(--rf-surface,var(--surface,#1c2023));color:var(--rf-text,inherit);box-shadow:0 8px 32px #0005}
  .rf-tool-copy .rf-tool-transport{font-size:.72rem;color:var(--rf-d2-muted)}
  .rf-network-label{color:var(--rf-d2-muted);font-size:.76rem}
  .rf-api-credential-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,240px),1fr));gap:8px}
  .rf-api-credential-grid .rf-card-head{padding:8px;border:1px solid var(--rf-d2-border);border-radius:8px;gap:6px}
  .rf-api-credential-grid .button{font-size:.78rem}
</style>
