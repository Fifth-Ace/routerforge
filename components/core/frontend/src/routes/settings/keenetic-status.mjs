// UI state only: a successful local RCI request does not prove token enforcement.
export function describeKeenetic(status, { busy = false, stale = false, locale = 'ru' } = {}) {
  const tr = (ru, en) => locale === 'ru' ? ru : en;
  const configured = status?.configured === true && ['automatic', 'manual'].includes(status.source);
  const credentialError = status?.state === 'credential_error';
  const source = credentialError ? tr('Не удалось прочитать токен', 'Credential unreadable') : configured
    ? (status.source === 'automatic' ? tr('Автоматический токен RouterForge', 'Automatic RouterForge token') : tr('Пользовательский токен', 'Manual token'))
    : status?.configured === false ? tr('Без токена', 'No token') : '—';
  const result = (tone, badge, title, detail) => ({ tone, badge, title, detail, source, configured });
  if (busy) return result('neutral', tr('Проверка…', 'Checking…'), tr('Проверяем подключение', 'Checking connection'), tr('Дождитесь результата запроса.', 'Waiting for the request result.'));
  if (stale) return result('warn', tr('Не проверено', 'Not checked'), tr('Статус не подтверждён', 'Status unconfirmed'), tr('Повторите проверку подключения.', 'Check the connection again.'));
  if (!status) return result('neutral', tr('Не проверено', 'Not checked'), tr('Состояние неизвестно', 'State unknown'), tr('Проверьте подключение к KeeneticOS.', 'Check the KeeneticOS connection.'));
  if (credentialError) return result('bad', tr('Ошибка токена', 'Token error'), tr('Токен недоступен', 'Credential unavailable'), tr('Переподключите RouterForge.', 'Reconnect RouterForge.'));
  if (status.state === 'authorization_required') return result('bad', tr('Нет доступа', 'Access denied'), configured ? tr('Токен отклонён', 'Token rejected') : tr('Требуется токен', 'Token required'), tr('Подключите действующий токен KeeneticOS.', 'Connect a valid KeeneticOS token.'));
  if (status.state === 'reachable' && configured) return result('good', tr('Подключено', 'Connected'), tr('Токен подключён', 'Token configured'), tr('Токен сохранён и передаётся в RCI. API доступен.', 'Token is stored and sent to RCI. API reachable.'));
  if (status.state === 'reachable' && status.configured === false) return result('warn', tr('Без токена', 'No token'), tr('Режим совместимости', 'Compatibility mode'), tr('RCI доступен. Подключите токен заранее.', 'RCI reachable. Connect a token in advance.'));
  return result('bad', tr('Нет связи', 'Unavailable'), configured ? tr('Токен сохранён, RCI недоступен', 'Token stored, RCI unavailable') : tr('RCI недоступен', 'RCI unavailable'), status.state === 'invalid_response' ? tr('Некорректный ответ KeeneticOS.', 'Unexpected KeeneticOS response.') : tr('Проверьте подключение повторно.', 'Check the connection again.'));
}
