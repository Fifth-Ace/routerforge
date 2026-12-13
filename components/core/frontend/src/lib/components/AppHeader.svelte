<script>
  import { page } from '$app/stores';
  import TransactionPlanner from '$lib/components/TransactionPlanner.svelte';
  import LiveService from '$lib/components/LiveService.svelte';
  import { snapshot, streamMode } from '$lib/stores/snapshot.js';
  import { adminSummary, adminOnline } from '$lib/stores/admin.js';
  import { systemModuleSummary, systemModuleOnline } from '$lib/stores/systemModule.js';
  import { catalog, catalogOnline } from '$lib/stores/catalog.js';
  import { authState, logoutAuth } from '$lib/stores/auth.js';
  import { settings } from '$lib/stores/settings.js';
  import { moduleDisplayName } from '$lib/app-center-i18n.js';
  import { t } from '$lib/i18n/index.js';
  import { integrationHubAvailable } from '$lib/integrations.js';

  $: locale = $settings.locale || 'ru';
  $: modules = $catalog.modules || [];
  $: integrations = $catalog.integrations || [];
  $: showIntegrationHub = integrationHubAvailable(modules, integrations);
  $: telemetryInstalled = modules.some((item) =>
    ['system', 'thermal', 'storage', 'network'].includes(item.id) && item.installed
  );
  $: dynamicModuleItems = modules
    .filter((item) => item.installed && item.presentation?.navigation?.href)
    .map((item) => ({
      href: item.presentation.navigation.href,
      label: moduleDisplayName({...item,name:item.presentation.navigation.label || item.name},locale),
      order: Number(item.presentation.navigation.order || 50)
    }))
    .sort((a, b) => a.order - b.order);

  let menuNode;
  let compactNavigation = true;
  $: items = [
    { href: '/', labelKey: 'nav.home', order: 10 },
    ...(telemetryInstalled ? [{ href: '/monitoring', label: moduleDisplayName({kind:'module',id:'monitoring'},locale), order: 20 }] : []),
    ...dynamicModuleItems,
    ...(showIntegrationHub ? [{ href: '/integrations', labelKey: 'integrationsUi.title', order: 60 }] : []),
    { href: '/policy-objects', label: 'Policy objects', order: 75 },
    { href: '/apps', labelKey: 'nav.marketplace', order: 80 },
    { href: '/settings', labelKey: 'nav.settings', order: 90 }
  ].sort((a, b) => a.order - b.order).filter((item,index,all)=>all.findIndex(other=>other.href===item.href)===index);

  $: s = $snapshot || {};
  $: coreModule = modules.find((item) => item.id === 'routerforge-core');
  $: coreVersion = String(coreModule?.version || s.version || '').trim();
  $: current = $page.url;
  $: activeItem = items.find(item=>active(item.href,current));
  $: if (current && menuNode) closeMenu();
  $: hostTelemetry = $adminOnline ? $adminSummary : $systemModuleOnline ? $systemModuleSummary : null;
  $: dnsInstalled = modules.some((item) => item.id === 'dns' && item.installed);
  $: primaryActiveDown = Number(s.primary_active_down ?? s.active_down ?? 0);
  $: primaryActiveDegraded = Number(s.primary_active_degraded ?? s.active_degraded ?? 0);
  $: primaryQualityBad = Number(s.primary_active_quality_bad ?? s.active_quality_bad ?? 0);
  $: primaryQualityWarn = Number(s.primary_active_quality_warn ?? s.active_quality_warn ?? 0);
  $: dnsState =
    s.capture_error ? 'ERROR'
      : primaryActiveDown ? 'DOWN'
      : (primaryActiveDegraded || primaryQualityBad || primaryQualityWarn) ? 'DEGRADED'
      : 'OK';
  $: state = dnsInstalled ? dnsState : 'OK';
  $: stateClass = state === 'OK' ? 'good' : state === 'DEGRADED' ? 'warn' : 'error';

  function active(href, url) {
    const target = new URL(href, url);
    if (target.pathname === '/') return url.pathname === '/';
    if (target.pathname === '/integrations' && !target.search && url.pathname === '/server-hub') return true;
    if (!(url.pathname === target.pathname || url.pathname.startsWith(`${target.pathname}/`))) return false;
    return [...target.searchParams].every(([key,value])=>url.searchParams.get(key)===value);
  }

  function navLabel(item, language) {
    if (!item) return '';
    if (item.href === '/policy-objects') return language === 'en' ? 'Policies' : 'Политики';
    if (item.href === '/apps') return language === 'en' ? 'Apps' : 'Приложения';
    return item.labelKey ? t(language, item.labelKey) : item.label;
  }

  // Measure the full tab row even when it is hidden. Observe both the space
  // available and its content so translations, installed modules and status
  // changes can switch layouts without reserving room for a duplicate menu.
  function fitNavigation(node) {
    const nav = node.querySelector('.main-nav');
    const liveSlot = node.querySelector('.live-service-slot');
    const measure = () => {
      const compact = nav.getBoundingClientRect().width + (liveSlot?.getBoundingClientRect().width || 0) + 6 > node.clientWidth;
      if (compact !== compactNavigation) {
        compactNavigation = compact;
        if (!compact) closeMenu();
      }
    };
    const observer = new ResizeObserver(measure);
    observer.observe(node);
    observer.observe(nav);
    if (liveSlot) observer.observe(liveSlot);
    measure();
    return { destroy: () => observer.disconnect() };
  }

  function closeMenu() {
    if (menuNode?.open) menuNode.open = false;
  }
  function closeOutside(event) {
    if (menuNode?.open && !menuNode.contains(event.target)) closeMenu();
  }
  function closeOnEscape(event) {
    if (menuNode?.open && event.key === 'Escape') {
      event.preventDefault();
      closeMenu();
      menuNode.querySelector('summary')?.focus();
    }
  }

  function setLocale(value) {
    settings.update((currentSettings) => ({ ...currentSettings, locale: value }));
  }

  async function logout() {
    await logoutAuth();
  }
