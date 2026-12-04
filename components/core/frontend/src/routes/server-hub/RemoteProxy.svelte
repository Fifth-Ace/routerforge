<script>
  import {onMount,onDestroy} from 'svelte';
  import {exportProxyProfile,importProxyProfile,downloadTransfer,readTransferFile,certificateDays,listenerRows} from '$lib/server-transfer.js';
  import {MAX_REQUEST,MAX_RESPONSE,clone,freshProfile,freshHost,freshRoute,profileFromDraft,planRequest,applyRequest,parseReply,validatePlan} from '$lib/proxy-profile.js';
  export let connectionId;
  export let locale='ru';
  export let allowed=false;
  export let generation;
  export let req;
  export let close;
  let tr; $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
  let tab='profiles',expanded=false,importInput,busy=false,problem='',notice='',inventory=null,profiles=[],listed=false,recovery=false,unknown=false,destroyed=false;
  let draft=null,tls=false,existing=false,planned=null,requestSnapshot=null,ackReload=false,ackPublic=false,controller=null;
  let generationSeen=generation;
  $: routeCount=draft?.hosts.reduce((n,h)=>n+h.routes.length,0)||0;
  $: if(!allowed||generationSeen!==generation){generationSeen=generation;invalidate();controller?.abort();}
  function invalidate(){planned=null;requestSnapshot=null;ackReload=false;ackPublic=false;}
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
          socket=new WebSocket(`${location.protocol==='https:'?'wss:':'ws:'}//${location.host}/api/modules/server-manager/proxy/ws?${q}`);socket.binaryType='arraybuffer';
          socket.onmessage=({data})=>{try{
            if(typeof data==='string'){
              const m=JSON.parse(data);
              if(m.state==='connected'&&!connected&&!m.error){connected=true;clearTimeout(timer);timer=setTimeout(()=>finish(Error('PROXY_OPERATION_TIMEOUT')),260000);socket.send(body);return;}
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
  async function execute(a){
    if(busy||!allowed||destroyed)return null;
    const c=new AbortController();controller=c;busy=true;problem='';notice='';
    const mutation=a.op==='apply'||a.op==='recover';
    try{const r=await rpc(a,c.signal);if(!r.ok){problem=r.error;if(r.error.includes('RECOVERY_REQUIRED')){recovery=true;listed=false;}return null;}return r.data;}
    catch(e){if(!destroyed){problem=e?.message||'PROXY_TRANSPORT_FAILED';if(mutation){unknown=true;listed=false;}}return null;}
    finally{if(controller===c){controller=null;busy=false;}}
  }
  async function refreshProfiles(){
    invalidate();const d=await execute({op:'list'});if(!d)return;
    if(!Array.isArray(d.profiles)||typeof d.recoveryRequired!=='boolean'){problem='PROXY_RPC_CONTRACT';return;}
    profiles=d.profiles;recovery=d.recoveryRequired;listed=true;
  }
  async function refreshInventory(){const d=await execute({op:'inventory'});if(!d)return;if(!d.inventory||!Array.isArray(d.inventory.nginx?.servers)){problem='PROXY_RPC_CONTRACT';return;}inventory=d.inventory;}
  function showTab(t){if(busy)return;tab=t;invalidate();if(t==='inventory'&&!inventory)void refreshInventory();if(t==='profiles'&&!listed)void refreshProfiles();}
  function newProfile(){if(busy||recovery||unknown)return;invalidate();draft=freshProfile();existing=false;tls=false;}
  function exportProfile(row){if(busy||!allowed||row.schemaVersion!==2)return;problem='';try{if(!confirm(tr('Файл содержит домены, адреса и пути к сертификатам, но не содержимое ключей. Экспортировать?','The file contains domains, addresses and certificate paths, not key contents. Export?')))return;downloadTransfer(exportProxyProfile(row.spec),'routerforge-proxy-'+row.spec.name+'.json');}catch(e){problem=e.message;}}
  async function importProfile(event){const input=event.currentTarget,file=input.files?.[0];input.value='';if(!file||busy||!listed||recovery||unknown||planned||!allowed)return;problem='';notice='';busy=true;try{const p=importProxyProfile(await readTransferFile(file));if(destroyed||!allowed)return;invalidate();const old=profiles.find(r=>r.spec.name===p.name);if(old){if(old.schemaVersion!==2)throw Error('PROFILE_V1_NAME_CONFLICT');const sameListener=old.spec.bind===p.bind&&old.spec.listen===p.listen&&old.spec.redirectPort===p.redirectPort&&!!old.spec.hosts[0].certificate===!!p.hosts[0].certificate;if(!sameListener)throw Error('PROFILE_LISTENER_CONFLICT_RENAME_FILE_OR_CREATE_NEW');if(!confirm(tr('Профиль с таким именем уже есть. Загрузить настройки в редактор существующего профиля? Ничего не применяется.','A profile with this name exists. Load settings into its editor? Nothing is applied.')))return;existing=true;}else existing=false;draft=p;tls=!!p.hosts[0].certificate;notice=tr('Профиль загружен в редактор. Проверьте адреса, пути и health-check, затем построите новый план.','Profile loaded into the editor. Review addresses, paths and health check, then build a fresh plan.');}catch(e){if(!destroyed)problem=e.message;}finally{busy=false;}}
  function serviceState(v){return ({active:tr('Активен','Active'),inactive:tr('Не активен','Inactive'),failed:tr('Ошибка','Failed'),unknown:tr('Неизвестно','Unknown')})[v]||v;}
  function inventoryState(v){return ({parsed:tr('Прочитано','Parsed'),partial:tr('Частично','Partial'),unavailable:tr('Недоступно','Unavailable')})[v]||v;}
  function certificateState(v){return ({not_expired:tr('Срок не истёк','Not expired'),expired:tr('Истёк','Expired'),CERT_PATH_UNSUPPORTED:tr('Путь не поддерживается','Unsupported path')})[v]||v||'—';}
  function expiry(c){const n=certificateDays(c.details?.notAfter);return n===null?'—':(n<0?tr('Истёк ','Expired ')+Math.abs(n):tr('Осталось ','Remaining ')+n)+' '+tr('дн.','days');}
  function edit(row){if(busy||recovery||unknown||row.schemaVersion!==2)return;invalidate();draft=clone(row.spec);existing=true;tls=!!draft.hosts[0].certificate;}
  function addHost(){if(draft.hosts.length<4&&routeCount<8){draft={...draft,hosts:[...draft.hosts,freshHost()]};}}
  function removeHost(i){if(draft.hosts.length>1)draft={...draft,hosts:draft.hosts.filter((_,k)=>k!==i)};}
  function addRoute(i){if(routeCount<8){draft={...draft,hosts:draft.hosts.map((h,k)=>k===i?{...h,routes:[...h.routes,freshRoute('/api/')]}:h)};}}
  function removeRoute(i,j){draft={...draft,hosts:draft.hosts.map((h,k)=>k===i&&h.routes.length>1?{...h,routes:h.routes.filter((_,n)=>n!==j)}:h)};}
  async function prepare(a){
    if(!listed||recovery||unknown||busy)return;invalidate();const snapshot=clone(a);const d=await execute(snapshot);if(!d)return;if(!validatePlan(d)){problem='PROXY_PLAN_CONTRACT';return;}planned=d;requestSnapshot=snapshot;
  }
  function planDraft(){if(!draft)return;if(!existing&&profiles.some(r=>r.spec.name===draft.name)){problem='PROFILE_ALREADY_EXISTS_USE_EDIT';return;}void prepare(planRequest('upsert',draft.name,profileFromDraft(draft,tls)));}
  function planAction(action,row){draft=null;void prepare(planRequest(action,row.spec.name));}
  async function apply(){
    if(!planned||!requestSnapshot||busy||recovery||unknown||!ackReload||(planned.publicListener&&!ackPublic))return;
    const a=applyRequest(requestSnapshot,planned,ackReload,ackPublic);if(!confirm(tr('Применить точный план и выполнить reload Nginx?','Apply the exact plan and reload Nginx?')))return;
    invalidate();const d=await execute(a);if(!d)return;
    draft=null;listed=false;const result=tr('Профиль применён и проверен.','Profile applied and verified.');await refreshProfiles();notice=result;
  }
  async function recover(){if(busy||!listed||!recovery||!ackReload||!ackPublic)return;if(!confirm(tr('Восстановить предыдущую конфигурацию? Reload загружает весь конфиг.','Restore the previous configuration? Reload loads all disk configuration.')))return;const d=await execute({op:'recover',confirm:true,ackFullReload:true,ackPublicListener:true});invalidate();if(d){unknown=false;listed=false;await refreshProfiles();notice=tr('Восстановление подтверждено.','Recovery confirmed.');}}
  function domains(r){return r.schemaVersion===2?r.spec.hosts.map(h=>h.domain).join(', '):r.spec.domain;}
  function closePanel(){if(busy&&!confirm(tr('Закрыть соединение? Результат активной операции может остаться неизвестным.','Close connection? The running operation outcome may be unknown.')))return;controller?.abort();close();}
  onMount(()=>{void refreshProfiles();});
  onDestroy(()=>{destroyed=true;controller?.abort();});
</script>
<section class="rf-remote-proxy" class:expanded aria-label="Reverse Proxy Manager">
  <header><div><strong>Reverse Proxy Manager</strong><small>{tr('Управление Nginx через доверенный SSH','Nginx management over trusted SSH')}</small></div><div class="toolbar"><button class="button" onclick={()=>expanded=!expanded}>{expanded?tr('Свернуть','Restore'):tr('Развернуть','Expand')}</button><button class="button" onclick={closePanel}>{tr('Закрыть','Close')}</button></div></header>
  <div class="toolbar"><button class="button tab-button" class:chosen={tab==='profiles'} disabled={busy} onclick={()=>showTab('profiles')}>{tr('Профили','Profiles')}</button><button class="button tab-button" class:chosen={tab==='inventory'} disabled={busy} onclick={()=>showTab('inventory')}>{tr('Инвентаризация','Inventory')}</button><span class="spacer"></span><button class="button" disabled={busy||!allowed} onclick={()=>tab==='profiles'?refreshProfiles():refreshInventory()}>{tr('Обновить','Refresh')}</button></div>
  {#if busy}<p role="status">{tr('Выполняется запрос SSH/RFS…','Running SSH/RFS request…')} <button class="button" onclick={()=>controller?.abort()}>{tr('Отмена соединения','Cancel connection')}</button></p>{/if}
  {#if problem}<p class="error" role="alert">{problem}</p>{/if}
  {#if notice}<p class="ok" role="status">{notice}</p>{/if}
  {#if unknown}<div class="warning" role="alert">{tr('Исход операции неизвестен. Обновите список, проверьте состояние и не повторяйте применение автоматически.','Operation outcome unknown. Refresh the list, review state and do not retry automatically.')} {#if listed&&!recovery}<button class="button" onclick={()=>unknown=false}>{tr('Состояние проверено','State reviewed')}</button>{/if}</div>{/if}
  {#if tab==='inventory'}
    {#if inventory}<div class="services">{#each Object.entries(inventory.services||{}) as [name,s]}<article class="service-card"><strong>{name}</strong><span class:ok={s.serviceState==='active'}>{s.binaryPresent?serviceState(s.serviceState):tr('Не установлен','Not installed')}</span><small>{tr('Бинарник','Binary')}: {s.binaryPresent?tr('Есть','Present'):tr('Нет','Absent')}</small></article>{/each}</div>
      <small>{tr('Снимок конфигурации с диска; запущенная конфигурация не подтверждена.','Disk configuration snapshot; running configuration not confirmed.')} · {inventoryState(inventory.nginx.state)}</small>
      {#each inventory.nginx.servers as s}<article><strong>{s.names.join(', ')||'—'}</strong><small>{s.source}</small><div>{s.listen.map(x=>x.address+(x.tls?' TLS':'')).join(', ')}</div>{#each s.routes as r}<div class="route-summary">{r.modifier||''} {r.path} → {r.upstreams.join(', ')||'—'}</div>{/each}{#each s.certificates as c}<div class="cert"><strong class:warning={certificateDays(c.details?.notAfter)!==null&&certificateDays(c.details?.notAfter)<=30}>{expiry(c)}</strong><small>TLS · {certificateState(c.status)} · {c.details?.notAfter||'—'}</small><small>{c.path}</small></div>{/each}</article>{:else}<p>{tr('Виртуальные хосты не найдены','No virtual hosts found')}</p>{/each}
      <details><summary>{tr('TCP слушатели','TCP listeners')} ({inventory.tcpListeners.length})</summary><div class="port-table"><table><thead><tr><th>{tr('Адрес','Address')}</th><th>{tr('Порт','Port')}</th></tr></thead><tbody>{#each listenerRows(inventory.tcpListeners) as row}<tr><td>{row.address}</td><td>{row.port}</td></tr>{/each}</tbody></table></div></details>
      {#if inventory.nginx.warnings?.length}<details><summary>{tr('Предупреждения инвентаризации','Inventory warnings')} ({inventory.nginx.warnings.length})</summary><pre>{JSON.stringify(inventory.nginx.warnings,null,2)}</pre></details>{/if}
    {:else}<p>{tr('Нет снимка инвентаризации','No inventory snapshot')}</p>{/if}
  {:else}
    {#if recovery}<div class="warning"><strong>RECOVERY_REQUIRED</strong><p>{tr('Есть незавершённая транзакция. Новые планы заблокированы.','A pending transaction blocks new plans.')}</p><label><input type="checkbox" bind:checked={ackReload}/> {tr('Подтверждаю полный reload','I acknowledge full reload')}</label><label><input type="checkbox" bind:checked={ackPublic}/> {tr('Подтверждаю возможное восстановление публичного слушателя','I acknowledge possible public listener restoration')}</label><button class="button" disabled={busy||!listed||!ackReload||!ackPublic} onclick={recover}>{tr('Восстановить','Recover')}</button></div>{/if}
    <div class="toolbar"><strong>{tr('Собственные профили','Owned profiles')} ({profiles.length})</strong><span class="spacer"></span><input class="transfer-input" type="file" accept=".json,application/json" aria-label={tr('Файл профиля прокси','Proxy profile file')} bind:this={importInput} onchange={importProfile}/><button class="button" disabled={!listed||busy||recovery||unknown||!!planned||!allowed} onclick={()=>importInput?.click()}>{tr('Импорт JSON','Import JSON')}</button><button class="button primary" disabled={!listed||busy||recovery||unknown||!!planned} onclick={newProfile}>{tr('Новый профиль','New profile')}</button></div>
    {#each profiles as row (row.spec.name)}<article><div class="toolbar"><strong>{row.spec.name}</strong><span class="chip">{row.enabled?tr('Включён','Enabled'):tr('Отключён','Disabled')}</span><span class="spacer"></span><small>{row.schemaVersion===2?'v2':'v1'}</small></div><div>{domains(row)} · {row.spec.bind}:{row.spec.listen}</div>{#if row.schemaVersion!==2}<small>{tr('Редактирование v1 через CLI.','Edit v1 via CLI.')}</small>{/if}<div class="toolbar"><button class="button" disabled={busy||!allowed||row.schemaVersion!==2} onclick={()=>exportProfile(row)}>{tr('Экспорт JSON','Export JSON')}</button><button class="button" disabled={busy||recovery||unknown||!!planned||row.schemaVersion!==2} onclick={()=>edit(row)}>{row.enabled?tr('Редактировать','Edit'):tr('Изменить / включить','Edit / enable')}</button><button class="button" disabled={busy||recovery||unknown||!!planned||!row.enabled} onclick={()=>planAction('disable',row)}>{tr('Отключить','Disable')}</button><button class="button" disabled={busy||recovery||unknown||!!planned} onclick={()=>planAction('remove',row)}>{tr('Удалить','Remove')}</button></div></article>{:else}{#if listed}<p>{tr('Управляемых профилей пока нет. Существующие конфиги не импортируются.','No owned profiles yet. Existing configurations are not imported.')}</p>{/if}{/each}
    {#if draft&&!planned}<form onsubmit={e=>{e.preventDefault();planDraft();}}>
      <div class="toolbar"><strong>{existing?tr('Редактирование профиля','Edit profile'):tr('Новый профиль','New profile')}</strong><span class="spacer"></span><button type="button" class="button" disabled={busy} onclick={()=>draft=null}>{tr('Отмена','Cancel')}</button></div>
      <fieldset disabled={busy||recovery||unknown}>
        <div class="fields"><label>{tr('Имя профиля','Profile name')}<input class="rfu-control" required disabled={existing} bind:value={draft.name} placeholder="example"/></label><label>{tr('IP слушателя','Listen IP')}<input class="rfu-control" required disabled={existing} bind:value={draft.bind}/></label><label>{tr('Порт','Port')}<input class="rfu-control" type="number" min="1" max="65535" required disabled={existing} bind:value={draft.listen}/></label><label class="check"><input type="checkbox" disabled={existing} bind:checked={tls}/> HTTPS / TLS</label>{#if tls}<label>{tr('Порт HTTP redirect (0 — нет)','HTTP redirect port (0 = none)')}<input class="rfu-control" type="number" min="0" max="65535" disabled={existing} bind:value={draft.redirectPort}/></label>{/if}</div>
        {#each draft.hosts as h,hi}<article class="host"><div class="toolbar"><strong>{tr('Виртуальный хост','Virtual host')} {hi+1}</strong><span class="spacer"></span><button type="button" disabled={draft.hosts.length<=1} class="button" onclick={()=>removeHost(hi)}>{tr('Удалить хост','Remove host')}</button></div><div class="fields"><label>{tr('Домен','Domain')} {hi+1}<input required class="rfu-control" bind:value={h.domain} placeholder="example.org"/></label>{#if tls}<label>{tr('Путь fullchain.pem','Fullchain path')}<input required class="rfu-control" bind:value={h.certificate} placeholder="/root/cert/example.org/fullchain.pem"/></label><label>{tr('Путь приватного ключа (не содержимое)','Private key path (not contents)')}<input required class="rfu-control" bind:value={h.key} placeholder="/root/cert/example.org/privkey.pem"/></label>{/if}</div>
        {#each h.routes as r,ri}<div class="route"><div class="toolbar"><strong>{tr('Маршрут','Route')} {hi+1}.{ri+1}</strong><span class="spacer"></span><button type="button" disabled={h.routes.length<=1} class="button" onclick={()=>removeRoute(hi,ri)}>{tr('Удалить маршрут','Remove route')}</button></div><div class="fields"><label>{tr('Префикс','Prefix')}<input required class="rfu-control" bind:value={r.path}/></label><label>Upstream IP<input required class="rfu-control" bind:value={r.upstreamHost}/></label><label>Upstream port<input required class="rfu-control" type="number" min="1" max="65535" bind:value={r.upstreamPort}/></label><label>{tr('Протокол','Scheme')}<select class="rfu-control" bind:value={r.scheme}><option value="http">HTTP</option><option value="https">HTTPS</option></select></label>{#if r.scheme==='https'}<label>CA<input class="rfu-control" required bind:value={r.upstreamCA}/></label><label>Upstream SNI<input class="rfu-control" required bind:value={r.upstreamName}/></label>{/if}<label>Health GET<input required class="rfu-control" bind:value={r.healthPath}/></label><label>{tr('Ожидаемый HTTP-код','Expected HTTP status')}<input class="rfu-control" required type="number" min="200" max="399" bind:value={r.expectedStatus}/></label><label>{tr('Connect timeout (сек.)','Connect timeout (s)')}<input class="rfu-control" required type="number" min="1" max="10" bind:value={r.connectTimeout}/></label><label>{tr('Read / send timeout (сек.)','Read / send timeout (s)')}<input class="rfu-control" required type="number" min="1" max="60" bind:value={r.readTimeout}/></label><label class="check"><input type="checkbox" bind:checked={r.websocket}/> WebSocket</label></div></div>{/each}
        <button type="button" class="button" disabled={routeCount>=8} onclick={()=>addRoute(hi)}>{tr('Добавить маршрут','Add route')}</button></article>{/each}
        <div class="toolbar"><button type="button" class="button" disabled={draft.hosts.length>=4||routeCount>=8} onclick={addHost}>{tr('Добавить хост','Add host')}</button><span class="spacer"></span><button type="submit" class="button primary" disabled={!listed}>{tr('Проверить и построить план','Validate and plan')}</button></div>
      </fieldset>
    </form>{/if}
    {#if planned}<article class="plan"><strong>{tr('Точный план изменений','Exact change plan')}</strong><small>{planned.token}</small><pre>{planned.diff||tr('Только метаданные профиля','Profile metadata only')}</pre><p class="warning">{tr('Reload загружает всю текущую конфигурацию Nginx с диска, включая чужие неприменённые изменения.','Reload loads all current Nginx disk configuration, including unrelated pending edits.')}</p><label class="check"><input type="checkbox" bind:checked={ackReload}/> {tr('Подтверждаю полный reload','I acknowledge full reload')}</label>{#if planned.publicListener}<label class="check"><input type="checkbox" bind:checked={ackPublic}/> {tr('Подтверждаю публичный слушатель и доступ к upstream','I acknowledge public listener and upstream exposure')}</label>{/if}<div class="toolbar"><button class="button" disabled={busy} onclick={invalidate}>{tr('Отменить план','Cancel plan')}</button><span class="spacer"></span><button class="button primary" disabled={busy||unknown||recovery||!ackReload||(planned.publicListener&&!ackPublic)} onclick={apply}>{tr('Применить','Apply')}</button></div></article>{/if}
  {/if}
  <footer><small>{tr('Только собственные профили; отдельные IP/порты, до 4 хостов / 8 маршрутов. DNS, выпуск сертификатов и firewall не меняются.','Owned profiles only; exclusive IP/ports, up to 4 hosts / 8 routes. DNS, certificate issuance and firewall are unchanged.')}</small></footer>
</section>
<style>
  .rf-remote-proxy{min-width:0;max-width:100%;display:flex;flex-direction:column;gap:.65rem;border:1px solid var(--border-color,#52606b);border-radius:8px;padding:.65rem;overflow:hidden}
  header,.toolbar{display:flex;gap:.45rem;align-items:center;flex-wrap:wrap;min-width:0}header{justify-content:space-between}header small,article small{display:block;overflow-wrap:anywhere;opacity:.8}.spacer{flex:1}.chosen{font-weight:600;outline:1px solid currentColor}.chip{padding:.2rem .4rem;border:1px solid currentColor;border-radius:4px;font-size:.82rem;opacity:.85}article,form,.route{border:1px solid var(--border-color,#52606b);border-radius:6px;padding:.6rem;min-width:0;overflow-wrap:anywhere}article{display:flex;flex-direction:column;gap:.4rem}.fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(150px,100%),1fr));gap:.5rem}.fields label{min-width:0;display:flex;flex-direction:column;gap:.25rem;font-size:.85rem}.fields input,.fields select{width:100%;min-width:0;box-sizing:border-box}.check,.fields .check{display:flex;flex-direction:row;align-items:center;gap:.4rem;flex-wrap:wrap}.check input,.fields .check input{width:auto}fieldset{border:0;margin:0;padding:0;min-width:0;display:flex;flex-direction:column;gap:.6rem}.host,.route{margin-top:.35rem}pre{max-height:350px;overflow:auto;white-space:pre-wrap;overflow-wrap:anywhere;font-size:.8rem;margin:0}.error,.warning{color:#d69038;overflow-wrap:anywhere}.error{color:#df6b64}.ok{color:#40b480}.warning label{display:block}.route-summary,footer,small{font-size:.82rem;overflow-wrap:anywhere}.button{white-space:normal}p{margin:.25rem 0}details{min-width:0;overflow-wrap:anywhere}
  .rf-remote-proxy.expanded{position:fixed;inset:12px;z-index:900;width:auto;max-width:none;overflow:auto;box-shadow:0 0 0 100vmax #0009;background:var(--rf-bg,#0b0d10);box-sizing:border-box;padding:14px}.rf-remote-proxy.expanded header{position:sticky;top:0;background:var(--rf-bg,#0b0d10);z-index:1;padding:4px 0}.tab-button.chosen{color:var(--rf-success,#42bc88);outline:none;border-color:var(--rf-success,#42bc88)}.services{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,140px),1fr));gap:8px}.service-card{background:var(--rf-panel,transparent)}.cert{display:grid;gap:3px;padding:.5rem;border-left:3px solid var(--rf-border,#343940)}.port-table{max-height:300px;overflow:auto;margin-top:8px}.port-table table{width:100%;border-collapse:collapse;font-size:.82rem}.port-table td,.port-table th{text-align:left;padding:.35rem .5rem;border-bottom:1px solid var(--rf-border,#343940)}.port-table td:last-child,.port-table th:last-child{text-align:right;font-variant-numeric:tabular-nums}.transfer-input{display:none}.rf-remote-proxy:not(.expanded){background:var(--rf-bg,#0b0d10)}@media(max-width:600px){.rf-remote-proxy.expanded{inset:4px;padding:8px}}
</style>
