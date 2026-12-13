<script>
  import { onMount } from 'svelte';
  import { describeKeenetic } from './keenetic-status.mjs';
  export let locale = 'ru';
  let status = null;
  let token = '';
  let busy = false;
  let stale = false;
  let checkedAt = null;
  let error = '';
  let notice = '';
  let disposed = false;
  const endpoint = '/api/settings/keenetic';
  const translate = (language) => (ru, en) => language === 'ru' ? ru : en;
  $: tr = translate(locale);
  $: view = describeKeenetic(status, { busy, stale, locale });
  $: checkedLabel = checkedAt ? checkedAt.toLocaleTimeString(locale === 'ru' ? 'ru-RU' : 'en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' }) : '—';
  $: canReplace = status?.configured === true || status?.state === 'credential_error';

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
      if (typeof data.configured !== 'boolean' || typeof data.state !== 'string' || typeof data.source !== 'string') throw new Error(tr('Некорректный ответ API', 'Unexpected API response'));
      if (disposed) return;
      status = data;
      checkedAt = new Date();
      stale = false;
      if ((kind === 'automatic' || kind === 'manual') && data.configured) notice = tr('Токен сохранён. Модули используют его без перезапуска.', 'Token saved. Modules use it without restarting.');
      if (kind === 'forget' && !data.configured) notice = tr('Токен отключён в RouterForge. Отзыв на KeeneticOS выполняется отдельно.', 'Token disconnected in RouterForge. Revoke it in KeeneticOS separately.');
    } catch (e) {
      if (!disposed) { error = String(e.message || e); stale = true; }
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

<section class="settings-section panel rf-rci-card">
  <div class="settings-title rf-rci-heading">
    <div class="rf-rci-heading-main">
      <span class="rf-rci-icon" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 16.5h.01M11 16.5h.01M12 13V9m-4-1a6 6 0 0 1 8 0M5 5a10 10 0 0 1 14 0"/></svg></span>
      <div><strong>{tr('Интеграция с KeeneticOS', 'KeeneticOS integration')}</strong><p>{tr('Общий доступ к нативному API для модулей RouterForge.', 'Shared native API access for RouterForge modules.')}</p></div>
    </div>
    <span class="rf-rci-chip" data-tone={view.tone} role="status">{view.badge}</span>
  </div>
  <div class="rf-rci-summary" data-tone={view.tone} aria-live="polite" aria-busy={busy}>
    <div class="rf-rci-summary-main">
      <span class="rf-rci-icon" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="12" cy="12" r="9"/>{#if view.tone === 'good'}<path d="m8 12 3 3 5-6"/>{:else}<path d="M12 7v5m0 4h.01"/>{/if}</svg></span>
      <div><strong>{view.title}</strong><p>{view.detail}</p></div>
    </div>
    <div class="rf-rci-meta"><span>{tr('Источник', 'Source')}: {view.source}</span><span>{tr('Проверено', 'Checked')}: {checkedLabel} · KeeneticOS {status?.version || '—'}</span></div>
  </div>
  <div class="setting-row rf-rci-row">
    <div class="rf-rci-heading-main"><span class="rf-rci-icon" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="m13 2-9 12h7l-1 8 10-12h-8z"/></svg></span><div><strong>{tr('Автоматическое подключение', 'Automatic connection')}</strong><p>{tr('Создаёт токен RouterForge и сохраняет текущую конфигурацию KeeneticOS.', 'Creates a RouterForge token and saves the current KeeneticOS configuration.')}</p></div></div>
    <div class="setting-control-slot rf-rci-actions"><button class="rf-rci-btn primary" type="button" disabled={busy || status === null || stale} onclick={() => action('automatic', canReplace)}>{canReplace ? tr('Выпустить новый токен', 'Issue new token') : tr('Подключить автоматически', 'Connect automatically')}</button></div>
  </div>
  <div class="setting-row rf-rci-row">
    <div class="rf-rci-heading-main"><span class="rf-rci-icon" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><circle cx="8" cy="8" r="4"/><path d="m11 11 10 10m-5-5 3-3m-6 0 3-3"/></svg></span><div><strong>{tr('Собственный токен', 'Manual token')}</strong><p>{tr('Используйте токен, созданный в KeeneticOS. Сохранённое значение скрыто.', 'Use a token issued in KeeneticOS. The stored value is hidden.')}</p></div></div>
    <div class="setting-control-slot rf-rci-actions rf-rci-manual"><input type="password" bind:value={token} autocomplete="new-password" spellcheck="false" placeholder={tr('Токен доступа', 'Access token')} aria-label={tr('Токен доступа KeeneticOS', 'KeeneticOS access token')} disabled={busy}/><button class="rf-rci-btn" type="button" disabled={busy || !token.trim()} onclick={() => action('manual')}>{tr('Сохранить', 'Save')}</button></div>
  </div>
  <div class="setting-row rf-rci-row">
    <div class="rf-rci-heading-main"><span class="rf-rci-icon" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d="M2 12h5l3-7 4 14 3-7h5"/></svg></span><div><strong>{tr('Проверка подключения', 'Connection check')}</strong><p>{tr('Проверяет доступность RCI с текущим способом подключения.', 'Checks RCI availability with the current connection method.')}</p></div></div>
    <div class="setting-control-slot rf-rci-actions"><button class="rf-rci-btn" type="button" disabled={busy} onclick={() => action()}>{tr('Проверить', 'Check')}</button>{#if canReplace}<button class="rf-rci-btn" type="button" disabled={busy || stale} onclick={() => action('forget')}>{tr('Отключить', 'Disconnect')}</button>{/if}</div>
  </div>
  {#if view.configured}<div class="rf-rci-note">{tr('На прошивке с открытым локальным RCI успешный ответ не подтверждает обязательность или валидность токена.', 'On firmware allowing anonymous local RCI, a successful response does not prove token validity or enforcement.')}</div>{/if}
  {#if error}<div class="settings-security-error" role="alert">{error}</div>{/if}
  {#if notice}<div class="settings-security-success" role="status">{notice}</div>{/if}
</section>

<style>
  .rf-rci-heading, .rf-rci-heading-main, .rf-rci-summary-main { display: flex; align-items: center; gap: 12px; min-width: 0; }
  .rf-rci-heading { justify-content: space-between; flex-wrap: wrap; }
  .rf-rci-heading-main > div, .rf-rci-summary-main > div { min-width: 0; }
  .rf-rci-card p { margin: 3px 0 0; font-size: 11px; line-height: 1.45; color: var(--rf-muted); font-weight: 400; overflow-wrap: anywhere; }
  .rf-rci-icon { width: 34px; height: 34px; flex: 0 0 34px; display: inline-grid; place-items: center; border-radius: var(--rf-radius-control, 5px); background: var(--rf-accent-soft); color: var(--rf-accent); margin: 0; }
  .rf-rci-icon svg { width: 20px; height: 20px; }
  .rf-rci-chip, .rf-rci-summary { --rci-tone: var(--rf-muted); }
  [data-tone='good'] { --rci-tone: var(--rf-good, var(--good, #2ea043)); }
  [data-tone='warn'] { --rci-tone: var(--rf-warn, var(--warn, #d29922)); }
  [data-tone='bad'] { --rci-tone: var(--rf-bad, var(--bad, #f85149)); }
  .rf-rci-chip { border: 1px solid color-mix(in srgb, var(--rci-tone) 40%, var(--rf-border)); background: color-mix(in srgb, var(--rci-tone) 10%, var(--rf-surface)); color: var(--rci-tone); border-radius: 999px; padding: 5px 11px; font-size: 11px; font-weight: 650; white-space: nowrap; }
  .rf-rci-summary { margin: 12px 15px 3px; padding: 13px; display: grid; grid-template-columns: minmax(0, 1fr) minmax(0, auto); align-items: center; gap: 16px; border: 1px solid color-mix(in srgb, var(--rci-tone) 35%, var(--rf-border)); border-radius: var(--rf-radius-card, 8px); background: color-mix(in srgb, var(--rci-tone) 8%, var(--rf-surface)); }
  .rf-rci-summary .rf-rci-icon { color: var(--rci-tone); background: transparent; }
  .rf-rci-summary-main strong { color: var(--rf-text); font-size: 14px; }
  .rf-rci-meta { display: grid; gap: 5px; padding-left: 14px; border-left: 1px solid var(--rf-border); color: var(--rf-muted); font-size: 11px; overflow-wrap: anywhere; }
  .rf-rci-card .rf-rci-row { grid-template-columns: minmax(0, 1fr) minmax(0, 38%); }
  .rf-rci-row .rf-rci-icon { margin: 0; }
  .rf-rci-actions { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; justify-content: flex-end; width: 100%; }
  .rf-rci-actions .rf-rci-btn { appearance: none; font: inherit; font-size: 12px; font-weight: 650; min-height: 34px; border: 1px solid var(--rf-border); border-radius: var(--rf-radius-control, 5px); background: var(--rf-surface-2); color: var(--rf-text); padding: 8px 12px; cursor: pointer; white-space: normal; }
  .rf-rci-actions .rf-rci-btn.primary { color: var(--rf-accent); background: var(--rf-accent-soft); border-color: var(--rf-accent-border); }
  .rf-rci-actions .rf-rci-btn:hover:not(:disabled) { border-color: var(--rf-accent); background: var(--rf-hover); }
  .rf-rci-actions .rf-rci-btn:disabled { opacity: .48; cursor: default; }
  .rf-rci-actions .rf-rci-btn:focus-visible, .rf-rci-manual input:focus-visible { outline: 2px solid var(--rf-accent); outline-offset: 2px; }
  .rf-rci-manual input { flex: 1 1 130px; min-width: 0; width: 100%; max-width: 100%; box-sizing: border-box; }
  .rf-rci-note { padding: 0 15px 12px; color: var(--rf-muted); font-size: 11px; line-height: 1.45; }
  @media (max-width: 900px) { .rf-rci-summary { grid-template-columns: minmax(0, 1fr); gap: 8px; } .rf-rci-meta { border-left: 0; padding-left: 46px; } }
  @media (max-width: 600px) { .rf-rci-card .rf-rci-row { grid-template-columns: minmax(0, 1fr); } .rf-rci-actions { justify-content: flex-start; } .rf-rci-summary { margin: 10px 12px 3px; padding: 10px; } .rf-rci-meta { padding-left: 0; } }
</style>
