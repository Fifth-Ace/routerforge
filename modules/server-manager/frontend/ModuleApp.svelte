<script>
  import { onMount } from 'svelte';
  import ServerHub from './ServerManager.svelte';
  import { settings } from '$lib/stores/settings.js';
  import { refreshAuth } from '$lib/stores/auth.js';

  let locale = 'ru';
  let ready = false;
  $: locale = $settings.locale === 'en' ? 'en' : 'ru';
  const tr = (ru, en) => locale === 'en' ? en : ru;

  function toggleLocale() {
    settings.update((value) => ({ ...value, locale: locale === 'ru' ? 'en' : 'ru' }));
  }

  // The standalone IPK bundle has its own compiled copy of the shared stores.
  // Hydrate the existing panel session before Server Manager evaluates the
  // protected credential and management capabilities.
  onMount(() => {
    let active = true;
    refreshAuth().catch(() => {}).finally(() => { if (active) ready = true; });
    return () => { active = false; };
  });
</script>

<svelte:head>
  <title>{locale === 'ru' ? 'RouterForge · Управление серверами' : 'RouterForge · Server Manager'}</title>
</svelte:head>

<div class="rf-module-shell" data-module="server-manager" data-ready={ready} data-testid="module-ui-loaded" data-ui-source="server-manager-ipk">
  <header class="rf-module-header">
    <a class="rf-module-brand" href="/" aria-label="RouterForge">RouterForge</a>
    <span class="rf-module-title">{tr('Управление серверами', 'Server Manager')}</span>
    <div class="rf-module-actions">
      <button type="button" class="rf-module-locale" onclick={toggleLocale}>{locale === 'ru' ? 'EN' : 'RU'}</button>
      <a class="rf-module-back" href="/integrations">{tr('Интеграции', 'Integrations')}</a>
    </div>
  </header>
  <main class="rf-module-content">
    <ServerHub />
  </main>
</div>
