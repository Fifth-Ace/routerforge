// Presentation-only capability contract. Server-side validation remains authoritative.
export function featureAvailability({allowed=true, supported=true, dependency=true, busy=false, uncertain=false, conflict=false, blocked=false, unsupportedReason='update-rfs', dependencyReason='dependency', blockedReason='blocked'}={}) {
  const reason=!allowed?'access':!supported?unsupportedReason:!dependency?dependencyReason:uncertain?'uncertain':conflict?'conflict':busy?'busy':blocked?blockedReason:'';
  return {enabled:reason==='',reason};
}

export function featureReason(reason,tr) {
  const labels={
    'update-rfs':['Обновите RouterForge Server (rfs self-update).','Update RouterForge Server (rfs self-update).'],
    'update-module':['Обновите модуль Server Manager или включите его поддержку.','Update Server Manager or enable its support.'],
    access:['Настройте разрешённый доступ к серверу.','Configure permitted access to the server.'],
    connection:['Настройте подключение RFS API или SSH.','Configure an RFS API or SSH connection.'],
    dependency:['Установите необходимые зависимости в RFS.','Install the required dependencies in RFS.'],
    uncertain:['Обновите состояние перед повторным действием.','Refresh the state before trying again.'],
    conflict:['Дождитесь завершения активной операции или остановите её.','Wait for the active operation to finish or stop it.'],
    busy:['Дождитесь ответа на текущий запрос.','Wait for the current request to finish.'],
    linked:['Переназначьте или удалите связанные задания.','Reassign or delete linked tasks.'],
    'no-storage':['Сначала подключите хранилище.','Connect a storage repository first.'],
    paused:['Возобновите задание и его хранилище.','Resume the task and its storage.'],
    blocked:['Действие сейчас недоступно.','This action is currently unavailable.']
  };
  return labels[reason]?tr(...labels[reason]):'';
}
