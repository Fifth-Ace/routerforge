<script>
  import { onMount } from 'svelte';
  import { metricValues, latestMetrics, preferredInterface, historySeries, deviceStatus } from '$lib/server-dashboard.js';
  import { settings } from '$lib/stores/settings.js';
  import { authState, markUnauthorized } from '$lib/stores/auth.js';
  let locale = 'ru', busy = false, state = 'loading', data = null, health = null, query = '', controller;
  let settingsOpen = false, expanded = {}, interfaces = {}, checksError = false, checkSequence = 0;
  let credentialEditor = null, credentialToken = '', credentialBusy = false;
  $: secureCredentialUI = typeof window !== 'undefined' && window.location.protocol === 'https:' && $authState.required && $authState.authenticated && $authState.user === 'root';
  let service = null, checks = [], limited = false, issue = '', notice = '', editor = null, revision = null;
  $: locale = $settings.locale === 'en' ? 'en' : 'ru';
  let tr;
  $: tr = locale === 'en' ? (ru,en)=>en : (ru,en)=>ru;
  const base = '/api/modules/server-manager', foundation = '/api/platform/foundation';
  const names = {linux:['Linux / VPS','Linux / VPS'],router:['Роутер','Router'],nas:['NAS','NAS'],web:['Веб-сервис','Web service'],other:['Другое','Other']};
  const clone = x=>JSON.parse(JSON.stringify(x));
  const protocols = ['icmp','tcp','http','https'];
  const adapters = ['http','https','3xui','lucx','routerforge','rfs-api'];
  const protocolAdapter = p=>p==='http'||p==='https'?'http':p;
  $: filtered = (data?.devices || []).filter(d=>`${d.name} ${d.kind} ${d.tags.join(' ')}`.toLowerCase().includes(query.trim().toLowerCase()));
  $: byConnection = Object.fromEntries(checks.map(c=>[c.connectionId,c.history]));
  $: deviceStates = Object.fromEntries((data?.devices || []).map(d=>[d.id,deviceStatus(d,byConnection,!!health?.polling_enabled,checksError)]));
  $: counts = Object.values(deviceStates).reduce((a,x)=>({...a,[x]:(a[x]||0)+1}),{});
  function statusLabel(s){return ({online:tr('Доступен','Online'),mixed:tr('Частично доступен','Mixed'),offline:tr('Недоступен','Offline'),attention:tr('Требует внимания','Needs attention'),paused:tr('Опрос выключен','Polling off'),unknown:tr('Нет данных','No data')})[s]||'—';}
  function adapterLabel(id){return ({'rfs-api':'RFS API',http:'HTTP(S)',https:'HTTPS',lucx:'LucX-UI','3xui':'3x-ui',routerforge:'RouterForge',icmp:'ICMP',tcp:'TCP'})[id]||id;}
  function numberPercent(x){return x==null?'—':x.toFixed(1)+'%';}
  function toggleDevice(id){expanded={...expanded,[id]:!expanded[id]};}
  function setInterface(id,v){interfaces={...interfaces,[id]:v};}
  function uuid(){const bytes=crypto.getRandomValues(new Uint8Array(16));bytes[6]=(bytes[6]&15)|64;bytes[8]=(bytes[8]&63)|128;const h=Array.from(bytes,b=>b.toString(16).padStart(2,'0')).join('');return `${h.slice(0,8)}-${h.slice(8,12)}-${h.slice(12,16)}-${h.slice(16,20)}-${h.slice(20)}`;}
  async function req(path, opts={}){
    const r=await fetch(path,{cache:'no-store',credentials:'same-origin',...opts});
    if(r.status===401){markUnauthorized();throw Error('AUTH_REQUIRED');}
    const body=await r.json();if(!r.ok)throw Error(body.error||`HTTP_${r.status}`);return body;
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
    busy=true;++checkSequence;state='loading';data=null;health=null;checks=[];limited=false;checksError=false;
    const c = new AbortController();controller=c;
    const timeout=setTimeout(()=>c.abort(),12000);
    let ready=false;
    try{
      try{const catalog=await req('/api/catalog',{signal:c.signal});if(!Array.isArray(catalog.modules))throw Error('CATALOG_CONTRACT');service=catalog.modules.find(x=>x.id==='server-manager')||{installed:false};}catch{service=null;}
      const h=await req(base+'/health',{signal:c.signal});
      if(h.id!=='server-manager'||h.api_version!==1||h.mode!=='catalog-read-only')throw Error('HEALTH_CONTRACT');
      ready=true;health=h;
      const d=await req(base+'/devices',{signal:c.signal});
      if(d.schemaVersion!==1||!Array.isArray(d.devices)||!d.devices.every(x=>typeof x.name==='string'&&Array.isArray(x.tags)&&Array.isArray(x.connections)))throw Error('CATALOG_CONTRACT');
      data=d;state='ready';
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
    if(busy||editor||credentialEditor||credentialBusy)return;busy=true;issue='';notice='';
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
        if(c&&(c.endpoints.length!==1||c.purpose!=='monitor'||!protocols.includes(c.protocol)||c.credentialRef!==null||c.endpoints[0].trustProfileRef!==null))throw Error(tr('Сложное подключение редактируется в общем каталоге.','Edit this complex connection in the shared catalogue.'));
        const p=c?cat.checkPolicies.find(x=>x.connectionId===c.id):null;
        editor={kind,deviceId,connection:c?clone(c):{id:uuid(),deviceId,protocol:'https',adapterId:'http',transport:'direct',endpoints:[{id:uuid(),scope:'external',scheme:'https',host:'',port:443,priority:0,trustProfileRef:null}],credentialRef:null,enabled:true,purpose:'monitor',timeoutMs:5000},policy:p?clone(p):{connectionId:c?.id||'',intervalSec:60,timeoutMs:3000,maxRetries:0,backoffSec:30,enabled:false}};
      }
      if(kind==='delete-device'||kind==='delete-connection')editor={kind,deviceId,connectionId,name:d?.name||''};
    }catch(e){issue=e.message;editor=null;revision=null;}finally{busy=false;}
  }
  function cancelEdit(){editor=null;revision=null;issue='';}
  function changeProtocol(){const c=editor.connection;c.adapterId=protocolAdapter(c.protocol);c.endpoints[0].scheme=c.protocol;if(c.protocol==='icmp')delete c.endpoints[0].port;else c.endpoints[0].port=c.protocol==='http'?80:c.protocol==='https'?443:443;if(c.protocol==='icmp'||c.protocol==='tcp')c.transport='direct';editor={...editor};}
  async function saveEditor(){
    if(busy||!editor||!revision)return;busy=true;issue='';notice='';let bindAfter='';
    try{
      const draft=clone(revision.current.catalog), e=editor;
      const replace=(rows,item,key='id')=>rows.some(x=>x[key]===item[key])?rows.map(x=>x[key]===item[key]?item:x):[...rows,item];
      if(e.kind==='device'||e.kind==='wizard'){
        const d=clone(e.device);d.name=d.name.trim();d.tags=e.tags.split(',').map(t=>t.trim()).filter(Boolean);draft.devices=replace(draft.devices,d);
        if(e.kind==='wizard'&&e.withConnection){const c=clone(e.connection);c.endpoints[0].host=c.endpoints[0].host.trim();draft.connections=replace(draft.connections,c);draft.checkPolicies=replace(draft.checkPolicies,{...e.policy,connectionId:c.id},'connectionId');}
      }else if(e.kind==='connection'){
        const c=clone(e.connection);c.endpoints[0].host=c.endpoints[0].host.trim();const p={...e.policy,connectionId:c.id};draft.connections=replace(draft.connections,c);draft.checkPolicies=replace(draft.checkPolicies,p,'connectionId');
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
    }catch(e){issue=e.message;}finally{busy=false;if(!editor){await refresh();if(bindAfter){const d=data?.devices.find(d=>d.connections.some(c=>c.id===bindAfter));const c=d?.connections.find(c=>c.id===bindAfter);if(c){expanded={...expanded,[d.id]:true};await openCredential(c);}}}}
  }
  async function openCredential(c){
    if (busy || editor || credentialEditor || credentialBusy) return;
    credentialBusy=true;issue='';credentialToken='';
    try {
      const r=await req(foundation+'/catalog');
      const row=r.current.catalog.connections.find(x=>x.id===c.id);
      if (!row || row.adapterId!=='rfs-api' || row.protocol!=='https' || row.endpoints.length!==1 || row.credentialRef!==null || row.endpoints[0].trustProfileRef!==null || !['','/','/api'].includes(row.endpoints[0].publicPath||'')) throw Error(tr('Нужно простое HTTPS-подключение RFS.','A simple RFS HTTPS connection is required.'));
      credentialEditor={id:c.id,etag:r.current.etag,host:row.endpoints[0].host,port:row.endpoints[0].port,configured:!!c.credentialConfigured};
    }catch(e){issue=e.message;}finally{credentialBusy=false;}
  }
  function closeCredential(){credentialToken='';credentialEditor=null;}
  async function saveCredential(action){
    if (!credentialEditor || credentialBusy || !secureCredentialUI) return;
    if(action==='save'&&!/^[A-Za-z0-9_-]{43}$/.test(credentialToken)){issue=tr('Неверный формат токена RFS.','Invalid RFS token format.');return;}
    if(!confirm(tr('Подтвердить изменение токена для ','Confirm token change for ')+credentialEditor.host+':'+credentialEditor.port+'?'))return;
    const e=credentialEditor;credentialBusy=true;issue='';
    try{
      const r=await req(base+'/rfs-credential',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({connectionId:e.id,etag:e.etag,confirm:e.id,action,token:action==='save'?credentialToken:''})});
      if(r.ok!==true)throw Error('RFS_CREDENTIAL_NOT_CONFIRMED');
      closeCredential();notice=tr('Токен изменён.','Token changed.');
    }catch(e){issue=e.message;credentialToken='';}finally{credentialBusy=false;if(!credentialEditor)await refresh();}
  }
  function gib(v){return Number.isFinite(v)?(v/1073741824).toFixed(2)+' '+tr('ГиБ','GiB'):'—';}
  function speed(v){return Number.isFinite(v)?(v/1024).toFixed(1)+' '+tr('КиБ/с','KiB/s'):'—';}
  function checkLabel(s){if(s==='auth-error')return tr('Ошибка авторизации','Authentication failed');if(s==='credentials-required')return tr('Требуется токен','Token required');if(s==='rate-limited')return tr('Лимит запросов','Rate limited');if(s==='invalid-response')return tr('Неверный ответ RFS','Invalid RFS response');return s==='up'?tr('Доступен','Reachable'):s==='http-error'?tr('HTTP ошибка','HTTP error'):s==='unsupported'?tr('Не поддерживается','Unsupported'):tr('Недоступен','Unreachable');}
  onMount(()=>{void refresh();const timer=setInterval(()=>{if(!busy&&!editor&&!credentialEditor&&!credentialBusy&&state==='ready'&&health?.monitoring&&health.polling_enabled){const c=new AbortController();const timeout=setTimeout(()=>c.abort(),5000);void loadChecks(c.signal).catch(()=>{if(!busy&&state==='ready')checksError=true;}).finally(()=>clearTimeout(timeout));}},15000);return ()=>{clearInterval(timer);controller?.abort();};});
