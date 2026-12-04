<script>
  import {onMount,onDestroy} from 'svelte';
  import {MAX_REQUEST,MAX_RESPONSE,parseReply} from '$lib/proxy-profile.js';
  export let connectionId;
  export let locale='ru';
  export let allowed=false;
  export let generation;
  export let req;
  export let close;
  let tr; $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
  let inventory=null,busy=false,problem='',destroyed=false,controller=null,query='',onlyUpdates=false,category='application';
  let generationSeen=generation;
  $: if(!allowed||generationSeen!==generation){generationSeen=generation;inventory=null;controller?.abort();}
  $: rows=inventory?.rows||[];
  function hasUpdate(r){return r.packages.some(p=>p.update==='available_cache')||r.releaseCheck?.state==='available';}
  function running(r){return r.services.some(s=>s.state==='active'&&(!s.substate||s.substate==='running'))||r.containers.some(c=>c.state==='running');}
  function failed(r){return r.services.some(s=>s.state==='failed')||r.containers.some(c=>c.state==='dead');}
  function completed(r){return r.services.some(s=>s.state==='active'&&s.substate==='exited');}
  function serviceText(s){return s.state==='active'&&s.substate==='exited'?tr('Завершено (oneshot)','Completed (oneshot)'):s.state==='active'&&s.substate&&s.substate!=='running'?tr('Активно','Active'):stateText(s.state);}
  $: categories=[{id:'application',label:tr('Приложения','Applications')},{id:'container',label:tr('Контейнеры','Containers')},{id:'service',label:tr('Системные службы','System services')},{id:'all',label:tr('Все','All')}];
  $: visible=rows.filter(r=>(category==='all'||r.kind===category)&&(!onlyUpdates||hasUpdate(r))&&[r.name,...r.services.map(s=>s.name),...r.packages.map(p=>p.name),...r.containers.map(c=>c.image)].join(' ').toLowerCase().includes(query.trim().toLowerCase()));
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
              if(m.state==='connected'&&!connected&&!m.error){connected=true;clearTimeout(timer);timer=setTimeout(()=>finish(Error('PROXY_OPERATION_TIMEOUT')),45000);socket.send(body);return;}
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
  function valid(d){return d&&d.schemaVersion===1&&d.mode==='read_only'&&d.mutationsSupported===false&&typeof d.scannedAt==='string'&&d.updateSource==='local_apt_cache'&&typeof d.truncated==='boolean'&&Array.isArray(d.warnings)&&d.warnings.every(x=>typeof x==='string')&&Array.isArray(d.rows)&&d.rows.length<=100&&d.rows.every(r=>typeof r.name==='string'&&typeof r.kind==='string'&&(r.identityConfirmed===undefined||typeof r.identityConfirmed==='boolean')&&(r.revision===undefined||(typeof r.revision==='string'&&/^[a-f0-9]{40}$/.test(r.revision)&&['dev','main','local'].includes(r.channel)))&&(r.releaseCheck===undefined||(r.releaseCheck&&['unknown','current','available','different'].includes(r.releaseCheck.state)&&typeof r.releaseCheck.checkedAt==='string'&&(r.releaseCheck.candidate===null||(typeof r.releaseCheck.candidate==='string'&&/^[a-f0-9]{40}$/.test(r.releaseCheck.candidate)))))&&Array.isArray(r.services)&&r.services.every(s=>typeof s.name==='string'&&typeof s.state==='string'&&typeof s.enablement==='string'&&(s.substate===undefined||typeof s.substate==='string'))&&Array.isArray(r.packages)&&r.packages.every(p=>typeof p.name==='string'&&typeof p.installed==='string'&&(p.candidate===null||typeof p.candidate==='string')&&['unknown','current_cache','available_cache','not_newer_cache'].includes(p.update))&&Array.isArray(r.containers)&&r.containers.every(c=>typeof c.name==='string'&&typeof c.image==='string'&&typeof c.state==='string')&&Array.isArray(r.evidence)&&r.evidence.every(x=>typeof x==='string'));}
  async function scan(online=false){
    if(busy||!allowed||destroyed)return;const c=new AbortController();controller=c;busy=true;problem='';if(!online)inventory=null;
    try{const r=await rpc({op:online?'software-check-updates':'software-inventory'},c.signal);if(c.signal.aborted||destroyed||!allowed)return;if(!r.ok)throw Error(r.error);if(!valid(r.data.inventory))throw Error('SOFTWARE_CONTRACT');inventory=r.data.inventory;}
    catch(e){if(!destroyed&&!c.signal.aborted)problem=e.message||'SOFTWARE_RPC_FAILED';}
    finally{if(controller===c){controller=null;busy=false;}}
  }
  onMount(()=>{void scan();});onDestroy(()=>{destroyed=true;controller?.abort();});
  function stateText(s){return ({active:tr('Работает','Active'),inactive:tr('Остановлено','Inactive'),failed:tr('Ошибка','Failed'),running:tr('Работает','Running'),exited:tr('Остановлено','Exited'),unknown:tr('Неизвестно','Unknown')})[s]||s;}
