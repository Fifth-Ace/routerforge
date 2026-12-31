<script>
  import { onMount } from 'svelte';
  import ServerHub from './ServerManager.svelte';
  import { refreshAuth } from '$lib/stores/auth.js';

  let ready = false;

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
  <title>RouterForge · Server Manager</title>
</svelte:head>

<div class="rf-module-root" data-module="server-manager" data-ready={ready} data-testid="module-ui-loaded" data-ui-source="server-manager-ipk">
  <ServerHub />
</div>
