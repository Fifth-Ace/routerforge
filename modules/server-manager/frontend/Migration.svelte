<script>
  import {compatibilityMessage,outcomeOf,actionsFor,duration,bytes,platformError} from './migration-view.js';
  import {onMount,onDestroy} from 'svelte';
  export let devices,connectionId,generation,req,locale,choose;
  let status=null,problem='',operationError='',busy=false,polling=false,manualRefresh=false,mode='ssh',source='',host='',port=22,user='root',auth='password',secret='',timer,closed=false,controller=new AbortController(),pollController=null,refreshEpoch=0;
  let awaiting=null;
  $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
  $: targets=devices.filter(d=>d.enabled).flatMap(d=>d.connections.filter(c=>c.enabled&&c.managementConfigured&&c.adapterId==='rfs-api').map(c=>({id:c.id,device:d.id,name:d.name})));
  $: current=targets.find(t=>t.id===connectionId);
  $: sources=targets.filter(t=>t.device!==current?.device);
  $: sshSources=devices.filter(d=>d.enabled&&d.id!==current?.device).flatMap(d=>d.connections.filter(c=>c.enabled&&c.adapterId==='ssh-linux').map(c=>({id:c.id,name:d.name,endpoint:c.endpoints?.[0]})));
  $: locked=!!status?.id&&status.phase!=='cancelled';
  $: labels={restart:tr('Запустить отказавшие приложения','Start failed applications'),verify:tr('Повторить итоговую проверку','Repeat final checks'),activate:tr('Запустить приложения на назначении','Start destination apps'),pause:tr('Приостановить','Pause'),check:tr('Проверить связь','Test connection'),prepare:tr('Подготовить','Prepare'),start:tr('Запустить миграцию','Start migration'),resume:tr('Продолжить','Resume'),retry:tr('Повторить','Retry'),cancel:tr('Отменить и очистить','Cancel and clean up'),cleanup:tr('Освободить место после приёмки','Free accepted migration artifacts'),finalize:tr('Завершить миграцию','Finalize migration'),stop:tr('Отменить после синхронизации','Cancel after sync'),return:tr('Вернуть на источник','Return to source'),source:tr('Запустить источник без остановки назначения','Start source without stopping destination')};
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
    MIGRATION_ACCEPTANCE_REQUIRED:tr('Подтверди ручную проверку приложений и SSH.','Confirm the manual application and SSH checks.'),
    MIGRATION_DNS_CONFIRMATION_REQUIRED:tr('Укажи фактическое состояние DNS.','Choose the actual DNS state.'),
    MIGRATION_CLEANUP_CHOICE_INVALID:tr('Не удалось определить решение по временным данным.','The temporary-data decision is invalid.'),
    MIGRATION_DESTINATION_IP:tr('Не удалось определить IPv4 назначения.','Destination IPv4 unavailable.'),
    MIGRATION_UPDATE_REQUIRED:tr('Обнови RFS на обоих серверах.','Update RFS on both servers.'),
    MIGRATION_LISTENER_FAILED:tr('Не удалось запустить временный SSH источника.','Could not start temporary source SSH.'),
    MIGRATION_SSH_FAILED:tr('Не удалось подключиться по SSH. Проверь доступность порта, ключ хоста и данные входа.','SSH failed. Check port reachability, the host key and credentials.'),MIGRATION_ROOT_REQUIRED:tr('Нужен пользователь с UID 0.','A UID 0 account is required.'),RFS_FULL_ACCESS_DISABLED:tr('Включи полный доступ RFS.','Enable RFS full access.'),MIGRATION_INTERRUPTED:tr('Операция прервана. Можно продолжить.','Interrupted. Resume the operation.'),LEASE_EXPIRY_FALLBACK:tr('Источник не подтвердил закрытие временного порта. Срок действия до 12 ч.','Source cleanup unconfirmed. The temporary listener expires within 12 hours.')};
  let speed='auto',defer=true,spaceEfficient=true,diskExclusions=[],optionsEdited=false;
  let edited=false, pending='', copied='', output, first=true,  cancelRequested=false, cleanupConfirm=false;
  let finalizeConfirm=false, finalizeApplications=false, finalizeSSH=false, finalizeDNS='', finalizeCleanup='keep', viewMode='auto', reportOpen='';
  $: summary=status?.summary||{};
  $: downtimeSeconds=summary.downtimeSeconds??summary.downtime_seconds??status?.downtimeSeconds??status?.downtime_seconds;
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
  $: activeName=pending?labels[pending]:task.op==='check'?labels.check:stage==='done'&&!hasReport?tr('Формирование отчёта','Preparing report'):phases[stage]||labels[task.op];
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
  function formatDate(at,lang){
    return at?new Date(at*1000).toLocaleString(lang,{dateStyle:'short',timeStyle:'short'}):'—';
  }
  $: endpointName=mode==='token'?sources.find(s=>s.id===source)?.name||status?.host:host;
  $: destinationName=targets.find(t=>t.id===connectionId)?.name;
  $: hasReport=!edited&&['done','returned'].includes(stage)&&!status?.active&&summary.reportReady!==false;
  $: historyOnly=!!status?.finalized&&viewMode==='history';
  $: newMigration=!!status?.finalized&&viewMode==='new';
  $: checkResults=[
    [tr('Приложения и сеть','Applications and network'),summary.accepted],
    summary.cutover?[tr('Источник остановлен для переключения','Source stopped for cutover'),status?.sourceState==='stopped']:[tr('Источник запущен','Source running'),status?.sourceState==='restored'],
    [tr('SSH назначения','Destination SSH'),summary.sshChecked],
    ...(summary.swap?.active>0?[[tr('SWAP назначения','Destination swap'),true]]:[]),
    ...(summary.dockerChecked?[['Docker',true]]:[])
  ];
  $: statusLabels={
    accepted:tr('Принято','Accepted'),success:tr('Успешно','Success'),passed:tr('Пройдено','Passed'),
    switched:tr('Переключён вручную','Switched manually'),'not-required':tr('Не требуется','Not required'),
    deferred:tr('Отложено пользователем','Deferred by user'),manual:tr('Остаётся ручным','Remains manual'),
    cleaned:tr('Уже очищены','Already cleaned'),keep:tr('Сохранить для последующей очистки','Keep for later cleanup'),
    warnings:tr('Предупреждения','Warnings'),failed:tr('Ошибка','Failed')
  };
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
  function openFinalize(){
    finalizeApplications=false;finalizeSSH=false;
    finalizeDNS=summary.dns?.state==='switched'?'switched':summary.dns?.state==='not-required'?'not-required':'';
    finalizeCleanup=cleanupComplete?'cleaned':'keep';
    finalizeConfirm=true;
  }
  function statusLabel(value){return statusLabels[value]||value||'—';}
  function historyReport(id){reportOpen=reportOpen===id?'':id;}
  function backToHistory(){
    viewMode='history';reportOpen='';edited=false;secret='';operationError='';problem='';
  }
  function openNewMigration(){
    clearTimeout(timer);viewMode='new';edited=true;problem='';operationError='';reportOpen='';void update();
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
  async function rpc(request,signal=controller.signal){
    const cat=await req('/api/platform/foundation/catalog',{signal});
    if(cat.current.generation!==undefined&&cat.current.generation!==generation)throw Error('CATALOG_CHANGED');
    const reply=await req('/api/modules/server-manager/management-backup',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({connectionId,etag:cat.current.etag,request}),signal});
    if(!reply.ok)throw Object.assign(Error(reply.error||'MIGRATION_UNAVAILABLE'),{uncertain:reply.uncertain});
    return reply.result;
  }
  async function update(op='',manual=false){
    const background=!op&&!manual;
    if(closed||(op?(busy||awaiting):(background?(busy||polling):busy)))return;
    clearTimeout(timer);
    const epoch=++refreshEpoch;
    let requestController;
    if(background){
      requestController=new AbortController();
      pollController=requestController;
      polling=true;
    }else{
      if(pollController){pollController.abort();pollController=null;polling=false;}
      requestController=controller;
      if(op)busy=true;
      else manualRefresh=true;
    }
    const signal=requestController.signal;
    if(op){problem='';pending=op;}
    try{
      if(!status){
        const caps=await rpc({action:'migration-capabilities'},signal);
        if(caps.version!==1)throw Error('RFS_MANAGEMENT_UPDATE_REQUIRED');
      }
      if(op){
        operationError='';
        const id=status.id||undefined;
        const control=['pause','stop'].includes(op);
        const requestId=Array.from(crypto.getRandomValues(new Uint8Array(16)),n=>n.toString(16).padStart(2,'0')).join('');
        const request=op==='cleanup'?{action:'migration-cleanup',id,requestId}:op==='finalize'?{action:'migration-finalize',id,requestId,applicationsConfirmed:finalizeApplications,sshConfirmed:finalizeSSH,dnsState:finalizeDNS,cleanupChoice:finalizeCleanup,sourceName:mode==='token'?sources.find(s=>s.id===source)?.name||source:host.trim(),destinationName}:control?{action:'migration-'+op,id,run:task.streaming?task.run:undefined}:mode==='token'?{action:'migration-token',source,operation:op,id,requestId}:{action:'migration-'+op,id,host:host.trim(),port,user,[auth]:secret,requestId,sourceName:host.trim(),destinationName};
        if(status.adaptive&&['prepare','resume','retry','start'].includes(op))Object.assign(request,{speed,defer,spaceEfficient,diskExclusions});
        const sent=Date.now();
        try{await rpc(request,signal);}
        catch(e){
          if(!e.uncertain&&!(e instanceof TypeError)&&!['RFS_MANAGEMENT_OUTCOME_UNKNOWN','MANAGEMENT_OUTCOME_UNKNOWN','MANAGEMENT_RPC_FAILED'].includes(e.message))throw e;
          awaiting={requestId,op,run:task.run,phase:status.phase,sent,control};
        }
        if(['prepare','resume','retry','start'].includes(op))optionsEdited=false;
        edited=false;cancelRequested=control?op:false;
        secret='';
      }
      const next=await rpc({action:'migration-status'},signal);
      if(!Array.isArray(next.actions))throw Error('MIGRATION_STATUS_INVALID');
      if(background&&epoch!==refreshEpoch)return;
      const previousRun=status?.task?.run;
      status=next;
      problem='';
      if(next.finalized&&(viewMode==='auto'||op==='finalize'))viewMode='history';
      if(next.id&&!next.finalized)viewMode='operation';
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
       if(next.finalized&&viewMode==='history')finalizeConfirm=false;
    }catch(e){
      if(background&&epoch!==refreshEpoch)return;
      const failure=['INVALID_RPC_ACTION_OR_FIELDS','RFS_MANAGEMENT_UPDATE_REQUIRED'].includes(e.message)?'RFS_MANAGEMENT_UPDATE_REQUIRED':e.message;
      if(background){
        // A transient poll failure must keep the last valid status and the local form intact.
        if(!status)problem=failure;
      }else{
        problem=failure;
        if(op){operationError=problem;problem='';}
      }
    }finally{
      if(background){
        if(pollController===requestController){pollController=null;polling=false;}
      }else if(op){pending='';busy=false;}
      else manualRefresh=false;
      if(!closed&&(status||problem)&&(background?epoch===refreshEpoch:true))timer=setTimeout(()=>update(),problem?2500:awaiting||status.active?1400:newMigration?2000:10000);
    }
  }
  onMount(()=>{void update();});
  onDestroy(()=>{closed=true;clearTimeout(timer);controller.abort();pollController?.abort();pollController=null;secret='';});
