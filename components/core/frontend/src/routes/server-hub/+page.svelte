<script>
  import ModuleFrontendHost from '$lib/components/ModuleFrontendHost.svelte';
  import ServerManagerLegacy from './ServerManagerLegacy.svelte';
  let moduleFailed = false;
</script>

<svelte:head><title>RouterForge Server</title></svelte:head>

<ModuleFrontendHost
  moduleId="server-manager"
  loading="Загрузка управления серверами…"
  unavailable="Интерфейс Server Manager недоступен. Обновите пакет Server Manager."
  bind:failed={moduleFailed}
/>
{#if moduleFailed}
  <section class="rf-module-fallback" role="region" aria-label="Server Manager fallback" data-testid="module-ui-fallback">
    <strong>Совместимый интерфейс Core / Compatible Core interface</strong>
    <small>Standalone bundle Server Manager не загрузился; показан диагностируемый fallback. / The standalone Server Manager bundle failed to load; a diagnostic fallback is shown.</small>
  </section>
  <ServerManagerLegacy />
{/if}

<style>
  .rf-module-fallback{display:grid;gap:4px;margin:12px auto;padding:10px 14px;max-width:760px;border:1px solid color-mix(in srgb,#c88a24 55%,var(--rf-border,#29313a));border-radius:8px;background:color-mix(in srgb,#c88a24 9%,transparent);font-size:.9rem}
  .rf-module-fallback small{color:var(--rf-muted,#98a3b2)}
</style>
