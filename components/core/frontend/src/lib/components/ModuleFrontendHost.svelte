<script>
  import { onMount } from 'svelte';

  export let moduleId;
  export let loading = 'Загрузка модуля…';
  export let unavailable = 'Интерфейс модуля недоступен.';
  export let failed = false;

  let host;
  let state = 'loading';
  let detail = '';
  let mounted;
  let styles = [];

  function moduleURL(path) {
    const url = new URL(path, window.location.origin);
    const prefix = `/api/modules/${encodeURIComponent(moduleId)}/ui/`;
    if (url.origin !== window.location.origin || !url.pathname.startsWith(prefix)) throw Error('MODULE_UI_SCOPE');
    return url;
  }

  async function load() {
    try {
      const indexURL = moduleURL(`/api/modules/${encodeURIComponent(moduleId)}/ui/index.html`);
      const response = await fetch(indexURL, { cache: 'no-store', credentials: 'same-origin' });
      if (!response.ok) throw Error(`MODULE_UI_${response.status}`);
      const html = await response.text();
      let modulePreload = '';
      for (const match of html.matchAll(/<link\b[^>]*>/gi)) {
        const tag = match[0];
        const rel = tag.match(/\brel=["']([^"']+)["']/i)?.[1]?.toLowerCase();
        const href = tag.match(/\bhref=["']([^"']+)["']/i)?.[1];
        if (rel === 'modulepreload' && href && !modulePreload) modulePreload = href;
        if (rel !== 'stylesheet' || !href) continue;
        const styleURL = moduleURL(new URL(href, indexURL).pathname);
        const link = document.createElement('link');
        link.rel = 'stylesheet';
        link.href = styleURL.href;
        link.dataset.routerforgeModule = moduleId;
        document.head.appendChild(link);
        styles.push(link);
      }
      const match = html.match(/<script[^>]+type=["']module["'][^>]+src=["']([^"']+)["'][^>]*>/i);
      const entryHref = modulePreload || match?.[1];
      if (!entryHref) throw Error('MODULE_UI_ENTRY_MISSING');
      const scriptURL = moduleURL(new URL(entryHref, indexURL).pathname);
      const entry = await import(/* @vite-ignore */ scriptURL.href);
      if (typeof entry.mountModule !== 'function') throw Error('MODULE_UI_MOUNT_MISSING');
      mounted = entry.mountModule(host);
      state = 'ready';
    } catch (error) {
      for (const link of styles) link.remove();
      styles = [];
      state = 'error';
      failed = true;
      detail = error?.message || 'MODULE_UI_UNAVAILABLE';
    }
  }

  onMount(() => {
    void load();
    return () => {
      mounted?.unmount?.();
      for (const link of styles) link.remove();
      styles = [];
    };
  });
</script>

{#if state === 'loading'}
  <section class="rf-module-loading" role="status" aria-live="polite" data-testid="module-ui-loading">{loading}</section>
{:else if state === 'error'}
  <section class="rf-module-unavailable" role="alert" data-testid="module-ui-error">
    <strong>{unavailable}</strong>
    <small>{detail}</small>
    <small data-testid="module-ui-fallback-status">Будет показан совместимый интерфейс Core. / The compatible Core interface will be shown.</small>
  </section>
{/if}
<div class="rf-module-host" bind:this={host} hidden={state !== 'ready'} data-testid="module-ui-host"></div>

<style>
  .rf-module-loading,.rf-module-unavailable{display:grid;gap:6px;margin:12px auto;padding:18px;max-width:760px;border:1px solid var(--rf-border,#29313a);border-radius:10px;background:var(--rf-surface,#12151a)}
  .rf-module-unavailable small{color:var(--rf-muted,#98a3b2)}
  .rf-module-host{min-width:0}
</style>