</script>

<section class="migration migration-v2" data-testid="migration-panel" data-outcome={showState} aria-label={tr('Миграция','Migration')}>
  <header class="operation-head" data-testid="migration-compact-summary">
    <div class="operation-title">
      <small class="eyebrow">{tr('Миграция сервера','Server migration')}{#if status?.id} · {status.id.slice(0,8)}{/if}</small>
      <h2>{newMigration?tr('Новая миграция','New migration'):status?title[showState]||phases[stage]||tr('Состояние операции','Operation status'):tr('Состояние операции','Operation status')}</h2>
      <p>{newMigration?tr('Нет активных миграций. Заполни форму подключения, чтобы проверить источник.','No active migrations. Fill in the connection form to check the source.'):status?(instructions[showState]||phases[stage]||tr('Состояние получено от RFS.','State received from RFS.')):tr('Получаем состояние операции от RFS.','Loading operation state from RFS.')}</p>
    </div>
    <div class="operation-head-actions">
      {#if status&&!newMigration}<span class="state-chip" data-state={showState}>{status.active?tr('Выполняется','Running'):tr('Подтверждено','Confirmed')}</span>{/if}
      <button class="button" type="button" data-refresh disabled={busy||manualRefresh} onclick={()=>update('',true)}>{tr('Обновить','Refresh')}</button>
    </div>
  </header>

  {#if status&&!historyOnly&&!newMigration}
    <div class="operation-progress" role="status">
      <span class:active={status.active||pending} class="progress-dot" aria-hidden="true"></span>
      <strong>{status.active&&lastEvent&&task.op!=='check'?(phases[lastEvent.operation]||activeName)+' '+lastEvent.detail:activeName||phases[stage]||'—'}</strong>
      {#if !edited&&task.op}<small>{tr('Задание','Task')} · {duration(status.elapsed)}</small>{/if}
      {#if lastEvent}<small>{tr('Последнее событие','Last event')} · {stamp(lastEvent.at,locale)}</small>{/if}
      {#if awaiting}<small>{tr('Ответ потерян, проверяем состояние задания','Response lost; checking job state')}</small>{/if}
    </div>
  {/if}

  {#if problem}<div role="alert" class="issue">{errorText(problem)}</div>{/if}
  {#if status}
    {#if historyOnly}
      <section class="history-panel" data-testid="migration-history">
        <div class="section-heading"><div><small>{tr('История миграций','Migration history')}</small><h3>{tr('Операция завершена и закрыта','Operation finalized')}</h3></div><span class="state-chip" data-state="success">{tr('Завершено','Completed')}</span></div>
        <p class="history-intro">{tr('Возврат к источнику больше не выполняется автоматически. Источник, его данные и резервные копии сохранены.','Return to the source is no longer automatic. The source, its data and backups are preserved.')}</p>
        {#if status.history?.length}
          <div class="history-list">
            {#each status.history as entry}
              <details class="history-entry" data-testid="migration-history-item">
                <summary><strong>{entry.source||'—'} → {entry.destination||'—'}</strong><span>{statusLabel(entry.result)} · {entry.endedAt?formatDate(entry.endedAt,locale):'—'} <button type="button" class="link-button" data-testid="migration-report" onclick={(event)=>{event.preventDefault();historyReport(entry.id)}}>{tr('Отчёт','Report')}</button></span></summary>
                <div class="history-facts"><span>{tr('Технический перенос','Technical transfer')} · {duration(entry.technicalDuration??entry.duration)}</span>{#if entry.acceptanceWaitSeconds>0}<span>{tr('Ожидание приёмки','Acceptance wait')} · {duration(entry.acceptanceWaitSeconds)}</span>{/if}<span>{tr('К переносу','Planned')} · {bytes(entry.plannedBytes,locale)}</span><span>{tr('Передано','Transferred')} · {bytes(entry.dataBytes,locale)}</span><span>{tr('Проверка','Verification')} · {statusLabel(entry.summary?.verification)}</span></div>
                {#if entry.finalization}<div class="history-facts"><span>{tr('SSH подтверждён вручную','SSH manually confirmed')} · {entry.finalization.sshConfirmed?tr('Да','Yes'):tr('Нет','No')}</span><span>{tr('DNS','DNS')} · {statusLabel(entry.finalization.dnsState)}</span><span>{tr('Очистка','Cleanup')} · {statusLabel(entry.finalization.cleanupChoice)}</span></div>{/if}
                {#if entry.report&&reportOpen===entry.id}<div class="technical-block"><strong>{tr('Полный отчёт','Full report')}</strong><pre>{entry.report}</pre></div>{/if}
              </details>
            {/each}
          </div>
      {:else}<p>{tr('История пока пуста.','No migration history yet.')}</p>{/if}
        <div class="rf-actions"><button type="button" class="button primary" data-testid="new-migration" onclick={openNewMigration}>{tr('Новая миграция','New migration')}</button></div>
      </section>
    {:else}
    {#if newMigration}
      <section class="new-migration-panel" data-testid="new-migration-panel">
        <div class="section-heading"><div><small>{tr('Нет активных миграций','No active migrations')}</small><h3>{tr('Новая миграция','New migration')}</h3></div><span class="state-chip">{tr('Подготовка','Preparing')}</span></div>
        <p>{tr('Сначала проверь связь с источником. Данные формы остаются на этой странице во время обновления состояния.','Test the source connection first. Form data stays on this page while status updates.')}</p>
        <div class="rf-actions"><button type="button" class="button" data-testid="cancel-new-migration" onclick={backToHistory}>{tr('Назад к истории','Back to history')}</button></div>
      </section>
    {/if}
    {#if !newMigration}
    {#if blocked&&!operationError}
      <div role="alert" class="issue"><strong>{tr('Несовместимая платформа','Unsupported platform')}</strong>
        {#each failedHosts as side}<div>{sides[side]} · {hosts[side].os||'—'} {hosts[side].version||''} · {hosts[side].arch||'—'}</div>{:else}<div>{tr('Старое задание не сохранило данные серверов. Проверь обе платформы.','The previous job has no host details. Check both platforms.')}</div>{/each}
        <div>{tr('Допустимые платформы','Eligible platforms')} · Ubuntu {status.supported?.versions?.join(' / ')||status.supported?.version||'24.04'} x86_64</div>
      </div>
    {/if}
    {#if !edited&&!operationError&&!problem&&!blocked&&(task.error||task.cleanup)&&showState!=='paused'}
      <div role="alert" class="issue"><strong>{phases[failedStep]||labels[failedStep]||labels[task.op]||''}</strong>
        {#if task.error}<div>{message(task.error)}</div>{/if}{#if task.cleanup}<div>{message(task.cleanup)}</div>{/if}
      </div>
    {/if}

    <section class="migration-overview" aria-label={tr('Сводка миграции','Migration summary')}>
    <section class="route-diagram" aria-label={tr('Источник и назначение','Source and destination')}>
      {#each ['source','destination'] as side}
        {@const sourceSide=side==='source'}
        {@const runtime=sourceSide?status.sourceState:status.destinationState}
        {#if !sourceSide}<div class="route-arrow" aria-hidden="true">→</div>{/if}
        <article class="route-node" data-route-side={side}>
          <small>{sides[side]}</small>
          <strong>{sourceSide?endpointName||'—':destinationName||'—'}</strong>
          <span class:positive={['restored','verified'].includes(runtime)}>{phases[runtime]||tr('Ожидание','Waiting')}</span>
        </article>
      {/each}
    </section>

    <section class="metric-grid" aria-label={tr('Ключевые показатели','Key metrics')}>
      {#each [[tr('К переносу','Planned'),bytes(summary.planned,locale)],[tr('Передано','Transferred'),bytes(summary.transferred,locale)],[tr('Время операции','Elapsed'),duration(summary.totalSeconds??status.elapsed??status.workSeconds)],[tr('Простой при переключении','Cutover downtime'),downtimeSeconds==null?'—':duration(downtimeSeconds)]] as metric}
        <div class="metric-tile"><small>{metric[0]}</small><strong>{metric[1]}</strong></div>
      {/each}
    </section>
    </section>

    {#if transfer}
      <section class="live-progress" data-testid="sync-live">
        <div class="section-heading"><div><small>{tr('Текущий проход','Current pass')}</small><h3>{modes[transfer.mode]||tr('Синхронизация','Synchronization')}</h3></div>{#if transfer.percent!=null}<b>{transfer.percent}%</b>{/if}</div>
        {#if transfer.percent!=null}<progress aria-label={tr('Текущая синхронизация','Current sync')} max="100" value={transfer.percent}></progress>{/if}
        <div class="live-facts"><strong>{bytes(transfer.bytes,locale)}{transfer.total!=null?' / '+bytes(transfer.total,locale):''}</strong><span>{tr('Осталось','ETA')} · {duration(transfer.eta)}</span>{#if transfer.workers!=null}<span data-workers>{tr('Потоки','Workers')} · {transfer.workers}{transfer.selected?' / '+transfer.selected:''}</span>{/if}</div>
        <div class="rates"><div><small>{tr('Сейчас','Current')}</small><strong>{state==='paused'?'—':transfer.current!=null?bytes(transfer.current,locale)+tr('/с','/s'):transfer.speed||'—'}</strong></div><div><small>{tr('В среднем','Average')}</small><strong>{transfer.average!=null?bytes(transfer.average,locale)+tr('/с','/s'):'—'}</strong></div><div><small>{tr('Передано файлов','Files transferred')}</small><strong>{transfer.files??'—'}</strong></div><div><small>{tr('Последняя активность','Last activity')}</small><strong>{stamp(transfer.lastActivity,locale)}</strong></div></div>
        {#if transfer.processed!=null}<small>{tr('Обработано записей','Entries processed')} · {transfer.processed} / {transfer.entries}</small>{/if}
        {#if transfer.mode==='idle'}<small>{tr('Нет новых данных rsync','No new rsync data')} · {duration(transfer.age)}</small>{/if}
        {#if stage==='final'}<small>{tr('Пауза снова запустит источник и потребует повторной проверки.','Pausing restarts the source and requires final verification again.')}</small>{/if}
      </section>
    {/if}
    {#if cleanupProgress}
      <section class="live-progress cleanup-progress" data-testid="cleanup-progress">
        <div class="section-heading"><div><small>{tr('Фоновая операция','Background operation')}</small><h3>{tr('Очистка временных данных','Temporary data cleanup')}</h3></div><b>{cleanupStages[cleanupProgress.stage]||cleanupProgress.stage||'—'}</b></div>
        {#if cleanupPercent!=null}<progress aria-label={tr('Прогресс очистки','Cleanup progress')} max="100" value={cleanupPercent}></progress>{:else}<progress aria-label={tr('Прогресс очистки','Cleanup progress')}></progress>{/if}
        <div class="live-facts"><strong>{bytes(cleanupProgress.removedBytes,locale)} / {bytes(cleanupProgress.totalBytes,locale)}</strong><span>{cleanupPercent!=null?Math.round(cleanupPercent)+'%':tr('Измерение','Measuring')}</span></div>
        <div class="rates"><div><small>{tr('Освобождено','Freed')}</small><strong>{bytes(cleanupProgress.removedBytes,locale)}</strong></div><div><small>{tr('Осталось удалить','Remaining')}</small><strong>{bytes(cleanupProgress.remainingBytes,locale)}</strong></div><div><small>{tr('Свободно сейчас','Free now')}</small><strong>{bytes(summary.disk?.free,locale)}</strong></div><div><small>{tr('Последний объект','Last item')}</small><strong>{cleanupProgress.current||'—'}</strong></div></div>
        {#if cleanupProgress.error}<div class="issue">{cleanupProgress.error}</div>{/if}<small>{tr('После успешной очистки учёт места обновляется автоматически. Повторный запуск удаляет только оставшиеся данные.','Disk accounting is refreshed after cleanup. A retry removes only remaining data.')}</small>
      </section>
    {/if}

    <section class="summary-pair">
      <div class="summary-column">
      <article class="card disk-card" data-testid="migration-disk-summary">
        <div class="section-heading"><h3>{tr('Дисковое пространство','Disk space')}</h3></div>
        {#if diskPercent!=null}<div class="disk-track" role="progressbar" aria-valuenow={Math.round(diskPercent)} aria-valuemin="0" aria-valuemax="100"><span style={`width:${diskPercent}%`}></span></div>{/if}
        <div class="disk-facts"><div><small>{tr('Текущее использование','Current usage')}</small><strong>{summary.disk?.used!=null?bytes(summary.disk.used,locale):summary.disk?.total!=null&&summary.disk?.free!=null?bytes(summary.disk.total-summary.disk.free,locale):'—'}</strong></div><div><small>{tr('Свободно сейчас','Free now')}</small><strong>{bytes(summary.disk?.free??summary.free??hosts.destination?.free,locale)}</strong></div><div><small>{tr('Можно освободить','Reclaimable')}</small><strong>{summary.disk?.reclaimable!=null?bytes(summary.disk.reclaimable,locale):'—'}</strong></div></div>
        {#if cleanupComplete}<span class="positive">✓ {tr('Временные данные очищены','Temporary data cleaned')}</span>{:else if summary.disk?.reclaimable!=null}<span class="warning-inline">{tr('Очистка доступна после приёмки','Cleanup available after acceptance')}</span>{/if}
      </article>
      <section class="dns-panel" data-dns-state={dnsState}>
        <div class="section-heading"><h3>DNS</h3><strong>{dnsState==='switched'?tr('Переключён','Switched'):dnsState==='not-required'?tr('Не требуется','Not required'):dnsState==='deferred'?tr('Отложен пользователем','Deferred by user'):dnsState==='manual'?tr('Остаётся ручным','Remains manual'):tr('Не выбран','Not selected')}</strong></div>
        {#if summary.dns?.message}<p>{summary.dns.message}</p>{:else}<p>{stage==='done'?tr('Подтвердите переключение DNS отдельно от автоматической проверки.','Confirm DNS cutover separately from the automated checks.'):tr('DNS остаётся на источнике до подтверждения результата.','DNS stays on the source until the result is accepted.')}</p>{/if}
        {#if stage==='done'}<div data-testid="dns-cutover" class="dns-addresses">{#each ['ipv4','ipv6'] as k}{#if hosts.source?.[k]?.length}<span><b>{k==='ipv4'?'A':'AAAA'}</b> {hosts.source[k].join(', ')} → {hosts.destination?.[k]?.join(', ')||tr('проверь адрес','check address')}</span>{/if}{/each}</div>{/if}
      </section>
      </div>
      <article class="card report verification-card">
        <div class="section-heading"><h3>{tr('Итоговая проверка','Final verification')}</h3><strong>{summary.verification==='warnings'?tr('Предупреждения','Warnings'):summary.accepted?tr('Пройдено','Passed'):tr('Не подтверждено','Unverified')}</strong></div>
        <div class="checks">{#each checkResults as check}<div class:positive={check[1]}><b>{check[1]?'✓':'—'}</b><span>{check[0]}</span><small>{check[1]?tr('Пройдено','Passed'):tr('Нет подтверждения','Unverified')}</small></div>{/each}</div>
        <div class="verification-facts"><span>{tr('Получено по сети','Network received')} · {bytes(summary.received,locale)}</span><span>{tr('Точки входа','Endpoints')} · {summary.endpoints??'—'}</span><span>SQLite · {summary.sqlite??'—'}</span>{#if hosts.destination?.ipv4?.length}<span>{tr('Адрес назначения','Destination address')} · {hosts.destination.ipv4.join(', ')}</span>{/if}</div>
        {#if summary.restoredApps?.length}<div>{tr('Восстановленные приложения','Restored applications')} · {summary.restoredApps.join(', ')}</div>{/if}
        {#if summary.restored?.length}<details><summary>{tr('Восстановленные службы','Restored units')} · {summary.restoredCount}</summary><p>{summary.restored.join(', ')}</p></details>{/if}
        {#if summary.reviewCount}<div class="warning-inline">{tr('Проверь ссылки на исходные IP и интерфейсы','Review references to source IPs and interfaces')} · {summary.reviewCount}</div>{/if}
      </article>
    </section>
    {/if}

    <section class="action-panel" data-testid="migration-actions">
      <div class="section-heading"><h3>{newMigration?tr('Подключение','Connection'):tr('Действия','Actions')}</h3>{#if cancelRequested}<span class="warning-inline">{cancelRequested==='pause'?tr('Пауза запрошена','Pause requested'):tr('Отмена запрошена','Cancellation requested')}</span>{/if}</div>
      {#if !locked&&!status.active}
        <div class="connection-block">
          <div class="line"><b>{tr('Подключение к источнику','Source connection')}</b><div class="switch" aria-label={tr('Способ подключения','Connection method')} role="group">{#each ['ssh','token'] as method}<button type="button" disabled={busy} aria-pressed={mode===method} onclick={()=>{if(mode!==method){changePeer();source='';mode=method;}}}>{method==='ssh'?'SSH':'RFS Token'}</button>{/each}</div></div>
          <div class="fields">
            {#if mode==='token'}<label>{sides.source}<select data-source bind:value={source} disabled={busy} onchange={changePeer}><option value="">{tr('Выбери сервер','Select server')}</option>{#each sources as s}<option value={s.id}>{s.name}</option>{/each}</select></label>{:else}{#if sshSources.length}<label>{sides.source}<select disabled={busy} onchange={e=>{changePeer();preset(e.currentTarget.value);}}><option value="">{tr('Другой сервер','Other server')}</option>{#each sshSources as s}<option value={s.id}>{s.name}</option>{/each}</select></label>{/if}<label>{tr('Адрес источника','Source host')}<input bind:value={host} disabled={busy} placeholder="IP / DNS" oninput={changePeer} autocomplete="off"/></label>{/if}
            <label>{sides.destination}<select data-destination value={connectionId} disabled={busy} onchange={e=>choose(targets.find(t=>t.id===e.currentTarget.value).device)}>{#each targets as t}<option value={t.id}>{t.name}</option>{/each}</select></label>
            {#if mode==='ssh'}<label>{tr('Порт SSH','SSH port')}<input type="number" min="1" max="65535" bind:value={port} oninput={changePeer} disabled={busy}/></label><label>{tr('Пользователь (UID 0)','User (UID 0)')}<input bind:value={user} oninput={changePeer} disabled={busy} autocomplete="off"/></label>{/if}
          </div>
          {#if mode==='token'&&!sources.length}<small>{tr('Добавь источник с токеном управления RFS.','Add a source with an RFS management token.')}</small>{/if}
        </div>
      {/if}
      {#if actions.length&&!problem}
        {#if status.adaptive&&!status.active&&!blocked}
          <div class="advanced-options">
            {#if ['idle','cancelled','inventory','initial'].includes(stage)}<label>{tr('Скорость передачи','Transfer speed')}<select data-speed bind:value={speed} onchange={()=>optionsEdited=true} disabled={busy}><option value="auto">{tr('Автоматически','Auto')}</option><option value="single">{tr('Обычная','Single')}</option><option value="fast">{tr('Ускоренная · до 4 потоков','Fast · up to 4 workers')}</option></select></label>{/if}
            {#if ['idle','cancelled','inventory','initial','prepare','ready','retry'].includes(stage)}
              <label class="check-option"><input type="checkbox" data-defer bind:checked={defer} onchange={()=>optionsEdited=true} disabled={busy}/>{tr('Отложить запуск приложений на назначении','Defer destination app activation')}</label>
              {#if status.fullStaging||status.directDeployment||summary.directMode||status.directDeployment===undefined}<label class="check-option"><input type="checkbox" bind:checked={spaceEfficient} onchange={()=>optionsEdited=true} disabled={busy}/>{tr('Экономный перенос без полной копии staging','Space-efficient direct deployment')}</label>{/if}
              {#if summary.diskCandidates?.length}<fieldset class="disk-options"><legend>{tr('Анализ больших каталогов','Large-directory analysis')}</legend><small>{tr('Ничего не исключается автоматически. Выбранные пути явно отображаются в плане.','Nothing is excluded automatically. Selected paths are shown explicitly in the plan.')}</small>{#each summary.diskCandidates as candidate}<label class="check-option"><input type="checkbox" checked={diskExclusions.includes(candidate.path)} onchange={e=>toggleExclusion(candidate.path,e.currentTarget.checked)} disabled={busy}/>{candidate.path} · {bytes(candidate.bytes,locale)}</label>{/each}</fieldset>{/if}
              {#if !defer}<small class="warning-inline">{tr('Приложения могут работать на двух серверах одновременно.','Apps may run on both servers simultaneously.')}</small>{/if}
            {/if}
          </div>
        {/if}
        {#if mode==='ssh'&&!status.active}<div class="fields credentials"><label>{tr('Авторизация','Authentication')}<select bind:value={auth} onchange={()=>secret=''}><option value="password">{tr('Пароль','Password')}</option><option value="privateKey">{tr('Ключ SSH','SSH key')}</option></select></label><label>{auth==='password'?tr('Пароль','Password'):tr('Закрытый ключ','Private key')}{#if auth==='password'}<input type="password" autocomplete="new-password" bind:value={secret}/>{:else}<textarea rows="3" autocomplete="off" spellcheck="false" bind:value={secret}></textarea>{/if}</label></div><small>{tr('Первый ключ хоста запоминается. Данные входа нужны для каждого нового задания.','The first host key is remembered. Enter credentials for each new task.')}</small>{/if}
        {#if cleanupConfirm}<div class="cleanup-confirm" role="alert"><strong>{tr('Очистить временные данные?','Remove temporary migration data?')}</strong><small>{tr('Будут удалены staging и резервные копии, которые больше не нужны после приёмки. Возможность возврата будет ограничена фактически сохранёнными данными.','Staging and rollback copies no longer needed after acceptance will be removed. Return capability will be limited to data that remains available.')}</small><div class="rf-actions"><button type="button" class="button primary" disabled={busy||!!awaiting} onclick={()=>{cleanupConfirm=false;update('cleanup')}}>{tr('Подтвердить очистку','Confirm cleanup')}</button><button type="button" class="button" disabled={busy} onclick={()=>cleanupConfirm=false}>{tr('Отмена','Cancel')}</button></div></div>{/if}
        <div class="rf-actions">{#each actions as action,i}<button type="button" class="button" class:primary={i===0&&!['stop','cancel','return','cleanup'].includes(action)} data-migration-action={action} disabled={busy||!!awaiting||cancelRequested||(!['stop','pause','cleanup','finalize'].includes(action)&&(mode==='token'?!source:!host.trim()||!user||!port||!secret))} onclick={()=>action==='cleanup'?(cleanupConfirm=true):action==='finalize'?openFinalize():update(action)}>{actionName(action)}</button>{/each}</div>
      {/if}
      {#if !edited&&stage==='done'&&status.actions?.includes('return')}<div class="return-warning">{tr('После запуска назначения данные могут разойтись. Возврат на источник не перенесёт новые записи обратно.','Data may diverge after activation. Returning to the source will leave new writes on the destination.')}</div>{/if}
    </section>

    {#if !newMigration}<details class="technical-details" open={showState==='failed'||!!operationError}>
      <summary>{tr('Технические подробности','Technical details')} · {phases[stage]||stage||tr('Нет данных','No data')}</summary>
      <div class="technical-body">
        {#if operationError}<div class="issue" role="alert">{errorText(operationError)}</div>{/if}
        {#if summary.fallback}<div class="warning-inline">{tr('Сбой параллельной передачи. Оставшиеся файлы передаются в один поток.','Parallel transfer failed. Remaining files use a single connection.')}</div>{/if}
        {#if !edited&&summary.cloneReplacements?.length}<div>{tr('Замены пакетов','Package replacements')} · {summary.cloneReplacements.join(', ')}</div>{/if}
        {#if !edited&&summary.repositoryWarnings?.length}<div class="warning-inline">{tr('Проверь выпуск репозитория','Check repository suite')} · {summary.repositoryWarnings.join(', ')}</div>{/if}
        {#if apt}<section data-apt class="technical-block"><strong>{apt.phase==='repositories'?tr('Подготовка репозиториев','Preparing repositories'):apt.phase==='resolve'?tr('Разрешение зависимостей','Resolving dependencies'):tr('Зависимости APT','APT dependencies')}</strong>{#if apt.available!=null}<span>{tr('Доступно пакетов','Available packages')} · {apt.available}</span>{/if}{#if apt.replacements?.length}<div>{tr('Замены','Replacements')} · {apt.replacements.join(', ')}</div>{/if}{#if apt.missing?.length}<div class="issue">{tr('Нерешённые зависимости','Unresolved dependencies')} · {apt.missing.join(', ')}</div>{/if}{#if apt.failed}<div class="issue">{apt.failed==='update'?tr('Не удалось обновить индексы APT','APT index update failed'):tr('Конфликт зависимостей при проверке APT','APT simulation conflict')}</div>{/if}{#if apt.warnings?.length}<div class="warning-inline">{tr('Предупреждения','Warnings')} · {apt.warnings.join(', ')}</div>{/if}</section>{/if}
        {#if summary.disk}<section class="technical-block" data-testid="migration-disk-accounting"><strong>{tr('Детальный учёт места','Detailed disk accounting')}</strong><div class="accounting-grid">{#each [[tr('Существующие данные','Existing data'),'existing'],[tr('Входящие данные','Incoming'),'incoming'],[tr('Staging','Staging'),'staging'],[tr('Опубликовано','Published'),'published'],[tr('Откат','Rollback'),'rollback'],[tr('Временные файлы','Temporary'),'temporary'],[tr('Управляемый SWAP','Managed SWAP'),'managedSwap'],[tr('Можно освободить','Reclaimable'),'reclaimable']] as item}<div><small>{item[0]}</small><strong>{bytes(summary.disk[item[1]],locale)}</strong></div>{/each}</div>{#if stage==='done'}<small>{tr('Фактическое использование','Measured usage')} · {bytes(summary.disk.used,locale)} · {tr('Свободно','Free')} · {bytes(summary.disk.free,locale)}{summary.disk.estimatedPeak!=null?` · ${tr('Расчётный пик до запуска','Estimated peak before activation')} · ${bytes(summary.disk.estimatedPeak,locale)}`:''}</small>{:else}<small>{tr('Расчётный пик','Estimated peak')} · {bytes(summary.disk.estimatedPeak,locale)} · {tr('Свободно','Free')} · {bytes(summary.disk.free,locale)}{summary.disk.rollbackEstimate?` · ${tr('Резерв выборочного отката','Selective rollback reserve')} · ${bytes(summary.disk.rollbackEstimate,locale)}`:''}{summary.disk.deficit?` · ${tr('Дефицит','Deficit')} · ${bytes(summary.disk.deficit,locale)}`:''}</small>{/if}</section>{/if}
        {#if !edited&&!blocked&&hosts.source?.version&&hosts.destination?.version&&hosts.source.version!==hosts.destination.version}<div>{tr('Проверка приложений между выпусками Ubuntu','Ubuntu cross-release application checks')} · {hosts.source.version} → {hosts.destination.version}</div>{/if}
        {#if !edited&&summary.logicalDatabases?.length}<div class="warning-inline">{tr('Логический перенос баз без паролей и прав. Проверь доступ приложений перед сменой DNS.','Logical database transfer excludes credentials and grants. Verify application access before switching DNS.')} · {summary.logicalDatabases.join(', ')}</div>{/if}
        {#if summary.inventoryStale}<div class="warning-inline">{tr('Не удалось обновить инвентаризацию назначения','Destination inventory refresh failed')}</div>{/if}
        {#if hosts.source||hosts.destination}<details class="technical-block inventory-details"><summary>{tr('Инвентаризация источника и назначения','Source and destination inventory')}</summary><div class="pair">{#each ['source','destination'] as side}{@const h=hosts[side]}{#if h}<article class="host" data-host={side}><div class="line"><b>{sides[side]}</b>{#if h.compatible!=null}<span class:positive={h.compatible} class:negative={!h.compatible}>{h.compatible?tr('Совместим','Compatible'):tr('Несовместим','Incompatible')}</span>{/if}</div><strong>{h.os==='ubuntu'?'Ubuntu':h.os||'—'} {h.version||''} · {h.arch||'—'}</strong><small>{tr('Ядро','Kernel')} · {h.kernel||'—'}</small>{#if h.memory}<details><summary>{tr('Инвентаризация','Inventory')}</summary><dl>{#each detailRows(h) as row}<div><dt>{row[0]}</dt><dd>{row[1]}</dd></div>{/each}</dl><div class="counts">{#each lists(h) as list}<details><summary>{list[0]} · {list[2]??list[1]?.length??'—'}</summary><p>{list[1]?.join(', ')||tr('Нет данных','No data')}</p></details>{/each}</div></details>{/if}</article>{/if}{/each}</div></details>{/if}
        {#each (edited?[]:summary.verificationIssues||[]) as issue}<div class="warning-inline">{issue}</div>{/each}
        {#if historySteps.length}<details class="technical-block"><summary>{tr('Предыдущие прерванные этапы','Earlier interrupted stages')}</summary>{#each historySteps as step}<div>{phases[step.phase]||step.phase} · {stepStatus[step.status]} · {duration(step.seconds)}</div>{/each}</details>{/if}
        {#if timeline.length}<details class="technical-block timeline" data-testid="migration-stage-groups"><summary>{tr('Этапы операции','Operation stages')} · {timeline.length} · {tr('сгруппировано','grouped')}</summary><div class="stage-groups">{#each stageGroups as group}<section class="stage-group" data-stage-group={group.id}><div class="line"><strong>{group.title}</strong><small>{group.items.filter(step=>step.status==='success').length}/{group.items.length} {tr('готово','done')}</small></div><div class="stage-chips">{#each group.items as step}<span class="stage-chip" data-step={step.phase} data-result={step.status} title={`${phases[step.phase]||step.phase} · ${stepStatus[step.status]}`}><i aria-hidden="true">{step.status==='planned'?'·':step.status==='success'?'✓':step.status==='failed'?'!':step.status==='running'?'●':'Ⅱ'}</i>{phases[step.phase]||step.phase}</span>{/each}</div></section>{/each}</div></details>{/if}
        {#if logText}<details class="technical-block log"><summary>{tr('Журнал операции','Operation log')}</summary><div class="line"><small aria-live="polite">{copied}</small><button type="button" class="button" onclick={copyLog}>{tr('Копировать','Copy')}</button></div><pre bind:this={output}>{logText}</pre></details>{/if}
      </div>
    </details>{/if}
    {/if}
  {:else}
    <div class="loading-panel" role="status">{tr('Получаем состояние операции от RFS…','Loading operation state from RFS…')}</div>
  {/if}
  {#if finalizeConfirm}
    <div class="modal-backdrop" role="presentation">
      <div class="finalize-modal" role="dialog" aria-modal="true" aria-labelledby="finalize-title" data-testid="migration-finalize-dialog">
        <div class="section-heading"><div><small>{tr('Окончательное закрытие','Final close')}</small><h3 id="finalize-title">{tr('Завершить миграцию','Finalize migration')}</h3></div><button type="button" class="button" onclick={()=>finalizeConfirm=false}>{tr('Закрыть','Close')}</button></div>
        <p>{tr('Технический перенос уже завершён. Подтвердите ручную приёмку перед освобождением активного слота. Это закрывает штатный автоматический возврат на источник, но не удаляет источник, его данные или резервные копии.','The technical transfer is complete. Confirm manual acceptance before freeing the active slot. This closes the normal automatic return path but does not delete the source, its data or backups.')}</p>
        <div class="finalize-checks">
          <label class="check-option"><input type="checkbox" bind:checked={finalizeApplications}/>{tr('Приложения и сервисы проверены вручную','Applications and services checked manually')}</label>
          <label class="check-option"><input type="checkbox" bind:checked={finalizeSSH}/>{tr('SSH назначения проверен вручную','Destination SSH checked manually')}</label>
        </div>
        <label>{tr('Состояние DNS','DNS state')}<select bind:value={finalizeDNS}><option value="" disabled>{tr('Выбери фактическое состояние','Choose the actual state')}</option><option value="switched">{tr('Переключён вручную','Switched manually')}</option><option value="not-required">{tr('Не требуется','Not required')}</option><option value="deferred">{tr('Отложен пользователем','Deferred by user')}</option><option value="manual">{tr('Остаётся ручным','Remains manual')}</option></select></label>
        {#if cleanupComplete}<div class="confirmed-choice"><small>{tr('Временные данные','Temporary data')}</small><strong class="positive">✓ {tr('Уже очищены','Already cleaned')}</strong></div>{:else}<label>{tr('Временные данные','Temporary data')}<select bind:value={finalizeCleanup}><option value="keep">{tr('Сохранить для последующей очистки','Keep for later cleanup')}</option></select></label>{/if}
        {#if !cleanupComplete&&summary.disk?.reclaimable>0}<small class="warning-inline">{tr('Остались временные данные. Их можно очистить отдельным действием до или после закрытия.','Temporary data remain. Use the separate cleanup action before or after closing.')}</small>{/if}
        <div class="rf-actions"><button type="button" class="button primary" disabled={busy||!!awaiting||!finalizeApplications||!finalizeSSH||!finalizeDNS} onclick={()=>{finalizeConfirm=false;update('finalize')}}>{tr('Подтвердить и закрыть','Confirm and close')}</button><button type="button" class="button" onclick={()=>finalizeConfirm=false}>{tr('Отмена','Cancel')}</button></div>
      </div>
    </div>
  {/if}
</section>

<style>
  .migration{--muted:var(--rf-muted,var(--rf-d2-muted));--edge:var(--rf-border,var(--rf-d2-border));--tone:var(--rf-accent,#3985ce);width:100%;min-width:0;display:grid;gap:var(--rf-ui-gap,8px);overflow-wrap:anywhere;align-content:start}
  .migration *{box-sizing:border-box;min-width:0}
  .operation-head,.operation-progress,.route-node,.metric-tile,.card,.dns-panel,.action-panel,.technical-details,.live-progress,.loading-panel{border:1px solid var(--edge);border-radius:var(--rf-radius-card,10px);background:var(--rf-surface,var(--rf-panel,transparent))}
  .operation-head{display:flex;justify-content:space-between;align-items:center;gap:14px;padding:2px 0 10px;border:0;border-bottom:1px solid var(--edge);border-radius:0;background:transparent}
  .operation-title{display:grid;gap:2px}.operation-title h2{margin:0;font-size:clamp(1.12rem,2vw,1.45rem);line-height:1.2}.operation-title p{margin:0;color:var(--muted);max-width:75ch}.eyebrow,small,dt{color:var(--muted);font-size:.86em}
  .operation-head-actions{display:flex;align-items:center;gap:8px;flex-wrap:wrap;justify-content:flex-end}.state-chip{padding:5px 10px;border:1px solid color-mix(in srgb,var(--tone) 55%,var(--edge));border-radius:999px;color:var(--tone);font-size:.84em;white-space:nowrap}.state-chip[data-state=failed],.state-chip[data-state=offline]{--tone:var(--rf-danger,#d54a4a)}.state-chip[data-state=success],.state-chip[data-state=connected]{--tone:var(--rf-success,#199569)}
  .operation-progress{display:flex;align-items:center;gap:9px;padding:10px 14px;flex-wrap:wrap}.progress-dot{width:9px;height:9px;border-radius:50%;background:var(--muted);flex:0 0 auto}.progress-dot.active{background:var(--tone);box-shadow:0 0 0 4px color-mix(in srgb,var(--tone) 15%,transparent)}
  .migration-overview{display:grid;gap:12px;padding:12px;border:1px solid var(--edge);border-radius:var(--rf-radius-card,10px);background:var(--rf-surface,var(--rf-panel,transparent))}.route-diagram{display:grid;grid-template-columns:minmax(0,1fr) auto minmax(0,1fr);align-items:stretch;gap:10px;padding-bottom:12px;border-bottom:1px solid var(--edge)}.route-node{display:grid;gap:5px;padding:11px;background:color-mix(in srgb,var(--rf-surface,var(--rf-panel,transparent)) 72%,var(--rf-bg,transparent));}.route-node strong{font-size:1.08rem;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.route-node span{color:var(--muted)}.route-arrow{display:grid;place-items:center;color:var(--tone);font-size:1.5rem;padding-inline:4px}
  .metric-grid{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:8px}.metric-tile{display:grid;gap:4px;padding:4px 4px 0;border:0;border-radius:0;background:transparent}.metric-tile strong{font-size:1.18rem;font-variant-numeric:tabular-nums}
  .summary-pair{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px;align-items:start}.summary-column{display:grid;gap:10px;align-content:start;min-width:0}.card,.dns-panel,.action-panel,.technical-details,.live-progress,.loading-panel{padding:12px}.section-heading,.line{display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap}.section-heading h3{margin:0;font-size:1.08rem}.section-heading>strong{font-variant-numeric:tabular-nums}
  .disk-card,.verification-card{display:grid;gap:8px;align-content:start;min-height:0}.disk-track{height:8px;overflow:hidden;border-radius:99px;background:color-mix(in srgb,var(--muted) 22%,transparent)}.disk-track span{display:block;height:100%;border-radius:inherit;background:var(--tone);transition:width .2s ease}.disk-facts,.verification-facts,.live-facts{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:8px}.verification-facts,.live-facts{grid-template-columns:repeat(2,minmax(0,1fr))}.disk-facts div,.verification-facts,.live-facts{font-variant-numeric:tabular-nums}.disk-facts div{display:grid;gap:3px}.disk-facts strong{font-size:1.04rem}.positive{color:var(--rf-success,#199569)}.warning-inline{color:var(--rf-warning,#c88a24)}
  .checks{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px}.checks>div{display:grid;grid-template-columns:auto minmax(0,1fr) auto;gap:7px;align-items:center;padding:8px;border:1px solid var(--edge);border-radius:8px}.checks>div.positive{border-color:color-mix(in srgb,var(--rf-success,#199569) 45%,var(--edge))}.verification-facts{font-size:.88em;color:var(--muted)}.verification-facts span{overflow-wrap:anywhere}
  .dns-panel{display:grid;gap:6px;padding:10px}.dns-panel p{margin:0;color:var(--muted)}.dns-addresses{display:grid;gap:5px;padding:8px;border-radius:8px;background:color-mix(in srgb,var(--tone) 8%,transparent)}.dns-addresses span{overflow-wrap:anywhere}
  .live-progress{display:grid;gap:10px;border-color:color-mix(in srgb,var(--tone) 48%,var(--edge));background:color-mix(in srgb,var(--tone) 5%,var(--rf-surface,var(--rf-panel,transparent)));font-variant-numeric:tabular-nums}.cleanup-progress{--tone:var(--rf-success,#199569)}progress{width:100%;max-width:100%;accent-color:var(--tone)}.rates{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(126px,100%),1fr));gap:8px}.rates div{display:grid;gap:3px;align-content:start}.rates strong{font-size:1.02rem}
  .action-panel{display:grid;gap:8px;border:0;background:transparent;padding:0}.action-panel>.section-heading{padding:0 0 2px}.connection-block,.advanced-options,.technical-block{display:grid;gap:9px;padding-top:10px;border-top:1px solid var(--edge)}.fields{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px}.fields label,.advanced-options label{display:grid;gap:5px}.check-option{display:flex!important;align-items:flex-start;gap:8px!important}.check-option input{width:17px;height:17px;flex:0 0 auto}.switch{display:flex;align-items:center;gap:2px;padding:3px;border:1px solid var(--edge);border-radius:9px}.switch button{font:inherit;background:transparent;color:inherit;border:0;border-radius:6px;padding:5px 10px;cursor:pointer}.switch [aria-pressed=true]{background:color-mix(in srgb,var(--tone) 17%,transparent);font-weight:600}.disk-options{display:grid;gap:7px;border:1px solid var(--edge);border-radius:8px;padding:10px}.disk-options legend{padding-inline:4px;color:var(--muted)}.rf-actions{display:flex;gap:8px;flex-wrap:wrap}.rf-actions button{min-width:150px}.cleanup-confirm{display:grid;gap:7px;padding:11px;border:1px solid var(--tone);border-radius:8px;background:color-mix(in srgb,var(--tone) 8%,transparent)}.return-warning,.issue{padding:10px 12px;border-radius:8px;background:color-mix(in srgb,var(--rf-warning,#c88a24) 10%,transparent)}.issue{--tone:var(--rf-danger,#d54a4a);background:color-mix(in srgb,var(--tone) 10%,transparent)}
  .technical-details{padding:0}.technical-details>summary{padding:14px;cursor:pointer;font-weight:600}.technical-body{display:grid;gap:10px;padding:0 14px 14px}.technical-block{overflow-wrap:anywhere}.accounting-grid{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:8px}.accounting-grid>div{display:grid;gap:3px;padding:8px;border:1px solid var(--edge);border-radius:7px}.accounting-grid strong{font-variant-numeric:tabular-nums}.pair{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:10px;margin-top:10px}.host{display:grid;gap:7px;padding:11px;border:1px solid var(--edge);border-radius:8px}.host dl{margin:0}.host dl div{display:flex;justify-content:space-between;gap:8px;border-top:1px solid var(--edge);padding:6px 0}.host dd{margin:0;text-align:end}.counts{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px}.counts details{padding:7px;border:1px solid var(--edge);border-radius:7px}.stage-groups{display:grid;grid-template-columns:repeat(2,minmax(0,1fr));gap:8px;margin-top:9px}.stage-group{display:grid;gap:8px;padding:9px;border:1px solid var(--edge);border-radius:8px}.stage-chips{display:flex;flex-wrap:wrap;gap:5px}.stage-chip{display:inline-flex;align-items:center;gap:4px;padding:4px 7px;border-radius:999px;background:color-mix(in srgb,var(--muted) 10%,transparent);font-size:.8em}.stage-chip i{font-style:normal}.stage-chip[data-result=success]{color:var(--rf-success,#199569)}.stage-chip[data-result=failed]{color:var(--rf-danger,#d54a4a)}.stage-chip[data-result=running]{color:var(--tone)}.log pre{margin:0;white-space:pre-wrap;overflow:auto;max-height:18rem;font-size:.88em;line-height:1.6}.loading-panel{text-align:center;color:var(--muted)}
  .history-panel{display:grid;gap:10px;padding:14px;border:1px solid var(--edge);border-radius:var(--rf-radius-card,10px);background:var(--rf-surface,var(--rf-panel,transparent))}.history-intro{color:var(--muted)}.history-list{display:grid;gap:8px}.history-entry{border:1px solid var(--edge);border-radius:8px;padding:9px}.history-entry summary{display:flex;justify-content:space-between;gap:10px;flex-wrap:wrap}.history-entry summary span,.history-facts{color:var(--muted);font-size:.9em}.history-facts{display:flex;gap:12px;flex-wrap:wrap;padding-top:8px}.history-entry pre{margin:8px 0 0;white-space:pre-wrap;max-height:22rem;overflow:auto}.link-button{border:0;background:none;color:var(--rf-accent,var(--tone));padding:0;text-decoration:underline;cursor:pointer;font:inherit}.new-migration-panel{display:grid;gap:8px;padding:14px;border:1px solid var(--edge);border-radius:var(--rf-radius-card,10px);background:var(--rf-surface,var(--rf-panel,transparent))}.new-migration-panel p{margin:0;color:var(--muted)}.confirmed-choice{display:grid;gap:5px;padding:9px 0}.modal-backdrop{position:fixed;inset:0;z-index:20;display:grid;place-items:center;padding:20px;background:color-mix(in srgb,#000 58%,transparent)}.finalize-modal{display:grid;gap:12px;width:min(560px,100%);max-height:min(90vh,760px);overflow:auto;padding:16px;border:1px solid var(--edge);border-radius:var(--rf-radius-card,12px);background:var(--rf-surface,var(--rf-panel,#20242a));box-shadow:0 18px 60px rgb(0 0 0 / .35)}.finalize-modal>label{display:grid;gap:5px}.finalize-checks{display:grid;gap:8px}.finalize-modal .rf-actions{justify-content:flex-end}
  input,textarea,select{box-sizing:border-box;width:100%;min-width:0;max-width:100%;accent-color:var(--tone)}summary{cursor:pointer}details p{margin:0;padding:6px 0}h3,p,pre{margin:0}
  @media(max-width:920px){.summary-pair{grid-template-columns:minmax(0,1fr)}.metric-grid{grid-template-columns:repeat(2,minmax(0,1fr))}.accounting-grid{grid-template-columns:repeat(2,minmax(0,1fr))}}
  @media(max-width:700px){.operation-head{display:grid}.operation-head-actions{justify-content:flex-start}.route-diagram{grid-template-columns:minmax(0,1fr)}.route-arrow{transform:rotate(90deg);height:22px}.fields,.checks,.pair,.counts,.stage-groups{grid-template-columns:minmax(0,1fr)}.rf-actions button{width:100%;min-width:0}.operation-progress{align-items:flex-start}.live-facts,.disk-facts,.verification-facts{grid-template-columns:minmax(0,1fr)}}
  @media(max-width:460px){.metric-grid{grid-template-columns:minmax(0,1fr)}.accounting-grid{grid-template-columns:minmax(0,1fr)}.card,.dns-panel,.action-panel,.technical-details,.live-progress{padding:11px}.operation-head{padding:13px}}
</style>