</script>
<section class="rf-remote-software" aria-label="Software Manager">
  <header><div><h3>Software Manager</h3><small>{tr('Инвентаризация выполняется на сервере через RFS','Inventory runs on the server through RFS')}</small></div><div class="actions"><button class="button primary" disabled={busy||!allowed} onclick={()=>scan()}>{tr('Сканировать','Scan')}</button><button class="button" disabled={busy||!allowed||!inventory} onclick={()=>scan(true)}>{tr('Проверить обновления','Check updates')}</button><button class="button" onclick={()=>{controller?.abort();close();}}>{tr('Закрыть приложения','Close software')}</button></div></header>
  {#if busy}<p role="status">{tr('Сканирование сервера…','Scanning server…')}</p>{/if}
  {#if problem}<div class="warning" role="alert">{problem==='UNSUPPORTED_RPC_OPERATION'?tr('Обновите RFS на сервере для поддержки Software Manager.','Update RFS on the server to enable Software Manager.'):tr('Не удалось получить инвентаризацию. Повторите сканирование.','Unable to retrieve inventory. Scan again.')}<small>{problem}</small></div>{/if}
  {#if inventory}
    <div class="stats"><article><small>{tr('Обнаружено','Discovered')}</small><strong>{rows.length}{inventory.truncated?'+':''}</strong></article><article><small>{tr('Работает','Running')}</small><strong class="ok">{rows.filter(running).length}</strong></article><article><small>{tr('Обновления','Updates')}</small><strong class="warn">{rows.filter(hasUpdate).length}</strong></article></div>
    <p class="hint">{tr('APT — локальный кэш. Проверка обновлений RFS выполняется по запросу; сторонние релизы пока не проверяются. Управление и установка обновлений недоступны.','APT uses the local cache. RFS checks its upstream on request; third-party releases are not checked yet. Management and update installation are disabled.')}</p>
    {#if inventory.warnings.length||inventory.truncated}<div class="warning">{tr('Инвентаризация неполная','Inventory incomplete')} · {inventory.warnings.join(', ')} {inventory.truncated?tr('Лимит записей','Row limit'):''}</div>{/if}
    <div class="category-tabs" role="group" aria-label={tr('Категории ПО','Software categories')}>{#each categories as c}<button class="button" class:primary={category===c.id} aria-pressed={category===c.id} data-category={c.id} onclick={()=>category=c.id}>{c.label} <small>{rows.filter(r=>c.id==='all'||r.kind===c.id).length}</small></button>{/each}</div>
    <div class="filters"><input aria-label={tr('Поиск приложений','Search software')} placeholder={tr('Поиск приложений…','Search software…')} bind:value={query}/><label><input type="checkbox" aria-label={tr('Только обновления','Updates only')} bind:checked={onlyUpdates}/> {tr('Только обновления','Updates only')}</label></div>
    <div class="software-list">{#each visible as r (r.name)}<article class="software-card"><div class="app-head"><span class="app-icon" aria-hidden="true"><svg viewBox="0 0 24 24"><path d="m3 7 9-5 9 5v10l-9 5-9-5zM3 7l9 5 9-5M12 12v10"/></svg></span><div class="app-title"><strong>{r.name}</strong><small>{r.evidence.join(' · ')}</small></div>{#if failed(r)}<span class="warn">● {tr('Ошибка службы','Service failure')}</span>{:else if running(r)}<span class="ok">● {tr('Работает','Running')}</span>{:else if completed(r)}<span>{tr('Завершено','Completed')}</span>{:else}<span>{tr('Обнаружено','Detected')}</span>{/if}</div>
      {#each r.services as s}<div class="detail"><span>{s.name}</span><small>{serviceText(s)} · {s.enablement}</small></div>{/each}
      {#each r.packages as p}<div class="detail"><span>{p.name} · {p.installed}</span><small class:warn={p.update==='available_cache'}>{p.update==='available_cache'?`${p.installed} → ${p.candidate}`:p.update==='current_cache'?tr('Совпадает с APT-кэшем','Matches APT cache'):tr('Обновление не подтверждено','Update unconfirmed')}</small></div>{/each}
      {#each r.containers as c}<div class="detail"><span>{c.image}</span><small>{stateText(c.state)}</small></div>{/each}
      {#if typeof r.revision==='string'&&/^[a-f0-9]{40}$/.test(r.revision)}<div class="detail"><span>RFS · {r.channel||'—'}</span><small title={r.revision}>{r.revision.slice(0,12)}</small></div>{/if}
      {#if r.releaseCheck&&typeof r.releaseCheck.checkedAt==='string'}<div class="detail"><span>{tr('Проверка канала RFS','RFS channel check')}</span><small class:warn={r.releaseCheck.state==='available'}>{({available:tr('Доступна новая ревизия','New revision available'),current:tr('Ревизия актуальна','Revision current'),different:tr('Ревизии расходятся','Revisions diverged'),unknown:tr('Не подтверждено','Unconfirmed')})[r.releaseCheck.state]||tr('Не подтверждено','Unconfirmed')}{#if typeof r.releaseCheck.candidate==='string'} · {r.releaseCheck.candidate.slice(0,12)}{/if}</small></div><small>{r.releaseCheck.checkedAt}</small>{/if}
      {#if r.kind==='application'&&r.identityConfirmed===false}<small>{tr('Обнаружены признаки установки; точный продукт или форк не подтверждён','Installation evidence found; exact product or fork unconfirmed')}</small>{/if}
      {#if !r.packages.length}<small>{tr('Обновление не подтверждено; тег образа не является версией приложения','Update unconfirmed; image tag is not the application version')}</small>{/if}
    </article>{:else}<p>{tr('Нет подходящих записей','No matching entries')}</p>{/each}</div>
    <small>{tr('Снимок','Snapshot')}: {inventory.scannedAt}</small>
  {/if}
</section>
<style>
.rf-remote-software{display:grid;gap:12px;min-width:0;padding:12px;background:var(--rf-bg,transparent);border:1px solid var(--rf-border,#343940);border-radius:10px;overflow-wrap:anywhere}header,.actions,.filters,.category-tabs,.app-head,.detail{display:flex;align-items:center;gap:8px;flex-wrap:wrap}header{justify-content:space-between}h3{margin:0 0 4px}small,.hint{color:var(--rf-d2-muted,#9099a5);font-size:.8rem}header small,.warning small{display:block}.stats{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:8px}.stats article,.software-card{border:1px solid var(--rf-border,#343940);border-radius:10px;padding:12px;background:var(--rf-panel,transparent);min-width:0;display:grid;gap:8px}.stats strong{font-size:1.55rem}.ok{color:var(--rf-success,#42bc88)}.warn,.warning{color:#e6a14b}.warning{border:1px solid #e6a14b70;padding:10px;border-radius:8px}.filters input:not([type=checkbox]){flex:1;min-width:100px;padding:8px;border:1px solid var(--rf-border,#343940);border-radius:7px;background:transparent;color:inherit}.software-list{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,290px),1fr));gap:9px}.app-icon{display:grid;place-items:center;width:37px;height:37px;border-radius:9px;background:#42bc881c;color:var(--rf-success,#42bc88)}.app-icon svg{width:22px;stroke:currentColor;fill:none;stroke-width:1.5}.app-title{flex:1;min-width:0;display:grid;gap:3px}.detail{justify-content:space-between;align-items:flex-start;border-top:1px solid var(--rf-border,#343940);padding-top:6px;font-size:.8rem}.app-head>span:last-child{font-size:.75rem}.hint{margin:0}@media(max-width:500px){.stats article{padding:7px}.stats strong{font-size:1.2rem}}
</style>
