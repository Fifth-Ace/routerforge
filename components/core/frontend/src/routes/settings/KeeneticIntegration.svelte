<script>
  import { onMount } from 'svelte';
  export let locale = 'ru';
  let status = null;
  let token = '';
  let busy = false;
  let error = '';
  let notice = '';
  let disposed = false;
  const endpoint = '/api/settings/keenetic';
  const tr = (ru, en) => locale === 'ru' ? ru : en;
  function stateLabel(state) {
    switch (state) {
      case 'reachable': return tr('RCI отвечает', 'RCI reachable');
      case 'authorization_required': return tr('Требуется действующий токен', 'Valid token required');
      case 'credential_error': return tr('Не удалось прочитать токен', 'Credential unavailable');
      case 'invalid_response': return tr('Некорректный ответ RCI', 'Unexpected RCI response');
      case 'unavailable': return tr('RCI недоступен', 'RCI unavailable');
      default: return tr('Не проверено', 'Not checked');
    }
  }
  function sourceLabel(value) {
    switch (value) {
      case 'automatic': return tr('Токен RouterForge', 'RouterForge token');
      case 'manual': return tr('Пользовательский токен', 'Manual token');
      case 'legacy': return tr('Без токена (совместимость)', 'Without token (legacy)');
      default: return '—';
    }
  }
  async function action(kind = 'check', replace = false, initial = false) {
    if (busy) return;
    busy = true;
    error = '';
    notice = '';
    try {
      const options = { credentials: 'same-origin', cache: 'no-store', headers: { Accept: 'application/json' } };
      if (!initial) {
        options.method = 'POST';
        options.headers['Content-Type'] = 'application/json';
        options.body = JSON.stringify({ action: kind, ...(kind === 'manual' ? { token: token.trim() } : {}), ...(replace ? { replace: true } : {}) });
      }
      const r = await fetch(endpoint, options);
      const data = await r.json().catch(() => ({}));
      if (!r.ok) throw new Error(data.error || 'HTTP ' + r.status);
      if (disposed) return;
      status = data;
      if (kind === 'automatic' || kind === 'manual') notice = tr('Токен сохранён. Модули используют его без перезапуска.', 'Token saved. Modules use it without restarting.');
      if (kind === 'forget') notice = tr('Токен удалён из RouterForge. Отзыв на KeeneticOS выполняется отдельно.', 'Token removed from RouterForge. Revoke it in KeeneticOS separately.');
    } catch (e) {
      if (!disposed) error = String(e.message || e);
    } finally {
      token = '';
      busy = false;
    }
  }
  onMount(() => {
    void action('check', false, true);
    return () => { disposed = true; token = ''; };
  });
</script>

<section class="settings-section panel">
  <div class="settings-title">{tr('Интеграция с KeeneticOS', 'KeeneticOS integration')}</div>
  <div class="setting-row static">
    <div><strong>{tr('Нативный API', 'Native API')}</strong><span>{status?.version || '—'} · {sourceLabel(status?.source)}</span></div>
    <div class="setting-control-slot"><span class="state-chip {status?.state === 'reachable' ? 'good' : 'neutral'}">{stateLabel(status?.state)}</span></div>
  </div>
  <div class="setting-row">
    <div><strong>{tr('Автоматическое подключение', 'Automatic connection')}</strong><span>{tr('Создаёт отдельный токен RouterForge через штатный CLI и сохраняет текущую конфигурацию KeeneticOS. Другие токены не изменяются.', 'Creates a dedicated RouterForge token via the native CLI and saves the current KeeneticOS configuration. Other tokens are not changed.')}</span></div>
    <div class="setting-control-slot"><button type="button" disabled={busy || status === null} onclick={() => action('automatic', Boolean(status?.configured || status?.state === 'credential_error'))}>{status?.configured || status?.state === 'credential_error' ? tr('Выпустить новый токен', 'Issue new token') : tr('Подключить автоматически', 'Connect automatically')}</button></div>
  </div>
  <div class="setting-row">
    <div><strong>{tr('Собственный токен', 'Manual token')}</strong><span>{tr('Вставьте токен доступа, созданный в KeeneticOS. Сохранённое значение не отображается.', 'Enter an access token issued in KeeneticOS. The stored value is never displayed.')}</span></div>
    <div class="setting-control-slot rf-rci-input"><input type="password" bind:value={token} autocomplete="new-password" spellcheck="false" placeholder={tr('Токен доступа', 'Access token')} aria-label={tr('Токен доступа KeeneticOS', 'KeeneticOS access token')} disabled={busy}/><button type="button" disabled={busy || !token.trim()} onclick={() => action('manual')}>{tr('Сохранить', 'Save')}</button></div>
  </div>
  <div class="setting-row">
    <div><strong>{tr('Проверка подключения', 'Connection check')}</strong><span>{tr('На прошивке с открытым локальным RCI ответ не доказывает обязательность или валидность токена. При смене прошивки проверьте подключение повторно.', 'On firmware allowing anonymous local RCI, a response does not prove token enforcement or validity. Check the connection again after upgrading firmware.')}</span></div>
    <div class="setting-control-slot rf-rci-input"><button type="button" disabled={busy} onclick={() => action()}>{tr('Проверить', 'Check')}</button>{#if status?.configured || status?.state === 'credential_error'}<button type="button" disabled={busy} onclick={() => action('forget')}>{tr('Отключить токен', 'Forget token')}</button>{/if}</div>
  </div>
  {#if busy}<div class="appearance-intro" aria-live="polite">{tr('Выполняется запрос…', 'Working…')}</div>{/if}
  {#if error}<div class="settings-security-error" role="alert">{error}</div>{/if}
  {#if notice}<div class="settings-security-success" role="status">{notice}</div>{/if}
</section>

<style>
  .rf-rci-input { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; justify-content: flex-end; }
  .rf-rci-input input { min-width: 0; max-width: 100%; }
  @media (max-width: 700px) { .rf-rci-input { justify-content: flex-start; } }
</style>
