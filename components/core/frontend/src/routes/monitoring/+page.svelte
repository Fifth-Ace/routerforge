<script>
  import ModuleFrame from '$lib/components/ModuleFrame.svelte';
  import FoundationLocalMetrics from '$lib/components/FoundationLocalMetrics.svelte';
  import { page } from '$app/stores';
  import { settings } from '$lib/stores/settings.js';
  import { t } from '$lib/i18n/index.js';
  $: view = $page.url.searchParams.get('tab') || 'system';
  $: locale = $settings.locale === 'en' ? 'en' : 'ru';
</script>
<svelte:head><title>RouterForge — {t(locale, 'nav.monitoring')}</title></svelte:head>
<details class="mon-core-details"><summary>{locale==='ru'?'Диагностика Core':'Core diagnostics'}</summary><FoundationLocalMetrics {locale} /></details>
<ModuleFrame moduleId="monitoring" {view} />
<style>.mon-core-details{margin-bottom:8px;color:var(--rf-muted);font-size:12px}.mon-core-details summary{cursor:pointer;padding:5px 0}.mon-core-details[open] summary{margin-bottom:6px}</style>
