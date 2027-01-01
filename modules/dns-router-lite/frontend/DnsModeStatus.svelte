<script>
  import { rfUi } from './rf-localization.js';
  let {mode = 'basic', onMode = () => {}} = $props();
</script>
<div class="p22-mode-switch rfds-segmented" role="group" aria-label={rfUi("Режим DNS Router","DNS Router mode")}>
  <button id="p22ModeBasic" type="button" class:selected={mode === 'basic'} aria-pressed={mode === 'basic'} onclick={() => onMode('basic')}>{rfUi("Обычный","Basic")}</button>
  <button id="p22ModeAdvanced" type="button" class:selected={mode === 'advanced'} aria-pressed={mode === 'advanced'} onclick={() => onMode('advanced')}>{rfUi("Расширенный","Advanced")}</button>
</div>
