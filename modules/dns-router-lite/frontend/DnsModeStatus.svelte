<script>
  import { rfUi } from './rf-localization.js';
  let {mode = 'basic', status = null, busy = false, onMode = () => {}, onRefresh = () => {}} = $props();
  let error = $derived(String(status?.last_error || ''));
  let text = $derived(!status ? rfUi('Статус ещё не проверен',"Status not checked yet") : status.active ? 'Сервис работает' : 'Сервис остановлен');
  let listener = $derived(status?.active ? String(status.listen || 'неизвестно') : rfUi('Не запущен',"Not running"));
</script>
<div class="dns-toolbar-mode">
  <span class="dns-toolbar-label">{rfUi("Режим интерфейса","Interface mode")}</span>
  <div class="p22-mode-switch rfds-segmented" role="group" aria-label={rfUi("Режим DNS Router","DNS Router mode")}>
    <button id="p22ModeBasic" type="button" class:selected={mode === 'basic'} aria-pressed={mode === 'basic'} onclick={() => onMode('basic')}>{rfUi("Обычный","Basic")}</button>
    <button id="p22ModeAdvanced" type="button" class:selected={mode === 'advanced'} aria-pressed={mode === 'advanced'} onclick={() => onMode('advanced')}>{rfUi("Расширенный","Advanced")}</button>
  </div>
</div>
<!-- Kept as a zero-visual compatibility host for the shipped Core shell.
     Runtime state is shown once in the page heading; this must not create a
     second status badge or a second refresh action. -->
<div class="dns-toolbar-runtime" hidden aria-hidden="true">
  <span class="status" role="status" title={error || 'Read-only DNS status'}>{text} · {listener}</span>
</div>