</script>
<svelte:head><title>RouterForge Server</title></svelte:head>
<div class="page rf-server-hub-page">
  <div class="rf-dashboard-head"><div><a class="rf-back" href="/integrations">← {tr('Интеграции','Integrations')}</a><h1>{tr('Серверы','Servers')}</h1><small>RouterForge Server {health?.version||''}</small></div><button type="button" class="button" aria-expanded={settingsOpen} onclick={()=>settingsOpen=!settingsOpen}>{tr('Настройки','Settings')}</button></div>
  <section class="panel rf-server-block rf-service">
    <div class="rf-server-top"><div><h2>{tr('Служба','Service')}</h2><p aria-live="polite">{health?tr('Модуль отвечает','Module responding'):service?.installed?(service.disabled?tr('Модуль отключён','Module disabled'):service.service_running?tr('Процесс запущен, API недоступен','Process running, API unavailable'):tr('Модуль остановлен','Module stopped')):service?tr('Модуль не установлен','Module not installed'):tr('Состояние службы неизвестно','Service state unknown')}</p></div>{#if service?.installed}<small>{tr('Автозапуск','Autostart')}: {service.autostart===true?tr('Включён','On'):service.autostart===false?tr('Выключен','Off'):tr('Обновите модуль для независимого управления','Update module for independent control')}</small>{/if}</div>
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
    {#if issue}<p class="rf-error" role="alert">{issue}</p>{/if}{#if notice}<p role="status">{notice}</p>{/if}
  </section>
  <section class="panel rf-server-block">
    <div class="rf-server-top"><div><h2>{tr('Устройства','Devices')}</h2><p aria-live="polite">{state==='loading'?tr('Проверяем модуль…','Checking module…'):state==='ready'?tr('Каталог доступен · редакция ','Catalogue available · revision ')+data.generation:state==='catalog-error'?tr('Модуль отвечает, каталог недоступен.','Module responds, catalogue unavailable.'):tr('Server Module не отвечает или не установлен.','Server Module is unavailable or not installed.')}</p></div><button class="button" type="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={refresh}>{tr('Обновить','Refresh')}</button></div>
    {#if state==='ready'}
      <div class="rf-overview"><div><small>{tr('Всего','Total')}</small><strong>{data.devices.length}</strong></div><div><small>{tr('Доступно','Online')}</small><strong class="rf-online">{counts.online||0}</strong></div><div><small>{tr('Требуют внимания','Need attention')}</small><strong>{(counts.mixed||0)+(counts.offline||0)+(counts.attention||0)}</strong></div><div><small>{tr('Нет данных / выключено','No data / off')}</small><strong>{(counts.unknown||0)+(counts.paused||0)}</strong></div></div>
      <div class="rf-toolbar"><label class="rf-server-search">{tr('Поиск','Search')} <input bind:value={query} placeholder={tr('Имя, тип, тег','Name, kind, tag')}/></label><button type="button" class="button primary" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('wizard')}>{tr('Добавить сервер','Add server')}</button></div>
      {#if editor}<div class="rf-editor">
        {#if editor.kind==='device'||editor.kind==='wizard'}<h3>{tr('Устройство','Device')}</h3><label>{tr('Название','Name')} <input bind:value={editor.device.name} maxlength="160"/></label><label>{tr('Тип','Kind')} <select bind:value={editor.device.kind}>{#each Object.keys(names) as k}<option value={k}>{names[k][locale==='ru'?0:1]}</option>{/each}</select></label><label>{tr('Теги через запятую','Comma-separated tags')} <input bind:value={editor.tags}/></label><label class="rf-check"><input type="checkbox" bind:checked={editor.device.enabled}/> {tr('Включено','Enabled')}</label>{#if editor.kind==='wizard'}<label class="rf-check"><input type="checkbox" bind:checked={editor.withConnection}/> {tr('Добавить подключение сразу','Add connection now')}</label>{/if}{/if}
        {#if editor.kind==='connection'||(editor.kind==='wizard'&&editor.withConnection)}<h3>{tr('Подключение и проверка','Connection and check')}</h3><label>{tr('Протокол','Protocol')} <select bind:value={editor.connection.protocol} onchange={changeProtocol}>{#each protocols as p}<option value={p}>{p.toUpperCase()}</option>{/each}</select></label>
          {#if ['http','https'].includes(editor.connection.protocol)}<label for="rf-server-service-type"><span id="rf-server-service-label">{tr('Тип сервиса','Service type')}</span> <select id="rf-server-service-type" aria-labelledby="rf-server-service-label" bind:value={editor.connection.adapterId}>{#each adapters.filter(a=>a!=='rfs-api'||editor.connection.protocol==='https') as a}<option value={a}>{a}</option>{/each}</select></label>{/if}
          <label>{tr('Адрес или домен','Address or hostname')} <input bind:value={editor.connection.endpoints[0].host} maxlength="253" placeholder="server.example.org"/></label>
          {#if editor.connection.protocol!=='icmp'}<label>{tr('Порт','Port')} <input type="number" min="1" max="65535" bind:value={editor.connection.endpoints[0].port}/></label>{/if}
          <label>{tr('Область','Scope')} <select bind:value={editor.connection.endpoints[0].scope}><option value="external">{tr('Внешняя','External')}</option><option value="local">{tr('Локальная','Local')}</option></select></label><label>{tr('Интервал (сек.)','Interval (sec)')} <input type="number" min="30" max="3600" bind:value={editor.policy.intervalSec}/></label>
          <label class="rf-check"><input type="checkbox" bind:checked={editor.connection.enabled}/> {tr('Подключение включено','Connection enabled')}</label><label class="rf-check"><input type="checkbox" bind:checked={editor.policy.enabled}/> {tr('Разрешить автоматические проверки доступности','Allow automatic availability checks')}</label><small>{editor.connection.adapterId==='rfs-api'?tr('RFS: доверенный HTTPS, путь /api/v1/status, отдельный токен после сохранения подключения.','RFS: trusted HTTPS, /api/v1/status, separate token after saving the connection.'):tr('Проверка панели без входа и токенов; HTTPS проверяет сертификат, перенаправления не выполняются.','Panel reachability only, without login or tokens; HTTPS verifies certificates and does not follow redirects.')}</small>
        {:else if editor.kind==='delete-device'||editor.kind==='delete-connection'}<h3>{editor.kind==='delete-device'?tr('Удалить устройство и его подключения?','Remove device and its connections?'):tr('Удалить подключение и проверку?','Remove connection and check?')}</h3><p>{editor.name}</p>{/if}
        <div class="rf-actions"><button type="button" class="button primary" disabled={busy} onclick={saveEditor}>{tr('Проверить и сохранить','Preview and save')}</button><button type="button" class="button" disabled={busy} onclick={cancelEdit}>{tr('Отмена','Cancel')}</button></div>
      </div>{/if}
      {#if credentialEditor}<div class="rf-editor">
        <h3>{tr('Токен RFS','RFS token')}</h3><p>{credentialEditor.host}:{credentialEditor.port} · {credentialEditor.id}</p>
        {#if secureCredentialUI}
          <label>{tr('Новый токен','New token')} <input type="password" autocomplete="off" spellcheck="false" maxlength="43" bind:value={credentialToken}/></label>
          <div class="rf-actions"><button class="button primary" type="button" disabled={credentialBusy} onclick={()=>saveCredential('save')}>{tr('Сохранить токен','Save token')}</button><button class="button" type="button" disabled={credentialBusy} onclick={()=>saveCredential('remove')}>{tr('Удалить токен','Remove token')}</button></div>
        {:else}
          <p>{tr('Ввод токена доступен через HTTPS с авторизацией root. При HTTP используйте локальную команду через SSH; токен не передаётся через браузер.','Token entry requires HTTPS with root authentication. For HTTP, use the local command via SSH; the token is not sent through the browser.')}</p>
          <code> /opt/bin/routerforge-server-manager --rfs-bind {credentialEditor.id}</code>
          <small>{tr('Передайте токен через stdin (скрытый ввод). Для удаления используйте --rfs-remove с тем же ID.','Pass the token on stdin (hidden input). To remove, use --rfs-remove with the same ID.')}</small>
        {/if}
        <button class="button" type="button" disabled={credentialBusy} onclick={closeCredential}>{tr('Закрыть','Close')}</button>
      </div>{/if}
      {#if limited}<p>{tr('Достигнут лимит: 32 активные проверки.','Limit reached: 32 active checks.')}</p>{/if}
      <div class="rf-server-grid">
        {#each filtered as d (d.id)}
          <article class="rf-device">
            <div class="rf-card-head"><div><h3>{d.name}</h3><small>{names[d.kind]?.[locale==='ru'?0:1]||d.kind}{#if d.tags.length} · {d.tags.join(' · ')}{/if}</small></div><span class="rf-status" class:good={deviceStates[d.id]==='online'} class:bad={['offline','attention','mixed'].includes(deviceStates[d.id])}>{statusLabel(deviceStates[d.id])}</span></div>
            {#if !d.connections.some(c=>byConnection[c.id]?.length)}<small>{tr('Доступность не проверялась','Availability not checked')}</small>{/if}
            {#each d.connections as c (c.id)}
              {@const history=byConnection[c.id]||[]}{@const last=history.at(-1)}{@const reading=latestMetrics(history)}{@const m=reading?.sample.metrics}{@const values=metricValues(m)}{@const net=preferredInterface(m,interfaces[c.id])}{@const series=historySeries(history,net?.interface||'')}{@const peak=Math.max(1,...series.flatMap(x=>[x.rx||0,x.tx||0]))}
              <div class="rf-connection">
                <div class="rf-card-head"><strong>{adapterLabel(c.adapterId)}</strong>{#if c.adapterId==='rfs-api'}<small>{c.credentialConfigured?tr('Токен привязан','Token bound'):tr('Токен не привязан','Token not bound')}</small>{/if}</div>
                {#if last}<p class="rf-check-result" class:good={last.status==='up'&&!checksError}>{#if checksError}{tr('Последняя проверка: ','Last check: ')}{/if}{checkLabel(last.status)} · {last.latencyMs} ms {last.httpStatus?'· HTTP '+last.httpStatus:''}</p>{/if}
                {#if m}
                  <div class="rf-metrics">{#each [{label:'CPU',value:values.cpu},{label:'RAM',value:values.ram},{label:tr('Диск /','Disk /'),value:values.disk}] as item}<div><small>{item.label}</small><strong>{numberPercent(item.value)}</strong><div class="rf-meter" aria-hidden="true"><i style:width={(item.value??0)+'%'} class:high={item.value>=85}></i></div></div>{/each}</div>
                  {#if reading.stale||checksError}<small class="rf-stale">{tr('Последний успешный снимок — данные могут быть устаревшими','Last successful snapshot — data may be stale')}</small>{/if}
                  <div class="rf-card-head"><small>{tr('Время работы','Uptime')}: {m.uptimeSec==null?'—':Math.floor(m.uptimeSec/86400)+' '+tr('д.','d')+' '+Math.floor(m.uptimeSec%86400/3600)+' '+tr('ч.','h')}</small><small>{reading.sample.partial?tr('Частичный снимок','Partial snapshot'):tr('Снимок','Snapshot')} · {new Date(reading.sample.observedAt||reading.sample.at).toLocaleString(locale==='ru'?'ru-RU':'en-US')}</small></div>
                  {#if net}<div class="rf-net-summary"><small>{net.interface}</small><span>↓ {speed(net.rxBps)}</span><span>↑ {speed(net.txBps)}</span></div>{/if}
                {/if}
                {#if expanded[d.id]}
                  <div class="rf-detail">
                    {#if last}<small>{new Date(last.at).toLocaleString(locale==='ru'?'ru-RU':'en-US')}{last.error?' · '+last.error:''}</small>{/if}
                    {#if m}
                      <div class="rf-card-head"><small>{m.system?.os||'—'} · {m.system?.arch||'—'}</small><small>RAM {gib(m.memory?.usedBytes)} / {gib(m.memory?.totalBytes)}</small></div>
                      <h4>{tr('История нагрузки','Resource history')} ({series.length}/8)</h4>
                      <div class="rf-charts">{#each [{key:'cpu',label:'CPU',max:100},{key:'ram',label:'RAM',max:100},{key:'rx',label:tr('Приём','RX')+' '+(net?.interface||''),max:peak},{key:'tx',label:tr('Передача','TX')+' '+(net?.interface||''),max:peak}] as chart}<div class="rf-chart"><small>{chart.label}</small><div class="rf-bars" aria-label={chart.label}>{#each series as row}<div class="rf-bar-slot" title={new Date(row.at).toLocaleTimeString()+' · '+(row[chart.key]==null?'—':chart.max===100&&['cpu','ram'].includes(chart.key)?numberPercent(row[chart.key]):speed(row[chart.key]))}>{#if row[chart.key]!=null}<i style:height={Math.max(0,Math.min(100,100*row[chart.key]/chart.max))+'%'} class:tx={chart.key==='tx'}></i>{:else}<span>—</span>{/if}</div>{/each}</div></div>{/each}</div>
                      <small>{tr('До 8 последних проверок в памяти; пропуски не заменяются нулём.','Up to 8 recent checks in memory; gaps are not replaced with zero.')}</small>
                      {#if net}<label class="rf-interface-select">{tr('Основной интерфейс','Primary interface')} <select value={net.interface} onchange={e=>setInterface(c.id,e.currentTarget.value)}>{#each m.network||[] as n}<option value={n.interface}>{n.interface}</option>{/each}</select></label>{/if}
                      <details><summary>{tr('Сетевые интерфейсы','Network interfaces')}</summary>{#each m.network||[] as n}<small>{n.interface} · ↓ {speed(n.rxBps)} · ↑ {speed(n.txBps)}</small>{/each}</details>
                    {/if}
                    {#if history.length}<details><summary>{tr('Последние проверки','Recent checks')}</summary>{#each [...history].reverse() as row}<small>{new Date(row.at).toLocaleTimeString()} · {checkLabel(row.status)} · {row.latencyMs} ms {row.error||''}</small>{/each}</details>{/if}
                    {#if c.adapterId==='rfs-api'&&health?.rfs_api}<button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openCredential(c)}>{tr('Настроить токен','Configure token')}</button>{/if}
                    <div class="rf-actions"><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('connection',d.id,c.id)}>{tr('Изменить подключение','Edit connection')}</button><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('delete-connection',d.id,c.id)}>{tr('Удалить подключение','Delete connection')}</button></div>
                  </div>
                {/if}
              </div>
            {:else}<small>{tr('Нет подключений','No connections')}</small>{/each}
            <div class="rf-actions rf-card-footer"><button class="button" type="button" aria-expanded={!!expanded[d.id]} onclick={()=>toggleDevice(d.id)}>{expanded[d.id]?tr('Свернуть','Collapse'):tr('Подробнее','Details')}</button>{#if expanded[d.id]}<button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('connection',d.id)}>{tr('Добавить подключение','Add connection')}</button><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('device',d.id)}>{tr('Изменить','Edit')}</button><button type="button" class="button" disabled={busy||!!editor||!!credentialEditor||credentialBusy} onclick={()=>openEditor('delete-device',d.id)}>{tr('Удалить','Delete')}</button>{/if}</div>
          </article>
        {:else}<p>{data.devices.length?tr('Ничего не найдено','No matching devices'):tr('Каталог пуст. Добавьте первый сервер.','Catalogue empty. Add your first server.')}</p>{/each}
      </div>
      {#if settingsOpen}<p><a class="button" href="/policy-objects">{tr('Открыть общий каталог','Open shared catalogue')}</a></p>{/if}
    {:else if state==='unavailable'}<a class="button" href="/apps?tab=routerforge">{tr('Центр приложений','App Center')}</a>{/if}
    {#if health}<small>Server Module · {health.version}</small>{/if}
  </section>

</div>
<style>
 .rf-dashboard-head,.rf-card-head,.rf-server-top,.rf-toolbar{display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;min-width:0}.rf-dashboard-head{margin-bottom:12px}.rf-dashboard-head h1{margin:3px 0}.rf-back{font-size:.8rem}.rf-server-hub-page{min-width:0}.rf-server-block{padding:12px;margin-bottom:12px}.rf-server-block h2{margin:0 0 4px;font-size:1.1rem}.rf-server-block p{margin:4px 0}.rf-service .rf-server-top{align-items:center}.rf-overview,.rf-metrics,.rf-charts{display:grid;gap:8px;grid-template-columns:repeat(4,minmax(0,1fr))}.rf-overview{margin:10px 0}.rf-overview>div,.rf-metrics>div,.rf-chart{display:grid;gap:4px;min-width:0;padding:9px;border:1px solid var(--rf-border,var(--border));border-radius:7px}.rf-overview strong{font-size:1.35rem}.rf-online,.rf-status.good,.rf-check-result.good{color:var(--success,#21966a)}.rf-status.bad,.rf-stale,.rf-error,.rf-check-result:not(.good){color:var(--danger,#c85e4c)}.rf-toolbar{margin:8px 0;align-items:end}.rf-server-search{display:grid;gap:4px;flex:1;min-width:140px}.rf-server-search input{width:100%;min-width:0}.rf-server-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,360px),1fr));gap:10px;align-items:start}.rf-device{display:grid;gap:6px;border:1px solid var(--rf-border,var(--border));border-radius:10px;padding:12px;overflow-wrap:anywhere;min-width:0}.rf-device h3,.rf-device h4{margin:0}.rf-card-head>div{min-width:0}.rf-status{font-size:.78rem}.rf-connection{display:grid;gap:6px;padding:8px 0;border-top:1px solid var(--rf-border,var(--border))}.rf-metrics{grid-template-columns:repeat(3,minmax(0,1fr))}.rf-meter{height:5px;border-radius:4px;background:var(--rf-border,var(--border));overflow:hidden}.rf-meter i,.rf-bars i{display:block;background:var(--success,#21966a);border-radius:3px}.rf-meter i.high{background:var(--danger,#c85e4c)}.rf-net-summary{display:flex;flex-wrap:wrap;justify-content:space-between;gap:6px;font-size:.85rem}.rf-detail{display:grid;gap:8px;padding-top:7px}.rf-charts{grid-template-columns:repeat(2,minmax(0,1fr))}.rf-bars{display:flex;align-items:stretch;height:56px;gap:3px}.rf-bar-slot{display:flex;align-items:end;flex:1;min-width:0}.rf-bars i{width:100%}.rf-bars i.tx{background:#4385ce}.rf-bar-slot span{font-size:.7rem}.rf-actions{display:flex;flex-wrap:wrap;gap:6px;margin:5px 0}.rf-card-footer{margin:0}.rf-editor{display:grid;gap:8px;border:1px solid var(--rf-border,var(--border));border-radius:9px;padding:12px;margin:10px 0}.rf-editor label,.rf-interface-select{display:grid;gap:4px;min-width:0}.rf-editor input,.rf-editor select{max-width:100%;min-width:0}.rf-editor label.rf-check{display:flex;align-items:center;gap:8px}.rf-connection details small{display:block;padding:2px 0}.rf-device small,.rf-server-block small,.rf-dashboard-head small{color:var(--rf-muted,var(--muted))}.rf-device small.rf-stale{color:var(--danger,#c85e4c)}@media(max-width:600px){.rf-overview{grid-template-columns:repeat(2,minmax(0,1fr))}.rf-server-block{padding:10px}.rf-device{padding:10px}.rf-card-head{align-items:start}.rf-toolbar button{max-width:100%}}
</style>
