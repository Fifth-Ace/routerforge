<script>
  import ModuleFrame from '$lib/components/ModuleFrame.svelte';
  import { settings } from '$lib/stores/settings.js';
  import { t } from '$lib/i18n/index.js';
  $: locale = $settings.locale === 'en' ? 'en' : 'ru';
</script>

<svelte:head><title>{t(locale, 'moduleFrame.networkToolsTitle')}</title></svelte:head>

<div class="doctor-link"><a class="button" href="/server-hub?view=doctor">{locale==='ru'?'Распределённая диагностика':'Distributed diagnostics'} →</a></div>
<ModuleFrame moduleId="network-tools" />
<style>.doctor-link{display:flex;justify-content:flex-end;margin-bottom:10px}</style>
