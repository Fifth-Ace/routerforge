<script>
  import { onMount, tick } from 'svelte';
  import { replaceState } from '$app/navigation';
  import SettingsDialog from '$lib/components/SettingsDialog.svelte';
  import {featureAvailability,featureReason} from '$lib/feature-availability.js';
  import ServerResourceChart from '$lib/components/ServerResourceChart.svelte';
  import SSHHostTrust from '$lib/components/SSHHostTrust.svelte';
  import SSHCredential from '$lib/components/SSHCredential.svelte';
  import ConnectionCheck from '$lib/components/ConnectionCheck.svelte';
  import RemoteTerminal from './RemoteTerminal.svelte';
  import RemoteFiles from './RemoteFiles.svelte';
  import RemoteProxy from './RemoteProxy.svelte';
  import RemoteSoftware from './RemoteSoftware.svelte';
  import Migration from './Migration.svelte';
  import ManagementAccess from './ManagementAccess.svelte';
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
  let terminalId='', terminalState='closed', filesId='', proxyId='', softwareId='', backupId='', transferOpen=false, workspaceExpanded='';
  const serverSections=['overview','network','connections','journal','terminal','files','proxy','software','backup','migration'];
  const toolSections=serverSections.slice(4,9);
  let restoreFrame=0;
  let listMode='cards', overviewMode='compact';
  const viewPreferenceKeys={list:'routerforge.server-manager.list-mode',overview:'routerforge.server-manager.overview-mode'};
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
  function saveLocation(){
    const u=new URL(location.href),old=u.searchParams.get('server');
    if(selectedId){u.searchParams.set('server',selectedId);u.searchParams.set('section',detailTab);}
    else{u.searchParams.delete('server');u.searchParams.delete('section');}
    if(old!==selectedId||!selectedId){u.searchParams.delete('backupSection');u.searchParams.delete('backupStorage');}
    if(u.href!==location.href)replaceState(u,{});
  }
  function selectSection(section){detailTab=serverSections.includes(section)?section:'overview';if(!toolSections.includes(detailTab))workspaceExpanded='';saveLocation();}
  function openDevice(id){closeRemoteViews();selectedId=id;settingsOpen=false;selectSection('overview');}
  function closeDevice(){closeRemoteViews();manualController?.abort();selectedId='';selectSection('overview');}
  function afterClose(tool){if(detailTab===tool){const next=[['terminal',terminalId],['files',filesId],['proxy',proxyId],['software',softwareId],['backup',backupId]].find(x=>x[1]);selectSection(next?.[0]||'overview');}}
  function closeTerminal(){terminalId='';terminalState='closed';afterClose('terminal');}
  function closeFiles(){filesId='';afterClose('files');}
  function closeProxy(){proxyId='';afterClose('proxy');}
  function closeSoftware(){softwareId='';afterClose('software');}
  function closeBackup(){backupId='';afterClose('backup');}
  function closeRemoteViews(){terminalId='';terminalState='closed';filesId='';proxyId='';softwareId='';backupId='';transferOpen=false;workspaceExpanded='';}
  function selectWorkspaceTool(id,tool){if(id===selectedId)selectSection(tool);}
  function restoreTool(){
    if(!toolSections.includes(detailTab))return;
    const d=data?.devices.find(x=>x.id===selectedId);
    if(!d)return;
    const api=d.connections.find(c=>apiAllowed(d,c,secureCredentialUI));
    const ssh=d.connections.find(c=>terminalAllowed(d,c,secureCredentialUI,manualResults[c.id]));
    const c=(detailTab==='backup'?health?.rfs_management:health?.rfs_native_tools)&&api||ssh;
    if(c)openWorkspaceTool(detailTab,d,c);
  }
  $: if(state==='ready'&&!busy&&secureCredentialUI&&selectedId&&toolSections.includes(detailTab))restoreTool();
  function scrollKey(){return 'rf.server.scroll:'+location.pathname+location.search;}
  function saveScroll(){try{sessionStorage.setItem(scrollKey(),String(window.scrollY));}catch{}}
  function restoreScroll(y){
    if(!(Number.isFinite(y)&&y>0))return;
    cancelAnimationFrame(restoreFrame);const deadline=performance.now()+4500;
    const apply=()=>{window.scrollTo(0,y);if(window.scrollY+2<y&&performance.now()<deadline)restoreFrame=requestAnimationFrame(apply);};
    restoreFrame=requestAnimationFrame(apply);
  }
  function stopScrollRestore(){cancelAnimationFrame(restoreFrame);}
  function apiAllowed(d,c,secure){return !!(secure&&d.enabled&&c?.enabled&&c.adapterId==='rfs-api'&&c.managementConfigured);}
  function openWorkspaceTool(tool,d,c){
    if(busy||editor||credentialEditor||credentialBusy||!c)return;
    if(c.adapterId==='rfs-api'&&!apiAllowed(d,c,secureCredentialUI)){if(secureCredentialUI)void openCredential(c);return;}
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
    const y=window.scrollY;closeRemoteViews();busy=true;++checkSequence;manualResults={};sshSignals={};state='loading';data=null;health=null;checks=[];limited=false;checksError=false;localAccessAllowed=false;localHTTPAllowed=false;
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
    if(state==='ready'){await tick();restoreTool();await tick();restoreScroll(y);}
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
    }catch(e){issue=e.message;}finally{busy=false;if(!editor){await refresh();if(bindAfter){const d=data?.devices.find(d=>d.connections.some(c=>c.id===bindAfter));const c=d?.connections.find(c=>c.id===bindAfter);if(c){openDevice(d.id);selectSection('connections');await openCredential(c);}}}}
  }
  async function openCredential(c,management=false){
    if (busy || editor || credentialEditor || credentialBusy) return;
    dialogOpener=document.activeElement;credentialBusy=true;issue='';notice='';credentialToken='';
    try {
      const r=await req(foundation+'/catalog');
      const row=r.current.catalog.connections.find(x=>x.id===c.id);
      if (!row || row.adapterId!=='rfs-api' || row.protocol!=='https' || row.endpoints.length!==1 || row.credentialRef!==null || row.endpoints[0].trustProfileRef!==null || !['','/','/api'].includes(row.endpoints[0].publicPath||'')) throw Error(tr('Нужно простое HTTPS-подключение RFS.','A simple RFS HTTPS connection is required.'));
      credentialEditor={id:c.id,etag:r.current.etag,host:row.endpoints[0].host,port:row.endpoints[0].port,configured:management?!!c.managementConfigured:!!(c.credentialConfigured||c.managementConfigured),management};
    }catch(e){issue=e.message;}finally{credentialBusy=false;}
  }
  function closeCredential(){credentialToken='';credentialEditor=null;issue='';}
  async function saveCredential(action){
    if (!credentialEditor || credentialBusy || !secureCredentialUI) return;
    if(action==='save'&&!/^[A-Za-z0-9_-]{43}$/.test(credentialToken)){issue=tr('Неверный формат токена RFS.','Invalid RFS token format.');return;}
    if(!confirm((action==='verify'?tr('Проверить и объединить сохранённые токены для ','Check and unify saved tokens for '):tr('Подтвердить изменение токена для ','Confirm token change for '))+credentialEditor.host+':'+credentialEditor.port+'?'))return;
    const e=credentialEditor;credentialBusy=true;issue='';
    try{
      const r=await req(base+(e.management?'/management-credential':'/rfs-credential'),{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({connectionId:e.id,etag:e.etag,confirm:e.id,action:!e.management&&action==='save'?'save-unified':action,token:action==='save'?credentialToken:''})});
      if(r.ok!==true)throw Error('RFS_CREDENTIAL_NOT_CONFIRMED');
      closeCredential();notice=action==='verify'?tr('Токены проверены.','Tokens checked.'):tr('Токен изменён.','Token changed.');if(terminalId===e.id)closeTerminal();if(filesId===e.id)closeFiles();if(proxyId===e.id)closeProxy();if(softwareId===e.id)closeSoftware();if(backupId===e.id)closeBackup();
      const next=await req(base+'/devices');if(next.schemaVersion!==1||!Array.isArray(next.devices))throw Error('CATALOG_CONTRACT');data=next;
    }catch(e){issue=({RFS_TOKEN_NOT_ACCEPTED:tr('Сервер отклонил токен. Проверьте токен или обновите RFS.','The server rejected the token. Check it or update RFS.'),RFS_ADDRESS_UNAVAILABLE:tr('Адрес сервера недоступен. Проверьте имя и IP.','Server address unavailable. Check the name and IP.'),RFS_TCP_UNAVAILABLE:tr('HTTPS-порт не отвечает. Включите внешний HTTPS API в RFS.','HTTPS port unavailable. Enable external HTTPS API in RFS.'),RFS_CONNECTION_TIMEOUT:tr('Сервер не ответил вовремя. Проверьте сеть и входящий порт.','Connection timed out. Check network and inbound port.'),RFS_TLS_UNTRUSTED:tr('Сертификат не доверен. Настройте доверенный TLS в RFS.','Untrusted certificate. Configure trusted TLS in RFS.'),RFS_TLS_NAME_MISMATCH:tr('Адрес не совпадает с сертификатом. Проверьте адрес HTTPS.','Address does not match the certificate. Check HTTPS endpoint.'),RFS_TLS_CERTIFICATE_INVALID:tr('Сертификат просрочен или недействителен.','Certificate expired or invalid.'),RFS_TLS_NOT_HTTPS:tr('На этом порту нет HTTPS.','This port does not speak HTTPS.'),HTTP_OR_TLS_FAILED:tr('Не удалось подключиться по HTTPS. Проверьте настройки RFS.','HTTPS connection failed. Check RFS settings.'),RFS_CAPABILITIES_UNAVAILABLE:tr('API не отвечает. Проверьте внешний HTTPS API.','API unavailable. Check external HTTPS API.'),RFS_CAPABILITIES_INVALID:tr('Сервер вернул неизвестный ответ API.','Server returned an invalid API response.')})[e.message]||e.message;credentialToken='';}finally{credentialBusy=false;}
  }
  function gib(v){return Number.isFinite(v)?(v/1073741824).toFixed(2)+' '+tr('ГиБ','GiB'):'—';}
  function speed(v){return Number.isFinite(v)?(v/1024).toFixed(1)+' '+tr('КиБ/с','KiB/s'):'—';}
  function arrayValue(value){if(Array.isArray(value))return value;return value==null?[]:[value];}
  function interfaceAddresses(item){return arrayValue(item?.addresses??item?.address??item?.ips).map(x=>typeof x==='string'?x:(x?.address||x?.ip||x?.value||'—')).filter(Boolean);}
  function networkPorts(metrics){const value=metrics?.listeningPorts??metrics?.ports??metrics?.listening;return Array.isArray(value)?value:[];}
  function networkRoutes(metrics){const value=metrics?.routes??metrics?.networkRoutes;return Array.isArray(value)?value:(Array.isArray(value?.routes)?value.routes:[]);}
  function portText(item){if(typeof item==='string')return item;return [item?.protocol,item?.port,item?.address||item?.host].filter(Boolean).join(' / ')||'—';}
  function routeText(item){if(typeof item==='string')return item;return [item?.destination||item?.to,item?.gateway,item?.interface||item?.dev].filter(Boolean).join(' · ')||'—';}
  function checkLabel(s){if(s==='auth-error')return tr('Ошибка авторизации','Authentication failed');if(s==='credentials-required')return tr('Требуется токен','Token required');if(s==='rate-limited')return tr('Лимит запросов','Rate limited');if(s==='invalid-response')return tr('Неверный ответ RFS','Invalid RFS response');return s==='up'?tr('Доступен','Reachable'):s==='http-error'?tr('HTTP ошибка','HTTP error'):s==='unsupported'?tr('Не поддерживается','Unsupported'):tr('Недоступен','Unreachable');}
  function restoreViewPreferences(){
    if(typeof window==='undefined')return;
    try{
      const savedList=localStorage.getItem(viewPreferenceKeys.list);
      const savedOverview=localStorage.getItem(viewPreferenceKeys.overview);
      if(savedList==='cards'||savedList==='table')listMode=savedList;
      if(savedOverview==='compact'||savedOverview==='detailed')overviewMode=savedOverview;
    }catch{}
  }
  function setListMode(mode){if(mode!=='cards'&&mode!=='table')return;listMode=mode;try{localStorage.setItem(viewPreferenceKeys.list,mode);}catch{}}
  function setOverviewMode(mode){if(mode!=='compact'&&mode!=='detailed')return;overviewMode=mode;try{localStorage.setItem(viewPreferenceKeys.overview,mode);}catch{}}
  onMount(()=>{
    restoreViewPreferences();
    const params=new URLSearchParams(location.search);
    if(params.get('view')==='doctor'){location.replace('/network-tools?view=distributed');return;}
    selectedId=params.get('server')||'';detailTab=serverSections.includes(params.get('section'))?params.get('section'):'overview';
    if(!selectedId)detailTab='overview';
    let savedY=0;try{if(performance.getEntriesByType('navigation')[0]?.type==='reload')savedY=Number(sessionStorage.getItem(scrollKey())||0);}catch{}
    window.addEventListener('pagehide',saveScroll);window.addEventListener('wheel',stopScrollRestore,{passive:true});window.addEventListener('touchstart',stopScrollRestore,{passive:true});window.addEventListener('keydown',stopScrollRestore);
    void refresh().then(()=>{if(state==='ready')restoreScroll(savedY);});
    const timer=setInterval(()=>{clockNow=Date.now();if(!busy&&!editor&&!credentialEditor&&!credentialBusy&&state==='ready'&&health?.monitoring&&health.polling_enabled){const c=new AbortController();const timeout=setTimeout(()=>c.abort(),5000);void loadChecks(c.signal).catch(()=>{if(!busy&&state==='ready')checksError=true;}).finally(()=>clearTimeout(timeout));}},15000);
    return ()=>{clearInterval(timer);clearTimeout(noticeTimer);controller?.abort();manualController?.abort();stopScrollRestore();window.removeEventListener('pagehide',saveScroll);window.removeEventListener('wheel',stopScrollRestore);window.removeEventListener('touchstart',stopScrollRestore);window.removeEventListener('keydown',stopScrollRestore);};
  });
