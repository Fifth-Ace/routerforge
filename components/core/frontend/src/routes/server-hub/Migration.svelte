<script>
  import {onMount,onDestroy} from 'svelte';
  export let devices,connectionId,generation,req,locale,choose;
  let status=null,problem='',operationError='',busy=false,mode='ssh',source='',host='',port=22,user='root',auth='password',secret='',timer,closed=false,controller=new AbortController();
  $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
  $: targets=devices.filter(d=>d.enabled).flatMap(d=>d.connections.filter(c=>c.enabled&&c.managementConfigured&&c.adapterId==='rfs-api').map(c=>({id:c.id,device:d.id,name:d.name})));
  $: current=targets.find(t=>t.id===connectionId);
  $: sources=targets.filter(t=>t.device!==current?.device);
  $: sshSources=devices.filter(d=>d.enabled&&d.id!==current?.device).flatMap(d=>d.connections.filter(c=>c.enabled&&c.adapterId==='ssh-linux').map(c=>({id:c.id,name:d.name,endpoint:c.endpoints?.[0]})));
  $: locked=!!status?.id&&status.phase!=='cancelled';
  $: labels={check:tr('Проверить связь','Test connection'),prepare:tr('Подготовить','Prepare'),start:tr('Запустить миграцию','Start migration'),resume:tr('Продолжить','Resume'),retry:tr('Повторить','Retry'),cancel:tr('Отменить и очистить','Cancel and clean up'),stop:tr('Отменить после синхронизации','Cancel after sync'),return:tr('Вернуть на источник','Return to source'),source:tr('Запустить оба сервера','Start both servers')};
  $: phases={idle:tr('Ожидание','Idle'),inventory:tr('Инвентаризация','Inventory'),initial:tr('Первая синхронизация','Initial sync'),prepare:tr('Подготовка','Preparing'),ready:tr('Готов к переносу','Ready to migrate'),final:tr('Финальная синхронизация','Final sync'),'resume-source':tr('Возврат источника','Restarting source'),publish:tr('Развёртывание','Deploying'),start:tr('Запуск приложений','Starting apps'),retry:tr('Нужен повтор','Retry needed'),done:tr('Перенос завершён','Migration complete'),returned:tr('Возвращено на источник','Returned to source'),returning:tr('Возврат','Returning'),cancelled:tr('Отменено','Cancelled'),undo:tr('Откат','Rolling back'),recovering:tr('Восстановление','Recovering'),unknown:tr('Нет данных','Unknown'),stopped:tr('Остановлен','Stopped'),verified:tr('Проверен','Verified'),unverified:tr('Не проверен','Unverified'),restored:tr('Восстановлен','Restored')};
  $: errors={
    MIGRATION_SSH_TIMEOUT:tr('Назначение не дождалось ответа SSH источника.','Destination timed out connecting to source SSH.'),
    MIGRATION_SSH_REFUSED:tr('Источник отклонил SSH-соединение.','Source refused the SSH connection.'),
    MIGRATION_SSH_HOST_KEY_MISMATCH:tr('Ключ хоста SSH не совпадает.','SSH host key mismatch.'),
    MIGRATION_SSH_AUTH_FAILED:tr('Источник не принял данные SSH.','SSH authentication failed.'),
    MIGRATION_SSH_UNREACHABLE:tr('Нет маршрута до источника.','Source network unreachable.'),
    MIGRATION_CLEANUP_FAILED:tr('Очистка временного доступа не подтверждена.','Temporary transport cleanup could not be verified.'),
    MIGRATION_DESTINATION_IP:tr('Не удалось определить IPv4 назначения.','Destination IPv4 unavailable.'),
    MIGRATION_UPDATE_REQUIRED:tr('Обнови RFS на обоих серверах.','Update RFS on both servers.'),
    MIGRATION_LISTENER_FAILED:tr('Не удалось запустить временный SSH источника.','Could not start temporary source SSH.'),
    MIGRATION_SSH_FAILED:tr('Не удалось подключиться по SSH. Проверь доступность порта, ключ хоста и данные входа.','SSH failed. Check port reachability, the host key and credentials.'),MIGRATION_ROOT_REQUIRED:tr('Нужен пользователь с UID 0.','A UID 0 account is required.'),RFS_FULL_ACCESS_DISABLED:tr('Включи полный доступ RFS.','Enable RFS full access.'),MIGRATION_INTERRUPTED:tr('Операция прервана. Можно продолжить.','Interrupted. Resume the operation.'),LEASE_EXPIRY_FALLBACK:tr('Источник не подтвердил закрытие временного порта. Срок действия до 12 ч.','Source cleanup unconfirmed. The temporary listener expires within 12 hours.')};
  function preset(id){
    const ep=sshSources.find(s=>s.id===id)?.endpoint;
    host=ep?.host||'';port=ep?.port||22;secret='';
  }
  async function rpc(request){
    const signal=controller.signal;
    const cat=await req('/api/platform/foundation/catalog',{signal});
    if(cat.current.generation!==undefined&&cat.current.generation!==generation)throw Error('CATALOG_CHANGED');
    const reply=await req('/api/modules/server-manager/management-backup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({connectionId,etag:cat.current.etag,request}),signal});
    if(!reply.ok)throw Error(reply.error||'MIGRATION_UNAVAILABLE');
    return reply.result;
  }
  async function update(op=''){
    if(closed||busy)return;
    clearTimeout(timer);
    busy=true;problem='';
    try{
      if(!status){
        const caps=await rpc({action:'migration-capabilities'});
        if(caps.version!==1)throw Error('RFS_MANAGEMENT_UPDATE_REQUIRED');
      }
      if(op){
        operationError='';
        const id=status.id||undefined;
        const request=op==='stop'?{action:'migration-stop',id}:mode==='token'?{action:'migration-token',source,operation:op,id}:{action:'migration-'+op,id,host:host.trim(),port,user,[auth]:secret};
        await rpc(request);
        secret='';
      }
      const next=await rpc({action:'migration-status'});
      if(!Array.isArray(next.actions))throw Error('MIGRATION_STATUS_INVALID');
      status=next;
      if(next.id&&next.phase!=='cancelled'){
        mode=next.mode;host=next.host;port=next.port;user=next.user;source=next.source;
      }
    }catch(e){
      problem=['INVALID_RPC_ACTION_OR_FIELDS','RFS_MANAGEMENT_UPDATE_REQUIRED'].includes(e.message)?tr('Нужна версия RFS с Migration API.','Update RFS to a version with Migration API.'):e.message;
      if(op){operationError=problem;problem='';}
    }finally{
      busy=false;
      if(!closed&&status)timer=setTimeout(()=>update(),status.active||problem?2500:10000);
    }
  }
  onMount(()=>{void update();});
  onDestroy(()=>{closed=true;clearTimeout(timer);controller.abort();secret='';});
</script>

<section class="migration" data-testid="migration-panel" aria-label={tr('Миграция','Migration')}>
  <div class="rf-card-head"><strong>{tr('Миграция сервера','Server migration')}</strong><button class="button" type="button" disabled={busy} onclick={()=>update()}>{tr('Обновить','Refresh')}</button></div>
  <div class="fields">
    <label>{tr('Назначение','Destination')}<select value={connectionId} disabled={busy} onchange={e=>choose(targets.find(t=>t.id===e.currentTarget.value).device)}>{#each targets as t}<option value={t.id}>{t.name}</option>{/each}</select></label>
    {#if status}
      <label>{tr('Подключение','Connection')}<select bind:value={mode} disabled={locked||busy||status.active} onchange={()=>{secret='';source='';}}><option value="ssh">SSH</option><option value="token">RFS Token</option></select></label>
      {#if mode==='token'}
        <label>{tr('Источник','Source')}<select bind:value={source} disabled={locked||busy||status.active}><option value="">{tr('Выбери сервер','Select server')}</option>{#each sources as s}<option value={s.id}>{s.name}</option>{/each}</select></label>
      {:else}
        {#if !locked&&sshSources.length}<label>{tr('Источник','Source')}<select onchange={e=>preset(e.currentTarget.value)}><option value="">{tr('Другой сервер','Other server')}</option>{#each sshSources as s}<option value={s.id}>{s.name}</option>{/each}</select></label>{/if}
        <label>{tr('Адрес источника','Source host')}<input bind:value={host} disabled={locked||status.active} placeholder="IP / DNS" autocomplete="off"/></label>
        <label>{tr('Порт SSH','SSH port')}<input type="number" min="1" max="65535" bind:value={port} disabled={locked||status.active}/></label>
        <label>{tr('Пользователь (UID 0)','User (UID 0)')}<input bind:value={user} disabled={locked||status.active} autocomplete="off"/></label>
        {#if !status.active}
          <label>{tr('Авторизация','Authentication')}<select bind:value={auth} onchange={()=>secret=''}><option value="password">{tr('Пароль','Password')}</option><option value="privateKey">{tr('Ключ SSH','SSH key')}</option></select></label>
          <label>{auth==='password'?tr('Пароль','Password'):tr('Закрытый ключ','Private key')}{#if auth==='password'}<input type="password" autocomplete="new-password" bind:value={secret}/>{:else}<textarea rows="3" autocomplete="off" spellcheck="false" bind:value={secret}></textarea>{/if}</label>
        {/if}
      {/if}
    {/if}
  </div>
  {#if status}
    <small>{mode==='token'?tr('Временный доступ ограничен IPv4 назначения.','Temporary access is limited to the destination IPv4.'):tr('Первый ключ хоста запоминается. Для повторного подключения введи пароль или ключ заново.','The first host key is remembered. Re-enter the password or key to reconnect.')}</small>
    <div class="rf-card-head"><strong>{phases[status.phase]||status.phase}</strong><span>{status.active?tr('В работе','Running'):''} · {status.elapsed} {tr('с','s')}</span></div>
    {#if status.transfer?.bytes!=null}
      <progress max="100" value={status.transfer.percent}></progress>
      <small>rsync · {status.transfer.percent}% · {status.transfer.bytes.toLocaleString()} B · {status.transfer.speed}</small>
    {/if}
    <div class="fields"><span>{tr('Источник','Source')} · {phases[status.sourceState]}</span><span>{tr('Назначение','Destination')} · {phases[status.destinationState]}</span></div>
    {#if status.task?.connected&&!operationError&&!status.task.cleanup}<small>{tr('Соединение установлено','Connection verified')}</small>{/if}
    {#if status.reboot}<p>{tr('Перезагрузи назначение и продолжи.','Reboot the destination and resume.')}</p>{/if}
    {#if !operationError&&(status.task?.error||status.task?.cleanup)}<p role="alert">{errors[status.task.error]||status.task.error} {errors[status.task.cleanup]||status.task.cleanup}</p>{/if}
    {#if status.phase==='ready'||status.phase==='retry'}<small>{tr('При финальной синхронизации приложения источника остановятся и запустятся снова. DNS не меняется.','Final sync will stop and restart source applications. DNS stays unchanged.')}</small>{/if}
    {#if status.phase==='done'}<small>{tr('Возврат остановит назначение без обратного копирования новых данных.','Returning stops the destination without copying new writes back.')}</small>{/if}
    <div class="rf-actions">
      {#each status.actions.filter(a=>labels[a]) as action}
        <button type="button" class="button" data-migration-action={action} disabled={busy||!!problem||(action!=='stop'&&(mode==='token'?!source:!host.trim()||!user||!port||!secret))} onclick={()=>update(action)}>{labels[action]}</button>
      {/each}
    </div>
    {#if status.log?.length}<details open><summary>{tr('Журнал','Log')}</summary><pre>{status.log.join('\n')}</pre></details>{/if}
  {/if}
  {#if operationError}<p role="alert">{operationError.split(' / ').map(code=>errors[code]||code).join(' · ')}</p>{/if}
  {#if problem}<p role="alert">{problem.split(' / ').map(code=>errors[code]||code).join(' · ')}</p>{/if}
</section>
<style>
  .migration{display:grid;gap:12px;min-width:0;padding:12px 0}
  .fields{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,190px),1fr));gap:10px}
  label{display:grid;gap:5px;font-size:.84rem;min-width:0}
  input,select,textarea,progress{width:100%;min-width:0;box-sizing:border-box}
  input,select,textarea,pre{font:inherit;border:1px solid var(--rf-d2-border);border-radius:7px;padding:8px;color:inherit;background:var(--rf-d2-bg,transparent)}
  pre{overflow:auto;max-height:14rem;font: .8rem monospace;white-space:pre-wrap;overflow-wrap:anywhere}
  progress{accent-color:var(--rf-success)}
  .rf-actions,.rf-card-head{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
  .rf-card-head{justify-content:space-between}
  [role=alert]{overflow-wrap:anywhere;color:var(--rf-danger)}
</style>
