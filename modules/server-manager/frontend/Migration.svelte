<script>
  import {compatibilityMessage,outcomeOf,actionsFor,duration,bytes,platformError} from './migration-view.js';
  import {onMount,onDestroy} from 'svelte';
  export let devices,connectionId,generation,req,locale,choose;
  let status=null,problem='',operationError='',busy=false,mode='ssh',source='',host='',port=22,user='root',auth='password',secret='',timer,closed=false,controller=new AbortController();
  let awaiting=null;
  $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
  $: targets=devices.filter(d=>d.enabled).flatMap(d=>d.connections.filter(c=>c.enabled&&c.managementConfigured&&c.adapterId==='rfs-api').map(c=>({id:c.id,device:d.id,name:d.name})));
  $: current=targets.find(t=>t.id===connectionId);
  $: sources=targets.filter(t=>t.device!==current?.device);
  $: sshSources=devices.filter(d=>d.enabled&&d.id!==current?.device).flatMap(d=>d.connections.filter(c=>c.enabled&&c.adapterId==='ssh-linux').map(c=>({id:c.id,name:d.name,endpoint:c.endpoints?.[0]})));
  $: locked=!!status?.id&&status.phase!=='cancelled';
  $: labels={restart:tr('Запустить отказавшие приложения','Start failed applications'),verify:tr('Повторить итоговую проверку','Repeat final checks'),activate:tr('Запустить приложения на назначении','Start destination apps'),pause:tr('Приостановить','Pause'),check:tr('Проверить связь','Test connection'),prepare:tr('Подготовить','Prepare'),start:tr('Запустить миграцию','Start migration'),resume:tr('Продолжить','Resume'),retry:tr('Повторить','Retry'),cancel:tr('Отменить и очистить','Cancel and clean up'),cleanup:tr('Освободить место после приёмки','Free accepted migration artifacts'),stop:tr('Отменить после синхронизации','Cancel after sync'),return:tr('Вернуть на источник','Return to source'),source:tr('Запустить источник без остановки назначения','Start source without stopping destination')};
  $: phases={reboot:tr('Перезагрузка назначения','Destination reboot'),checks:tr('Итоговая проверка','Final checks'),dependencies:tr('Согласование пакетов APT','Resolving APT dependencies'),install:tr('Установка пакетов','Installing packages'),dkms:tr('Сборка DKMS','Building DKMS'),systemd:tr('Запуск служб systemd','Starting systemd services'),deferred:tr('Запуск отложен','Activation deferred'),unchanged:tr('Без изменений','Unchanged'),staging:tr('Подготовка данных','Staging data'),cleanup:tr('Очистка временных данных','Temporary data cleanup'),check:labels.check,stopping:tr('Остановка','Stopping'),'legacy-source':labels.source,'restart-source':labels.source,idle:tr('Ожидание','Idle'),inventory:tr('Инвентаризация','Inventory'),initial:tr('Первая синхронизация','Initial sync'),prepare:tr('Подготовка','Preparing'),ready:tr('Готов к переносу','Ready to migrate'),final:tr('Финальная синхронизация','Final sync'),'resume-source':tr('Возврат источника','Restarting source'),publish:tr('Развёртывание','Deploying'),start:tr('Запуск приложений','Starting apps'),retry:tr('Нужен повтор','Retry needed'),done:tr('Итоговая проверка','Final checks'),returned:tr('Возвращено на источник','Returned to source'),returning:tr('Возврат','Returning'),cancelled:tr('Отменено','Cancelled'),undo:tr('Откат','Rolling back'),recovering:tr('Восстановление','Recovering'),unknown:tr('Нет данных','Unknown'),stopped:tr('Остановлен','Stopped'),verified:tr('Проверен','Verified'),unverified:tr('Не проверен','Unverified'),restored:tr('Восстановлен','Restored')};
  $: errors={
    MIGRATION_KERNEL_PREPARATION_FAILED:tr('Не удалось подготовить ядро после перезагрузки. Проверь журнал.','Kernel preparation failed after reboot. Review the log.'),
    RFS_MANAGEMENT_UPDATE_REQUIRED:tr('Нужна версия RFS с Migration API.','Update RFS to a version with Migration API.'),
    MIGRATION_ACTION:tr('Действие недоступно. Обнови статус.','Action unavailable. Refresh status.'),
    MIGRATION_SOURCE_REQUIRED:tr('Выбери другой сервер источником.','Choose a different source server.'),
    RFS_MANAGEMENT_TOKEN_REQUIRED:tr('Проверь токен управления источника.','Check the source management token.'),
    MIGRATION_STALE:tr('Состояние изменилось. Обнови статус.','Operation changed. Refresh status.'),
    MIGRATION_BUSY:tr('На назначении уже выполняется операция.','Another operation is running on the destination.'),
    SWAP_INSUFFICIENT_SPACE:tr('На назначении не хватает места для SWAP.','The destination has insufficient space for swap.'),
    SWAPOFF_INSUFFICIENT_MEMORY:tr('На назначении недостаточно памяти для отключения SWAP.','The destination has insufficient memory to disable swap.'),
    MIGRATION_HOST:tr('Проверь адрес источника.','Check the source address.'),
    MIGRATION_LOGIN:tr('Проверь порт и имя пользователя SSH.','Check the SSH port and username.'),
    MIGRATION_CREDENTIAL:tr('Проверь пароль или закрытый ключ.','Check the password or private key.'),
    MIGRATION_FIREWALL_FAILED:tr('Не удалось настроить временное правило сетевого экрана.','Temporary firewall rule failed.'),
    MIGRATION_FIREWALL_UNAVAILABLE:tr('Сетевой экран недоступен.','Firewall unavailable.'),
    MIGRATION_FIREWALL_UNSUPPORTED:tr('Конфигурация сетевого экрана не поддерживается.','Unsupported firewall configuration.'),
    MIGRATION_INCOMPLETE:tr('Перенос не завершён. Проверь этапы.','Migration incomplete. Review the steps.'),
    MIGRATION_INSUFFICIENT_SPACE:tr('На назначении не хватает места для рассчитанного прямого переноса.','The destination lacks the calculated space for direct deployment.'),
    MIGRATION_NOT_CANCELLED:tr('Отмена не подтверждена.','Cancellation unconfirmed.'),
    MIGRATION_NOT_RETURNED:tr('Возврат на источник не подтверждён.','Return to source unconfirmed.'),
    'Same machine':tr('Источник и назначение совпадают.','Source and destination are the same machine.'),
    'Target already running containers':tr('На назначении уже работают контейнеры.','Containers already running on the destination.'),
    'SSH ports changed':tr('Порты SSH назначения изменились.','Destination SSH ports changed.'),
    MIGRATION_NOT_READY:tr('Подготовка не завершена.','Preparation incomplete.'),
    MIGRATION_STATUS_INVALID:tr('Неверный ответ RFS.','Invalid RFS response.'),
    CATALOG_CHANGED:tr('Список серверов изменился. Обнови страницу.','Server list changed. Reload the page.'),
    MIGRATION_SSH_TIMEOUT:tr('Назначение не дождалось ответа SSH источника.','Destination timed out connecting to source SSH.'),
    MIGRATION_SSH_REFUSED:tr('Источник отклонил SSH-соединение.','Source refused the SSH connection.'),
    MIGRATION_SSH_HOST_KEY_MISMATCH:tr('Ключ хоста SSH не совпадает.','SSH host key mismatch.'),
    MIGRATION_SSH_AUTH_FAILED:tr('Источник не принял данные SSH.','SSH authentication failed.'),
    MIGRATION_SSH_UNREACHABLE:tr('Нет маршрута до источника.','Source network unreachable.'),
    MIGRATION_CLEANUP_FAILED:tr('Очистка временного доступа не подтверждена.','Temporary transport cleanup could not be verified.'),
    MIGRATION_CLEANUP_NOT_READY:tr('Очистка доступна после подтверждённой приёмки миграции.','Cleanup is available after migration acceptance.'),
    MIGRATION_DESTINATION_IP:tr('Не удалось определить IPv4 назначения.','Destination IPv4 unavailable.'),
    MIGRATION_UPDATE_REQUIRED:tr('Обнови RFS на обоих серверах.','Update RFS on both servers.'),
    MIGRATION_LISTENER_FAILED:tr('Не удалось запустить временный SSH источника.','Could not start temporary source SSH.'),
    MIGRATION_SSH_FAILED:tr('Не удалось подключиться по SSH. Проверь доступность порта, ключ хоста и данные входа.','SSH failed. Check port reachability, the host key and credentials.'),MIGRATION_ROOT_REQUIRED:tr('Нужен пользователь с UID 0.','A UID 0 account is required.'),RFS_FULL_ACCESS_DISABLED:tr('Включи полный доступ RFS.','Enable RFS full access.'),MIGRATION_INTERRUPTED:tr('Операция прервана. Можно продолжить.','Interrupted. Resume the operation.'),LEASE_EXPIRY_FALLBACK:tr('Источник не подтвердил закрытие временного порта. Срок действия до 12 ч.','Source cleanup unconfirmed. The temporary listener expires within 12 hours.')};
  let speed='auto',defer=true,spaceEfficient=true,diskExclusions=[],optionsEdited=false;
  let edited=false, pending='', copied='', output, first=true,  cancelRequested=false, cleanupConfirm=false;
  $: summary=status?.summary||{};
  $: task=status?.task||{};
  $: state=edited?'idle':outcomeOf(status);
  $: apt=edited||state==='cancelled'?null:summary.apt;
  $: hosts=edited||state==='cancelled'?{}:summary.hosts||task.hosts||{};
  $: failedHosts=['source','destination'].filter(side=>hosts[side]?.compatible===false);
  $: blocked=!edited&&(platformError(task.error)||failedHosts.length>0&&state!=='cancelled');
  $: stage=status?.phase||'idle';
  $: showState=problem?'offline':operationError?'failed':pending?'submitting':state;
  $: cleanupAccepted=!!(status?.cleanupAccepted||status?.cleanup?.verified||summary.cleanupAccepted||summary.cleanup?.verified||summary.cleanup?.state==='complete'||summary.cleanupState==='complete');
  $: actions=actionsFor(status,state,blocked,edited).filter(a=>labels[a]&&!(a==='cleanup'&&cleanupAccepted));
  $: if (!actions.includes('cleanup')) cleanupConfirm=false;
  $: title={
    deferred:tr('Данные подготовлены · запуск отложен','Data staged · activation deferred'),
    submitting:tr('Отправка команды','Submitting command'),loading:tr('Получаем состояние','Loading status'),idle:tr('Не начато','Not started'),
    connected:tr('Соединение установлено','Connection verified'),running:tr('Выполняется','Running'),
    ready:tr('Готово к миграции','Ready to migrate'),paused:tr('Приостановлено','Paused'),
    failed:tr('Ошибка','Failed'),partial:stage==='done'&&summary.verificationIssues?.length?tr('Перенос выполнен, требуется проверка приложений','Transferred, application review required'):tr('Завершено частично','Partially completed'),
    success:summary.verification==='warnings'?tr('Миграция завершена с предупреждениями','Migration complete with warnings'):tr('Миграция завершена · готово к переключению DNS','Migration complete · ready for DNS cutover'),cancelled:tr('Миграция отменена','Cancelled'),
    returned:tr('Работа возвращена на источник','Workloads returned to source'),
    offline:summary.kernelResume?phases.reboot:tr('Состояние недоступно','Status unavailable')
  };
  $: stepStatus={planned:tr('Запланировано','Planned'),running:title.running,paused:title.paused,failed:title.failed,success:tr('Готово','Passed'),cancelled:tr('Отменено','Cancelled')};
  $: sides={source:tr('Источник','Source'),destination:tr('Назначение','Destination')};
  $: instructions={
    deferred:tr('Источник восстановлен. Перед запуском назначения останови конфликтующие приложения на источнике. Проверка запуска ещё не выполнена.','Source restored. Stop conflicting source workloads before starting the destination. Runtime checks are pending.'),
    idle:tr('Выбери серверы и проверь доступ с назначения к источнику.','Choose the servers and test access from destination to source.'),
    connected:tr('Можно собрать инвентаризацию и подготовить назначение.','Run inventory and prepare the destination.'),
    ready:tr('Сверь ресурсы и службы. Во время финальной синхронизации приложения источника остановятся и запустятся снова.','Review resources and services. Final sync will stop and restart the source applications.'),
    paused:summary.kernelResume?tr('Назначение перезагружается. Подготовка продолжится автоматически.','The destination is rebooting. Preparation will resume automatically.'):status?.reboot?tr('Перезагрузи назначение и продолжи подготовку.','Reboot the destination and continue preparation.'):tr('Продолжи с сохранённого этапа.','Resume from the saved checkpoint.'),
    cancelled:tr('Для нового переноса сначала проверь связь.','Test the connection to start another migration.'),
    failed:tr('Устрани причину ошибки перед повтором.','Resolve the error before retrying.'),
    success:tr('Проверь приложения снаружи и переключи DNS вручную.','Check external access and switch DNS manually.'),
    returned:tr('Назначение остановлено. Новые записи с него не копировались.','The destination is stopped. Its new writes were not copied back.'),
    partial:tr('Проверь результаты и предупреждения до переключения DNS.','Review the results and warnings before switching DNS.'),
    offline:tr('Автоматически восстанавливаем связь с исполнителем.','Reconnecting to the worker automatically.')
  };
  $: steps=edited?[]:status?.steps||[];
  $: activeName=pending?labels[pending]:task.op==='check'?labels.check:stage==='done'?tr('Формирование отчёта','Preparing report'):phases[stage]||labels[task.op];
  $: failedStep=summary.failedStep||(stage==='idle'||task.op==='check'?'check':stage);
  $: transfer=['running','paused'].includes(state)&&!problem&&(status?.transfer?.mode||status?.transfer?.bytes!=null)&&['initial','final','ready','retry'].includes(stage)&&status.transfer.mode!=='complete'?status.transfer:null;
  $: cleanupProgress=!edited&&status?.transfer?.op==='cleanup'?status.transfer:null;
  $: cleanupPercent=cleanupProgress?.totalBytes>0?Math.min(100,Math.max(0,cleanupProgress.removedBytes*100/cleanupProgress.totalBytes)):null;
  $: cleanupStages={queued:tr('Поставлено в очередь','Queued'),scanning:tr('Проверка временных данных','Scanning temporary data'),removing:tr('Удаление временных данных','Removing temporary data'),removed:tr('Удалено','Removed'),refreshing:tr('Обновление учёта диска','Refreshing disk accounting'),complete:tr('Очистка завершена','Cleanup complete'),failed:tr('Очистка остановлена, можно продолжить','Cleanup stopped; resume is available')};
  $: modes={probe:tr('Измерение пропускной способности','Measuring throughput'),reconcile:tr('Сверка файлов и метаданных','Reconciling files and metadata'),scan:tr('Подсчёт файлов','Scanning files'),waiting:tr('Ожидание данных','Waiting for data'),transfer:tr('Синхронизация','Transferring'),
    idle:tr('Нет активности','No activity'),verify:tr('Проверка контрольных сумм','Checking file checksums'),
    paused:title.paused,cancelled:title.cancelled,interrupted:tr('Передача прервана','Transfer interrupted'),complete:tr('Проход завершён','Pass complete')};
  $: plan=['inventory','initial','prepare','ready','final','resume-source','publish',status?.adaptive&&defer?'deferred':'start'];
  $: future=!edited&&!blocked&&['connected','running','ready','paused','idle'].includes(state)&&!['done','cancelled','returned','returning','recovering','undo'].includes(stage)
    ?plan.slice(stage==='retry'?3:Math.max(0,plan.indexOf(stage)+(stage==='ready'||steps.some(s=>s.phase===stage)?1:0))).map(phase=>({phase,status:'planned'})):[];
  $: historySteps=steps.filter(step=>step.previous);
  $: timeline=[...steps.filter(step=>!step.previous),...future];
  $: stageGroups=[
    {id:'prepare',title:tr('Подготовка','Preparation'),items:timeline.filter(step=>['inventory','initial','prepare','ready'].includes(step.phase))},
    {id:'transfer',title:tr('Синхронизация','Synchronization'),items:timeline.filter(step=>['final','resume-source','publish'].includes(step.phase))},
    {id:'activation',title:tr('Активация','Activation'),items:timeline.filter(step=>['deferred','start','retry','done','returned','returning','recovering','undo','cancelled'].includes(step.phase))},
    {id:'recovery',title:tr('Повторы и восстановление','Retries and recovery'),items:timeline.filter(step=>!['inventory','initial','prepare','ready','final','resume-source','publish','deferred','start','retry','done','returned','returning','recovering','undo','cancelled'].includes(step.phase))}
  ].filter(group=>group.items.length);
  $: diskPercent=summary.disk?.total>0?Math.min(100,Math.max(0,(summary.disk.used??(summary.disk.total-summary.disk.free))*100/summary.disk.total)):null;
  $: cleanupComplete=!edited&&!status?.active&&(cleanupAccepted||stage==='done'&&(summary.reclaimable!=null&&summary.disk?.staging===0&&summary.disk?.temporary===0));
  $: dnsState=summary.dns?.state||'manual';
  function stamp(at,lang){
    return at?new Date(at*1000).toLocaleTimeString(lang,{hour12:false}):'—';
  }
  $: endpointName=mode==='token'?sources.find(s=>s.id===source)?.name||status?.host:host;
  $: destinationName=targets.find(t=>t.id===connectionId)?.name;
  $: hasReport=!edited&&['done','returned'].includes(stage)&&!status?.active;
  $: checkResults=[
    [tr('Приложения и сеть','Applications and network'),summary.accepted],
    summary.cutover?[tr('Источник остановлен для переключения','Source stopped for cutover'),status?.sourceState==='stopped']:[tr('Источник запущен','Source running'),status?.sourceState==='restored'],
    [tr('SSH назначения','Destination SSH'),summary.sshChecked],
    ...(summary.swap?.active>0?[[tr('SWAP назначения','Destination swap'),true]]:[]),
    ...(summary.dockerChecked?[['Docker',true]]:[])
  ];
  $: activity=edited?[]:summary.activity||[];
  $: lastEvent=activity[activity.length-1];
  $: logText=edited?'':[
    ...activity.map(e=>[stamp(e.at,locale),phases[e.operation]||e.operation,e.detail].filter(Boolean).join(' · ')),
    ...(status?.log||[]).map(line=>line.replace(/([a-z-]+)$/,key=>phases[key]||key)),
    ...(task.cleanup?[task.cleanup]:[]),
    ...steps.map(step=>(phases[step.phase]||step.phase)+' · '+stepStatus[step.status]+' · '+duration(step.seconds)),
    ...(status?.events||[]).map(e=>[stamp(e.at,locale),modes[e.mode],e.bytes!=null?bytes(e.bytes,locale):'',e.speed,e.files!=null?tr('Файлов ','Files ')+e.files:''].filter(Boolean).join(' · ')),
    ...(task.connected?[title.connected]:[]),...(operationError?[operationError]:[])
  ].join('\n');
  function changePeer(){
    edited=true;secret='';operationError='';copied='';
  }
  function message(code){
    if(!code)return '';
    if(code==='MIGRATION_OPTIONS')return tr('Недопустимый режим передачи','Invalid transfer mode');
    if(compatibilityMessage(code,tr))return compatibilityMessage(code,tr);
    if(['MIGRATION_TICKET','MIGRATION_KEY_INVALID','MIGRATION_PUBLIC_KEY','MIGRATION_LEASE_INVALID'].includes(code))return tr('Временный доступ недействителен. Проверь связь снова.','Temporary access invalid. Test the connection again.');
    if(['Source changed','Repeat source changed','MIGRATION_SOURCE_CHANGED'].includes(code))return tr('Изменилась идентификация источника.','Source identity changed.');
    if(['Target identity changed','Repeat destination changed'].includes(code))return tr('Изменилась идентификация назначения.','Destination identity changed.');
    if(platformError(code))return tr('Несовместимая платформа','Unsupported platform');
    if(/Insufficient staging space|Insufficient free space/.test(code))return tr('Недостаточно места на назначении.','Not enough space on the destination.');
    if(code.includes('Insufficient available memory'))return tr('Недостаточно свободной памяти.','Insufficient available memory.');
    if(code.startsWith('Runtime missing:')){
      const detail=code.slice('Runtime missing:'.length);
      if(/\bVPN\s/.test(detail))return tr('На назначении отсутствует VPN-интерфейс. Проверь запуск VPN-приложения.','A VPN interface is missing on the destination. Check the VPN application startup.');
      if(/\broute\s/.test(detail))return tr('На назначении отсутствует маршрут VPN. Проверь таблицу маршрутизации.','A VPN route is missing on the destination. Check the routing table.');
      if(/\bpolicy\s/.test(detail))return tr('На назначении отсутствует policy rule VPN. Проверь правила маршрутизации.','A VPN policy rule is missing on the destination. Check the routing rules.');
      if(/\bIPv[46]\s+(?:tcp|udp)\//.test(detail))return tr('Не восстановлен обязательный сетевой порт приложения.','A required application network port was not restored.');
      return tr('Не все сетевые проверки пройдены.','Some network checks failed.');
    }
    if(/Network rollback incomplete|VPN rollback incomplete/.test(code))return tr('Откат сети завершён не полностью. Назначение оставлено остановленным.','Network rollback is incomplete. The destination remains stopped.');
    if(code.startsWith('MIGRATION_COMMAND_RC_'))return tr('Команда завершилась с ошибкой.','A command failed.');
    return errors[code]||tr('Операция не выполнена. Подробности в журнале.','Operation failed. See the log for details.');
  }
  function actionName(action){
    if(action==='activate')return labels.activate;
    if(action==='stop'&&task.streaming)return labels.cancel;
    if(action==='retry'&&task.paused)return tr('Продолжить с проверкой','Resume with verification');
    if(action==='start')return tr('Начать миграцию','Start migration');
    if(action==='resume'&&state==='failed')return tr('Повторить этап','Retry step');
    if(action==='retry'&&stage==='done')return tr('Повторить перенос','Repeat migration');
    if(action==='check'&&blocked)return tr('Проверить платформы','Check platforms');
    return labels[action];
  }
  async function copyLog(){
    try{
      if(navigator.clipboard?.writeText)await navigator.clipboard.writeText(logText);
      else {
        const range=document.createRange();range.selectNodeContents(output);
        const selection=window.getSelection();selection.removeAllRanges();selection.addRange(range);
        if(!document.execCommand('copy'))throw Error();
        selection.removeAllRanges();
      }
      copied=tr('Скопировано','Copied');
    }catch{copied=tr('Выдели журнал и скопируй вручную','Select the log and copy manually');}
  }
  function errorText(error){
    if(error==='MIGRATION_REQUEST_NOT_CONFIRMED')return tr('Сервер доступен, но запуск задания не подтверждён. Показано текущее состояние.','The server is reachable, but job submission was not confirmed. The current state is shown.');
    return compatibilityMessage(error,tr)||error.split(' / ').map(message).join(' · ');
  }
  function detailRows(h){
    return [
      [tr('Публичные IP','Public IPs'),[...(h.ipv4||[]),...(h.ipv6||[])].join(', ')||'—'],
      [tr('RAM / доступно','RAM / available'),bytes(h.memory?.MemTotal,locale)+' / '+bytes(h.memory?.MemAvailable,locale)],
      [tr('Swap / свободно','Swap / free'),bytes(h.memory?.SwapTotal,locale)+' / '+bytes(h.memory?.SwapFree,locale)],
      [tr('Пакеты / сокеты','Packages / sockets'),(h.packageCount??'—')+' / '+(h.listenerCount??'—')],
      [tr('Интерфейсы','Interfaces'),h.interfaces?.join(', ')||'—'],
      [tr('Маршруты / правила','Routes / rules'),(h.routeCount??'—')+' / '+(h.ruleCount??'—')],
      ['UFW',h.ufw==null?'—':h.ufw?tr('Включён','Active'):tr('Выключен','Inactive')]
    ];
  }
  function lists(h){
    return [[tr('Приложения','Applications'),h.applications],[tr('Системные службы и таймеры','System units'),h.services,h.serviceCount],
      [tr('Пользовательские службы','User service files'),h.userUnits],[tr('Контейнеры','Containers'),h.containers],
      ['DKMS',h.modules],[tr('Удерживаемые пакеты','Held packages'),h.held],
      [tr('Тома Docker','Docker volumes'),h.volumes],[tr('Службы баз данных','Database services'),h.databases]];
  }

  function preset(id){
    const ep=sshSources.find(s=>s.id===id)?.endpoint;
    host=ep?.host||'';port=ep?.port||22;secret='';
  }
  function toggleExclusion(path,checked){diskExclusions=checked?[...new Set([...diskExclusions,path])]:diskExclusions.filter(x=>x!==path);optionsEdited=true;}
  async function rpc(request){
    const signal=controller.signal;
    const cat=await req('/api/platform/foundation/catalog',{signal});
    if(cat.current.generation!==undefined&&cat.current.generation!==generation)throw Error('CATALOG_CHANGED');
    const reply=await req('/api/modules/server-manager/management-backup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({connectionId,etag:cat.current.etag,request}),signal});
    if(!reply.ok)throw Object.assign(Error(reply.error||'MIGRATION_UNAVAILABLE'),{uncertain:reply.uncertain});
    return reply.result;
  }
  async function update(op=''){
    if(closed||busy||op&&awaiting)return;
    clearTimeout(timer);
    busy=true;problem='';pending=op;
    try{
      if(!status){
        const caps=await rpc({action:'migration-capabilities'});
        if(caps.version!==1)throw Error('RFS_MANAGEMENT_UPDATE_REQUIRED');
      }
      if(op){
        operationError='';
        const id=status.id||undefined;
        const control=['pause','stop'].includes(op);
        const requestId=Array.from(crypto.getRandomValues(new Uint8Array(16)),n=>n.toString(16).padStart(2,'0')).join('');
        const request=op==='cleanup'?{action:'migration-cleanup',id,requestId}:control?{action:'migration-'+op,id,run:task.streaming?task.run:undefined}:mode==='token'?{action:'migration-token',source,operation:op,id,requestId}:{action:'migration-'+op,id,host:host.trim(),port,user,[auth]:secret,requestId};
        if(status.adaptive&&['prepare','resume','retry','start'].includes(op))Object.assign(request,{speed,defer,spaceEfficient,diskExclusions});
        const sent=Date.now();
        try{await rpc(request);}
        catch(e){
          if(!e.uncertain&&!(e instanceof TypeError)&&!['RFS_MANAGEMENT_OUTCOME_UNKNOWN','MANAGEMENT_OUTCOME_UNKNOWN','MANAGEMENT_RPC_FAILED'].includes(e.message))throw e;
          awaiting={requestId,op,run:task.run,phase:status.phase,sent,control};
        }
        if(['prepare','resume','retry','start'].includes(op))optionsEdited=false;
        edited=false;cancelRequested=control?op:false;
        secret='';
      }
      const next=await rpc({action:'migration-status'});
      if(!Array.isArray(next.actions))throw Error('MIGRATION_STATUS_INVALID');
      const previousRun=status?.task?.run;
      status=next;
      if(awaiting){
        const observed=next.task?.requestId===awaiting.requestId||
          !next.task?.requestId&&next.task?.run!==awaiting.run&&next.task?.op===awaiting.op||
          awaiting.control&&(next.requested===awaiting.op||next.phase!==awaiting.phase||!next.active);
        if(observed)awaiting=null;
        else if(!next.active&&Date.now()-awaiting.sent>105000){
          awaiting=null;
          operationError='MIGRATION_REQUEST_NOT_CONFIRMED';
        }
      }
      if(next.adaptive&&!optionsEdited){
        speed=next.active&&next.task?.speed||next.speed||'auto';
        defer=(next.active?next.task?.defer:next.defer)??true;
        spaceEfficient=(next.active?next.task?.spaceEfficient:next.spaceEfficient)??true;
        diskExclusions=(next.active?next.task?.diskExclusions:next.diskExclusions)||[];
      }
      if(next.active||next.id&&next.phase!=='cancelled')edited=false;
      if(next.active||next.task?.run!==previousRun&&operationError!=='MIGRATION_REQUEST_NOT_CONFIRMED')operationError='';
      cancelRequested=next.active?(next.requested||cancelRequested):false;
      if((first||(!edited&&!op&&next.task?.op==='check'&&!next.active))&&next.task?.host){
        const t=next.task;
        mode=t.mode||'ssh';host=t.host;port=t.port||22;user=t.user||'root';source=t.source||'';
      }
      first=false;
      if(next.id&&next.phase!=='cancelled'){
        mode=next.mode;host=next.host;port=next.port;user=next.user;source=next.source;
      }
    }catch(e){
      problem=['INVALID_RPC_ACTION_OR_FIELDS','RFS_MANAGEMENT_UPDATE_REQUIRED'].includes(e.message)?'RFS_MANAGEMENT_UPDATE_REQUIRED':e.message;
      if(op){operationError=problem;problem='';}
    }finally{
      pending='';busy=false;
      if(!closed&&(status||problem))timer=setTimeout(()=>update(),problem?2500:awaiting||status.active?1400:10000);
    }
  }
  onMount(()=>{void update();});
  onDestroy(()=>{closed=true;clearTimeout(timer);controller.abort();secret='';});
</script>

<section class="migration" data-testid="migration-panel" data-outcome={showState} aria-label={tr('Миграция','Migration')}>
  {#if status}
    <article class="compact-summary" data-testid="migration-compact-summary">
      <div class="compact-summary-head">
        <div><small>{tr('Перенос','Migration')}</small><h2>{title[showState]}</h2></div>
        <span class="summary-state" data-state={showState}>{status.active?tr('Выполняется','Running'):tr('Состояние подтверждено','State confirmed')}</span>
      </div>
      {#if endpointName||destinationName}
        <div class="compact-route" aria-label={tr('Источник и назначение','Source and destination')}>
          <span><small>{sides.source}</small><strong>{endpointName||'—'}</strong></span><b aria-hidden="true">→</b><span><small>{sides.destination}</small><strong>{destinationName||'—'}</strong></span>
        </div>
      {/if}
      <div class="compact-metrics">
        <div><small>{tr('К переносу','Planned')}</small><strong>{bytes(summary.planned,locale)}</strong></div>
        <div><small>{tr('Передано','Transferred')}</small><strong>{bytes(summary.transferred,locale)}</strong></div>
        <div><small>{tr('Свободно','Free')}</small><strong>{bytes(summary.disk?.free??summary.free??hosts.destination?.free,locale)}</strong></div>
        <div><small>{tr('Время','Elapsed')}</small><strong>{duration(summary.totalSeconds??status.elapsed)}</strong></div>
      </div>
      {#if summary.disk}
        <div class="compact-disk" data-testid="migration-disk-summary">
          <div class="line"><strong>{tr('Место на назначении','Destination disk')}</strong><span>{diskPercent!=null?Math.round(diskPercent)+'% · ':''}{bytes(summary.disk.free,locale)} {tr('свободно','free')}</span></div>
          {#if diskPercent!=null}<div class="disk-track" role="progressbar" aria-valuenow={Math.round(diskPercent)} aria-valuemin="0" aria-valuemax="100"><span style={`width:${diskPercent}%`}></span></div>{/if}
          <small>{tr('Пиковая оценка','Estimated peak')} · {bytes(summary.disk.estimatedPeak,locale)}{summary.disk.reclaimable!=null?' · '+tr('можно освободить','reclaimable')+' · '+bytes(summary.disk.reclaimable,locale):''}</small>
        </div>
      {/if}
      <div class="compact-statuses">
        <span data-dns-state={dnsState}><b>{tr('DNS','DNS')}</b> · {dnsState==='switched'?tr('Переключён','Switched'):tr('Не переключался автоматически','Manual cutover')}</span>
        <span><b>{tr('Очистка','Cleanup')}</b> · {cleanupComplete?tr('Завершена','Complete'):summary.disk?.reclaimable!=null?tr('Доступна после приёмки','Available after acceptance'):tr('Не требуется сейчас','Not required now')}</span>
      </div>
    </article>
  {/if}
  <div class="rf-card-head">
    <strong>{tr('Миграция сервера','Server migration')}</strong>
    <button class="button" type="button" data-refresh disabled={busy} onclick={()=>update()}>{tr('Обновить','Refresh')}</button>
  </div>
  {#if status}
    {#if !hasReport}<article class="card hero" class:good={['connected','ready','success','returned'].includes(showState)} class:bad={showState==='failed'} class:warn={['paused','partial','offline','deferred'].includes(showState)}>
      <div class="line">
        <h3 role="status"><i aria-hidden="true"></i>{title[showState]}</h3>
        {#if !edited&&task.op}<span class="time">{tr('Задание','Task')} · {duration(status.elapsed)}</span>{/if}
      </div>
      {#if showState==='running'||showState==='submitting'}
        {#if endpointName&&destinationName&&!edited}
          <b>{endpointName} → {destinationName}</b>
        {/if}
        <strong>{status.active&&lastEvent&&task.op!=='check'?(phases[lastEvent.operation]||activeName)+' '+lastEvent.detail:activeName}</strong>
        {#if lastEvent}<small>{tr('Последнее событие','Last event')} · {stamp(lastEvent.at,locale)}</small>{/if}
      {:else if blocked&&!operationError}
        <div role="alert" class="issue">
          <strong>{tr('Несовместимая платформа','Unsupported platform')}</strong>
          {#each failedHosts as side}
            <div>{sides[side]} · {hosts[side].os||'—'} {hosts[side].version||''} · {hosts[side].arch||'—'}</div>
          {:else}
            <div>{tr('Старое задание не сохранило данные серверов. Проверь обе платформы.','The previous job has no host details. Check both platforms.')}</div>
          {/each}
          <div>{tr('Допустимые платформы','Eligible platforms')} · Ubuntu {status.supported?.versions?.join(' / ')||status.supported?.version||'24.04'} x86_64</div>
        </div>
      {:else}
        {#if !edited&&!operationError&&!problem&&(task.error||task.cleanup)&&showState!=='paused'}
          <div role="alert" class="issue"><strong>{phases[failedStep]||labels[failedStep]||labels[task.op]||''}</strong>
            {#if task.error}<div>{message(task.error)}</div>{/if}
            {#if task.cleanup}<div>{message(task.cleanup)}</div>{/if}
          </div>
        {/if}
        {#if instructions[showState]}<small>{instructions[showState]}</small>{/if}
      {/if}
      {#if operationError}<div class="issue" role="alert">{errorText(operationError)}</div>{/if}
      {#if awaiting}<p role="status">{tr('Ответ потерян. Проверяем состояние задания на сервере.','Response lost. Checking the job on the server.')}</p>{/if}
      {#if !edited&&(locked||endpointName)&&!problem}
        <div class="route">
          {#each ['source','destination'] as side}
            {@const sourceSide=side==='source'}
            {@const runtime=sourceSide?status.sourceState:status.destinationState}
            {#if !sourceSide}<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M3 12h17m-6-6 6 6-6 6"/></svg>{/if}
            <div>
              <small>{sides[side]}</small><b>{sourceSide?endpointName||'—':destinationName}</b>
              <span class:positive={['restored','verified'].includes(runtime)}>{phases[runtime]||'—'}</span>
            </div>
          {/each}
        </div>
      {/if}
      {#if !edited&&summary.cloneReplacements?.length}
        <div>{tr('Замены пакетов','Package replacements')} · {summary.cloneReplacements.join(', ')}</div>
      {/if}
      {#if !edited&&summary.repositoryWarnings?.length}
        <div class="warning">{tr('Проверь выпуск репозитория','Check repository suite')} · {summary.repositoryWarnings.join(', ')}</div>
      {/if}
      {#if apt}
        <section data-apt class="apt">
          <strong>{apt.phase==='repositories'?tr('Подготовка репозиториев','Preparing repositories'):apt.phase==='resolve'?tr('Разрешение зависимостей','Resolving dependencies'):tr('Зависимости APT','APT dependencies')}</strong>
          {#if apt.available!=null}<span>{tr('Доступно пакетов','Available packages')} · {apt.available}</span>{/if}
          {#if apt.replacements?.length}<div>{tr('Замены','Replacements')} · {apt.replacements.join(', ')}</div>{/if}
          {#if apt.missing?.length}<div class="issue">{tr('Нерешённые зависимости','Unresolved dependencies')} · {apt.missing.join(', ')}</div>{/if}
          {#if apt.failed}<div class="issue">{apt.failed==='update'?tr('Не удалось обновить индексы APT','APT index update failed'):tr('Конфликт зависимостей при проверке APT','APT simulation conflict')}</div>{/if}
          {#if apt.warnings?.length}<div class="warning">{tr('Предупреждения','Warnings')} · {apt.warnings.join(', ')}</div>{/if}
        </section>
      {/if}
      {#if transfer}
        <div class="transfer" data-testid="sync-live">
          <div class="line"><strong>{modes[transfer.mode]||tr('Текущая синхронизация','Current sync')}</strong>
            {#if transfer.workers!=null}<span data-workers>{tr('Потоки','Workers')} · {transfer.workers}{transfer.selected?' / '+transfer.selected:''}</span>{/if}
            {#if transfer.percent!=null}<b>{transfer.percent}%</b>{/if}
          </div>
          {#if transfer.percent!=null}
            <progress aria-label={tr('Текущая синхронизация','Current sync')} max="100" value={transfer.percent}></progress>
          {/if}
          <div class="line">
            <strong>{bytes(transfer.bytes,locale)}{transfer.total!=null?' / '+bytes(transfer.total,locale):''}</strong>
            <span>{tr('Осталось','ETA')} · {duration(transfer.eta)}</span>
          </div>
          <div class="rates">
            <div><small>{tr('Сейчас','Current')}</small><strong>{state==='paused'?'—':transfer.current!=null?bytes(transfer.current,locale)+tr('/с','/s'):transfer.speed||'—'}</strong></div>
            <div><small>{tr('В среднем','Average')}</small><strong>{transfer.average!=null?bytes(transfer.average,locale)+tr('/с','/s'):'—'}</strong></div>
            <div><small>{tr('Передано файлов','Files transferred')}</small><strong>{transfer.files??'—'}</strong></div>
            <div><small>{tr('Последняя активность','Last activity')}</small><strong>{stamp(transfer.lastActivity,locale)}</strong></div>
          </div>
          {#if transfer.processed!=null}<small>{tr('Обработано записей','Entries processed')} · {transfer.processed} / {transfer.entries}</small>{/if}
          {#if transfer.mode==='idle'}<small>{tr('Нет новых данных rsync','No new rsync data')} · {duration(transfer.age)}</small>{/if}
          {#if stage==='final'}<small>{tr('При паузе источник будет запущен снова. Потребуется повторная финальная проверка.','Pausing restarts the source. Final verification must run again.')}</small>{/if}
        </div>
      {/if}
      {#if cleanupProgress}
        <div class="transfer cleanup-progress" data-testid="cleanup-progress">
          <div class="line"><strong>{tr('Очистка временных данных','Temporary data cleanup')}</strong><span>{cleanupStages[cleanupProgress.stage]||cleanupProgress.stage||'—'}</span></div>
          {#if cleanupPercent!=null}<progress aria-label={tr('Прогресс очистки','Cleanup progress')} max="100" value={cleanupPercent}></progress>{:else}<progress aria-label={tr('Прогресс очистки','Cleanup progress')}></progress>{/if}
          <div class="line"><strong>{bytes(cleanupProgress.removedBytes,locale)} / {bytes(cleanupProgress.totalBytes,locale)}</strong><span>{cleanupPercent!=null?Math.round(cleanupPercent)+'%':tr('Измерение','Measuring')}</span></div>
          <div class="rates">
            <div><small>{tr('Освобождено','Freed')}</small><strong>{bytes(cleanupProgress.removedBytes,locale)}</strong></div>
            <div><small>{tr('Осталось удалить','Remaining')}</small><strong>{bytes(cleanupProgress.remainingBytes,locale)}</strong></div>
            <div><small>{tr('Свободно сейчас','Free now')}</small><strong>{bytes(summary.disk?.free,locale)}</strong></div>
            <div><small>{tr('Последний объект','Last item')}</small><strong>{cleanupProgress.current||'—'}</strong></div>
            <div><small>{tr('Последняя активность','Last activity')}</small><strong>{stamp(cleanupProgress.lastActivity,locale)}</strong></div>
          </div>
          {#if cleanupProgress.error}<div class="issue">{cleanupProgress.error}</div>{/if}
          <small>{tr('После успешной очистки учёт места обновляется автоматически. Повторный запуск удаляет только оставшиеся данные.','Disk accounting is refreshed after cleanup. A retry removes only remaining data.')}</small>
        </div>
      {/if}
    </article>{/if}
    {#if !locked&&!status.active}
      <div class="card setup">
        <div class="line"><b>{tr('Подключение','Connection')}</b>
          <div class="switch" aria-label={tr('Способ подключения','Connection method')} role="group">
            {#each ['ssh','token'] as method}
              <button type="button" disabled={busy} aria-pressed={mode===method} onclick={()=>{if(mode!==method){changePeer();source='';mode=method;}}}>{method==='ssh'?'SSH':'RFS Token'}</button>
            {/each}
          </div>
        </div>
        <div class="fields">
          {#if mode==='token'}
            <label>{sides.source}<select data-source bind:value={source} disabled={busy} onchange={changePeer}><option value="">{tr('Выбери сервер','Select server')}</option>{#each sources as s}<option value={s.id}>{s.name}</option>{/each}</select></label>
          {:else}
            {#if sshSources.length}<label>{sides.source}<select disabled={busy} onchange={e=>{changePeer();preset(e.currentTarget.value);}}><option value="">{tr('Другой сервер','Other server')}</option>{#each sshSources as s}<option value={s.id}>{s.name}</option>{/each}</select></label>{/if}
            <label>{tr('Адрес источника','Source host')}<input bind:value={host} disabled={busy} placeholder="IP / DNS" oninput={changePeer} autocomplete="off"/></label>
          {/if}
          <label>{sides.destination}<select data-destination value={connectionId} disabled={busy} onchange={e=>choose(targets.find(t=>t.id===e.currentTarget.value).device)}>{#each targets as t}<option value={t.id}>{t.name}</option>{/each}</select></label>
          {#if mode==='ssh'}
            <label>{tr('Порт SSH','SSH port')}<input type="number" min="1" max="65535" bind:value={port} oninput={changePeer} disabled={busy}/></label>
            <label>{tr('Пользователь (UID 0)','User (UID 0)')}<input bind:value={user} oninput={changePeer} disabled={busy} autocomplete="off"/></label>
          {/if}
        </div>
        {#if mode==='token'&&!sources.length}<small>{tr('Добавь источник с токеном управления RFS.','Add a source with an RFS management token.')}</small>{/if}
      </div>
    {/if}
    {#if summary.fallback&&!edited}<small class="warning">{tr('Сбой параллельной передачи. Оставшиеся файлы передаются в один поток.','Parallel transfer failed. Remaining files use a single connection.')}</small>{/if}
    {#if actions.length&&!problem}
      <div class="card command">
        {#if status.adaptive&&!status.active&&!blocked}
          {#if ['idle','cancelled','inventory','initial'].includes(stage)}
            <label class="mode">{tr('Скорость передачи','Transfer speed')}
              <select data-speed bind:value={speed} onchange={()=>optionsEdited=true} disabled={busy}>
                <option value="auto">{tr('Автоматически','Auto')}</option>
                <option value="single">{tr('Обычная','Single')}</option>
                <option value="fast">{tr('Ускоренная · до 4 потоков','Fast · up to 4 workers')}</option>
              </select>
            </label>
          {/if}
          {#if ['idle','cancelled','inventory','initial','prepare','ready','retry'].includes(stage)}
            <label class="defer"><input type="checkbox" data-defer bind:checked={defer} onchange={()=>optionsEdited=true} disabled={busy}/>{tr('Отложить запуск приложений на назначении','Defer destination app activation')}</label>
            {#if status.fullStaging||status.directDeployment||summary.directMode||status.directDeployment===undefined}
              <label class="defer"><input type="checkbox" bind:checked={spaceEfficient} onchange={()=>optionsEdited=true} disabled={busy}/>{tr('Экономный перенос без полной копии staging','Space-efficient direct deployment')}</label>
            {/if}
            {#if summary.diskCandidates?.length}
              <fieldset class="disk-options"><legend>{tr('Необязательный анализ больших каталогов','Optional large-directory analysis')}</legend>
                <small>{tr('Ничего не исключается автоматически. Выбранные пути не переносятся и явно отображаются в плане.','Nothing is excluded automatically. Selected paths are omitted and shown explicitly in the plan.')}</small>
                {#each summary.diskCandidates as candidate}
                  <label class="defer"><input type="checkbox" checked={diskExclusions.includes(candidate.path)} onchange={e=>toggleExclusion(candidate.path,e.currentTarget.checked)} disabled={busy}/>{candidate.path} · {bytes(candidate.bytes,locale)}</label>
                {/each}
              </fieldset>
            {/if}
            {#if !defer}<small class="warning">{tr('Приложения могут работать на двух серверах одновременно.','Apps may run on both servers simultaneously.')}</small>{/if}
          {/if}
        {/if}
        {#if mode==='ssh'&&!status.active}
          <div class="fields">
            <label>{tr('Авторизация','Authentication')}<select bind:value={auth} onchange={()=>secret=''}><option value="password">{tr('Пароль','Password')}</option><option value="privateKey">{tr('Ключ SSH','SSH key')}</option></select></label>
            <label>{auth==='password'?tr('Пароль','Password'):tr('Закрытый ключ','Private key')}{#if auth==='password'}<input type="password" autocomplete="new-password" bind:value={secret}/>{:else}<textarea rows="3" autocomplete="off" spellcheck="false" bind:value={secret}></textarea>{/if}</label>
          </div>
          <small>{tr('Первый ключ хоста запоминается. Данные входа нужны для каждого нового задания.','The first host key is remembered. Enter credentials for each new task.')}</small>
        {/if}
        {#if cleanupConfirm}
          <div class="cleanup-confirm" role="alert">
            <strong>{tr('Очистить временные данные?','Remove temporary migration data?')}</strong>
            <small>{tr('Будут удалены staging и резервные копии, которые больше не нужны после приёмки. Возможность возврата будет ограничена фактически сохранёнными данными.','Staging and rollback copies no longer needed after acceptance will be removed. Return capability will be limited to data that remains available.')}</small>
            <div class="rf-actions">
              <button type="button" class="button primary" disabled={busy||!!awaiting} onclick={()=>{cleanupConfirm=false;update('cleanup')}}>{tr('Подтвердить очистку','Confirm cleanup')}</button>
              <button type="button" class="button" disabled={busy} onclick={()=>cleanupConfirm=false}>{tr('Отмена','Cancel')}</button>
            </div>
          </div>
        {/if}
        <div class="rf-actions">
          {#each actions as action,i}
            <button type="button" class="button" class:primary={i===0&&!['stop','cancel','return','cleanup'].includes(action)} data-migration-action={action} disabled={busy||!!awaiting||cancelRequested||(!['stop','pause','cleanup'].includes(action)&&(mode==='token'?!source:!host.trim()||!user||!port||!secret))} onclick={()=>action==='cleanup'?(cleanupConfirm=true):update(action)}>{actionName(action)}</button>
          {/each}
          {#if cancelRequested}<small>{cancelRequested==='pause'?tr('Запрошена пауза','Pause requested'):tr('Отмена запрошена','Cancellation requested')}</small>{/if}
        </div>
      </div>
    {/if}
    {#if !hasReport&&!edited && summary.totalSeconds!=null}
      <article class="card clocks">
        <div><small>{tr('Общее время','Total elapsed')}</small><strong>{duration(summary.totalSeconds)}</strong></div>
        <div><small>{tr('Простой при переключении','Cutover downtime')}</small><strong>{duration(summary.downtimeSeconds)}</strong></div>
      </article>
    {/if}
    {#if !hasReport&&!edited&&(summary.planned!=null||summary.transferred!=null||summary.disk?.free!=null||summary.free!=null||status.workSeconds>0)}
      <div class="metrics">
          {#each [[tr('К переносу','Planned'),bytes(summary.planned,locale)],[tr('Передано за все проходы','All sync passes'),bytes(summary.transferred,locale)],[tr('Свободно на назначении','Destination free'),bytes(summary.disk?.free??summary.free??hosts.destination?.free,locale)],[tr('Время работы','Active time'),duration(status.workSeconds)]] as metric}
          <div class="card"><small>{metric[0]}</small><strong>{metric[1]}</strong></div>
        {/each}
      </div>
    {/if}
    {#if !hasReport&&!edited&&summary.disk}
      <article class="card disk-accounting" data-testid="migration-disk-accounting">
        <strong>{tr('Учёт места на назначении','Destination disk accounting')}</strong>
        <div class="metrics">
          {#each [[tr('Существующие данные','Existing data'),'existing'],[tr('Входящие данные','Incoming'),'incoming'],[tr('Staging','Staging'),'staging'],[tr('Опубликовано','Published'),'published'],[tr('Откат','Rollback'),'rollback'],[tr('Временные файлы','Temporary'),'temporary'],[tr('Управляемый SWAP','Managed SWAP'),'managedSwap'],[tr('Можно освободить','Reclaimable'),'reclaimable']] as item}
            <div><small>{item[0]}</small><strong>{bytes(summary.disk[item[1]],locale)}</strong></div>
          {/each}
        </div>
        {#if stage==='done'}
          <small>{tr('Фактическое использование','Measured usage')} · {bytes(summary.disk.used,locale)} · {tr('Свободно','Free')} · {bytes(summary.disk.free,locale)}</small>
        {:else}
          <small>{tr('Пик','Estimated peak')} · {bytes(summary.disk.estimatedPeak,locale)} · {tr('Свободно','Free')} · {bytes(summary.disk.free,locale)}{summary.disk.rollbackEstimate?` · ${tr('Резерв выборочного отката','Selective rollback reserve')} · ${bytes(summary.disk.rollbackEstimate,locale)}`:''}{summary.disk.deficit?` · ${tr('Дефицит','Deficit')} · ${bytes(summary.disk.deficit,locale)}`:''}</small>
        {/if}
      </article>
    {/if}
    {#if !edited&&!blocked&&hosts.source?.version&&hosts.destination?.version&&hosts.source.version!==hosts.destination.version}
      <small>{tr('Проверка приложений между выпусками Ubuntu','Ubuntu cross-release application checks')} · {hosts.source.version} → {hosts.destination.version}</small>
    {/if}
    {#if !edited&&summary.logicalDatabases?.length}
      <div class="warning">{tr('Логический перенос баз без паролей и прав. Проверь доступ приложений перед сменой DNS.','Logical database transfer excludes credentials and grants. Verify application access before switching DNS.')} · {summary.logicalDatabases.join(', ')}</div>
    {/if}
    {#if hasReport}
      <article class="card report">
        <div class="line"><b>{tr('Итоговая проверка','Final checks')}</b><small>{tr('Получено по сети','Network received')} · {bytes(summary.received,locale)}</small></div>
        <div class="checks">
          {#each checkResults as check}
            <div class:positive={check[1]}><b>{check[1]?'✓':'—'}</b> {check[0]} · {check[1]?tr('Пройдено','Passed'):tr('Нет подтверждения','Unverified')}</div>
          {/each}
        </div>
        <small>{tr('Постоянные точки входа','Persistent endpoints')} · {summary.endpoints??'—'} &nbsp; SQLite · {summary.sqlite??'—'}</small>
        {#if summary.restoredApps?.length}<div>{tr('Восстановленные приложения','Restored applications')} · {summary.restoredApps.join(', ')}</div>{/if}
        {#if summary.restored?.length}
          <details><summary>{tr('Восстановленные службы','Restored units')} · {summary.restoredCount}</summary><p>{summary.restored.join(', ')}</p></details>
        {/if}
        {#if summary.reviewCount}<div class="warning">{tr('Проверь ссылки на исходные IP и интерфейсы','Review references to source IPs and interfaces')} · {summary.reviewCount}</div>{/if}
        {#if stage==='done'}
          <strong data-testid="dns-cutover">{tr('DNS не переключался автоматически','DNS was not switched automatically')}</strong>
          {#each ['ipv4','ipv6'] as k}
            {#if hosts.source?.[k]?.length}
              <div class="dns"><b>{k==='ipv4'?'A':'AAAA'}</b> {hosts.source[k].join(', ')} → {hosts.destination?.[k]?.join(', ')||tr('проверь адрес','check address')}</div>
            {/if}
          {/each}
          <small>{tr('Проверь фоновые задачи на двух серверах. Возврат остановит назначение без копирования новых записей обратно.','Check scheduled jobs on both servers. Returning stops the destination without copying new writes back.')}</small>
        {/if}
      </article>
    {/if}
    {#if !edited&&stage==='done'&&status.actions?.includes('return')}
      <div class="warning">{tr('После запуска назначения данные могут разойтись. Возврат на источник не перенесёт новые записи обратно.','Data may diverge after activation. Returning to the source will leave new writes on the destination.')}</div>
    {/if}
    {#if summary.inventoryStale}
      <div class="warning">{tr('Не удалось обновить инвентаризацию назначения','Destination inventory refresh failed')}</div>
    {/if}
    {#if hosts.source||hosts.destination}
      <details class="card inventory-details"><summary>{tr('Инвентаризация источника и назначения','Source and destination inventory')}</summary>
      <div class="pair">
        {#each ['source','destination'] as side}
          {@const h=hosts[side]}
          {#if h}
            <article class="card host" data-host={side}>
              <div class="line"><b>{sides[side]}</b>
                {#if h.compatible!=null}<span class:positive={h.compatible} class:negative={!h.compatible}>{h.compatible?tr('Совместим','Compatible'):tr('Несовместим','Incompatible')}</span>{/if}
              </div>
              <strong>{h.os==='ubuntu'?'Ubuntu':h.os||'—'} {h.version||''} · {h.arch||'—'}</strong>
              <small>{tr('Ядро','Kernel')} · {h.kernel||'—'}</small>
              {#if h.memory}
                <details>
                  <summary>{tr('Инвентаризация','Inventory')}</summary>
                <dl>{#each detailRows(h) as row}<div><dt>{row[0]}</dt><dd>{row[1]}</dd></div>{/each}</dl>
                <div class="counts">
                  {#each lists(h) as list}
                    <details>
                      <summary>{list[0]} · {list[2]??list[1]?.length??'—'}</summary>
                      <p>{list[1]?.join(', ')||tr('Нет данных','No data')}</p>
                    </details>
                  {/each}
                </div>
                </details>
              {/if}
            </article>
          {/if}
        {/each}
      </div>
      </details>
    {/if}
    {#each (edited?[]:summary.verificationIssues||[]) as issue}
      <div class="warning">{issue}</div>
    {/each}
    {#if historySteps.length}
      <details class="card">
        <summary>{tr('Предыдущие прерванные этапы','Earlier interrupted stages')}</summary>
        {#each historySteps as step}
          <div>{phases[step.phase]||step.phase} · {stepStatus[step.status]} · {duration(step.seconds)}</div>
        {/each}
      </details>
    {/if}
    {#if timeline.length}
      <details class="card timeline" data-testid="migration-stage-groups">
        <summary>{tr('Этапы операции','Operation stages')} · {timeline.length} · {tr('сгруппировано','grouped')}</summary>
        <div class="stage-groups">
          {#each stageGroups as group}
            <section class="stage-group" data-stage-group={group.id}>
              <div class="line"><strong>{group.title}</strong><small>{group.items.filter(step=>step.status==='success').length}/{group.items.length} {tr('готово','done')}</small></div>
              <div class="stage-chips">
                {#each group.items as step}
                  <span class="stage-chip" data-step={step.phase} data-result={step.status} title={`${phases[step.phase]||step.phase} · ${stepStatus[step.status]}`}>
                    <i aria-hidden="true">{step.status==='planned'?'·':step.status==='success'?'✓':step.status==='failed'?'!':step.status==='running'?'●':'Ⅱ'}</i>{phases[step.phase]||step.phase}
                  </span>
                {/each}
              </div>
            </section>
          {/each}
        </div>
      </details>
    {/if}
    {#if logText}
      <details class="card log">
        <summary>{tr('Журнал операции','Operation log')}</summary>
        <div class="line"><small aria-live="polite">{copied}</small><button type="button" class="button" onclick={copyLog}>{tr('Копировать','Copy')}</button></div>
        <pre bind:this={output}>{logText}</pre>
      </details>
    {/if}
  {/if}
  {#if problem}<p role="alert" class="issue">{errorText(problem)}</p>{/if}
</section>

<style>
  .compact-summary{display:grid;gap:10px;padding:12px;border:1px solid var(--edge,var(--rf-border,#29313a));border-radius:10px;background:linear-gradient(135deg,color-mix(in srgb,var(--rf-accent,#3985ce) 9%,var(--rf-surface,#12151a)),var(--rf-surface,#12151a));}
  .compact-summary-head,.compact-route,.compact-metrics,.compact-statuses,.stage-groups,.stage-group,.stage-chips{display:grid;gap:8px;min-width:0}
  .compact-summary-head{grid-template-columns:minmax(0,1fr) auto;align-items:center}.compact-summary h2{margin:2px 0 0;font-size:clamp(1.05rem,2vw,1.35rem)}
  .summary-state{padding:4px 8px;border:1px solid color-mix(in srgb,var(--tone,#3985ce) 50%,var(--edge,#29313a));border-radius:999px;color:var(--tone,#3985ce);font-size:.82em;white-space:nowrap}
  .compact-route{grid-template-columns:minmax(0,1fr) auto minmax(0,1fr);align-items:center;padding:8px 0;border-block:1px solid var(--edge,#29313a)}.compact-route span{display:grid;gap:2px;min-width:0}.compact-route strong{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.compact-route>b{color:var(--muted,#98a3b2)}
  .compact-metrics{grid-template-columns:repeat(4,minmax(0,1fr))}.compact-metrics div{display:grid;gap:2px}.compact-metrics strong{font-variant-numeric:tabular-nums}
  .compact-disk{display:grid;gap:5px}.disk-track{height:8px;overflow:hidden;border-radius:99px;background:color-mix(in srgb,var(--muted,#98a3b2) 20%,transparent)}.disk-track span{display:block;height:100%;border-radius:inherit;background:var(--tone,#3985ce);transition:width .2s ease}
  .compact-statuses{grid-template-columns:repeat(2,minmax(0,1fr));font-size:.86em}.compact-statuses span{padding:6px 8px;border-radius:7px;background:color-mix(in srgb,var(--muted,#98a3b2) 8%,transparent)}
  .stage-groups{grid-template-columns:repeat(2,minmax(0,1fr));margin-top:8px}.stage-group{padding:8px;border:1px solid var(--edge,#29313a);border-radius:8px;background:color-mix(in srgb,var(--muted,#98a3b2) 4%,transparent)}.stage-chips{display:flex;flex-wrap:wrap;gap:5px}.stage-chip{display:inline-flex;align-items:center;gap:4px;padding:3px 6px;border-radius:999px;background:color-mix(in srgb,var(--muted,#98a3b2) 10%,transparent);font-size:.78em}.stage-chip i{font-style:normal}.stage-chip[data-result=success]{color:var(--rf-success,#19855f)}.stage-chip[data-result=failed]{color:var(--rf-danger,#d54a4a)}.stage-chip[data-result=running]{color:var(--tone,#3985ce)}
  .migration,.card,.setup label,.command label,.route div,.transfer{display:grid;gap:10px;grid-template-columns:minmax(0,1fr);min-width:0;align-content:start}
  .migration{--muted:var(--rf-muted,var(--rf-d2-muted));--edge:var(--rf-border,var(--rf-d2-border));--tone:var(--rf-accent,#3985ce);overflow-wrap:anywhere;gap:8px}
  .card{padding:11px;border:1px solid var(--edge);border-radius:var(--rf-radius-card,10px);background:var(--rf-surface,var(--rf-panel,transparent))}
  .cleanup-confirm{display:grid;gap:6px;padding:10px;border:1px solid var(--tone);border-radius:8px;background:color-mix(in srgb,var(--tone) 8%,transparent)}
  .clocks{grid-template-columns:repeat(auto-fit,minmax(min(150px,100%),1fr))}
  .clocks div{display:grid;gap:4px}
  .clocks strong{font-size:clamp(1.25rem,3vw,1.8rem);font-variant-numeric:tabular-nums}
  .route div{background:color-mix(in srgb,var(--muted) 8%,transparent);border-radius:8px;padding:12px}
  .hero{border-inline-start:4px solid var(--tone)}
  .good{--tone:#199569}.bad{--tone:#d54a4a}.warn{--tone:#c88a24}
  .line,.rf-card-head,.rf-actions,h3,.switch{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
  .line,.rf-card-head{justify-content:space-between}
  h3,p,dl,dd,ol,pre{margin:0}
  h3 i{width:9px;height:9px;border-radius:50%;background:var(--tone)}
  small,dt,.time,time{color:var(--muted);font-size:.88em}
  time,.time,.metrics,progress{font-variant-numeric:tabular-nums}
  .apt{display:grid;gap:6px;overflow-wrap:anywhere;max-height:18rem;overflow:auto}
  .issue,.warning,.dns{padding:9px 12px;border-radius:8px;background:color-mix(in srgb,var(--tone) 9%,transparent)}
  .issue{--tone:#d54a4a}.warning{--tone:#c88a24}
  .positive,[data-result=success]>span{color:var(--rf-success,#19855f)}
  .negative,[data-result=failed]>span{color:var(--rf-danger,#d54a4a)}
  .route,.metrics,.fields,.checks,.pair,.counts{display:grid;gap:10px;grid-template-columns:repeat(2,minmax(0,1fr))}
  .route{grid-template-columns:1fr auto 1fr;align-items:center;border-top:1px solid var(--edge);padding-top:10px}
  .route div,label{gap:4px}.route svg{width:22px;height:22px;fill:none;stroke:var(--muted);stroke-width:2}
  .metrics{grid-template-columns:repeat(4,minmax(0,1fr))}
  .command .defer,.command .mode{display:flex;align-items:center;gap:8px;flex-wrap:wrap}
  .command .defer{flex-wrap:nowrap}
  .defer input{width:17px;height:17px;flex-shrink:0}
  .mode select{width:auto;flex:1}
  .transfer{border-top:1px solid var(--edge);padding-top:10px;font-variant-numeric:tabular-nums}
  .cleanup-progress{border:1px solid color-mix(in srgb,var(--rf-success,#199569) 45%,var(--edge));border-radius:8px;padding:10px;background:color-mix(in srgb,var(--rf-success,#199569) 5%,transparent)}
  .rates{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(126px,100%),1fr));gap:8px}
  .rates div{display:grid;gap:3px;align-content:start}
  [data-result=planned]{color:var(--muted)}
  [data-result=running]>span{color:var(--tone)}
  .metrics strong{font-size:1.13em}
  input,textarea,select,progress{box-sizing:border-box;width:100%;min-width:0;max-width:100%;accent-color:var(--tone)}
  .switch{border-radius:9px;border:1px solid var(--edge);padding:3px;gap:2px}
  .switch button{font:inherit;background:transparent;color:inherit;border:0;border-radius:6px;padding:5px 10px;cursor:pointer}
  .switch [aria-pressed=true]{background:color-mix(in srgb,var(--tone) 17%,transparent);font-weight:600}
  dl div{display:flex;justify-content:space-between;gap:8px;border-top:1px solid var(--edge);padding:6px 0}
  dd{text-align:end}summary{cursor:pointer;font-weight:600}details p{padding:6px 0}
  ol{list-style:none;padding:0}
  li{display:grid;grid-template-columns:24px minmax(0,1fr) auto;align-items:center;gap:10px;padding:7px 0;border-top:1px solid var(--edge)}
  li span{border:1px solid var(--edge);border-radius:50%;line-height:22px;text-align:center}
  li small{display:block}
  pre{white-space:pre-wrap;overflow:auto;max-height:18rem;font-size:.88em;line-height:1.6}
  .log .line{margin:8px 0}
  @media(max-width:850px){.metrics,.compact-metrics,.stage-groups{grid-template-columns:repeat(2,minmax(0,1fr))}.pair,.checks{grid-template-columns:minmax(0,1fr)}}
  @media(max-width:560px){.fields,.counts{grid-template-columns:minmax(0,1fr)}.card{padding:10px}.rf-actions button{width:100%;white-space:normal;height:auto}.route{gap:4px}}
  .migration{width:100%;min-width:0;display:grid;gap:10px;}
  .migration>.rf-card-head{margin:0;}
  .migration .card{min-width:0;}
  .migration details.card>summary,.migration .inventory-details>summary{cursor:pointer;}
  .migration .inventory-details{padding:10px;}
  .migration .inventory-details>.pair{margin-top:10px;}
  .migration .timeline{padding:10px;}
  .migration .timeline>.stage-groups{margin-top:10px;}
  .migration .cleanup-progress{border-color:color-mix(in srgb,var(--rf-accent,#3985ce) 45%,var(--edge,#29313a));}
  @media(max-width:700px){.compact-metrics,.compact-statuses{grid-template-columns:repeat(2,minmax(0,1fr));}.compact-route{gap:5px;}.migration .rf-card-head{align-items:flex-start;}}
</style>


