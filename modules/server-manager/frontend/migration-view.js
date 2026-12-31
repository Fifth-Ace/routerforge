// Migration V1 checkpoints survive errors. Only worker evidence can advance the UI.
export const platformError = code => code === 'Ubuntu 24.04 x86_64 required' || code === 'MIGRATION_PLATFORM';

export function outcomeOf(row) {
  if (!row) return 'loading';
  const task = row.task || {};
  if (row.active) return 'running';
  if (platformError(task.error)) return 'failed';
  if (task.error === 'MIGRATION_INTERRUPTED' || (row.reboot && (!task.error || task.error === 'MIGRATION_NOT_READY'))) return 'paused';
  if (task.cleanup) return 'partial';
  if (task.error) return row.outcome === 'partial' || ['done','publish','start','retry'].includes(row.phase) ? 'partial' : 'failed';
  if (row.phase === 'done' && !(row.summary?.accepted && row.summary?.reportReady && (row.sourceState === 'restored' || (row.summary.cutover && row.sourceState === 'stopped')) && row.destinationState === 'verified')) return 'partial';
  if (row.outcome) return row.outcome;
  if (task.connected) return 'connected';
  return ({idle:'idle',ready:'ready',cancelled:'cancelled',returned:'returned'})[row.phase] || 'paused';
}

export function actionsFor(row, outcome, blocked, edited) {
  if (!row) return [];
  const allowed = row.actions;
  if (row.active) return allowed.filter(a=>a==='stop'||a==='pause');
  // A completed migration can still need post-acceptance cleanup even when
  // an old host compatibility warning keeps the general command set blocked.
  // Cleanup is independently authorized by RFS and must remain visible.
  if (blocked && !edited) return allowed.filter(a=>a==='check'||a==='cancel'||a==='cleanup');
  if (edited || ['idle','cancelled'].includes(row.phase)) {
    if (!edited && outcome==='connected') return allowed.filter(a=>a==='prepare'||a==='check').sort(a=>a==='prepare'?-1:1);
    return allowed.filter(a=>a==='check');
  }
  const result=allowed.filter(a=>{
    if (a==='stop') return row.phase==='initial';
    if (a==='start') return row.phase==='ready' && row.summary?.prepared!==false && !row.reboot;
    if (a==='source') return row.sourceState!=='restored';
    if (a==='check') return !allowed.includes('resume');
    if (a==='cancel' && row.phase==='done') return false;
    return ['restart','verify','activate','retry','return','resume','cancel','cleanup','finalize'].includes(a);
  });
  // A deferred publish is waiting for activation, not another generic
  // "continue" action. Keep the server-provided set but make that next
  // operation the visible primary button.
  const priority=row.phase==='deferred'?['activate','resume','cancel']:
    row.phase==='ready'?['start','cancel']:[];
  return priority.length?result.sort((a,b)=>priority.indexOf(a)-priority.indexOf(b)):result;
}

export function duration(seconds) {
  if (!Number.isFinite(seconds)) return '—';
  const n=Math.max(0,Math.floor(seconds));
  return [Math.floor(n/3600), Math.floor(n/60)%60,n%60].map(x=>String(x).padStart(2,'0')).join(':');
}

export function bytes(value,locale) {
  if (!Number.isFinite(value)||value<0) return '—';
  const i=Math.min(4,Math.floor(Math.log2(Math.max(1,value))/10));
  return (value/1024**i).toLocaleString(locale,{maximumFractionDigits:1})+' '+(locale==='ru'?['Б','КиБ','МиБ','ГиБ','ТиБ']:['B','KiB','MiB','GiB','TiB'])[i];
}

export function compatibilityMessage(code,tr) {
  const match=/^COMPAT_([A-Z_]+) \/ (.+)$/.exec(code);
  if (!match) return '';
  const labels={
    ARCH:tr('Несовместимая архитектура или платформа','Incompatible architecture or platform'),
    PACKAGE:tr('В репозиториях назначения нет подходящего пакета','No compatible destination package'),
    REPO:tr('Проверь выпуск репозитория и доверенный ключ на назначении','Check repository suite and trusted key on the destination'),
    DKMS:tr('Не удалось собрать или проверить модуль для ядра назначения','Target kernel module build or verification failed'),
    VENV:tr('Не удалось пересобрать окружение Python','Python environment rebuild failed'),
    VENV_LOCAL:tr('Локальной зависимости нужен переносимый дистрибутив','Local dependency needs a portable distribution'),
    WHEEL:tr('Не удалось установить совместимый wheel для Python назначения','Cannot install a compatible wheel for the target Python'),
    LIBRARY:tr('На назначении отсутствует библиотека','Missing destination library'),
    GLIBC:tr('Приложению нужна более новая glibc','Application requires a newer glibc'),
    ELF:tr('Не удалось проверить исполняемый файл','Cannot inspect executable'),
    SQL:tr('Проверь логический дамп, версию СУБД и отсутствие конфликтующих данных','Check logical dump, database version and conflicting data'),
    CHANGED:tr('Состав или платформа изменились после подготовки','Platform or inventory changed after preparation')
  };
  return match[2]+' · '+(labels[match[1]]||tr('Несовместимый компонент','Incompatible component'));
}