</script>

<svelte:window onpointerdown={closeOutside} onkeydowncapture={closeOnEscape} />

<header class="app-header">
  <div class="header-inner">
    <a class="brand" href="/" aria-label="RouterForge">
      <img class="routerforge-header-mark" src="/routerforge-mark.png" alt="" aria-hidden="true"/>
      <span class="brand-copy">
        <strong>RouterForge</strong>
        <span>{t(locale, 'shell.routerConsole')}</span>
      </span>
      <span class="version-badge">v{coreVersion || '…'}</span>
    </a>

    <div class="header-navigation" class:compact={compactNavigation} use:fitNavigation>
      <nav class="main-nav" aria-label={locale==='ru'?'Основная навигация':'Main navigation'} data-sveltekit-preload-code="eager" data-sveltekit-preload-data="hover">
        {#each items as item (item.href)}
          <a class:active={active(item.href,current)} class="nav-link" href={item.href} aria-current={active(item.href,current)?'page':undefined}>{navLabel(item,locale)}</a>
        {/each}
      </nav>
      <span class="compact-current">{navLabel(activeItem,locale)}</span>
      <details class="header-menu" bind:this={menuNode}>
        <summary class="button" aria-label={locale==='ru'?'Все разделы':'All sections'}><span aria-hidden="true">☰</span> {locale==='ru'?'Меню':'Menu'}</summary>
        <div class="header-menu-panel">
          <nav aria-label={locale==='ru'?'Все разделы':'All sections'}>
            {#each items as item (item.href)}
              <a class="nav-link" class:active={active(item.href,current)} href={item.href} aria-current={active(item.href,current)?'page':undefined} onclick={closeMenu}>{navLabel(item,locale)}</a>
            {/each}
          </nav>
          <div class="header-menu-tools">
            <div class="rf-language-switch" aria-label={t(locale,'common.language')}>
              <button type="button" class:active={locale==='ru'} aria-pressed={locale==='ru'} onclick={()=>setLocale('ru')}>RU</button><span>/</span><button type="button" class:active={locale==='en'} aria-pressed={locale==='en'} onclick={()=>setLocale('en')}>EN</button>
            </div>
            {#if $authState.required}<button class="button" type="button" onclick={()=>{closeMenu();void logout();}}>{t(locale,'nav.logout')}</button>{/if}
          </div>
        </div>
      </details>
      <div class="live-service-slot"><LiveService {locale} /></div>
    </div>

    <div class="header-status mono">
      <TransactionPlanner {locale} />
      <div class="rf-language-switch" aria-label={t(locale, 'common.language')}>
        <button type="button" class:active={locale === 'ru'} aria-pressed={locale === 'ru'} onclick={() => setLocale('ru')}>RU</button>
        <span>/</span>
        <button type="button" class:active={locale === 'en'} aria-pressed={locale === 'en'} onclick={() => setLocale('en')}>EN</button>
      </div>
      <span class="header-separator"></span>
      {#if hostTelemetry}
        <span class="header-meta"><i>{t(locale, 'shell.host')}:</i><b>{hostTelemetry.hostname || '—'}</b></span>
        <span class="header-separator"></span>
      {/if}
      {#if $authState.required}
        <span class="header-auth"><i>{t(locale, 'auth.user')}:</i><b>{$authState.user || 'root'}</b><button type="button" onclick={logout}>{t(locale, 'nav.logout')}</button></span>
        <span class="header-separator"></span>
      {/if}
      <span class="stream-label">{$streamMode.toUpperCase()}</span>
      <span class="core-state {stateClass}">
        <span class="status-dot {stateClass}"></span>
        {moduleDisplayName({id:'routerforge-core',kind:'module'},locale)}: {$catalogOnline ? t(locale, 'common.online') : t(locale, 'common.offline')}
      </span>
    </div>
  </div>
</header>

<style>
  .header-navigation {position:relative;display:flex;align-items:center;gap:6px;min-width:0;height:100%;justify-content:flex-start;}
  .header-navigation.compact {justify-content:flex-end;}
  .live-service-slot {display:flex;align-items:center;flex:none;margin-left:auto;}
  .header-navigation .main-nav {flex:none;width:max-content;max-width:none;min-width:0;white-space:nowrap;overflow:visible;}
  .header-navigation.compact .main-nav {position:absolute;top:0;right:0;visibility:hidden;pointer-events:none;}
  .header-navigation .main-nav .nav-link {flex:none;white-space:nowrap;}
  .compact-current {display:none;min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;color:var(--rf-muted,var(--muted));}
  .header-menu {display:none;position:relative;flex:none;}
  .header-navigation.compact .header-menu {display:block;}
  .header-navigation.compact .compact-current {display:block;}
  .header-menu summary {list-style:none;white-space:nowrap;cursor:pointer;}
  .header-menu summary::-webkit-details-marker {display:none;}
  .header-menu-panel {position:absolute;top:calc(100% + 8px);right:0;z-index:110;width:min(290px,calc(100vw - 24px));max-height:calc(100dvh - var(--header-height) - 16px);overflow:auto;padding:6px;border:1px solid var(--rf-border,var(--border));border-radius:8px;background:var(--rf-surface,var(--surface));box-shadow:0 12px 30px #0005;}
  .header-navigation.compact .live-service-slot {margin-left:0;}
  .header-navigation.compact .header-menu-panel {position:fixed;top:calc(var(--header-height) + 8px);right:12px;}
  .header-menu:not([open]) .header-menu-panel {display:none;}
  .header-menu-panel nav {display:grid;gap:3px;}
  .header-menu-panel .nav-link {display:flex;min-height:36px;white-space:normal;overflow-wrap:anywhere;}
  .header-menu-tools {display:flex;justify-content:space-between;align-items:center;gap:8px;padding:8px 6px 2px;border-top:1px solid var(--rf-border,var(--border));margin-top:5px;}
  /* Keep the brand and version, but reclaim the redundant subtitle on
     typical desktop widths so the full navigation has room to fit. */
  @media(max-width:2200px) { .brand-copy > span {display:none;} }
  @media(max-width:920px) {
    .header-inner {grid-template-columns:auto minmax(0,1fr);width:100%;}
  }
  @media(max-width:520px) { .header-navigation.compact .compact-current {display:none;} }

  .rf-language-switch {
    display: inline-flex;
    align-items: center;
    gap: .22rem;
    white-space: nowrap;
  }

  .rf-language-switch button {
    appearance: none;
    border: 0;
    background: transparent;
    color: var(--rf-muted, var(--muted));
    font: inherit;
    font-weight: 600;
    padding: .15rem .18rem;
    cursor: pointer;
  }

  .rf-language-switch button:hover,
  .rf-language-switch button.active {
    color: var(--rf-text, var(--text));
  }

  .rf-language-switch button.active {
    text-decoration: underline;
    text-decoration-color: var(--rf-accent, var(--accent));
    text-underline-offset: .25rem;
  }

  .rf-language-switch span {
    color: var(--rf-border-strong, var(--border));
  }
</style>