</script>

{#snippet serverTabIcon(id)}
  <svg class="rf-tab-icon" viewBox="0 0 24 24" aria-hidden="true" focusable="false">
    {#if id==='overview'}<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>
    {:else if id==='network'}<rect x="9" y="3" width="6" height="5" rx="1"/><rect x="3" y="16" width="6" height="5" rx="1"/><rect x="15" y="16" width="6" height="5" rx="1"/><path d="M12 8v4M6 16v-4h12v4"/>
    {:else if id==='connections'}<path d="M9 3v5m6-5v5M7 8h10v3a5 5 0 0 1-10 0V8Zm5 8v5"/>
    {:else if id==='journal'}<path d="M3 12h4l3-7 4 14 3-7h4"/>
    {:else if id==='terminal'}<rect x="3" y="4" width="18" height="16" rx="2"/><path d="m7 9 3 3-3 3m6 0h4"/>
    {:else if id==='files'}<path d="M3 7a2 2 0 0 1 2-2h5l2 3h7a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2Z"/>
    {:else if id==='proxy'}<rect x="3" y="9" width="5" height="6" rx="1"/><rect x="16" y="3" width="5" height="6" rx="1"/><rect x="16" y="15" width="5" height="6" rx="1"/><path d="M8 12h4V6h4m-4 6v6h4"/>
    {:else if id==='software'}<path d="m12 3 9 5v8l-9 5-9-5V8l9-5Zm0 10 9-5M12 13 3 8m9 5v8"/>
    {:else if id==='migration'}<path d="M3 7h17m-5-5 5 5-5 5M21 17H4m5 5-5-5 5-5"/>
    {:else if id==='backup'}<rect x="3" y="3" width="18" height="5" rx="1"/><path d="M5 8v12h14V8m-9 4h4"/>{/if}
  </svg>
{/snippet}
{#snippet serverHeaderActions()}
  <div class="rf-actions rf-head-actions"><button class="button" type="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy||transferOpen} onclick={refresh}>{tr('Обновить','Refresh')}</button><button type="button" class="button" aria-expanded={settingsOpen} disabled={transferOpen} onclick={()=>settingsOpen=!settingsOpen}>{tr('Настройки','Settings')}</button>{#if state==='ready'&&!selectedDevice&&secureCredentialUI&&!transferOpen}<button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={openTransfer}>{tr('Перенос каталогов','Catalogue transfer')}</button>{/if}{#if state==='ready'&&!selectedDevice&&!transferOpen}<button type="button" class="button primary" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('wizard')}>{tr('Добавить сервер','Add server')}</button>{/if}</div>
{/snippet}
<svelte:head><title>RouterForge Server</title></svelte:head>
<div class="rf-server-hub-page" class:rf-server-selected={!!selectedDevice}>
  <div class="rf-dashboard-head"><div class="rf-header-identity">{#if selectedDevice}<button class="button rf-back-to-servers" type="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={closeDevice}>← {tr('Все серверы','All servers')}</button>{:else}<a class="rf-back" href="/integrations">← {tr('Интеграции','Integrations')}</a>{/if}<h1>{tr('Серверы','Servers')}</h1></div>{#if !selectedDevice}{@render serverHeaderActions()}{/if}</div>
  <section class="rf-service" class:rf-service-open={settingsOpen||!health} class:rf-service-quiet={!!selectedDevice&&!!health&&!settingsOpen&&(!issue||!!editor||!!credentialEditor)}>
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
      <div class="rf-toolbar"><label class="rf-server-search"><span>{tr('Поиск','Search')}</span><input class="rfu-control" bind:value={query} placeholder={tr('Имя, тип, тег','Name, kind, tag')}/></label><div class="rf-view-toggle" role="group" aria-label={tr('Режим списка серверов','Server list mode')} data-testid="server-list-mode"><button type="button" class:active={listMode==='cards'} aria-pressed={listMode==='cards'} onclick={()=>setListMode('cards')}>{tr('Карточки','Cards')}</button><button type="button" class:active={listMode==='table'} aria-pressed={listMode==='table'} onclick={()=>setListMode('table')}>{tr('Таблица','Table')}</button></div></div>{/if}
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
      {#if credentialEditor}<SettingsDialog title={credentialEditor.management?tr('Дополнительный токен управления (старый RFS)','Legacy management token'):tr('Токен доступа RFS','RFS access token')} {locale} busy={credentialBusy} close={closeCredential} error={issue} returnFocus={dialogOpener}><div class="rf-editor">
        {#if credentialEditor.management}<p>{tr('Включите управление в меню RFS → API RouterForge. Вставьте выданный управляющий токен. Токен мониторинга не меняется.','Enable management in RFS → RouterForge API. Enter the issued management token. The monitoring token is unchanged.')}</p>{:else}<p>{tr('Вставьте универсальный токен из меню RFS. RouterForge сам проверит его возможности. Токен только для мониторинга также поддерживается.','Enter the universal token from the RFS menu. RouterForge detects its scope automatically. A monitoring-only token is also supported.')}</p>{/if}<p>{credentialEditor.host}:{credentialEditor.port}</p>
        {#if secureCredentialUI}
          {#if localHTTPAllowed}<small>{tr('Локальный HTTP: данные передаются без транспортного шифрования.','Local HTTP: data is transmitted without transport encryption.')}</small>{/if}
          <label>{tr('Новый токен','New token')} <input class="rfu-control" disabled={credentialBusy} type="password" autocomplete="off" spellcheck="false" maxlength="43" bind:value={credentialToken}/></label>
          <div class="rf-actions"><button class="button primary" type="button" disabled={credentialBusy} onclick={()=>saveCredential('save')}>{tr('Сохранить токен','Save token')}</button><button class="button" type="button" disabled={credentialBusy} onclick={()=>saveCredential('remove')}>{tr('Удалить токен','Remove token')}</button>{#if !credentialEditor.management&&credentialEditor.configured}<button class="button" type="button" disabled={credentialBusy} onclick={()=>saveCredential('verify')}>{tr('Проверить и объединить токены','Check and unify tokens')}</button>{/if}</div>
        {:else}
          <p>{tr('Ввод токена доступен по внутреннему IP или через HTTPS с авторизацией root. Иначе используйте локальную команду через SSH.','Token entry is available on the private IP or over HTTPS with root authentication. Otherwise use the local SSH command.')}</p>
          {#if !credentialEditor.management}<code> /opt/bin/routerforge-server-manager --rfs-bind {credentialEditor.id}</code>{/if}
          <small>{tr('Передайте токен через stdin (скрытый ввод). Для удаления используйте --rfs-remove с тем же ID.','Pass the token on stdin (hidden input). To remove, use --rfs-remove with the same ID.')}</small>
        {/if}
        <button class="button" type="button" disabled={credentialBusy} onclick={closeCredential}>{tr('Закрыть','Close')}</button>
      </div></SettingsDialog>{/if}
      {#if limited}<p>{tr('Достигнут лимит: 32 активные проверки.','Limit reached: 32 active checks.')}</p>{/if}
      {#if !selectedDevice&&listMode==='table'}
      <div class="rf-server-table-wrap" data-testid="server-table-view"><table class="rf-server-table"><thead><tr><th>{tr('Сервер','Server')}</th><th>{tr('Адрес / система','Address / system')}</th><th>{tr('Состояние','State')}</th><th>CPU</th><th>RAM</th><th>{tr('Диск','Disk')}</th><th>{tr('Действия','Actions')}</th></tr></thead><tbody>{#each visibleDevices as d (d.id)}
        {@const primary=d.connections.find(c=>c.adapterId==='rfs-api'&&latestMetrics(byConnection[c.id]||[]))||d.connections.find(c=>c.adapterId==='rfs-api')||d.connections[0]}
        {@const reading=primary?latestMetrics(byConnection[primary.id]||[],clockNow,freshness[primary.id]):null}{@const values=metricValues(reading?.sample?.metrics)}
        <tr><td><strong>{d.name||'—'}</strong><small>{d.kind?names[d.kind]?.[locale==='ru'?0:1]||d.kind:'—'}</small></td><td><span>{primary?.endpoints?.[0]?.host||'—'}{primary?.endpoints?.[0]?.port?':'+primary.endpoints[0].port:''}</span><small>{reading?.sample?.metrics?.system?.os||'—'}</small></td><td><span class="rf-status" class:good={deviceStates[d.id]==='online'} class:bad={['offline','attention','mixed'].includes(deviceStates[d.id])}><span class="rf-dot"></span>{statusLabel(deviceStates[d.id])}</span></td><td>{numberPercent(values.cpu)}</td><td>{numberPercent(values.ram)}</td><td>{numberPercent(values.disk)}</td><td><button class="button" type="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openDevice(d.id)}>{tr('Открыть','Open')}</button></td></tr>
      {:else}<tr><td colspan="7" class="rf-empty">{data.devices.length?tr('Ничего не найдено','No matching devices'):tr('Каталог пуст. Добавьте первый сервер.','Catalogue empty. Add your first server.')}</td></tr>{/each}</tbody></table></div>
      {:else}
      <div class="rf-server-grid" class:rf-detail-grid={!!selectedDevice} data-testid="server-card-view">
        {#each visibleDevices as d (d.id)}
          {@const active=selectedId===d.id}
          {@const api=d.connections.find(c=>c.adapterId==='rfs-api'&&c.enabled&&c.managementConfigured)||d.connections.find(c=>c.adapterId==='rfs-api'&&c.enabled)}
          {@const primary=d.connections.find(c=>c.adapterId==='rfs-api'&&latestMetrics(byConnection[c.id]||[]))||d.connections.find(c=>c.adapterId==='rfs-api')||d.connections[0]}
          {@const history=primary?byConnection[primary.id]||[]:[]}
          {@const last=history.at(-1)}{@const lastFresh=!!health?.polling_enabled&&!checksError&&evidenceFresh(last,clockNow,freshness[primary?.id])}{@const reading=latestMetrics(history,clockNow,freshness[primary?.id])}{@const m=reading?.sample.metrics}{@const values=metricValues(m)}{@const net=preferredInterface(m,primary?interfaces[primary.id]:undefined)}{@const series=historySeries(history,net?.interface||'')}{@const windowSeries=chartWindow(series,historyMinutes)}
          <article class="rf-device" class:rf-device-detail={active}>
            <div class="rf-card-head rf-device-head"><div class="rf-device-identity"><span class="rf-server-icon" aria-hidden="true"><svg viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" stroke-width="1.6"><rect x="3" y="3" width="18" height="7" rx="2"/><rect x="3" y="14" width="18" height="7" rx="2"/><path d="M6 6.5h.01M6 17.5h.01M10 6.5h7M10 17.5h7" stroke-linecap="round"/></svg></span><div><h3>{d.name}</h3><small>{m?.system?.os||names[d.kind]?.[locale==='ru'?0:1]||d.kind}{#if d.tags.length} · {d.tags.join(' · ')}{/if}</small></div></div><span class="rf-status" class:good={deviceStates[d.id]==='online'} class:bad={['offline','attention','mixed'].includes(deviceStates[d.id])}><span class="rf-dot"></span>{statusLabel(deviceStates[d.id])}</span>{#if active}{@render serverHeaderActions()}{/if}</div>
{#if active}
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
  {@const tools = [{id:'terminal',available:health?.ssh_terminal||health?.rfs_native_tools,title:tr('Терминал','Terminal'),label:tr('Открыть терминал','Open terminal'),desc:tr('Интерактивная консоль','Interactive console'),opened:!!terminalId},{id:'files',available:health?.sftp||health?.rfs_native_tools,title:tr('Файлы','Files'),label:tr('Открыть файлы','Open files'),desc:'Commander / Explorer',opened:!!filesId},{id:'proxy',available:health?.reverse_proxy||health?.rfs_native_tools,title:'Reverse Proxy',label:'Reverse Proxy Manager',desc:'Nginx · HTTP / HTTPS',opened:!!proxyId},{id:'software',available:health?.reverse_proxy||health?.rfs_native_tools,title:tr('Приложения','Software'),label:'Software Manager',desc:tr('ПО · Версии · Обновления','Apps · Versions · Updates'),opened:!!softwareId},{id:'backup',available:health?.backup_engine,title:tr('Бэкапы','Backups'),label:tr('Резервное копирование','Backup Center'),desc:tr('Снимки · Задания · Восстановление','Snapshots · Tasks · Restore'),opened:!!backupId}].map(t=>({...t,access:featureAvailability({allowed:secureCredentialUI&&d.enabled,supported:!!t.available,dependency:!!targets[t.id]&&(t.id==='backup'?!!(api||ssh):!!(ssh||health?.rfs_native_tools&&api)),unsupportedReason:'update-module',dependencyReason:'connection'})}))}
  {@const activeTool = tools.find(t=>t.id===detailTab&&t.opened)?.id || ''}
  <section class="rf-workspace rf-tool-shell" class:workspace-expanded={workspaceExpanded===d.id} aria-label={tr('Разделы сервера','Server sections')}>
    <div class="rf-workspace-bar">
      <nav class="rf-workspace-tabs" aria-label={tr('Разделы сервера','Server sections')}>
        {#each [{id:'overview',title:tr('Обзор','Overview')},{id:'network',title:tr('Сеть','Network')},{id:'connections',title:tr('Подключения','Connections')},{id:'journal',title:tr('Проверки','Checks')}] as section}
          <button type="button" class:active={detailTab===section.id} aria-pressed={detailTab===section.id} disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>selectSection(section.id)}>{@render serverTabIcon(section.id)}<span class="rf-tab-label">{section.title}</span></button>
        {/each}
        {#if api&&health?.rfs_management}
          <button type="button" class:active={detailTab==='migration'} aria-pressed={detailTab==='migration'} aria-label={tr('Миграция','Migration')} disabled={busy||!!editor||!!credentialEditor||credentialBusy||!secureCredentialUI} onclick={()=>apiAllowed(d,api,secureCredentialUI)?selectSection('migration'):openCredential(api)}>{@render serverTabIcon('migration')}<span class="rf-tab-label">{tr('Миграция','Migration')}</span></button>
        {/if}
        {#each tools as tool (tool.id)}
          <button type="button" class:active={detailTab===tool.id} aria-label={tool.label} title={tool.access.enabled?tool.desc+(targets[tool.id]?' · '+(targets[tool.id].adapterId==='rfs-api'?'RFS API':'SSH'):''):featureReason(tool.access.reason,tr)} aria-pressed={detailTab===tool.id} data-tool={tool.id} disabled={busy||!!editor||!!credentialEditor||credentialBusy||!tool.access.enabled} onclick={()=>openWorkspaceTool(tool.id,d,targets[tool.id])}>{@render serverTabIcon(tool.id)}<span class="rf-tab-label">{tool.title}</span>{#if tool.opened}<span class="rf-dot live" aria-hidden="true"></span>{/if}</button>
        {/each}
        {#if activeTool}<button type="button" class="rf-workspace-expand button" aria-pressed={workspaceExpanded===d.id} aria-label={workspaceExpanded===d.id?tr('Свернуть рабочую область','Restore workspace'):tr('Развернуть рабочую область','Expand workspace')} title={workspaceExpanded===d.id?tr('Свернуть рабочую область','Restore workspace'):tr('Развернуть рабочую область','Expand workspace')} onclick={()=>workspaceExpanded=workspaceExpanded===d.id?'':d.id}><svg viewBox="0 0 24 24" aria-hidden="true">{#if workspaceExpanded===d.id}<path d="M4 10h6V4m4 0v6h6M4 14h6v6m4 0v-6h6"/>{:else}<path d="M4 10V4h6m4 0h6v6M4 14v6h6m4 0h6v-6"/>{/if}</svg></button>{/if}
      </nav>
    </div>
    {#each [...new Set(tools.filter(t=>!t.access.enabled).map(t=>t.access.reason))] as reason}<small class="rf-stale" data-testid="server-tool-unavailable">{tools.filter(t=>t.access.reason===reason).map(t=>t.title).join(', ')}: {featureReason(reason,tr)}</small>{/each}
    {#if detailTab==='migration'}
      {#if apiAllowed(d,api,secureCredentialUI)&&health?.rfs_management}
        {#key api.id+':'+data.generation}<Migration devices={data.devices} connectionId={api.id} generation={data.generation} {req} {locale} choose={id=>{openDevice(id);selectSection('migration');}}/>{/key}
      {:else}<small>{tr('Нужен токен управления RFS.','An RFS management token is required.')}</small>{/if}
    {/if}
    {#if toolSections.includes(detailTab)&&!activeTool}<div class="rf-empty" role="status">{tr('Инструмент пока не подключён. Выберите его вкладку или проверьте настройки подключения.','The tool is not connected yet. Select its tab or check connection settings.')}</div>{/if}
      {#if terminalConnection}<div class="rf-tool-pane" data-pane="terminal" hidden={activeTool!=='terminal'}>{#if health?.rfs_native_tools&&api&&usableSSH}<div class="rf-card-head"><small>{terminalConnection.adapterId==='rfs-api'?'RFS API':'SSH'}</small><button type="button" class="button" onclick={()=>{if(terminalConnection.adapterId==='rfs-api')terminalId=usableSSH.id;else if(apiAllowed(d,api,secureCredentialUI))terminalId=api.id;else openCredential(api);}}>{terminalConnection.adapterId==='rfs-api'?tr('Перейти на SSH','Use SSH'):tr('Перейти на API','Use API')}</button></div>{/if}{#key terminalId}<RemoteTerminal connectionId={terminalId} native={terminalConnection.adapterId==='rfs-api'} {locale} allowed={toolAllowed(d,terminalConnection,secureCredentialUI,manualResults[terminalConnection.id])} generation={data?.generation} {req} change={(next)=>terminalChanged(terminalConnection.id,next,terminalConnection.adapterId==='rfs-api')} close={closeTerminal}/>{/key}</div>{/if}
      {#if filesConnection}<div class="rf-tool-pane" data-pane="files" hidden={activeTool!=='files'}>{#if health?.rfs_native_tools&&api&&usableSSH}<div class="rf-card-head"><small>{filesConnection.adapterId==='rfs-api'?'RFS API':'SSH'}</small><button type="button" class="button" onclick={()=>{if(filesConnection.adapterId==='rfs-api')filesId=usableSSH.id;else if(apiAllowed(d,api,secureCredentialUI))filesId=api.id;else openCredential(api);}}>{filesConnection.adapterId==='rfs-api'?tr('Перейти на SSH','Use SSH'):tr('Перейти на API','Use API')}</button></div>{/if}{#key filesId}<RemoteFiles connectionId={filesId} native={filesConnection.adapterId==='rfs-api'} {locale} allowed={toolAllowed(d,filesConnection,secureCredentialUI,manualResults[filesConnection.id])} generation={data?.generation} {req} change={(next)=>filesChanged(filesConnection.id,next,filesConnection.adapterId==='rfs-api')} close={closeFiles}/>{/key}</div>{/if}
      {#if proxyConnection}<div class="rf-tool-pane" data-pane="proxy" hidden={activeTool!=='proxy'}>{#if health?.rfs_native_tools&&api&&usableSSH}<div class="rf-card-head"><small>{proxyConnection.adapterId==='rfs-api'?'RFS API':'SSH'}</small><button type="button" class="button" onclick={()=>{if(!confirm(tr('Сменить канал управления? Если операция уже запущена, проверьте её состояние перед повтором.','Switch management channel? Check the state of any running operation before retrying.')))return;if(proxyConnection.adapterId==='rfs-api')proxyId=usableSSH.id;else if(apiAllowed(d,api,secureCredentialUI))proxyId=api.id;else openCredential(api);}}>{proxyConnection.adapterId==='rfs-api'?tr('Перейти на SSH','Use SSH'):tr('Перейти на API','Use API')}</button></div>{/if}{#key proxyId}<RemoteProxy connectionId={proxyId} native={proxyConnection.adapterId==='rfs-api'} {locale} allowed={toolAllowed(d,proxyConnection,secureCredentialUI,manualResults[proxyConnection.id])} generation={data?.generation} {req} close={closeProxy}/>{/key}</div>{/if}
      {#if softwareConnection}<div class="rf-tool-pane" data-pane="software" hidden={activeTool!=='software'}>{#if health?.rfs_native_tools&&api&&usableSSH}<div class="rf-card-head"><small>{softwareConnection.adapterId==='rfs-api'?'RFS API':'SSH'}</small><button type="button" class="button" onclick={()=>{if(!confirm(tr('Сменить канал управления? Если операция уже запущена, проверьте её состояние перед повтором.','Switch management channel? Check the state of any running operation before retrying.')))return;if(softwareConnection.adapterId==='rfs-api')softwareId=usableSSH.id;else if(apiAllowed(d,api,secureCredentialUI))softwareId=api.id;else openCredential(api);}}>{softwareConnection.adapterId==='rfs-api'?tr('Перейти на SSH','Use SSH'):tr('Перейти на API','Use API')}</button></div>{/if}{#key softwareId}<RemoteSoftware connectionId={softwareId} native={softwareConnection.adapterId==='rfs-api'} {locale} allowed={toolAllowed(d,softwareConnection,secureCredentialUI,manualResults[softwareConnection.id])} generation={data?.generation} {req} summary={(next)=>rememberSoftware(d.id,softwareConnection.id,next)} close={closeSoftware}/>{/key}</div>{/if}
      {#if health?.backup_engine&&backupId&&backupConnection}<div class="rf-tool-pane" data-pane="backup" hidden={activeTool!=='backup'}>
        <div class="rf-card-head"><small>{backupConnection.adapterId==='rfs-api'?tr('Управление через RFS API','Managed via RFS API'):tr('Управление через SSH','Managed via SSH')}</small>{#if api&&health?.rfs_management}<div class="rf-actions">{#if backupConnection.adapterId==='rfs-api'&&usableSSH}<button class="button" type="button" onclick={()=>backupId=usableSSH.id}>{tr('Перейти на SSH','Use SSH')}</button>{:else if backupConnection.adapterId==='ssh-linux'}<button class="button" type="button" onclick={()=>apiAllowed(d,api,secureCredentialUI)?backupId=api.id:openCredential(api)}>{tr('Перейти на API','Use API')}</button>{/if}</div>{/if}</div>
        {#key backupId}<RemoteBackup active={detailTab==='backup'} connectionId={backupId} native={backupConnection.adapterId==='rfs-api'} {locale} allowed={backupConnection.adapterId==='rfs-api'?apiAllowed(d,backupConnection,secureCredentialUI):terminalAllowed(d,backupConnection,secureCredentialUI,manualResults[backupId])} generation={data?.generation} {req} close={closeBackup}/>{/key}
      </div>{/if}
    </section>
{/if}
            {#if !active||detailTab==='overview'}
              {#if primary}<div class="rf-card-head rf-meta"><strong>{adapterLabel(primary.adapterId)}</strong>{#if last}<span class="rf-check-result" class:good={last.status==='up'&&lastFresh}>{#if !lastFresh}{tr('Последняя проверка: ','Last check: ')}{/if}{checkLabel(last.status)} · {last.latencyMs} ms {#if !lastFresh}· {tr('Устарело','Stale')}{/if} {last.httpStatus?'· HTTP '+last.httpStatus:''}</span>{/if}</div>{/if}
              {#if !d.connections.some(c=>byConnection[c.id]?.length)}<small>{tr('Доступность не проверялась','Availability not checked')}</small>{/if}
              {#if active&&apiAllowed(d,api,secureCredentialUI)}
                {#key api.id+':'+data.generation}<ManagementAccess connectionId={api.id} generation={data.generation} {req} {locale}/>{/key}
              {/if}
              {#if m}
                <div class="rf-metrics">{#each [{label:'CPU',value:values.cpu},{label:'RAM',value:values.ram},{label:tr('Диск /','Disk /'),value:values.disk}] as item}<div class="rf-gauge"><svg viewBox="0 0 100 100" aria-hidden="true"><circle cx="50" cy="50" r="39" fill="none" stroke="currentColor" stroke-opacity=".14" stroke-width="8"/>{#if item.value!=null}<circle class="rf-gauge-fill" cx="50" cy="50" r="39" fill="none" stroke={gaugeColor(item.value)} stroke-width="8" stroke-linecap="round" stroke-dasharray={`${item.value*2.450442} 245.0442`} transform="rotate(-90 50 50)"/>{/if}<text x="50" y="55" text-anchor="middle" fill="currentColor" font-size="17" font-weight="650">{numberPercent(item.value)}</text></svg><small>{item.label}</small></div>{/each}</div>
                {#if reading.stale||checksError}<small class="rf-stale">{tr('Последний успешный снимок — данные могут быть устаревшими','Last successful snapshot — data may be stale')}</small>{/if}
                {#if net}<div class="rf-net-summary"><div class="rf-card-head"><small>{tr('Сеть','Network')} · {net.interface}</small></div><div class="rf-net-values"><div><small class="rf-rx">↓ {tr('Приём','RX')}</small><strong>{speed(net.rxBps)}</strong></div><div><small class="rf-tx">↑ {tr('Передача','TX')}</small><strong>{speed(net.txBps)}</strong></div></div></div>{/if}
                <div class="rf-card-head rf-meta"><small>{tr('Время работы','Uptime')}: {uptime(m)}</small><small>{reading.sample.partial?tr('Частичный снимок','Partial snapshot'):tr('Снимок','Snapshot')} · {new Date(reading.sample.observedAt||reading.sample.at).toLocaleTimeString(locale==='ru'?'ru-RU':'en-US')}</small></div>
                {#if active}<div class="rf-detail"><div class="rf-card-head"><small>{m.system?.os||'—'} · {m.system?.arch||'—'}</small><small>RAM {gib(m.memory?.usedBytes)} / {gib(m.memory?.totalBytes)}</small></div><div class="rf-overview-toolbar"><h4>{tr('История нагрузки','Resource history')} ({series.filter(x=>['cpu','ram','rx','tx'].some(k=>x[k]!=null)).length}/{series.length})</h4><div class="rf-view-toggle" role="group" aria-label={tr('Плотность графиков','Chart density')} data-testid="overview-mode-toggle"><button type="button" class:active={overviewMode==='compact'} aria-pressed={overviewMode==='compact'} onclick={()=>setOverviewMode('compact')}>{tr('Компактно','Compact')}</button><button type="button" class:active={overviewMode==='detailed'} aria-pressed={overviewMode==='detailed'} onclick={()=>setOverviewMode('detailed')}>{tr('Подробно','Detailed')}</button></div></div>
                  <div class="rf-card-head rf-history-toolbar">{#if net}<label class="rf-interface-select">{tr('Основной интерфейс','Primary interface')} <select class="rfu-control" aria-label={tr('Основной интерфейс','Primary interface')} value={net.interface} onchange={e=>setInterface(primary.id,e.currentTarget.value)}>{#each m.network||[] as n}<option value={n.interface}>{n.interface}</option>{/each}</select></label>{/if}
                  <label class="rf-interface-select">{tr('Период','Period')} <select class="rfu-control" aria-label={tr('Период','Period')} bind:value={historyMinutes}>{#each [2,5,15,30,0] as min}<option value={min}>{min?min+' '+tr('мин','min'):tr('Вся история','All history')}</option>{/each}</select></label></div>
                  <div class="rf-charts" class:rf-charts-detailed={overviewMode==='detailed'} data-testid="server-resource-charts">
                    <ServerResourceChart compact={overviewMode==='compact'} rows={windowSeries} label="CPU" {locale} ceiling={chartCeiling(windowSeries,['cpu'],true)} series={[{key:'cpu',label:'CPU',color:'#6398ec',current:values.cpu}]}/>
                    <ServerResourceChart compact={overviewMode==='compact'} rows={windowSeries} label="RAM" {locale} series={[{key:'ram',label:'RAM',color:'#42bc88',current:values.ram}]}/>
                    <ServerResourceChart compact={overviewMode==='compact'} rows={windowSeries} label={tr('Диск /','Disk /')} {locale} series={[{key:'disk',label:tr('Диск','Disk'),color:'#a795eb',current:values.disk}]}/>
                    <ServerResourceChart compact={overviewMode==='compact'} rows={windowSeries} label={tr('Подкачка','Swap')} {locale} series={[{key:'swap',label:tr('Подкачка','Swap'),color:'#e6a14b',current:metricValues(m).swap??null}]}/>
                    {#if net}<ServerResourceChart wide compact={overviewMode==='compact'} rows={windowSeries} label={tr('Скорость передачи трафика','Network throughput')+' · '+net.interface} {locale} kind="speed" ceiling={chartCeiling(windowSeries,['rx','tx'])} series={[{key:'rx',label:'↓ '+tr('Приём','RX'),color:'#42bc88',current:net.rxBps},{key:'tx',label:'↑ '+tr('Передача','TX'),color:'#6398ec',current:net.txBps}]} totals={{rx:net.rxBytes,tx:net.txBytes}}/>{/if}
                  </div><small>{tr('До 60 проверок в RAM. Период ограничен накопленными замерами; среднее — по доступным точкам, пропуски не заполняются.','Up to 60 checks in RAM. Period is limited to collected samples; averages use available points, gaps stay missing.')}</small></div>{/if}
              {:else}<div class="rf-empty-metrics">{tr('Метрики пока недоступны','Metrics not available yet')}</div>{/if}
              {#if !active}<button class="button rf-open-device" type="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openDevice(d.id)}>{tr('Подробнее','Details')} <span aria-hidden="true">→</span></button>{/if}
            {:else if detailTab==='network'}
              <div class="rf-detail"><div class="rf-card-head"><h4>{tr('Сеть','Network')}</h4>{#if reading?.stale||checksError}<small class="rf-stale">{tr('Данные могут быть устаревшими','Data may be stale')}</small>{/if}</div><div class="rf-network-columns"><section class="rf-network-panel"><h5>{tr('Интерфейсы и адреса','Interfaces and addresses')}</h5>{#if m?.network?.length}<div class="rf-network-row rf-network-label"><strong>{tr('Интерфейс','Interface')}</strong><span>{tr('Адреса','Addresses')}</span><span>{tr('Трафик','Traffic')}</span></div>{#each m.network as n}<div class="rf-network-row"><strong>{n.interface||'—'}</strong><span>{interfaceAddresses(n).join(', ')||'—'}</span><span>↓ {speed(n.rxBps)} · ↑ {speed(n.txBps)}</span></div>{/each}{:else}<small>{tr('Нет сетевых метрик','No network metrics')}</small>{/if}</section><section class="rf-network-panel"><h5>{tr('Прослушиваемые порты','Listening ports')}</h5>{#if networkPorts(m).length}{#each networkPorts(m) as port}<div class="rf-network-row rf-network-one"><strong>{portText(port)}</strong><span>{port?.process||port?.service||'—'}</span></div>{/each}{:else}<small>{tr('Нет данных о прослушиваемых портах','Listening port data unavailable')}</small>{/if}</section></div><section class="rf-network-panel"><h5>{tr('Маршруты','Routes')}</h5>{#if networkRoutes(m).length}{#each networkRoutes(m) as route}<div class="rf-network-row rf-network-one"><strong>{routeText(route)}</strong><span>{route?.metric!=null?route.metric:'—'}</span></div>{/each}{:else}<small>{tr('Нет данных о маршрутах','Route data unavailable')}</small>{/if}</section><details class="rf-network-details"><summary>{tr('IPv6, политики и firewall','IPv6, policies and firewall')}</summary><p><small>{tr('Подробные данные отображаются только если их вернул текущий снимок.','Details are shown only when returned by the current snapshot.')}</small></p><pre>{JSON.stringify({ipv6:m?.ipv6??null,policies:m?.policies??null,firewall:m?.firewall??null},null,2)}</pre></details></div>
            {:else if detailTab==='connections'}
              <div class="rf-detail"><div class="rf-card-head"><h4>{tr('Подключения','Connections')} ({d.connections.length})</h4>{#if health?.manual_checks}<button class="button" type="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy||!secureCredentialUI||!d.enabled||!d.connections.some(c=>c.enabled)} onclick={()=>manualCheck(d.connections)}>{tr('Проверить все подключения','Check all connections')}</button>{/if}</div>{#each d.connections as c (c.id)}{@const check=byConnection[c.id]?.at(-1)}<div class="rf-connection"><div class="rf-card-head"><strong>{adapterLabel(c.adapterId)}</strong><small>{c.protocol.toUpperCase()} · {c.enabled?tr('Включено','Enabled'):tr('Выключено','Disabled')}</small></div>{#if health?.manual_checks}<ConnectionCheck connection={c} deviceEnabled={d.enabled} result={manualResults[c.id]||null} automatic={check||null} now={clockNow} freshUntil={freshness[c.id]} polling={!!health?.polling_enabled} readFailed={checksError} {locale} disabled={busy||!!editor||!!credentialEditor||credentialBusy||!secureCredentialUI} checking={manualBusyId===c.id} sessionState={terminalId===c.id?terminalState:'closed'} run={()=>manualCheck([c])}/>{:else if check}<small>{checkLabel(check.status)} · {check.latencyMs} ms {check.error||''}</small>{/if}{#if c.adapterId==='rfs-api'&&health?.rfs_api}<div class="rf-api-credential-grid"><div class="rf-card-head"><small>{c.unifiedToken?tr('Универсальный токен · мониторинг и управление','Universal token · monitoring and management'):c.credentialConfigured?(c.managementConfigured?tr('Раздельные токены (совместимость)','Separate tokens (compatibility)'):tr('Токен мониторинга','Monitoring token')):tr('Токен не привязан','Token not bound')}</small><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openCredential(c)}>{tr('Настроить токен','Configure token')}</button></div>{#if health?.rfs_management&&!c.unifiedToken}<details><summary>{tr('Дополнительные настройки старых RFS','Legacy RFS settings')}</summary><div class="rf-card-head"><small>{c.managementConfigured?tr('Управление настроено','Management configured'):tr('Дополнительный токен управления не задан','Legacy management token not set')}</small><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy||!secureCredentialUI} onclick={()=>openCredential(c,true)}>{tr('Настроить управление','Configure management')}</button></div></details>{/if}</div>{/if}{#if c.protocol==='ssh'&&c.adapterId==='ssh-linux'&&health?.ssh_host_trust}<div class="rf-ssh-setup">{#if localHTTPAllowed}<small>{tr('Локальный HTTP: данные передаются без транспортного шифрования.','Local HTTP: data is transmitted without transport encryption.')}</small>{/if}<SSHHostTrust connectionId={c.id} {locale} secure={secureCredentialUI} disabled={busy||!!editor||!!credentialEditor||credentialBusy} change={(next,action)=>updateSSH(c.id,'trust',next,action)} {req}/>{#if health?.ssh_credentials}<SSHCredential connectionId={c.id} {locale} secure={secureCredentialUI} disabled={busy||!!editor||!!credentialEditor||credentialBusy} openSignal={sshSignals[c.id]||0} change={(next,action)=>updateSSH(c.id,'profile',next,action)} {req}/>{/if}</div>{/if}<div class="rf-actions"><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('connection',d.id,c.id)}>{tr('Изменить подключение','Edit connection')}</button><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('delete-connection',d.id,c.id)}>{tr('Удалить подключение','Delete connection')}</button></div></div>{:else}<small>{tr('Нет подключений','No connections')}</small>{/each}<div class="rf-actions"><button type="button" class="button primary" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('connection',d.id)}>{tr('Добавить подключение','Add connection')}</button><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('device',d.id)}>{tr('Изменить','Edit')}</button><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('delete-device',d.id)}>{tr('Удалить','Delete')}</button></div></div>
            {:else if detailTab==='journal'}<div class="rf-detail"><h4>{tr('Последние проверки','Recent checks')}</h4>{#each d.connections as c (c.id)}<div class="rf-connection"><strong>{adapterLabel(c.adapterId)}</strong>{#each [...(byConnection[c.id]||[])].reverse() as row}<div class="rf-network-row"><small>{new Date(row.at).toLocaleTimeString()}</small><span>{checkLabel(row.status)} · {row.latencyMs} ms</span><small>{row.error||''}</small></div>{:else}<small>{tr('Нет проверок','No checks')}</small>{/each}</div>{:else}<small>{tr('Нет подключений','No connections')}</small>{/each}</div>{/if}
          </article>
        {:else}<p class="rf-empty">{data.devices.length?tr('Ничего не найдено','No matching devices'):tr('Каталог пуст. Добавьте первый сервер.','Catalogue empty. Add your first server.')}</p>{/each}
      </div>
      {/if}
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

  .rf-workspace{min-width:0;border:1px solid var(--rf-d2-border);border-radius:12px;background:var(--rf-bg,#0b0d10);padding:10px;display:grid;gap:10px;box-sizing:border-box}.rf-workspace-head{display:flex;align-items:center;justify-content:space-between;gap:8px;flex-wrap:wrap;padding:4px 2px}.rf-workspace-head strong{font-size:.9rem}.rf-workspace-head small{font-size:.74rem;overflow-wrap:anywhere}
  .rf-workspace-tabs{display:flex;gap:4px;align-items:center;flex-wrap:wrap;border-bottom:1px solid var(--rf-d2-border);padding-bottom:5px;min-width:0}.rf-workspace-tabs button{font:inherit;font-size:.82rem;display:flex;align-items:center;gap:6px;min-width:0;max-width:100%;border:1px solid transparent;border-radius:7px;background:transparent;color:inherit;padding:8px 11px;cursor:pointer}.rf-workspace-tabs button.active{background:#42bc8818;color:var(--rf-success,#42bc88);border-color:#42bc884d}.rf-workspace-tabs button:hover:not(.active){border-color:var(--rf-d2-border)}.rf-workspace-tabs button:focus-visible{outline:2px solid var(--rf-success,#42bc88);outline-offset:1px}
  .rf-tool-pane{min-width:0;max-width:100%;width:100%}.rf-tool-pane[hidden]{display:none!important}.rf-tool-pane :global(.rf-remote-terminal),.rf-tool-pane :global(.rf-remote-files),.rf-tool-pane :global(.rf-remote-proxy){border-color:transparent;padding:4px;box-sizing:border-box}.rf-tool-pane :global(.expanded){border-color:var(--rf-d2-border)}
  .rf-ssh-setup{display:flex;flex-wrap:wrap;align-items:flex-start;gap:8px;width:100%;min-width:0;padding-top:10px;border-top:1px solid var(--rf-d2-border)}.rf-ssh-setup>small{width:100%;font-size:.76rem;color:var(--rf-d2-muted,#9099a5)}.rf-ssh-setup :global(.ssh-trust),.rf-ssh-setup :global(.ssh-credential){flex:1 1 270px;min-width:0;max-width:100%}
  .rf-connection{padding:14px;gap:10px;background:var(--rf-panel,var(--panel,transparent));border-radius:12px}.rf-connection>.rf-card-head:first-child{padding-bottom:8px;border-bottom:1px solid var(--rf-d2-border)}.rf-connection>.rf-actions{justify-content:flex-end;gap:6px}.rf-connection>.rf-actions>.button{font-size:.78rem}.rf-connection :global(.rf-check-summary){min-width:0;overflow-wrap:anywhere}
  @media(max-width:600px){.rf-workspace{padding:5px}.rf-tool-pane :global(.rf-remote-terminal),.rf-tool-pane :global(.rf-remote-files),.rf-tool-pane :global(.rf-remote-proxy){padding:2px}.rf-workspace-head{padding-inline:1px}}
  .rf-workspace-bar{min-width:0;display:grid;gap:7px}.rf-workspace-head>div{display:grid;gap:3px;min-width:0}.rf-workspace-expand.button{display:grid;place-items:center;padding:7px;min-width:34px;flex:none}.rf-workspace-expand svg,.rf-workspace-tabs svg{width:17px;height:17px;stroke:currentColor;fill:none;stroke-width:1.75;stroke-linecap:round;stroke-linejoin:round;flex:none}.rf-workspace.workspace-expanded{position:fixed;inset:12px;z-index:899;overflow:auto;align-content:start;width:auto;max-width:none;box-shadow:0 0 0 100vmax #0009;background:var(--rf-bg,#0b0d10)}.workspace-expanded .rf-workspace-bar{position:sticky;top:0;z-index:2;background:var(--rf-bg,#0b0d10);padding:4px 0}.workspace-expanded .rf-workspace-head{padding-top:2px}.workspace-expanded .rf-tool-pane :global(.rf-remote-terminal .terminal-canvas){height:clamp(22rem,65vh,75rem)}@media(max-width:600px){.rf-workspace.workspace-expanded{inset:4px;padding:8px}.workspace-expanded .rf-tool-pane :global(.rf-remote-terminal .terminal-canvas){height:60vh}}
  .rf-save-notice{position:fixed;right:16px;bottom:16px;z-index:1000;max-width:min(420px,calc(100vw - 32px));display:flex;align-items:center;gap:12px;padding:10px 14px;border:1px solid var(--rf-d2-border);border-radius:10px;background:var(--rf-surface,var(--surface,#1c2023));color:var(--rf-text,inherit);box-shadow:0 8px 32px #0005}

  .rf-network-label{color:var(--rf-d2-muted);font-size:.76rem}
  .rf-api-credential-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,240px),1fr));gap:8px}
  .rf-api-credential-grid .rf-card-head{padding:8px;border:1px solid var(--rf-d2-border);border-radius:8px;gap:6px}
  .rf-api-credential-grid .button{font-size:.78rem}
  .rf-workspace.rf-tool-shell:not(.workspace-expanded){border:0;padding:0;background:transparent;gap:12px;}
  .rf-server-hub-page.rf-server-selected{width:100%;max-width:none;margin-inline:0;box-sizing:border-box;}
  .rf-detail-grid{width:100%;max-width:none;}
  .rf-server-selected{gap:6px;row-gap:6px;}
  .rf-server-selected .rf-dashboard-head{margin:0 0 4px;gap:6px;min-height:0;padding:0;}
  .rf-server-selected .rf-back-to-servers{padding:5px 9px;min-height:30px;font-size:.81rem;line-height:1.2;}
  .rf-server-selected .rf-service.rf-service-quiet{display:contents;}
  .rf-server-selected .rf-server-block{margin:0;}
  .rf-server-selected .rf-header-identity{display:flex;align-items:center;gap:12px;flex-wrap:wrap;min-width:0;}
  .rf-server-selected .rf-dashboard-head h1{font-size:1rem;margin:0;line-height:1.2;font-weight:600;}
  .rf-server-selected .rf-head-actions{width:auto;gap:6px;margin:0;flex:none;}
  .rf-server-selected .rf-head-actions .button{padding:6px 10px;min-height:32px;font-size:.8rem;line-height:1.2;}
  .rf-server-selected .rf-service:not(.rf-service-open){margin:0;padding:0;gap:0;}
  .rf-server-selected .rf-service:not(.rf-service-open)>.rf-server-top,.rf-server-selected .rf-service:not(.rf-service-open)>small{display:none;}
  .rf-server-selected .rf-service:not(.rf-service-open)>.rf-error{padding:6px 0;}
  .rf-server-selected .rf-catalog-ready{display:none;}
  .rf-device-detail{padding:10px;gap:7px;}
  .rf-device-detail>.rf-device-head{align-items:center;padding-bottom:7px;gap:8px;margin:0;}
  .rf-device-detail .rf-server-icon{width:36px;height:36px;}
  .rf-device-detail .rf-device-identity h3{font-size:1.2rem;line-height:1.2;}
  .rf-device-detail .rf-device-identity small{font-size:.76rem;line-height:1.2;}
  .rf-workspace.rf-tool-shell:not(.workspace-expanded){gap:7px;}
  .rf-server-selected .rf-workspace-bar{gap:0;}
  .rf-workspace-tabs{gap:5px;padding:0 0 5px;align-items:stretch;}
  .rf-workspace-tabs button:not(.rf-workspace-expand){flex:1 1 110px;justify-content:center;min-height:36px;padding:6px 8px;font-size:.84rem;line-height:1.2;white-space:normal;border:1px solid var(--rf-d2-border);border-radius:8px;background:var(--rf-panel,var(--panel,transparent));box-sizing:border-box;}
  .rf-workspace-tabs button.active{border-color:var(--rf-success,#42bc88);color:var(--rf-success,#42bc88);background:#42bc8818;}
  .rf-workspace-tabs button:not(.active):not(:disabled):hover{background:#42bc880d;border-color:#42bc884d;}
  .rf-workspace-tabs button:disabled{opacity:.5;cursor:default;}
  .rf-workspace-tabs .rf-tab-icon{width:19px;height:19px;color:var(--rf-d2-muted);}
  .rf-workspace-tabs button.active .rf-tab-icon{color:inherit;}
  .rf-tab-label{min-width:0;overflow-wrap:normal;word-break:normal;}
  .rf-workspace-tabs .rf-workspace-expand{margin-left:auto;align-self:stretch;}
  .rf-workspace-tabs .rf-dot{width:5px;height:5px;}
  @media(min-width:601px){.rf-workspace-tabs button:not(.rf-workspace-expand){min-width:max-content;white-space:nowrap;}}
  @media(min-width:1100px){.rf-workspace-tabs button:not(.rf-workspace-expand){flex:1 0 auto;min-width:max-content;padding-inline:5px;gap:4px;}.rf-workspace-tabs .rf-tab-icon{width:17px;height:17px;}.rf-tab-label{white-space:nowrap;}.rf-workspace-tabs button[data-tool="proxy"]{flex-grow:1.2;}.rf-workspace-tabs button:nth-child(3){flex-grow:1.2;}}
  @media(max-width:600px){.rf-device-detail>.rf-device-head{display:grid;grid-template-columns:minmax(0,1fr) auto;gap:6px;}.rf-server-selected .rf-head-actions{grid-column:1/-1;width:100%;flex-wrap:wrap;justify-content:flex-end;}.rf-device-detail{padding:8px;gap:6px;}.rf-workspace-tabs{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:4px;}.rf-workspace-tabs button:not(.rf-workspace-expand){min-height:36px;padding:5px 4px;gap:4px;font-size:.76rem;}.rf-workspace-tabs .rf-tab-icon{width:16px;height:16px;}.rf-tab-label{overflow-wrap:anywhere;}.rf-workspace-tabs .rf-workspace-expand{grid-column:3;justify-self:end;margin-left:0;}}
  /* H4C layout: the Core shell owns the page width; this module fills it. */
  /* The Core shell supplies the rail, theme and typography.  Keep the module
     full-width while restoring the shell's content rhythm locally. */
  .rf-server-hub-page{width:100%;max-width:none;margin:0;padding:var(--page-pad,18px);box-sizing:border-box;}
  .rf-server-hub-page:not(.rf-server-selected) .rf-dashboard-head{margin-bottom:var(--rf-ui-gap,8px);}
  .rf-server-hub-page:not(.rf-server-selected) .rf-service{margin-bottom:calc(var(--rf-ui-gap,8px) + 4px);}
  .rf-server-hub-page:not(.rf-server-selected) .rf-overview{margin-bottom:calc(var(--rf-ui-gap,8px) + 4px);}
  .rf-server-hub-page:not(.rf-server-selected) .rf-toolbar{margin-bottom:calc(var(--rf-ui-gap,8px) + 4px);}
  .rf-server-grid{grid-template-columns:repeat(auto-fill,minmax(min(100%,310px),440px));justify-content:start;}
  .rf-detail-grid{width:100%;max-width:none;}
  .rf-view-toggle{display:inline-flex;align-items:center;gap:2px;padding:2px;border:1px solid var(--rf-d2-border);border-radius:8px;min-width:0;}
  .rf-view-toggle button{border:0;border-radius:6px;background:transparent;color:inherit;padding:6px 10px;cursor:pointer;font:inherit;font-size:.82rem;}
  .rf-view-toggle button.active{background:var(--rf-hover,var(--rf-surface-2,var(--rf-surface)));color:var(--rf-accent);}
  .rf-overview-toolbar{display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;}
  .rf-overview-toolbar h4{margin:0;}
  .rf-charts{grid-template-columns:repeat(4,minmax(0,1fr));}
  .rf-charts.rf-charts-detailed{grid-template-columns:repeat(2,minmax(0,1fr));}
  .rf-server-table-wrap{width:100%;overflow-x:auto;border:1px solid var(--rf-d2-border);border-radius:10px;}
  .rf-server-table{width:100%;border-collapse:collapse;min-width:760px;font-size:.86rem;}
  .rf-server-table th,.rf-server-table td{padding:10px 12px;border-bottom:1px solid var(--rf-d2-border);text-align:left;vertical-align:middle;}
  .rf-server-table th{color:var(--rf-d2-muted);font-size:.76rem;font-weight:600;white-space:nowrap;}
  .rf-server-table tbody tr:last-child td{border-bottom:0;}
  .rf-server-table td:first-child{min-width:180px;}
  .rf-server-table td>small,.rf-server-table td>span+small{display:block;color:var(--rf-d2-muted);margin-top:3px;}
  .rf-network-columns{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:12px;}
  .rf-network-panel{min-width:0;border:1px solid var(--rf-d2-border);border-radius:10px;padding:10px;}
  .rf-network-panel h5{margin:0 0 8px;font-size:.9rem;}
  .rf-network-panel .rf-network-row{grid-template-columns:minmax(0,1fr) minmax(0,1.3fr) minmax(0,1.2fr);padding:8px 0;}
  .rf-network-panel .rf-network-row.rf-network-one{grid-template-columns:minmax(0,1fr) minmax(0,.6fr);}
  .rf-network-details{border:1px solid var(--rf-d2-border);border-radius:10px;padding:9px 10px;}
  .rf-network-details pre{max-width:100%;overflow:auto;font-size:.72rem;color:var(--rf-d2-muted);}
  @media(max-width:1100px){.rf-charts{grid-template-columns:repeat(2,minmax(0,1fr));}}
  @media(max-width:700px){.rf-network-columns{grid-template-columns:minmax(0,1fr);}.rf-charts,.rf-charts.rf-charts-detailed{grid-template-columns:minmax(0,1fr);}.rf-toolbar{align-items:stretch;}.rf-view-toggle{align-self:flex-start;}.rf-server-table{min-width:680px;}}
</style>


