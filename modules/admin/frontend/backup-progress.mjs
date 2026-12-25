// Presentation only: never infer a total from an RFF's compressed size.
const amount = value => typeof value === 'number' && Number.isFinite(value) && value >= 0 ? value : null;
export function recoveryResultTitle(state,locale) {
  const t=(ru,en)=>locale==='ru'?ru:en;
  if(state==='restored_unverified')return t('Данные восстановлены, службы требуют проверки','Data restored, services need verification');
  if(state==='restored')return t('Система восстановлена','System restored');
  if(state==='rolled_back_unverified')return t('Прежняя система возвращена, службы требуют проверки','Previous system recovered, services need verification');
  return t('Прежняя система возвращена','Previous system recovered');
}
export function backupProgress({ locale='ru', mode='job', job={}, uploading=false, uploadLoaded=0, uploadTotal=0, uploadRate=null, restoreState='', statusKnown=true, busy=false }={}) {
  const t=(ru,en)=>locale==='ru'?ru:en;
  const phase=job.phase||'';
  let title=t('Операция резервного копирования','Backup operation'), hint='', active=-1, doneThrough=-1, terminal=false, tone='running';
  let rows=[], showMetrics=busy, bytes=amount(job.bytes), entries=amount(job.entries), rate=amount(job.bytes_per_second), total=null;
  if(mode==='restore') {
    title=t('Восстановление системы','System recovery');
    rows=[t('Получение и проверка копии','Receive and verify backup'),t('Подготовка приложений и данных','Prepare apps and data'),t('Подтверждение восстановления','Confirm recovery'),t('Применение данных и запуск служб','Apply data and start services'),t('Результат восстановления','Recovery result')];
    if(uploading) {
      active=0; bytes=amount(uploadLoaded); total=amount(uploadTotal); rate=amount(uploadRate); entries=null; showMetrics=true;
      if(total>0&&bytes>=total){hint=t('Файл передан. Роутер проверяет архив.','File sent. The router is verifying the archive.');bytes=null;total=null;rate=null;}
      else hint=t('Загрузка архива с компьютера','Uploading backup from your computer');
    } else if(!statusKnown) {
      showMetrics=false; active=['activation_pending','switching'].includes(restoreState)?3:busy&&phase==='prepare'&&((bytes||0)>0||(entries||0)>0)?1:0; doneThrough=active-1; tone='waiting';
      hint=t('Проверяем состояние восстановления. После переподключения информация обновится автоматически.','Checking recovery status. Information will refresh automatically after reconnection.');
    } else if(busy) {
      active=phase==='prepare'&&((bytes||0)>0||(entries||0)>0)?1:0; doneThrough=active-1;
      hint=phase==='receive'?t('Получаем копию из хранилища','Receiving backup from storage'):phase==='verify'?t('Проверяем резервную копию','Checking the backup'):t('Готовим приложения и настройки. Действующая система пока не меняется.','Preparing apps and settings. The live system is not changed yet.');
    } else if(restoreState==='prepared') {
      active=2;doneThrough=1;showMetrics=false;tone='ready';
      hint=t('Копия подготовлена. Можно применить данные.','The backup is prepared. You can apply the data.');
    } else if(['activation_pending','switching'].includes(restoreState)) {
      active=3;doneThrough=2;showMetrics=false;
      hint=t('Не выключайте роутер. Интерфейс может временно отключиться; состояние обновится после переподключения.','Do not power off the router. The interface may disconnect temporarily; status will refresh after reconnection.');
    } else if(['restored','restored_unverified','rolled_back','rolled_back_unverified'].includes(restoreState)) {
      terminal=true;showMetrics=false;const restored=restoreState.startsWith('restored'); const unverified=restoreState.endsWith('_unverified');
      tone=restored?(unverified?'warning':'success'):'warning';doneThrough=restored?3:2;active=4;
      title=recoveryResultTitle(restoreState,locale);
      hint=unverified?t('Работоспособность всех служб не подтверждена. Проверьте приложения и настройки. Страховочная копия сохранена.','Not all services have a confirmed working status. Check apps and settings. The safety copy is retained.'):t('Проверьте приложения и настройки. Страховочная копия сохранена.','Check your apps and settings. The safety copy is retained.');
    } else {
      showMetrics=false;tone='waiting';active=0;hint=t('Ожидаем состояние восстановления','Waiting for recovery status');
    }
  } else if(uploading) {
    title=t('Импорт резервной копии','Importing a backup');
    rows=[t('Загрузка архива','Upload archive'),t('Проверка архива','Verify archive')];
    active=0;bytes=amount(uploadLoaded);total=amount(uploadTotal);rate=amount(uploadRate);entries=null;showMetrics=true;
    if(total>0&&bytes>=total){active=1;doneThrough=0;bytes=null;total=null;rate=null;hint=t('Файл передан. Роутер проверяет архив.','File sent. The router is verifying the archive.');}
    else hint=t('Загрузка архива с компьютера','Uploading backup from your computer');
  } else if(mode==='capture'&&job.kind==='full-capture') {
    title=t('Создание резервной копии','Creating a backup');
    rows=[t('Подготовка','Preparation'),t('Сохранение приложений и данных','Save apps and data'),t('Проверка архива','Verify archive')];
    const external=['transfer','remote-verify'].includes(phase)||job.transfer_total>0||job.external_copied===true;
    if(external) rows.push(t('Передача на хранилище','Transfer to storage'),t('Проверка внешней копии','Verify external copy'));
    const index={prepare:0,capture:1,verify:2,transfer:3,'remote-verify':4}[phase];
    active=index??0;doneThrough=active-1;
    if(phase==='transfer')total=amount(job.transfer_total);
    if(!busy&&job.state==='full_verified'){terminal=true;tone='success';active=rows.length-1;doneThrough=active-1;showMetrics=false;title=t('Резервная копия готова','Backup ready');}
    hint=phase==='capture'?t('Сохраняем файлы, настройки и приложения','Saving files, settings and applications'):phase==='verify'?t('Проверяем созданный архив','Verifying the created archive'):phase==='transfer'?t('Передаём архив на хранилище','Transferring archive to storage'):phase==='remote-verify'?t('Проверяем копию на внешнем хранилище','Checking the external backup'):t('Подготавливаем резервную копию','Preparing the backup');
    if(terminal)hint=t('Копия создана и проверена.','Backup created and verified.');
  } else {
    if(['capture','scheduled-capture'].includes(job.kind))title=t('Создание резервной копии','Creating a backup');
    else if(['full-import','import','import-upload'].includes(job.kind))title=t('Импорт резервной копии','Importing a backup');
    else if(['full-export','export'].includes(job.kind))title=t('Передача резервной копии','Transferring a backup');
    else if(['full-current-prepare','full-current-prepare-direct','full-stage','restore-stage'].includes(job.kind))title=t('Подготовка восстановления','Preparing recovery');
    hint=({prepare:t('Подготовка','Preparing'),capture:t('Копирование данных','Saving data'),verify:t('Проверка архива','Verifying archive'),receive:t('Получение копии','Receiving backup'),transfer:t('Передача архива','Transferring archive'),'remote-verify':t('Проверка внешней копии','Verifying external copy')})[phase]||t('Операция выполняется','Operation running');
    rows=[hint];active=0;
    if(phase==='transfer')total=amount(job.transfer_total);
  }
  if(!uploading&&busy&&job.state==='cancelling') {hint=t('Отмена операции…','Cancelling operation…');tone='waiting';}
  if(!showMetrics){bytes=null;entries=null;rate=null;total=null;}
  // Totals and counters must refer to the same phase and units. Do not clamp a contradictory report into 100%.
  const measured=total!==null&&total>0&&bytes!==null&&bytes<=total;
  const percent=measured?Math.floor(bytes/total*100):null;
  const eta=measured&&rate>0&&bytes<total?Math.ceil((total-bytes)/rate):null;
  const steps=rows.map((label,i)=>({label,status:terminal&&mode==='restore'&&tone==='warning'&&i===3?'warning':terminal&&i===active?(tone==='success'?'done':'warning'):i<=doneThrough?'done':i===active?(tone==='ready'?'ready':tone==='waiting'?'waiting':'active'):'pending'}));
  return {title,hint,steps,tone,terminal,showMetrics,bytes,entries,rate:rate>0?rate:null,total:measured?total:null,percent,eta,showBar:!terminal&&tone!=='ready'};
}
export function progressBytes(value){
  if(value===null||value===undefined)return '—';
  return value>=1073741824?`${(value/1073741824).toFixed(2)} GiB`:value>=1048576?`${(value/1048576).toFixed(1)} MiB`:value>=1024?`${(value/1024).toFixed(1)} KiB`:`${value} B`;
}
export function progressETA(seconds,locale='ru'){
  if(seconds===null||seconds===undefined)return '—';
  const s=Math.max(0,Math.ceil(seconds)),h=Math.floor(s/3600),m=Math.floor(s%3600/60),r=s%60;
  return h?`${h} ${locale==='ru'?'ч':'h'} ${m} ${locale==='ru'?'мин':'min'}`:m?`${m} ${locale==='ru'?'мин':'min'} ${r} ${locale==='ru'?'с':'s'}`:`${r} ${locale==='ru'?'с':'s'}`;
}

// A finished transaction is history, not an active wizard. The server may
// retain its result until the user separately removes the safety copy.
export function isRecoveryResult(state) {
  return ['restored','restored_unverified','rolled_back','rolled_back_unverified'].includes(state);
}
export function shouldOpenRecovery(state, statusKnown, job={}, busy=false) {
  if(statusKnown && isRecoveryResult(state)) return false;
  if(statusKnown && state && state!=='idle') return true;
  return job.kind==='full-current-prepare-direct' && (busy || job.state==='failed' || (!statusKnown && job.state==='current_prepared'));
}
