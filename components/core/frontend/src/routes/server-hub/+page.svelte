<script>
  import ModuleFrontendHost from '$lib/components/ModuleFrontendHost.svelte';
  import ServerManagerLegacy from './ServerManagerLegacy.svelte';
  let moduleFailed = false;
</script>

<svelte:head><title>RouterForge Server</title></svelte:head>

{#if moduleFailed}
  <ServerManagerLegacy />
{:else}
  <ModuleFrontendHost
    moduleId="server-manager"
    loading="Загрузка управления серверами…"
    unavailable="Интерфейс Server Manager недоступен. Обновите пакет Server Manager."
    bind:failed={moduleFailed}
  />
{/if}
