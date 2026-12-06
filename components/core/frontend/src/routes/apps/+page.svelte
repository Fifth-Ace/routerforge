<script>
  import { onMount, onDestroy } from 'svelte';
  import { catalog, refreshCatalog, forceRefreshCatalog } from '$lib/stores/catalog.js';
  import { settings } from '$lib/stores/settings.js';
  import { authState } from '$lib/stores/auth.js';
  import {
    catalogAction, setCatalogChannel, getEntwarePackages,
    refreshEntwarePackages,
    getEntwarePackageDetail, preflightAppAction, startAppAction,
    getAppActions, getAppAction, getAppTransactionHistoryDetail, cancelAppAction, appActionEventsURL, probeCatalogWeb
  } from '$lib/api.js';
  import { stateInfo, catalogWebURL, catalogWebPort, catalogWebSecurityDecision, catalogWebResolvedURL, catalogWebProbeStatusAllowed, bytes } from '$lib/utils.js';
  import { appText as a } from '$lib/app-center-i18n.js';
  import { t } from '$lib/i18n/index.js';
  import InstallPlanner from '$lib/components/InstallPlanner.svelte';
  import CatalogIcon from '$lib/components/CatalogIcon.svelte';
  import { displayVersion, integrationDescription, reviewCatalogAction } from '$lib/app-center-ux.js';
  import { mergeOperationHistory, transactionHistoryDetail } from '$lib/unified-history.js';
  import { appUpdates, startOfficialUpdates, openUpdateProgress, refreshUpdateProgress } from '$lib/stores/app-updates.js';
  import { officialUpdateMode, transactionErrorText } from '$lib/transaction-preview.js';
  import RemoveConfirm from '$lib/components/RemoveConfirm.svelte';
  import ExternalWebWorkspace from '$lib/components/ExternalWebWorkspace.svelte';
  import SourceManager from '$lib/components/SourceManager.svelte';
  import ModuleLifecycleControls from '$lib/components/ModuleLifecycleControls.svelte';
  import { routerForgeServerPreview, routerForgeServerPreviewMatches } from '$lib/routerforge-server-preview.js';
  import {
    catalogCategoryKey,
    catalogCategoryLabel,
    buildCatalogCategoryOptions,
    buildCatalogDisplayRows
  } from '$lib/catalogPresentation.js';

  const acronyms = {
    'awg-manager':'AWG', nfqws2:'NQ2', nfqws:'NQ1', 'nfqws-web':'NQW', 'hydraroute-neo':'HRN',
    'routerforge-core':'RFC', 'routerforge-server':'RFS', dns:'DNS', admin:'ADM', monitoring:'MON', system:'SYS', thermal:'TMP', storage:'DSK', network:'NET',
    admin:'ADM', profiling:'PRF', xkeen:'XKN', 'xkeen-ui':'XUI', 'keen-pbr':'PBR', kvas:'KVS',
    'bypass-keenetic':'BYP', 'traffic-via-vpn':'VPN', 'adguardhome-keenetic':'AGH', skeen:'SKN',
    'chur-keenetic':'CHR', 'keenetic-sing-box-ui':'SBU', 'keenetic-entware-extras':'KEE'
  };

  let tab = 'routerforge';
  let viewMode = 'cards';
  let selectedUpdates = [];
  $: workerMode = officialUpdateMode($appUpdates.capability,releaseChannel,releaseTarget)==='worker';
  async function selectedOfficialUpdateMode(){
    const next=await refreshUpdateProgress();
    return officialUpdateMode(next,releaseChannel,releaseTarget);
  }
  $: updateBusy = Boolean($appUpdates.launching || $appUpdates.running);
  $: selectedOfficialUpdates = officialRouterForgeUpdates.filter(item => selectedUpdates.includes(item.id));
  let search = '';
  let categoryFilter = 'all';
  let sortMode = 'name';
  let groupMode = 'none';
  let plannerItem = null;
  let detailStartTab='about';
  function openDetails(item,tab='about'){detailStartTab=tab;plannerItem=item;}
  $: detailItem = plannerItem ? [...modules,...integrations].find(item=>item.id===plannerItem.id && item.kind===plannerItem.kind) || plannerItem : null;
  function detailAction(action) {
    const item=detailItem;
    if (!item || busyId || updateBusy || !canAction(item,action)) return;
    plannerItem=null;
    if(action==='remove') removeItem=item;
    else void runCatalogAction(item,action);
  }
  // Native details stays keyboard accessible; its panel is out of grid flow.
  function closeCardMenu(node) {
    const outside=(event)=>{if(node.open && !node.contains(event.target))node.open=false;};
    const key=(event)=>{if(node.open && event.key==='Escape'){node.open=false;node.querySelector('summary')?.focus();}};
    const selected=(event)=>{if(event.target.closest?.('button,a'))node.open=false;};
    const place=()=>{if(!node.open)return;const panel=node.querySelector('.rf-more-actions');if(!panel)return;node.classList.remove('rf-menu-up');const rect=panel.getBoundingClientRect();if(rect.bottom>window.innerHeight-8 && node.getBoundingClientRect().top>rect.height+8)node.classList.add('rf-menu-up');};
    document.addEventListener('pointerdown',outside);
    document.addEventListener('keydown',key);
    node.addEventListener('click',selected);
    node.addEventListener('toggle',place);
    return {destroy(){document.removeEventListener('pointerdown',outside);document.removeEventListener('keydown',key);node.removeEventListener('click',selected);node.removeEventListener('toggle',place);}};
  }
  let removeItem = null;
  let webWorkspace = null;
  let webProbeBusyId = '';
  let busyId = '';
  let busyAction = '';
  let actionNotice = null;
  let channelBusy = false;
  let checkingUpdates = false;
  let checkingAll = false;
  let bulkUpdating = false;
  let entwareLoading = false;
  let entwareRefreshing = false;
  let entwareState = 'all';
  let entwareData = { items:[], total:0, offset:0, limit:100, installed_count:0, upgradable_count:0, online:false };
  let activeJob = null;
  let actionLog = [];
  let actionHistory = [];
  let actionHistoryExpanded = false;
  let historyStateFilter = 'all';
  let historyOperationFilter = 'all';
  let historyTargetFilter = 'all';
  let historyVisibleLimit = 20;
  let selectedHistoryJob = null;
  let historyCopyDone = false;
  let actionEvents = null;
  let entwareDetail = null;
  let sourceManagerOpen = false;

  onMount(() => {
    try {
      const savedView = localStorage.getItem('routerforge:app-center-view');
      if (['cards','list'].includes(savedView)) viewMode = savedView;
      const savedSort = localStorage.getItem('routerforge:app-center-sort');
      const savedGroup = localStorage.getItem('routerforge:app-center-group-v2');
      if (['name','category','publisher','installed','updates'].includes(savedSort)) sortMode = savedSort;
      if (['category','state','publisher','none'].includes(savedGroup)) groupMode = savedGroup;
    } catch {}

    void refreshActionHistory();
    void openRequestedCatalogWeb();
    void refreshAppCenterOnEntry();
  });

  onDestroy(() => {
    actionEvents?.close();
  });

  $: locale = $settings.locale || 'ru';
  $: data = $catalog || { modules:[], integrations:[], read_only:true, package_management_enabled:false };
  $: packageMode = Boolean(data.package_management_enabled);
  $: releaseChannel = data.release?.channel || 'beta';
  $: releaseTarget = data.release?.target || '—';
  $: modules = data.modules || [];
  $: serverModuleRegistered = modules.some(item => item.id === 'server-manager');
  $: integrations = data.integrations || [];
  $: routerForgeUpdates = modules.filter(hasCatalogUpdate);
  $: officialRouterForgeUpdates = routerForgeUpdates.filter(isOfficialRouterForgeUpdate);
  $: integrationUpdates = integrations.filter(hasCatalogUpdate);
  $: installedCatalog = [...modules, ...integrations].filter((item) => item.installed);
  $: updateCatalog = [...routerForgeUpdates, ...integrationUpdates];
  $: unifiedHistory = mergeOperationHistory(actionHistory,$appUpdates.snapshot,locale);
  $: historyTargets = [...new Set(unifiedHistory.map((job) => String(job?.target || '').trim()).filter(Boolean))].sort();
  $: filteredActionHistory = unifiedHistory.filter((job) =>
    (historyStateFilter === 'all' || String(job?.state || '') === historyStateFilter)
    && (historyTargetFilter === 'all' || String(job?.target || '') === historyTargetFilter)
    && (historyOperationFilter === 'all' || (historyOperationFilter === 'other' ? !['update','install','remove'].includes(job.action) : job.action === historyOperationFilter))
  );
  $: actionHistoryGroups = buildActionHistoryGroups(filteredActionHistory);
  $: visibleActionHistoryGroups = actionHistoryGroups.slice(0, historyVisibleLimit);

  $: catalogBaseItems = tab === 'routerforge' ? modules
    : tab === 'integrations' ? integrations
    : tab === 'installed' ? installedCatalog
    : tab === 'updates' ? updateCatalog
    : [];
  $: catalogSearchItems = filterCatalog(catalogBaseItems, search);
  $: categoryOptions = buildCategoryOptions(catalogSearchItems, locale);
  $: catalogItems = filterCatalogCategory(catalogSearchItems, categoryFilter);
  $: effectiveGroupMode = tab === 'routerforge' ? 'none' : groupMode;
  $: effectiveSortMode = tab === 'routerforge' ? 'source' : sortMode;
  $: catalogDisplayRows = buildCatalogDisplayRows(catalogItems, effectiveGroupMode, effectiveSortMode, locale);

  $: sectionTitle = tab === 'routerforge' ? a(locale,'tabs.routerforge')
    : tab === 'integrations' ? a(locale,'tabs.integrations')
    : tab === 'installed' ? a(locale,'tabs.installed')
    : tab === 'updates' ? a(locale,'tabs.updates')
    : a(locale,'tabs.entware');

  $: sectionSubtitle = tab === 'routerforge' ? a(locale,'routerforgeSubtitle')
    : tab === 'integrations' ? a(locale,'integrationsSubtitle')
    : tab === 'installed' ? a(locale,'installedSubtitle')
    : tab === 'updates' ? a(locale,'updatesSubtitle')
    : a(locale,'entwareSubtitle');

  $: tabs = [
    ['routerforge', a(locale,'tabs.routerforge'), modules.length],
    ['integrations', a(locale,'tabs.integrations'), integrations.length],
    ['entware', a(locale,'tabs.entware'), entwareData.total || ''],
    ['installed', a(locale,'tabs.installed'), ''],
    ['updates', a(locale,'tabs.updates'), updateCatalog.length + Number(entwareData.upgradable_count || 0)]
  ];

  async function openRequestedCatalogWeb() {
    const params = new URLSearchParams(window.location.search);
    const requestedTab = String(params.get('tab') || '').trim();

    if (['routerforge','integrations','entware','installed','updates'].includes(requestedTab)) {
      setTab(requestedTab);
    }

    const requestedID = String(params.get('open') || '').trim();
    if (!requestedID) return;

    params.delete('open');
    const query = params.toString();
    window.history.replaceState(
      window.history.state,
      '',
      `${window.location.pathname}${query ? `?${query}` : ''}${window.location.hash}`
    );

    let current = $catalog || { modules:[], integrations:[] };
    let item = [...(current.modules || []), ...(current.integrations || [])]
      .find((candidate) => candidate.id === requestedID);

    if (!item) {
      current = await refreshCatalog() || { modules:[], integrations:[] };
      item = [...(current.modules || []), ...(current.integrations || [])]
        .find((candidate) => candidate.id === requestedID);
    }

    if (!item || !item.installed || !catalogWebURL(item)) {
      actionNotice = {
        cls:'warn',
        text: a(locale,'msgIntegrationNotReady')
      };
      return;
    }

    await openEmbeddedWeb(item);
  }

  function hasCatalogUpdate(item) {
    return Boolean(item?.installed && item?.update_available && item?.actions?.update);
  }
  function isOfficialRouterForgeUpdate(item) {
    return Boolean(
      hasCatalogUpdate(item)
      && (item?.id === 'routerforge-core' || item?.publisher?.id === 'routerforge' || item?.source === 'routerforge-official')
    );
  }

  function filterCatalog(items, query) {
    const q = String(query || '').trim().toLowerCase();
    if (!q) return items;
    return items.filter((item) =>
      `${item.name} ${item.category || ''} ${catalogCategoryLabel(item, locale)} ${item.description || ''} ${item.version || ''} ${item.available_version || ''} ${(item.detection?.packages || []).join(' ')} ${(item.capabilities || []).join(' ')} ${item.publisher?.name || ''}`
        .toLowerCase().includes(q)
    );
  }

  function catalogCategory(item) {
    return catalogCategoryLabel(item, locale);
  }

  function buildCategoryOptions(items, currentLocale) {
    return buildCatalogCategoryOptions(items, currentLocale);
  }

  function filterCatalogCategory(items, category) {
    if (!category || category === 'all') return items;
    return (items || []).filter((item) => catalogCategoryKey(item) === category);
  }

  function catalogVersionText(item, currentLocale) {
    const installed = String(item?.version || '').trim();
    const available = String(item?.release?.version || item?.available_version || '').trim();
    if (item?.update_available && installed && available && installed !== available) {
      return `${displayVersion(installed)} → ${displayVersion(available)}`;
    }
    if (installed) return displayVersion(installed);
    if (available) return `${currentLocale === 'ru' ? 'доступно' : 'available'} ${displayVersion(available)}`;
    return currentLocale === 'ru' ? 'версия —' : 'version —';
  }

  function cardTitle(item) {
    const names={'routerforge-core':'Core','routerforge-admin':'Control','routerforge-monitoring':'Monitoring','routerforge-dns':'DNS','routerforge-dns-router':'DNS Router','routerforge-network-tools':'Network Tools','routerforge-nfqws-manager':'NFQWS Manager','routerforge-antiscan-manager':'Antiscan Manager','routerforge-crowdsec-manager':'CrowdSec Manager','routerforge-port-access-manager':'Port Access Manager','routerforge-profiling':'Profiling'};
    if (item.id==='routerforge-core') return 'Core';
    return names[item.release?.package] || item.name;
  }
  function acronym(item) {
    const icons={'routerforge-nfqws-manager':'NFQ','routerforge-antiscan-manager':'ANT','routerforge-port-access-manager':'PAM','routerforge-crowdsec-manager':'CRW','routerforge-dns-router':'DR','routerforge-network-tools':'NET'};
    return icons[item.release?.package] || acronyms[item.id] || String(item.name || 'APP').replace(/[^A-Za-z0-9]/g,'').slice(0,3).toUpperCase() || 'APP';
  }

  function packageText(item) {
    const packages = item.install?.packages || item.detection?.packages || [];
    return packages.length ? packages.join(', ') : item.id === 'routerforge-core' ? 'routerforge-core' : '—';
  }

  function compatibilityText(item) {
    const hints = item.compatibility?.hints || [];
    if (item.compatibility?.status === 'built-in') return a(locale,'msgBuiltIn');
    return hints.length ? hints.join(' · ') : (item.compatibility?.status || '—');
  }

  function descriptionText(item, language=locale) {
    if (item?.kind === 'module') {
      const key = `moduleDescriptions.${item.id}`;
      const translated = a(language, key);
      if (translated !== key) return translated;
    }
    return integrationDescription(item, language);
  }

  function hasServiceContract(item) {
    if (item?.id === 'routerforge-core') return true;
    return Boolean(item?.service) || Boolean(item?.detection?.services?.length);
  }

  function serviceStatusText(item) {
    if (item?.id === 'routerforge-core') return a(locale,'coreService');
    if (item?.disabled) return a(locale,'msgServiceDisabled');
    return item?.service_running ? a(locale,'running') : a(locale,'stopped');
  }

  function coreRestartTransportError(error) {
    if (error?.code === 'EMPTY_JSON_RESPONSE' || error?.code === 'INVALID_JSON_RESPONSE') return true;
    if (error?.payload) return false;
    const message = String(error?.message || '').toLowerCase();
    return message.includes('failed to fetch')
      || message.includes('networkerror')
      || message.includes('network request failed')
      || message.includes('load failed')
      || message.includes('empty response')
      || message.includes('invalid json')
      || message.includes('unexpected end of json input');
  }

  async function waitForCoreRecovery(targetVersion, timeoutMs = 45000) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      try {
        const refreshed = await refreshCatalog();
        const core = (refreshed?.modules || []).find((candidate) => candidate.id === 'routerforge-core');
        if (core?.installed && (!targetVersion || String(core.version || '') === String(targetVersion))) {
          return core;
        }
      } catch {
        // Core may disappear briefly while its package restarts the service.
      }
      await new Promise((resolve) => setTimeout(resolve, 750));
    }
    return null;
  }

  function jobStateLabel(state) {
    const value = String(state || 'queued').toLowerCase();
    const keys = {
      queued:'jobQueued',
      running:'jobRunning',
      succeeded:'jobSucceeded',
      failed:'jobFailed',
      cancelled:'jobCancelled'
    };
    return a(locale, keys[value] || 'jobQueued');
  }

  function actionVerb(job) {
    const value = String(job?.action || '').toLowerCase();
    return value === 'install' ? a(locale,'msgVerbInstall') : value === 'remove' ? a(locale,'msgVerbRemove') : value === 'update' ? a(locale,'msgVerbUpdate') : (value || a(locale,'msgVerbAction'));
  }

  function historyDuration(job) {
    if (job?.transaction_id && (!job.started_at || !job.completed_at)) return '—';
    const direct = Number(job?.duration_ms || 0);
    let ms = direct;
    if (!(ms > 0)) {
      const start = Date.parse(job?.started_at || '');
      const end = Date.parse(job?.completed_at || '');
      if (Number.isFinite(start) && Number.isFinite(end) && end >= start) ms = end - start;
    }
    if (!(ms >= 0)) return '—';
    if (ms < 1000) return `${Math.round(ms)} ms`;
    const seconds = ms / 1000;
    if (seconds < 60) return `${seconds.toFixed(seconds < 10 ? 1 : 0)} s`;
    const minutes = Math.floor(seconds / 60);
    const rest = Math.round(seconds % 60);
    return `${minutes}m ${rest}s`;
  }

  function historyVersion(job) {
    return String(job?.target_version || '').trim();
  }

  function historyChannel(job) {
    const direct = String(job?.channel || '').trim().toLowerCase();
    if (direct) return direct;
    const version = historyVersion(job).toLowerCase();
    if (!version) return '';
    if (version.includes('dev') || version.includes('alpha')) return 'dev';
    if (version.includes('beta') || version.includes('rc')) return 'beta';
    return 'stable';
  }

  function historySummary(job) {
    const version = historyVersion(job);
    const channel = historyChannel(job);
    const parts = [actionVerb(job)];
    if (version) parts.push(displayVersion(version));
    if (job?.transaction_id) parts.push(`${job.package_count} ${locale==='ru'?'компонентов':'components'}`);
    if (channel) parts.push(channel.toUpperCase());
    return parts.join(' · ');
  }

  function buildActionHistoryGroups(items) {
    const result = [];
    const batches = new Map();
    for (const job of items || []) {
      const batchID = String(job?.batch_id || '').trim();
      if (!batchID) {
        result.push({ id:`job:${job.id}`, batch:false, jobs:[job], started:actionHistoryTimestamp(job) });
        continue;
      }
      let group = batches.get(batchID);
      if (!group) {
        group = { id:`batch:${batchID}`, batch:true, batch_id:batchID, jobs:[], started:actionHistoryTimestamp(job) };
        batches.set(batchID, group);
        result.push(group);
      }
      group.jobs.push(job);
      group.started = Math.max(group.started, actionHistoryTimestamp(job));
    }
    result.sort((left, right) => right.started - left.started);
    return result;
  }

  function historyGroupState(group) {
    const states = (group?.jobs || []).map((job) => String(job?.state || ''));
    if (states.includes('failed')) return 'failed';
    if (states.includes('running') || states.includes('queued')) return 'running';
    if (states.includes('cancelled')) return 'cancelled';
    return 'succeeded';
  }

  function historyGroupChannel(group) {
    const channels = [...new Set((group?.jobs || []).map(historyChannel).filter(Boolean))];
    return channels.length === 1 ? channels[0] : '';
  }

  async function openHistoryJob(job) {
    const pending = { ...job, history_loading: true };
    selectedHistoryJob = pending;
    historyCopyDone = false;
    try {
      const detail = job.transaction_id ? transactionHistoryDetail(job,await getAppTransactionHistoryDetail(job.transaction_id)) : await getAppAction(job.id);
      if (selectedHistoryJob === pending) selectedHistoryJob = detail;
    } catch {
      if (selectedHistoryJob === pending) selectedHistoryJob = { ...job, history_unavailable: true };
    }
  }

  function historyLogText(job) {
    const lines = [...(job?.lines || [])];
    const error = String(job?.error || '').trim();
    if (error) lines.unshift(`[ERROR] ${error}`, '');
    return lines.join('\n');
  }

  async function copyHistoryLog() {
    const text = historyLogText(selectedHistoryJob);
    if (!text) return;
    try {
      await navigator.clipboard.writeText(text);
      historyCopyDone = true;
      setTimeout(() => historyCopyDone = false, 1500);
    } catch {
      historyCopyDone = false;
    }
  }

  function adoptActiveConflict(error) {
    const job = error?.payload?.active;
    if (!job?.id) return false;
    actionHistoryExpanded = true;
    watchActionJob(job, job.target || 'app-center');
    actionNotice = {
      cls:'warn',
      text: a(locale,'msgAlreadyRunning',{target:job.target || job.kind,action:actionVerb(job)})
    };
    return true;
  }
  function moduleURL(item) {
    if (item.id === 'server-manager') return '/server-hub';
    if (item.id === 'admin') return '/manage';
    if (item.id === 'dns') return '/dns';
    if (item.id === 'monitoring') return '/monitoring';
    if (['system','thermal','storage','network'].includes(item.id)) return `/monitoring?tab=${encodeURIComponent(item.id)}`;
    return '';
  }

  function officialRouterForgeLifecycleAction(item, action) {
    const plan = action === 'install' ? item?.install : action === 'update' ? item?.update : null;
    const official = item?.id === 'routerforge-core'
      || (String(item?.publisher?.id || '').toLowerCase() === 'routerforge'
        && String(item?.trust?.status || '').toLowerCase() === 'official');
    return Boolean(official && plan?.method === 'routerforge-release' && item?.release?.version);
  }

  function canAction(item, action) {
    return Boolean(item.actions?.[action])
      && (action === 'remove' || packageMode || officialRouterForgeLifecycleAction(item, action));
  }

  function webSecurityDecision(item) {
    return catalogWebSecurityDecision(item, $authState);
  }

  function showWebSecurityNotice(item) {
    const decision = webSecurityDecision(item);
    const text = decision.reason === 'session-cookie-cross-port'
      ? (a(locale,'msgWebCookieBlocked'))
      : decision.reason === 'mixed-content'
        ? (a(locale,'msgWebMixedContent'))
        : (a(locale,'msgWebUnavailable'));

    actionNotice = { cls:'warn', text };
  }

  async function openEmbeddedWeb(item) {
    const decision = webSecurityDecision(item);
    if (!decision.embedAllowed) {
      showWebSecurityNotice(item);
      return;
    }

    webProbeBusyId = item.id;
    try {
      const probe = await probeCatalogWeb(item.id);
      const safe = probe?.reachable === true
        && catalogWebProbeStatusAllowed(item, probe)
        && probe?.redirect === false
        && ['embedded-supported', 'probe-required'].includes(probe?.mode)
        && probe?.embed === true
        && probe?.frame_header_policy === 'no-blocking-header-detected';

      const frameBlocked = probe?.reachable === true
        && probe?.frame_header_policy === 'blocked';

      if (frameBlocked) {
        actionNotice = {
          cls:'warn',
          text: a(locale,'msgWebFrameBlocked')
        };
        return;
      }

      if (!safe) {
        actionNotice = {
          cls:'warn',
          text: a(locale,'msgWebProbeUnsafe')
        };
        return;
      }

      const resolvedURL = catalogWebResolvedURL(item, probe, $authState);
      if (!resolvedURL) {
        actionNotice = {
          cls:'warn',
          text: a(locale,'msgWebListenerMissing')
        };
        return;
      }

      webWorkspace = { item, url:resolvedURL, probe };
    } catch (error) {
      actionNotice = {
        cls:'warn',
        text:error?.payload?.error || error?.message || 'web probe failed'
      };
    } finally {
      webProbeBusyId = '';
    }
  }

  function trustLabel(item) {
    if (item?.kind === 'integration' && !item?.manifest_id) {
      return a(locale,'msgNoManifest');
    }
    const value = String(item.trust?.status || 'unverified').toLowerCase();
    const labels = { official:a(locale,'msgTrustOfficial'), verified:a(locale,'msgTrustVerified'), changed:a(locale,'msgTrustChanged'), blocked:a(locale,'msgTrustBlocked'), deprecated:a(locale,'msgTrustDeprecated'), unverified:a(locale,'msgTrustUnverified') };
    return labels[value] || labels.unverified;
  }

  function trustClass(item) {
    const value = String(item.trust?.status || '').toLowerCase();
    if (value === 'official') return 'official';
    if (value === 'verified') return 'verified';
    if (value === 'changed') return 'warn';
    if (value === 'blocked') return 'error';
    return 'neutral';
  }

  function catalogWarning(item) {
    const status = String(item?.trust?.status || 'unverified').toLowerCase();
    if (item?.kind === 'integration' && (!item?.manifest_id || status === 'unverified')) {
      return a(locale,'msgManifestWarning');
    }
    if (item?.builtin) return '';
    const hasAction = Boolean(item?.actions?.install || item?.actions?.update || item?.actions?.remove);
    return hasAction ? '' : (item?.actions?.reason || '');
  }

  function entwareMode() {
    if (tab === 'installed') return 'installed';
    if (tab === 'updates') return 'upgradable';
    return entwareState === 'all' ? '' : entwareState;
  }

  function actionHistoryTimestamp(job) {
    const value = Date.parse(job?.started_at || job?.recorded_at || '');
    return Number.isFinite(value) ? value : 0;
  }

  function formatActionHistoryTime(value) {
    const date = new Date(value || '');
    if (Number.isNaN(date.getTime())) return '—';
    return new Intl.DateTimeFormat(locale === 'en' ? 'en-GB' : 'ru-RU', {
      dateStyle:'short',
      timeStyle:'medium'
    }).format(date);
  }

  async function refreshActionHistory() {
    try {
      const result = await getAppActions();
      const items = Array.isArray(result?.items) ? result.items : [];
      actionHistory = [...items].sort((left, right) =>
        actionHistoryTimestamp(right) - actionHistoryTimestamp(left)
        || String(right?.id || '').localeCompare(String(left?.id || ''))
      );
      const running = actionHistory.find((job) => !['succeeded','failed','cancelled'].includes(String(job?.state || '')));
      if (running && (!activeJob || ['succeeded','failed','cancelled'].includes(String(activeJob?.state || '')))) {
        activeJob = running;
        actionLog = running.lines || [];
      }
    } catch {
      actionHistory = [];
    }
  }

  function jobStateClass(state) {
    if (state === 'succeeded') return 'good';
    if (state === 'failed') return 'error';
    if (state === 'cancelled') return 'warn';
    return 'info';
  }

  async function refreshAfterPackageAction() {
    try {
      const result = await forceRefreshCatalog();
      const nextCatalog = result?.catalog || null;
      const remote = Boolean(nextCatalog?.registry?.online && String(nextCatalog?.registry?.source || '').toLowerCase() === 'remote');
      return { catalog:nextCatalog, remote };
    } catch {
      const fallback = await refreshCatalog();
      return { catalog:fallback, remote:false };
    }
  }

  function registryFallbackText() {
    return a(locale,'msgRegistryCache');
  }

  async function finishWatchedAction(state, error = '') {
    if (!activeJob) return;
    const finished = activeJob;
    activeJob = { ...activeJob, state, error };
    busyId = '';
    busyAction = '';
    actionEvents?.close();
    actionEvents = null;
    const refreshResult = state === 'succeeded'
      ? await refreshAfterPackageAction()
      : { catalog:await refreshCatalog(), remote:true };
    if (['entware','installed','updates'].includes(tab)) await loadEntware(entwareData.offset || 0);
    await refreshActionHistory();
    actionNotice = state === 'succeeded'
      ? refreshResult.remote
        ? { cls:'good', text: a(locale,'msgActionCompleted',{target:finished.target}) }
        : { cls:'warn', text:registryFallbackText() }
      : { cls: state === 'cancelled' ? 'warn' : 'error', text: error || (a(locale,'msgActionState',{state:jobStateLabel(state),target:finished.target})) };
  }

  async function pollAction(id) {
    for (let i = 0; i < 190; i += 1) {
      try {
        const job = await getAppAction(id);
        activeJob = job;
        actionLog = job.lines || actionLog;
        if (['succeeded','failed','cancelled'].includes(job.state)) {
          await finishWatchedAction(job.state, job.error || '');
          return;
        }
      } catch (error) {
        actionNotice = { cls:'warn', text:error?.payload?.error || error?.message || 'action polling failed' };
      }
      await new Promise((resolve) => setTimeout(resolve, 1000));
    }
  }

  function watchActionJob(job, busyTarget) {
    activeJob = job;
    actionLog = job.lines || [];
    busyId = busyTarget;
    busyAction = job.action || '';
    actionEvents?.close();

    const source = new EventSource(appActionEventsURL(job.id));
    actionEvents = source;
    source.onmessage = async (message) => {
      let event;
      try { event = JSON.parse(message.data); } catch { return; }
      if (event.type === 'line') {
        actionLog = [...actionLog, event.line].slice(-320);
        return;
      }
      if (event.type === 'state') {
        activeJob = { ...activeJob, state:event.state, error:event.error || '' };
        if (['succeeded','failed','cancelled'].includes(event.state)) {
          await finishWatchedAction(event.state, event.error || '');
        }
      }
    };
    source.onerror = () => {
      source.close();
      if (actionEvents === source) actionEvents = null;
      if (activeJob && !['succeeded','failed','cancelled'].includes(activeJob.state)) {
        void pollAction(job.id);
      }
    };
  }

  function preflightMessage(preflight, title) {
    const lines = [title];
    if (preflight?.method) lines.push(`${a(locale,'method')}: ${preflight.method}`);
    if (preflight?.packages?.length) lines.push(`${a(locale,'packages')}: ${preflight.packages.join(', ')}`);
    const entware = preflight?.entware;
    if (entware?.architecture) lines.push(`${a(locale,'architecture')}: ${entware.architecture}`);
    if (entware?.download_size_bytes) lines.push(`${a(locale,'download')}: ${bytes(entware.download_size_bytes)}`);
    if (entware?.installed_size_bytes) lines.push(`${a(locale,'installedSize')}: ${bytes(entware.installed_size_bytes)}`);
    if (entware?.dependencies?.length) lines.push(`${a(locale,'depends')}: ${entware.dependencies.join(', ')}`);
    if (entware?.reverse_dependencies?.length) lines.push(`${a(locale,'reverseDepends')}: ${entware.reverse_dependencies.join(', ')}`);
    if (preflight?.warnings?.length) lines.push('', ...preflight.warnings.map((value) => `! ${value}`));
    return lines.join('\n');
  }

  async function runAsyncCatalogAction(item, action, confirm = '') {
    if (busyId || updateBusy || bulkUpdating || channelBusy) return;
    busyId = item.id;
    busyAction = action;
    actionNotice = null;
    let handedOff = false;
    try {
      const title = `${action === 'install' ? a(locale,'install') : action === 'remove' ? a(locale,'remove') : a(locale,'update')} ${item.name}?`;
      const result = await reviewCatalogAction({
        item, action, typed:confirm,
        officialInstall:officialRouterForgeLifecycleAction(item, action),
        preflight:preflightAppAction,
        ask:message=>window.confirm(message),
        describe:plan=>preflightMessage(plan,title),
        riskText:a(locale,'msgUnverifiedRisk',{name:item.name,source:item.registry_source,publisher:item.publisher?.name || '—'})
      });
      if (result.state === 'rejected') {
        actionNotice = {cls:'error',text:result.reason || a(locale,'msgPreflightRejected')};
        return;
      }
      if (result.state !== 'approved') return;
      const job = await startAppAction(result.request);
      if (action === 'remove') removeItem = null;
      watchActionJob(job, item.id);
      handedOff = true;
    } catch (error) {
      handedOff = adoptActiveConflict(error);
      if (!handedOff) actionNotice = {cls:'error',text:error?.payload?.detail || error?.payload?.error || error?.message || 'error'};
    } finally {
      if (!handedOff) { busyId = ''; busyAction = ''; }
    }
  }

  async function showEntwareDetail(pkg) {
    try {
      entwareDetail = await getEntwarePackageDetail(pkg.name);
    } catch (error) {
      actionNotice = { cls:'error', text:error?.payload?.error || error?.message || 'error' };
    }
  }

  async function cancelCurrentAction() {
    if (!activeJob?.id || ['succeeded','failed','cancelled'].includes(activeJob.state)) return;
    try {
      await cancelAppAction(activeJob.id);
    } catch (error) {
      actionNotice = { cls:'error', text:error?.payload?.error || error?.message || 'cancel failed' };
    }
  }
  async function runCatalogAction(item, action, confirm = '', skipConfirm = false) {
    if (!canAction(item, action) || busyId || updateBusy || bulkUpdating || channelBusy) return;
    if (action === 'update' && isOfficialRouterForgeUpdate(item)) {
      const mode=await selectedOfficialUpdateMode();
      if (busyId || updateBusy || bulkUpdating || channelBusy) return;
      if(mode==='unknown'){actionNotice={cls:'error',text:transactionErrorText('UPDATE_UNAVAILABLE',locale)};return;}
      if(mode==='worker'){
        await launchOfficial([item]);
        return;
      }
    }
    if (item.id !== 'routerforge-core') {
      await runAsyncCatalogAction(item, action, confirm);
      return;
    }
    if (!skipConfirm && !window.confirm(`${action === 'install' ? a(locale,'install') : a(locale,'update')} ${item.name}?`)) return;

    const targetVersion = String(item.release?.version || item.available_version || '').trim();
    busyId = item.id;
    busyAction = action;
    actionNotice = { cls:'warn', text:a(locale,'coreRestarting') };

    try {
      try {
        await catalogAction(item.id, action, confirm);
      } catch (error) {
        if (!coreRestartTransportError(error)) throw error;
      }

      const recovered = await waitForCoreRecovery(targetVersion);
      if (!recovered) {
        throw new Error(a(locale,'coreRecoveryTimeout',{version:targetVersion || '?'}));
      }

      actionNotice = { cls:'good', text:a(locale,'actionDone',{name:item.name}) };
      if (action === 'remove') removeItem = null;
      setTimeout(() => window.location.reload(), 250);
    } catch (error) {
      actionNotice = { cls:'error', text:a(locale,'actionFailed',{name:item.name,error:error?.payload?.detail || error?.payload?.error || error?.message || 'error'}) };
    } finally {
      busyId = '';
      busyAction = '';
    }
  }

  async function changeReleaseChannel(event) {
    const select = event.currentTarget;
    const next = String(select.value || '').toLowerCase();
    const current = String(releaseChannel || 'beta').toLowerCase();
    if (next === current || channelBusy || busyId) return;

    const confirmKey = next === 'dev'
      ? 'channelDev'
      : next === 'beta'
        ? 'channelBeta'
        : 'channelStable';

    const channelNotice=locale==='ru'?'\n\nПри смене канала версии пакетов могут стать численно ниже. Новые функции могут быть недоступны на более старой версии.':'\n\nSwitching channels may install numerically older packages. Newer features may be unavailable on older releases.';
    if (!window.confirm(a(locale, confirmKey)+channelNotice)) {
      select.value = current;
      return;
    }

    channelBusy = true;
    try {
      const result = await setCatalogChannel(next);
      await refreshCatalog();
      selectedUpdates=[];
      await refreshUpdateProgress();
      const release = result?.release || {};
      actionNotice = {
        cls: release.online === false ? 'warn' : 'good',
        text: a(locale,'channelDone',{channel:String(release.channel || next).toUpperCase(),target:release.target || '—'})
      };
    } catch (error) {
      select.value = current;
      actionNotice = { cls:'error', text:error?.payload?.error || error?.message || 'error' };
    } finally {
      channelBusy = false;
    }
  }

  async function refreshAppCenterOnEntry() {
    try {
      await forceRefreshCatalog(false);
      await refreshCatalog();
      await refreshUpdateProgress();
    } catch {
      // App Center remains usable from the last known snapshot.
    }
  }

  async function checkCurrentUpdates() {
    if (checkingUpdates || checkingAll || channelBusy || busyId) return;
    if (tab !== 'routerforge' && tab !== 'integrations') return;

    const scope = tab;
    checkingUpdates = true;
    try {
      const result = await forceRefreshCatalog(true);
      const current = await refreshCatalog() || result?.catalog || { modules:[], integrations:[] };
      const count = scope === 'routerforge'
        ? (current.modules || []).filter(hasCatalogUpdate).length
        : (current.integrations || []).filter(hasCatalogUpdate).length;
      actionNotice = {
        cls:'good',
        text: scope === 'routerforge'
          ? (a(locale,'msgRouterforgeChecked',{count}))
          : (a(locale,'msgIntegrationsChecked',{count}))
      };
    } catch (error) {
      actionNotice = { cls:'error', text:error?.payload?.error || error?.message || 'error' };
    } finally {
      checkingUpdates = false;
    }
  }

  async function checkAllUpdates() {
    if (checkingAll || checkingUpdates || channelBusy || entwareRefreshing || bulkUpdating || busyId) return;
    checkingAll = true;

    const failures = [];
    try {
      try {
        await forceRefreshCatalog(true);
      } catch (error) {
        failures.push(`Registry: ${error?.payload?.error || error?.message || 'error'}`);
      }

      if (packageMode) {
        try {
          await refreshEntwarePackages();
        } catch (error) {
          failures.push(`Entware: ${error?.payload?.detail || error?.payload?.error || error?.message || 'error'}`);
        }
      }

      await refreshCatalog();
      await loadEntware(0);

      actionNotice = failures.length
        ? {
            cls:'warn',
            text: a(locale,'msgCheckWarnings',{failures:failures.join(' · ')})
          }
        : {
            cls:'good',
            text: a(locale,'msgAllSourcesChecked')
          };
    } finally {
      checkingAll = false;
    }
  }

  async function waitForCatalogItemVersion(id, targetVersion, timeoutMs = 60000) {
    const deadline = Date.now() + timeoutMs;
    while (Date.now() < deadline) {
      try {
        const refreshed = await refreshCatalog();
        const item = (refreshed?.modules || []).find((candidate) => candidate.id === id);
        if (item?.installed && (!targetVersion || String(item.version || '') === String(targetVersion))) return item;
      } catch {
        // Package/service transitions can briefly interrupt catalog reads.
      }
      await new Promise((resolve) => setTimeout(resolve, 750));
    }
    return null;
  }

  async function recheckBulkPreflight(item, request, preflight) {
    if (preflight?.allowed) return { item, allowed:true };

    const refreshed = await refreshAfterPackageAction();
    const current = (refreshed.catalog?.modules || []).find((candidate) => candidate.id === item.id);
    if (!isOfficialRouterForgeUpdate(current)) {
      return { item:current, allowed:false, alreadyCurrent:true };
    }

    const retryPreflight = await preflightAppAction(request);
    if (retryPreflight?.allowed) return { item:current, allowed:true };
    throw new Error(`${item.name || item.id}: ${retryPreflight?.reason || preflight?.reason || 'preflight rejected update'}`);
  }

  async function runBulkRestartingUpdate(item) {
    const targetVersion = String(item.release?.version || item.available_version || '').trim();
    busyId = item.id;
    busyAction = 'update';
    try {
      if (item.id !== 'routerforge-core') {
        const request = { kind:'catalog', target:item.id, action:'update', confirm:'' };
        const preflight = await preflightAppAction(request);
        const checked = await recheckBulkPreflight(item, request, preflight);
        if (checked.alreadyCurrent) return;
        item = checked.item || item;
      }

      try {
        await catalogAction(item.id, 'update', '');
      } catch (error) {
        if (!coreRestartTransportError(error)) {
          const refreshed = await refreshAfterPackageAction();
          const current = (refreshed.catalog?.modules || []).find((candidate) => candidate.id === item.id);
          if (!isOfficialRouterForgeUpdate(current)) return;
          throw new Error(`${item.name || item.id}: ${error?.payload?.detail || error?.payload?.error || error?.message || 'update failed'}`);
        }
      }

      const recovered = item.id === 'routerforge-core'
        ? await waitForCoreRecovery(targetVersion, 60000)
        : await waitForCatalogItemVersion(item.id, targetVersion, 60000);
      if (!recovered) throw new Error(`RouterForge ${item.name || item.id} recovery timeout (${targetVersion || '?'})`);

      // The bulk caller reloads immediately after Core recovery.
    } finally {
      busyId = '';
      busyAction = '';
    }
  }

  async function runBulkModuleUpdate(item, batchId = '') {
    const request = { kind:'catalog', target:item.id, action:'update', confirm:'', batch_id:batchId };
    const preflight = await preflightAppAction(request);
    const checked = await recheckBulkPreflight(item, request, preflight);
    if (checked.alreadyCurrent) return;
    item = checked.item || item;

    const job = await startAppAction(request);
    activeJob = job;
    actionLog = job.lines || [];
    busyId = item.id;
    busyAction = 'update';

    try {
      for (let i = 0; i < 190; i += 1) {
        const current = await getAppAction(job.id);
        activeJob = current;
        actionLog = current.lines || actionLog;
        if (current.state === 'succeeded') {
          await refreshCatalog();
          return;
        }
        if (current.state === 'failed' || current.state === 'cancelled') {
          throw new Error(current.error || `${item.name || item.id}: ${current.state}`);
        }
        await new Promise((resolve) => setTimeout(resolve, 1000));
      }
      throw new Error(`${item.name || item.id}: update timeout`);
    } finally {
      busyId = '';
      busyAction = '';
    }
  }

  async function updateAllRouterForge() {
    if (bulkUpdating || busyId || updateBusy || channelBusy) return;
    const initial = [...officialRouterForgeUpdates];
    if (!initial.length) return;

    const names = initial.map((item) => item.name || item.id).join('\n• ');
    const question = a(locale,'msgBulkConfirm',{count:initial.length,names});
    const mode=await selectedOfficialUpdateMode();
    if (bulkUpdating || busyId || updateBusy || channelBusy) return;
    if(mode==='unknown'){actionNotice={cls:'error',text:transactionErrorText('UPDATE_UNAVAILABLE',locale)};return;}
    if (mode==='worker') { await launchOfficial(initial); return; }
    if (!window.confirm(question)) return;

    const priority = (item) => item.id === 'profiling' ? 20 : item.id === 'routerforge-core' ? 30 : 10;
    const queue = [...initial].sort((a, b) => priority(a) - priority(b) || String(a.id).localeCompare(String(b.id)));
    const batchId = `routerforge-bulk-${Date.now().toString(36)}`;

    bulkUpdating = true;
    try {
      for (let index = 0; index < queue.length; index += 1) {
        const refreshed = await refreshCatalog();
        const current = (refreshed?.modules || []).find((candidate) => candidate.id === queue[index].id);
        if (!isOfficialRouterForgeUpdate(current)) continue;

        actionNotice = {
          cls:'warn',
          text: a(locale,'msgBulkProgress',{index:index + 1,total:queue.length,name:current.name || current.id})
        };

        if (current.id === 'routerforge-core' || current.id === 'profiling') {
          await runBulkRestartingUpdate(current);
        } else {
          await runBulkModuleUpdate(current, batchId);
        }

        if (current.id === 'routerforge-core') {
          actionNotice = {
            cls:'good',
            text: a(locale,'msgCoreUpdated')
          };
          setTimeout(() => window.location.reload(), 250);
          return;
        }
      }

      const registryRefresh = await refreshAfterPackageAction();
      await refreshActionHistory();
      actionNotice = registryRefresh.remote
        ? {
            cls:'good',
            text: a(locale,'msgAllUpdatesInstalled')
          }
        : { cls:'warn', text:registryFallbackText() };
      setTimeout(() => window.location.reload(), 450);
    } catch (error) {
      actionNotice = { cls:'error', text:error?.payload?.detail || error?.payload?.error || error?.message || 'bulk update failed' };
      try { await refreshCatalog(); } catch {}
      try { await refreshActionHistory(); } catch {}
    } finally {
      bulkUpdating = false;
      busyId = '';
      busyAction = '';
    }
  }
  function setViewMode(mode) { viewMode=mode; try { localStorage.setItem('routerforge:app-center-view',mode); } catch {} }
  function toggleSelected(id) { selectedUpdates=selectedUpdates.includes(id)?selectedUpdates.filter(x=>x!==id):[...selectedUpdates,id]; }
  async function launchOfficial(items) {
    if (updateBusy || busyId || bulkUpdating || channelBusy || !items.length) return;
    actionNotice=null;
    try {
      const started = await startOfficialUpdates(items.map(item=>item.release?.package), rows => {
        const title=locale==='ru'?'Будут установлены более ранние версии пакетов. Продолжить?':'Earlier package versions will be installed. Continue?';
        return window.confirm(title+'\n\n'+rows.map(row=>`${row.name}: ${row.from} → ${row.to}`).join('\n'));
      });
      if (started) selectedUpdates=[];
    }
    catch(error) { actionNotice={cls:'error',text:transactionErrorText(error?.payload?.error || error?.message || 'UPDATE_UNAVAILABLE',locale)}; }
  }
  async function updateSelected() { if (selectedOfficialUpdates.length) await launchOfficial(selectedOfficialUpdates); }
  function reviewRouterForgeUpdates() {
    setTab('updates');
  }

  async function loadEntware(offset = 0) {
    if (entwareLoading) return;
    entwareLoading = true;
    try {
      entwareData = await getEntwarePackages({
        query: search,
        state: entwareMode(),
        offset,
        limit: 100
      });
    } catch (error) {
      entwareData = { ...entwareData, online:false, error:error?.payload?.error || error?.message || 'error', items:[] };
    } finally {
      entwareLoading = false;
    }
  }

  async function refreshEntware() {
    if (entwareRefreshing || busyId) return;
    entwareRefreshing = true;
    try {
      await refreshEntwarePackages();
      await refreshCatalog();
      await loadEntware(0);
      actionNotice = { cls:'good', text:a(locale,'entwareListsDone') };
    } catch (error) {
      actionNotice = { cls:'error', text:error?.payload?.detail || error?.payload?.error || error?.message || 'error' };
    } finally {
      entwareRefreshing = false;
    }
  }

  async function runEntwareAction(pkg, action) {
    if (!packageMode || busyId || updateBusy || bulkUpdating || channelBusy) return;
    busyId = `entware:${pkg.name}`;
    busyAction = action;
    actionNotice = null;
    let handedOff = false;
    const confirm = action === 'remove' ? pkg.name : '';
    const request = { kind:'entware', target:pkg.name, action, confirm };
    try {
      const preflight = await preflightAppAction(request);
      if (!preflight.allowed) {
        actionNotice = { cls:'error', text:preflight.reason || a(locale,'msgPreflightRejected') };
        return;
      }
      const question = action === 'install' ? a(locale,'confirmInstall',{name:pkg.name})
        : action === 'update' ? a(locale,'confirmUpdate',{name:pkg.name})
        : a(locale,'confirmRemove',{name:pkg.name});
      if (!window.confirm(preflightMessage(preflight, question))) return;
      const job = await startAppAction(request);
      watchActionJob(job, `entware:${pkg.name}`);
      handedOff = true;
    } catch (error) {
      handedOff = adoptActiveConflict(error);
      if (!handedOff) {
        actionNotice = { cls:'error', text:a(locale,'actionFailed',{name:pkg.name,error:error?.payload?.detail || error?.payload?.error || error?.message || 'error'}) };
      }
    } finally {
      if (!handedOff) { busyId = ''; busyAction = ''; }
    }
  }

  function setSortMode(value) {
    sortMode = value;
    try { localStorage.setItem('routerforge:app-center-sort', value); } catch {}
  }

  function setGroupMode(value) {
    groupMode = value;
    try { localStorage.setItem('routerforge:app-center-group-v2', value); } catch {}
  }

  function setTab(next) {
    tab = next;
    search = '';
    categoryFilter = 'all';
    entwareState = 'all';
    if (['entware','installed','updates'].includes(next)) void loadEntware(0);
  }
</script>

<svelte:head><title>RouterForge — {a(locale,'pageTitle')}</title></svelte:head>
<svelte:window onkeydown={(event) => { if (event.key === 'Escape' && selectedHistoryJob) selectedHistoryJob = null; }} />

<div class="page catalog-page app-center-page">
  <div class="page-head">
    <div>
      <h1>{a(locale,'pageTitle')}</h1>
      <p>{a(locale,'subtitle')}</p>
    </div>
    <div class="page-head-actions">
      <div class="page-head-sources-row">
        <button class="button compact" onclick={() => sourceManagerOpen = true}>{a(locale,'uiSources')}</button>
      </div>
      <span class="state-chip {data.registry?.online && String(data.registry?.source || '').toLowerCase() === 'remote' ? 'good' : data.registry?.source === 'cache' ? 'warn' : 'neutral'}">
        {a(locale,'registry')} {(data.registry?.source || 'BUNDLED').toUpperCase()}
      </span>
      <button class="button check-all-button" disabled={checkingAll || checkingUpdates || channelBusy || entwareRefreshing || bulkUpdating || Boolean(busyId)} onclick={checkAllUpdates}>
        {checkingAll ? a(locale,'uiCheckingAll') : a(locale,'uiCheckAll')}
      </button>
    </div>
  </div>

  <div class="subtabs app-center-tabs">
    {#each tabs as entry (entry[0])}
      <button class:active={tab === entry[0]} aria-pressed={tab === entry[0]} onclick={() => setTab(entry[0])}>
        {entry[1]} {#if entry[2] !== ''}<span class="pill">{entry[2]}</span>{/if}
      </button>
    {/each}
  </div>

  <div class="toolbar catalog-toolbar-v4" class:routerforge={tab === 'routerforge'}>
    <div class="catalog-search-group">
      <div class="search-control flex">
        <span>⌕</span>
        <input bind:value={search} onkeydown={(event) => { if (event.key === 'Enter' && ['entware','installed','updates'].includes(tab)) void loadEntware(0); }} placeholder={a(locale,'search')}/>
      </div>
      {#if ['entware','installed','updates'].includes(tab)}
        <button class="button search-submit" disabled={entwareLoading} onclick={() => loadEntware(0)}>{a(locale,'searchButton')}</button>
      {/if}
    </div>

    <div class="catalog-control-group">
      {#if ['integrations','installed','updates'].includes(tab)}
        <select
          class="channel-select catalog-order-select"
          aria-label={a(locale,'uiSortAria')}
          value={sortMode}
          onchange={(event) => setSortMode(event.currentTarget.value)}
        >
          <option value="name">{a(locale,'uiSortName')}</option>
          <option value="category">{a(locale,'uiSortCategory')}</option>
          <option value="publisher">{a(locale,'uiSortPublisher')}</option>
          <option value="installed">{a(locale,'uiSortInstalled')}</option>
          <option value="updates">{a(locale,'uiSortUpdates')}</option>
        </select>
        <select
          class="channel-select catalog-group-select"
          aria-label={a(locale,'uiGroupAria')}
          value={groupMode}
          onchange={(event) => setGroupMode(event.currentTarget.value)}
        >
          <option value="none">{a(locale,'uiNoGrouping')}</option>
          <option value="category">{a(locale,'uiGroupCategory')}</option>
          <option value="state">{a(locale,'uiGroupState')}</option>
          <option value="publisher">{a(locale,'uiGroupPublisher')}</option>
        </select>
      {/if}

      {#if tab === 'entware'}
        <select class="entware-state-select" bind:value={entwareState} onchange={() => loadEntware(0)}>
          <option value="all">{a(locale,'all')}</option>
          <option value="installed">{a(locale,'installedOnly')}</option>
          <option value="available">{a(locale,'availableOnly')}</option>
          <option value="upgradable">{a(locale,'tabs.updates')}</option>
        </select>
      {/if}

      {#if tab === 'routerforge'}
        <select class="channel-select" aria-label={a(locale,'channel')} value={releaseChannel} disabled={channelBusy || checkingUpdates || checkingAll || Boolean(busyId)} onchange={changeReleaseChannel}>
          <option value="stable">RouterForge Stable</option>
          <option value="beta">RouterForge Beta</option>
          <option value="dev">RouterForge Dev</option>
        </select>
        <button class="button check-updates-button" disabled={checkingUpdates || checkingAll || channelBusy || Boolean(busyId)} onclick={checkCurrentUpdates}>
          {checkingUpdates ? a(locale,'checking') : a(locale,'checkUpdates')}
        </button>
      {:else if tab === 'integrations'}
        <button class="button check-updates-button" disabled={checkingUpdates || checkingAll || Boolean(busyId)} onclick={checkCurrentUpdates}>
          {checkingUpdates ? a(locale,'checking') : (a(locale,'uiCheckIntegrations'))}
        </button>
      {/if}

      {#if tab === 'entware' && packageMode}
        <button class="button" disabled={entwareRefreshing || checkingAll || Boolean(busyId)} onclick={refreshEntware}>
          {entwareRefreshing ? a(locale,'updatingLists') : a(locale,'updateLists')}
        </button>
      {/if}

      {#if tab === 'routerforge'}
        <a class="button" href={'/release-notes?channel=' + (releaseChannel==='stable'?'stable':'beta')}>{locale==='ru'?'Что нового':'What’s new'}</a>
        <button class="button primary" disabled={updateBusy || bulkUpdating || checkingUpdates || checkingAll || Boolean(busyId) || officialRouterForgeUpdates.length === 0} onclick={updateAllRouterForge}>
          {bulkUpdating ? (a(locale,'msgBulkRunning')) : a(locale,'routerforgeUpdateAll')} ({officialRouterForgeUpdates.length})
        </button>
      {/if}

      {#if tab === 'routerforge' && packageMode && routerForgeUpdates.length}
        <button class="button" disabled={bulkUpdating || checkingUpdates || checkingAll || Boolean(busyId)} onclick={reviewRouterForgeUpdates}>
          {a(locale,'msgReviewUpdates')} ({routerForgeUpdates.length})
        </button>
      {/if}
    </div>
  </div>

  <div class="market-safety-line mono" class:test-mode={packageMode}>
    <span><i class="status-dot {packageMode ? 'good' : 'neutral'}"></i> {a(locale,'packageManagement')} <strong>{packageMode ? a(locale,'active').toUpperCase() : a(locale,'readOnly').toUpperCase()}</strong></span>
    <span>{a(locale,'channel')} <strong>{String(releaseChannel).toUpperCase()}</strong></span>
    <span>{a(locale,'target')} <strong>{releaseTarget}</strong>{#if data.release?.experimental} · {a(locale,'experimental')}{/if}</span>
    <span>{a(locale,'registry')} <strong>{data.registry?.revision ? data.registry.revision.slice(0,12) : '—'}</strong></span>
  </div>

  {#if workerMode && ($appUpdates.running || $appUpdates.launching)}
    <div class="rf-update-link"><button class="button" onclick={openUpdateProgress}>{locale==='ru'?'Ход обновления':'Update progress'}</button></div>
  {/if}

  {#if actionNotice}
    <div class="catalog-install-notice {actionNotice.cls}">
      <span class="status-dot {actionNotice.cls}"></span><span>{actionNotice.text}</span>
      <button class="icon-button" aria-label={t(locale,'common.close')} onclick={() => actionNotice = null}>×</button>
    </div>
  {/if}

  {#if activeJob}
    <section class="app-action-console">
      <div class="app-action-console-head">
        <div>
          <strong>{!['succeeded','failed','cancelled'].includes(activeJob.state) ? (a(locale,'uiRunningNow')) : (a(locale,'uiLatestAction'))}</strong>
          <span class="mono">{activeJob.kind} / {activeJob.target} / {activeJob.action}</span>
        </div>
        <div class="catalog-actions">
          <span class="state-chip {jobStateClass(activeJob.state)}">{jobStateLabel(activeJob.state)}</span>
          {#if !['succeeded','failed','cancelled'].includes(activeJob.state)}
            <button class="button danger-subtle" onclick={cancelCurrentAction}>{a(locale,'uiCancel')}</button>
          {/if}
        </div>
      </div>
      {#if activeJob.error}<div class="catalog-install-notice error">{activeJob.error}</div>{/if}
      <pre class="app-action-log mono">{actionLog.length ? actionLog.join('\n') : (a(locale,'uiWaitingOutput'))}</pre>
    </section>
  {/if}

    <section class="app-action-history">
      <button
        class="app-action-history-toggle"
        type="button"
        aria-expanded={actionHistoryExpanded}
        aria-controls="app-action-history-list"
        onclick={() => actionHistoryExpanded = !actionHistoryExpanded}
      >
        <span class="app-action-history-title">
          <strong>{locale==='ru'?'История операций':'Operation history'}</strong>
          <small>{locale==='ru'?'Обновления RouterForge, установки и действия с интеграциями':'RouterForge updates, installations and integration actions'}</small>
        </span>
        <span class="app-action-history-meta">
          <span class="state-chip neutral">{unifiedHistory.length} {a(locale,'uiHistoryCountUnit')}</span>
          <span class:expanded={actionHistoryExpanded} class="app-action-history-chevron" aria-hidden="true">v</span>
        </span>
      </button>
      {#if actionHistoryExpanded}
        <div class="app-action-history-controls">
          <select bind:value={historyOperationFilter} onchange={() => historyVisibleLimit = 20} aria-label={locale==='ru'?'Тип операции':'Operation type'}>
            <option value="all">{locale==='ru'?'Все операции':'All operations'}</option>
            <option value="update">{locale==='ru'?'Обновления':'Updates'}</option>
            <option value="install">{locale==='ru'?'Установки':'Installations'}</option>
            <option value="remove">{locale==='ru'?'Удаления':'Removals'}</option>
            <option value="other">{locale==='ru'?'Другие действия':'Other actions'}</option>
          </select>
          <select bind:value={historyStateFilter} onchange={() => historyVisibleLimit = 20} aria-label={a(locale,'uiResultFilterAria')}>
            <option value="all">{a(locale,'uiAllResults')}</option>
            <option value="succeeded">{a(locale,'uiSucceeded')}</option>
            <option value="failed">{a(locale,'uiFailed')}</option>
            <option value="cancelled">{a(locale,'uiCancelled')}</option>
            <option value="running">{a(locale,'uiRunning')}</option>
          </select>
          <select bind:value={historyTargetFilter} onchange={() => historyVisibleLimit = 20} aria-label={a(locale,'uiTargetFilterAria')}>
            <option value="all">{a(locale,'uiAllTargets')}</option>
            {#each historyTargets as target (target)}
              <option value={target}>{target}</option>
            {/each}
          </select>
          <span class="mono muted">{filteredActionHistory.length} / {unifiedHistory.length}</span>
        </div>
        <div class="app-action-history-list" id="app-action-history-list">
          {#if $appUpdates.snapshot?.history_available===false}<p class="muted" role="status">{locale==='ru'?'История Worker временно недоступна. Старые операции сохранены.':'Worker history is temporarily unavailable. Legacy operations are preserved.'}</p>{/if}
          {#each visibleActionHistoryGroups as group (group.id)}
            {#if group.batch && group.jobs.length > 1}
              <div class="app-action-history-batch">
                <div class="app-action-history-batch-head">
                  <span>
                    <strong>{a(locale,'uiBulkUpdate')}</strong>
                    <small class="mono">{formatActionHistoryTime(group.jobs[0]?.started_at)}{#if historyGroupChannel(group)} · {historyGroupChannel(group).toUpperCase()}{/if} · {group.jobs.length} {a(locale,'uiOperations')}</small>
                  </span>
                  <span class="state-chip {jobStateClass(historyGroupState(group))}">{jobStateLabel(historyGroupState(group))}</span>
                </div>
                {#each group.jobs as job (job.id)}
                  <button class="app-action-history-row nested" type="button" onclick={() => openHistoryJob(job)}>
                    <span class="app-action-history-copy">
                      <strong>{job.target}</strong>
                      <small>{historySummary(job)}</small>
                      <small class="mono">{formatActionHistoryTime(job.started_at || job.recorded_at)}{#if !job.started_at && job.recorded_at} ({locale==='ru'?'архив':'archived'}){/if} · {historyDuration(job)}</small>
                    </span>
                    <span class="state-chip {jobStateClass(job.state)}">{jobStateLabel(job.state)}</span>
                  </button>
                {/each}
              </div>
            {:else}
              {@const job = group.jobs[0]}
              <button class="app-action-history-row" type="button" onclick={() => openHistoryJob(job)}>
                <span class="app-action-history-copy">
                  <strong>{job.target}</strong>
                  <small>{historySummary(job)}</small>
                  <small class="mono">{formatActionHistoryTime(job.started_at || job.recorded_at)}{#if !job.started_at && job.recorded_at} ({locale==='ru'?'архив':'archived'}){/if} · {historyDuration(job)}</small>
                </span>
                <span class="state-chip {jobStateClass(job.state)}">{jobStateLabel(job.state)}</span>
              </button>
            {/if}
          {/each}
          {#if !filteredActionHistory.length}
            <div class="catalog-empty">{a(locale,'uiHistoryEmpty')}</div>
          {/if}
        </div>
        {#if visibleActionHistoryGroups.length < actionHistoryGroups.length}
          <div class="app-action-history-more">
            <button class="button compact" type="button" onclick={() => historyVisibleLimit += 20}>
              {a(locale,'uiShowMore')} ({actionHistoryGroups.length - visibleActionHistoryGroups.length})
            </button>
          </div>
        {/if}
      {/if}
    </section>

  <section class="catalog-market-section">
    <div class="catalog-section-head">
      <div><h2>{sectionTitle}</h2><p>{sectionSubtitle}</p></div>
      {#if tab === 'routerforge'}<span class="state-chip info">{a(locale,'coreCapability')}</span>
      {:else}<span class="state-chip neutral">{tab === 'entware' ? entwareData.total || 0 : catalogItems.length + (['installed','updates'].includes(tab) ? Number(entwareData.total || 0) : 0)}</span>{/if}
    </div>

    {#if ['integrations','installed','updates'].includes(tab) && categoryOptions.length > 1}
      <div class="catalog-facets" aria-label={a(locale,'categories')}>
        <button
          type="button"
          class="catalog-facet"
          class:active={categoryFilter === 'all'}
          aria-pressed={categoryFilter === 'all'}
          onclick={() => categoryFilter = 'all'}
        >
          <span>{a(locale,'allCategories')}</span>
          <strong>{catalogSearchItems.length}</strong>
        </button>
        {#each categoryOptions as category (category.key)}
          <button
            type="button"
            class="catalog-facet"
            class:active={categoryFilter === category.key}
            aria-pressed={categoryFilter === category.key}
            onclick={() => categoryFilter = category.key}
          >
            <span>{category.name}</span>
            <strong>{category.count}</strong>
          </button>
        {/each}
      </div>
    {/if}

    {#if tab !== 'entware'}
      <div class="rf-view-controls">
        <button class="button compact" aria-pressed={viewMode==='cards'} onclick={()=>setViewMode('cards')}>{locale==='ru'?'Карточки':'Cards'}</button>
        <button class="button compact" aria-pressed={viewMode==='list'} onclick={()=>setViewMode('list')}>{locale==='ru'?'Список':'List'}</button>
        {#if workerMode && tab==='routerforge' && officialRouterForgeUpdates.length}
          <button class="button compact" disabled={updateBusy} onclick={()=>selectedUpdates=selectedOfficialUpdates.length===officialRouterForgeUpdates.length?[]:officialRouterForgeUpdates.map(item=>item.id)}>{locale==='ru'?'Выбрать / снять все':'Select / clear all'}</button>
          <button class="button primary compact" disabled={updateBusy || Boolean(busyId) || bulkUpdating || channelBusy || !selectedOfficialUpdates.length} onclick={updateSelected}>{locale==='ru'?'Обновить выбранные':'Update selected'} ({selectedOfficialUpdates.length})</button>
        {/if}
      </div>
      <div class="catalog-grid catalog-grid-v2 rf-compact-grid" class:rf-list-view={viewMode==='list'}>
        {#if !catalogItems.length && !['installed','updates'].includes(tab) && !(tab === 'routerforge' && routerForgeServerPreviewMatches(search))}<div class="catalog-empty">{a(locale,'noItems')}</div>{/if}
        {#each catalogDisplayRows as row (row.key)}
          {#if row.type === 'group'}
            <div class="catalog-group-row">
              <div>
                <strong>{row.label}</strong>
                <span>{row.count}</span>
              </div>
            </div>
          {:else}
          {@const item = row.item}
          {@const st = stateInfo(item,locale)}
          {@const ownURL = item.kind === 'module' && item.installed ? moduleURL(item) : ''}
          {@const warning = catalogWarning(item)}
          <article class="catalog-card catalog-card-compact rf-compact-card" class:rf-selected={selectedUpdates.includes(item.id)} class:update-available={item.update_available}>
            <div class="catalog-card-main">
              <div class="catalog-card-head">
                <div class="catalog-identity">
                  <div class="catalog-icon rf-app-icon"><CatalogIcon {item}/></div>
                  <div>
                    <h3><button class="rf-app-title" type="button" title={item.name} onclick={()=>openDetails(item)}>{cardTitle(item)}</button></h3>
                    <span class="mono">{item.publisher?.name || item.source || 'community'} · {catalogCategory(item)}</span>
                  </div>
                </div>
                <div class="catalog-state-stack">
                  {#if item.update_available}<span class="state-chip warn">{a(locale,'updateBadge')}</span>{/if}
                  {#if workerMode && tab==='routerforge' && isOfficialRouterForgeUpdate(item)}<input type="checkbox" aria-label={(locale==='ru'?'Выбрать ':'Select ')+item.name} checked={selectedUpdates.includes(item.id)} disabled={updateBusy} onchange={()=>toggleSelected(item.id)} />{/if}
                  {#if !(item.installed && item.service_running && !item.disabled && hasServiceContract(item))}<span class="state-chip {st.cls}">{st.label}</span>{/if}
                </div>
              </div>

              <p class="catalog-card-description" title={descriptionText(item,locale)}>{descriptionText(item,locale)}</p>

              <div class="catalog-card-meta">

                <span class="catalog-meta-chip mono" class:good={item.update_available}>{catalogVersionText(item, locale).replace(/v1~dev\.(r\d+)\.[a-f0-9]{12}/g,"$1")}</span>
                {#if item.installed && hasServiceContract(item)}
                  <span
                    class="catalog-meta-chip"
                    class:good={item.id === 'routerforge-core' || item.service_running}
                  >
                    {serviceStatusText(item)}
                  </span>
                {/if}
              </div>


            </div>

            <div class="catalog-card-foot compact-foot">
              <div class="catalog-actions">
                {#if item.installed && canAction(item,'update')}
                  <button
                    class="button"
                    class:primary={item.update_available}
                    disabled={Boolean(busyId) || updateBusy}
                    onclick={() => runCatalogAction(item,'update')}
                  >
                    {busyId === item.id ? a(locale,'updating') : a(locale,'update')}
                  </button>
                {/if}

                {#if isOfficialRouterForgeUpdate(item) && (releaseChannel==='stable' || releaseChannel==='beta')}
                  <a class="button" href={'/release-notes?channel=' + releaseChannel + '&version=' + encodeURIComponent(String(item.release?.version || item.available_version || '').replace('~beta.','-beta.'))}>{locale==='ru'?'Что изменилось':'Release notes'}</a>
                {/if}

                {#if ownURL}
                  <a class="button" class:primary={!item.update_available} href={ownURL}>{a(locale,'open')}</a>
                {/if}

                {#if !item.installed && canAction(item,'install')}
                  <button
                    class="button primary"
                    disabled={Boolean(busyId) || updateBusy}
                    onclick={() => runCatalogAction(item,'install')}
                  >
                    {busyId === item.id ? a(locale,'installing') : a(locale,'install')}
                  </button>
                {/if}

                <button class="button rf-details-button" type="button" onclick={()=>openDetails(item)}>{a(locale,'details')}</button>
                <details class="rf-card-more" use:closeCardMenu>
                  <summary title={warning || (locale==='ru'?'Дополнительно':'More')} aria-label={locale==='ru'?'Дополнительно':'More'}>{#if warning}<span class="rf-warning-mark">!</span>{/if}⋯</summary>
                  <div class="rf-more-actions">
                    <span class="state-chip {trustClass(item)}">{trustLabel(item)}</span>
                    {#if warning}<button class="button" type="button" onclick={()=>openDetails(item,'install')}>{locale==='ru'?'Условия установки':'Installation details'}</button>{/if}

                {#if item.installed && catalogWebURL(item)}
                  {#if webSecurityDecision(item).externalAllowed}
                    <a class="button compact" target="_blank" rel="noopener noreferrer" href={catalogWebURL(item)}>{a(locale,'open')} :{catalogWebPort(item)}</a>
                  {:else}
                    <button class="button compact" type="button" onclick={() => showWebSecurityNotice(item)}>{a(locale,'open')} :{catalogWebPort(item)}</button>
                  {/if}
                  {#if webSecurityDecision(item).embedAllowed}
                    <button class="button compact" type="button" disabled={webProbeBusyId === item.id} onclick={() => openEmbeddedWeb(item)}>
                      {webProbeBusyId === item.id ? (a(locale,'msgEmbedChecking')) : (a(locale,'msgEmbedMode'))}
                    </button>
                  {/if}
                {/if}

                {#if item.project_url}
                  <a class="button compact" target="_blank" rel="noopener noreferrer" href={item.project_url}>{a(locale,'project')}</a>
                {/if}

                {#if item.installed && item.lifecycle_managed && item.id!=='routerforge-core'}
                  <button class="button" type="button" onclick={()=>openDetails(item)}>{locale==='ru'?'Управление службой':'Manage service'}</button>
                {/if}

                {#if item.installed && canAction(item,'remove')}
                  <button class="button danger-subtle compact" disabled={Boolean(busyId) || updateBusy} onclick={() => removeItem = item}>{a(locale,'remove')}</button>
                {/if}
                  </div>
                </details>
              </div>
            </div>          </article>
          {/if}
        {/each}
        {#if tab === 'routerforge' && !serverModuleRegistered && routerForgeServerPreviewMatches(search)}
          <article class="catalog-card catalog-card-compact rf-compact-card rf-server-preview-card" aria-label="RouterForge Server">
            <div class="catalog-card-main">
              <div class="catalog-card-head">
                <div class="catalog-identity">
                  <div class="catalog-icon mono">RFS</div>
                  <div><h3>{routerForgeServerPreview.name}</h3><span class="mono">RouterForge Ecosystem · Linux / VPS</span></div>
                </div>
                <div class="catalog-state-stack">
                  <span class="state-chip warn">{locale === 'ru' ? 'В разработке' : 'In development'}</span>
                </div>
              </div>
              <p class="catalog-card-description">{locale === 'ru'
                ? 'Серверный менеджер уже доступен как самостоятельный проект. Модуль связи с RouterForge пока готовится.'
                : 'The standalone server manager is available. Integration with RouterForge is being developed.'}</p>
              <div class="catalog-card-meta">
                <span class="catalog-meta-chip">Linux / VPS</span>
                <span class="catalog-meta-chip mono">CLI v1.0.0</span>

              </div>
            </div>
            <div class="catalog-card-foot compact-foot">
              <div class="catalog-actions">
                <a class="button" href="/server-hub">{locale === 'ru' ? 'Подробнее' : 'Learn more'}</a>
                <a class="button compact" target="_blank" rel="noopener noreferrer" href={routerForgeServerPreview.repository}>{locale === 'ru' ? 'Проект' : 'Project'}</a>

              </div>
            </div>
          </article>
        {/if}
      </div>
    {/if}

    {#if ['entware','installed','updates'].includes(tab)}
      <div class="entware-summary mono">
        <span>{a(locale,'total')}: <strong>{entwareData.total || 0}</strong></span>
        <span>{a(locale,'installedCount')}: <strong>{entwareData.installed_count || 0}</strong></span>
        <span>{a(locale,'updatesCount')}: <strong>{entwareData.upgradable_count || 0}</strong></span>
      </div>
      {#if tab === 'entware'}<div class="catalog-action-reason">{a(locale,'entwareWarning')}</div>{/if}

      {#if entwareLoading}
        <div class="catalog-empty">{t(locale,'common.loading')}</div>
      {:else if entwareData.error}
        <div class="catalog-install-notice error">{entwareData.error}</div>
      {:else}
        <div class="entware-package-list">
          {#if !(entwareData.items || []).length && !catalogItems.length}<div class="catalog-empty">{a(locale,'noItems')}</div>{/if}
          {#each entwareData.items || [] as pkg (pkg.name)}
            <article class="entware-package-row">
              <div class="entware-package-main">
                <div><strong>{pkg.name}</strong>{#if pkg.upgradable}<span class="state-chip warn">{a(locale,'updateBadge')}</span>{/if}{#if pkg.installed}<span class="state-chip good">{a(locale,'installedBadge')}</span>{/if}</div>
                <p>{pkg.description || a(locale,'unknown')}</p>
                <span class="mono muted">{pkg.installed_version ? a(locale,'installedVersion',{version:pkg.installed_version}) : ''}{pkg.installed_version && pkg.available_version ? ' · ' : ''}{pkg.available_version ? a(locale,'availableVersion',{version:pkg.available_version}) : ''}</span>
              </div>
              <div class="catalog-actions">
                <button class="button" disabled={Boolean(busyId) || updateBusy} onclick={() => showEntwareDetail(pkg)}>{a(locale,'details')}</button>
                {#if !pkg.installed && packageMode}<button class="button primary" disabled={Boolean(busyId) || updateBusy} onclick={() => runEntwareAction(pkg,'install')}>{busyId === `entware:${pkg.name}` ? a(locale,'installing') : a(locale,'install')}</button>{/if}
                {#if pkg.installed && pkg.upgradable && packageMode}<button class="button" disabled={Boolean(busyId) || updateBusy} onclick={() => runEntwareAction(pkg,'update')}>{busyId === `entware:${pkg.name}` ? a(locale,'updating') : a(locale,'update')}</button>{/if}
                {#if pkg.installed && !pkg.name.startsWith('routerforge-') && pkg.name !== 'opkg'}<button class="button danger-subtle" disabled={Boolean(busyId) || updateBusy} onclick={() => runEntwareAction(pkg,'remove')}>{busyId === `entware:${pkg.name}` ? a(locale,'removing') : a(locale,'remove')}</button>{/if}
              </div>
            </article>
          {/each}
        </div>

        {#if Number(entwareData.total || 0) > Number(entwareData.limit || 100)}
          <div class="entware-pagination">
            <button class="button" disabled={Number(entwareData.offset || 0) <= 0} onclick={() => loadEntware(Math.max(0, Number(entwareData.offset || 0) - Number(entwareData.limit || 100)))}>{a(locale,'prev')}</button>
            <span class="mono">{Number(entwareData.offset || 0) + 1}–{Math.min(Number(entwareData.total || 0), Number(entwareData.offset || 0) + Number(entwareData.limit || 100))} / {entwareData.total}</span>
            <button class="button" disabled={Number(entwareData.offset || 0) + Number(entwareData.limit || 100) >= Number(entwareData.total || 0)} onclick={() => loadEntware(Number(entwareData.offset || 0) + Number(entwareData.limit || 100))}>{a(locale,'next')}</button>
          </div>
        {/if}
      {/if}
    {/if}
  </section>
</div>

{#if sourceManagerOpen}
  <SourceManager
    {locale}
    onclose={() => sourceManagerOpen = false}
    onchanged={async () => { await refreshCatalog(); }}
  />
{/if}


{#if selectedHistoryJob}
  <div class="app-history-sheet-backdrop" role="presentation" onclick={() => selectedHistoryJob = null}></div>
  <section class="app-history-sheet" role="dialog" aria-modal="true" aria-label={a(locale,'uiHistoryDialogAria')}>
    <header class="app-history-sheet-topbar">
      <div class="app-history-sheet-title">
        <div class="app-history-sheet-kicker">
          <span class="app-history-sheet-dot {jobStateClass(selectedHistoryJob.state)}"></span>
          <em>{historyChannel(selectedHistoryJob).toUpperCase() || 'LOCAL'}</em>
        </div>
        <strong>{selectedHistoryJob.target}</strong>
        <span class="app-history-sheet-path">{historySummary(selectedHistoryJob)} · {formatActionHistoryTime(selectedHistoryJob.started_at)}</span>
      </div>
      <div class="app-history-sheet-actions">
        <span class="app-history-sheet-state {jobStateClass(selectedHistoryJob.state)}">{jobStateLabel(selectedHistoryJob.state)}</span>
        <button type="button" onclick={copyHistoryLog}>
          {historyCopyDone ? (a(locale,'uiCopied')) : (a(locale,'uiCopyLog'))}
        </button>
        <button class="close" type="button" aria-label={t(locale,'common.close')} onclick={() => selectedHistoryJob = null}>×</button>
      </div>
    </header>

    <div class="app-history-sheet-meta mono">
      <span>{a(locale,'uiJobId')} {selectedHistoryJob.id}</span>
      <span>{actionVerb(selectedHistoryJob)}</span>
      <span>{historyDuration(selectedHistoryJob)}</span>
      <span class="spacer"></span>
      <span>{historyVersion(selectedHistoryJob) || '—'}</span>
    </div>

    <div class="app-history-sheet-surface">
      <aside class="app-history-sheet-summary mono">
        <div><span>{a(locale,'uiLogChannel')}</span><strong>{historyChannel(selectedHistoryJob).toUpperCase() || '—'}</strong></div>
        <div><span>{a(locale,'uiLogVersion')}</span><strong>{historyVersion(selectedHistoryJob) || '—'}</strong></div>
        <div><span>{a(locale,'uiLogMethod')}</span><strong>{selectedHistoryJob.method || '—'}</strong></div>
        <div><span>{a(locale,'uiLogPackages')}</span><strong>{selectedHistoryJob.packages?.length ? selectedHistoryJob.packages.join(', ') : '—'}</strong></div>
        <div><span>{a(locale,'uiLogStarted')}</span><strong>{formatActionHistoryTime(selectedHistoryJob.started_at)}</strong></div>
        <div><span>{a(locale,'uiLogCompleted')}</span><strong>{selectedHistoryJob.completed_at ? formatActionHistoryTime(selectedHistoryJob.completed_at) : '—'}</strong></div>
        <div><span>{a(locale,'uiLogDuration')}</span><strong>{historyDuration(selectedHistoryJob)}</strong></div>
        {#if selectedHistoryJob.transaction_id}<div><span>{locale==='ru'?'Компонентов подтверждено':'Verified components'}</span><strong>{selectedHistoryJob.verified_count ?? '—'} / {selectedHistoryJob.package_count}</strong></div>{/if}
        {#if selectedHistoryJob.batch_id}<div><span>Batch ID</span><strong>{selectedHistoryJob.batch_id}</strong></div>{/if}
      </aside>

      <div class="app-history-sheet-log">
        <div class="app-history-sheet-log-head">
          <strong>{a(locale,'uiTechnicalLog')}</strong>
          <span>{a(locale,'uiTechnicalOutput')}</span>
        </div>
        {#if selectedHistoryJob.history_loading}<p class="muted">{locale==='ru'?'Загрузка журнала…':'Loading log…'}</p>{:else if selectedHistoryJob.history_unavailable || selectedHistoryJob.log_available===false}<p class="muted">{locale==='ru'?'Журнал недоступен. Сводка операции сохранена.':'Log unavailable. Operation summary retained.'}</p>{/if}
        {#if selectedHistoryJob.log_truncated}<p class="muted">{locale==='ru'?'Показан последний 1 МиБ журнала.':'Showing the last 1 MiB of the log.'}</p>{/if}
        <pre class="app-history-sheet-log-body mono" class:error-log={Boolean(selectedHistoryJob.error)}>{historyLogText(selectedHistoryJob) || (a(locale,'uiNoLog'))}</pre>
      </div>
    </div>

    <footer class="app-history-sheet-footer mono">
      <span>Esc — {a(locale,'uiCloseEsc')}</span>
      <span class="spacer"></span>
      <button type="button" onclick={() => selectedHistoryJob = null}>{a(locale,'uiCloseButton')}</button>
    </footer>
  </section>
{/if}
{#if entwareDetail}
  <div class="app-detail-backdrop" role="presentation" onclick={() => entwareDetail = null}>
    <section class="app-detail-modal" role="dialog" aria-modal="true" onclick={(event) => event.stopPropagation()}>
      <div class="catalog-section-head">
        <div><h2>{entwareDetail.name}</h2><p>{entwareDetail.description || ''}</p></div>
        <button class="icon-button" aria-label={t(locale,'common.close')} onclick={() => entwareDetail = null}>x</button>
      </div>
      <div class="tech-box mono">
        <div><span>{a(locale,'version')}</span><strong>{entwareDetail.version || entwareDetail.available_version || a(locale,'unknown')}</strong></div>
        <div><span>{a(locale,'installed')}</span><strong>{entwareDetail.installed_version || a(locale,'notInstalled')}</strong></div>
        {#if entwareDetail.architecture}<div><span>{a(locale,'architecture')}</span><strong>{entwareDetail.architecture}</strong></div>{/if}
        {#if entwareDetail.section}<div><span>{a(locale,'section')}</span><strong>{entwareDetail.section}</strong></div>{/if}
        {#if Number(entwareDetail.download_size_bytes || 0) > 0}<div><span>{a(locale,'downloadSize')}</span><strong>{bytes(entwareDetail.download_size_bytes)}</strong></div>{/if}
        {#if Number(entwareDetail.installed_size_bytes || 0) > 0}<div><span>{a(locale,'installedSize')}</span><strong>{bytes(entwareDetail.installed_size_bytes)}</strong></div>{/if}
        {#if entwareDetail.depends?.length}<div><span>{a(locale,'depends')}</span><strong>{entwareDetail.depends.join(', ')}</strong></div>{/if}
        {#if entwareDetail.maintainer}<div><span>{a(locale,'maintainer')}</span><strong>{entwareDetail.maintainer}</strong></div>{/if}
      </div>
    </section>
  </div>
{/if}

{#if webWorkspace}<ExternalWebWorkspace workspace={webWorkspace} {locale} onclose={() => webWorkspace = null}/>{/if}
{#if detailItem}
  <InstallPlanner item={detailItem} initialTab={detailStartTab} description={descriptionText(detailItem,locale)} warning={catalogWarning(detailItem)}
    canInstall={canAction(detailItem,'install')} canUpdate={canAction(detailItem,'update')} canRemove={canAction(detailItem,'remove')}
    disabled={Boolean(busyId) || updateBusy} onaction={detailAction} onclose={()=>plannerItem=null}>
    <div slot="actions" class="rf-detail-action-slot">
      {#if detailItem.kind==='module' && detailItem.installed && moduleURL(detailItem)}<a class="button" href={moduleURL(detailItem)} onclick={()=>plannerItem=null}>{a(locale,'open')}</a>{/if}
      {#if detailItem.installed && catalogWebURL(detailItem)}
        {#if webSecurityDecision(detailItem).externalAllowed}<a class="button" target="_blank" rel="noopener noreferrer" href={catalogWebURL(detailItem)}>{a(locale,'open')} :{catalogWebPort(detailItem)}</a>
        {:else}<button class="button" type="button" onclick={()=>{const item=detailItem;plannerItem=null;showWebSecurityNotice(item);}}>{a(locale,'open')} :{catalogWebPort(detailItem)}</button>{/if}
        {#if webSecurityDecision(detailItem).embedAllowed}<button class="button" type="button" disabled={webProbeBusyId===detailItem.id} onclick={()=>{const item=detailItem;plannerItem=null;void openEmbeddedWeb(item);}}>{a(locale,'msgEmbedMode')}</button>{/if}
      {/if}
      <ModuleLifecycleControls item={detailItem} {locale} disabled={Boolean(busyId) || updateBusy} onnotice={(notice)=>{actionNotice=notice;plannerItem=null;}}/>
    </div>
  </InstallPlanner>
{/if}
{#if removeItem}<RemoveConfirm item={removeItem} busy={busyId === removeItem.id && busyAction === 'remove'} oncancel={() => { if (!busyId) removeItem = null; }} onconfirm={(typed) => runCatalogAction(removeItem,'remove',typed)}/>{/if}

<style>
  .app-center-tabs { margin-bottom: 1rem; }
  .app-center-page .page-head-actions {
    display:flex;
    align-items:center;
    justify-content:flex-end;
    gap:.5rem;
    flex-wrap:wrap;
  }
  .app-center-page .check-all-button {
    white-space:nowrap;
  }
  .app-center-page .catalog-toolbar-v4 {
    display:grid;
    grid-template-columns:minmax(18rem,1fr) auto;
    gap:.65rem;
    align-items:center;
    padding:.55rem;
  }
  .app-center-page .catalog-search-group,
  .app-center-page .catalog-control-group {
    min-width:0;
    display:flex;
    align-items:center;
    gap:.48rem;
  }
  .app-center-page .catalog-search-group .search-control {
    min-width:12rem;
    flex:1 1 24rem;
  }
  .app-center-page .catalog-search-group .search-control input {
    width:100%;
    min-width:0;
  }
  .app-center-page .catalog-control-group {
    justify-content:flex-end;
    flex-wrap:wrap;
  }
  .app-center-page .channel-select {
    min-width:10.5rem;
  }
  .app-center-page .check-updates-button {
    white-space:nowrap;
  }

  .app-center-page .catalog-facets {
    display:flex;
    align-items:center;
    gap:.42rem;
    margin:.75rem 0 .85rem;
    padding:.15rem 0 .2rem;
    flex-wrap:wrap;
    overflow:visible;
  }

  .app-center-page .catalog-facet {
    flex:0 0 auto;
    display:inline-flex;
    align-items:center;
    gap:.42rem;
    min-height:30px;
    padding:.32rem .58rem;
    border:1px solid var(--rf-border,var(--border));
    border-radius:999px;
    background:transparent;
    color:var(--rf-muted,var(--muted));
    font:inherit;
    font-size:.78rem;
    cursor:pointer;
  }

  .app-center-page .catalog-facet:hover {
    color:var(--rf-text,var(--text));
    border-color:color-mix(in srgb,var(--rf-text,var(--text)) 28%,var(--rf-border,var(--border)));
  }

  .app-center-page .catalog-facet.active {
    color:var(--rf-text,var(--text));
    border-color:var(--rf-accent-border, rgba(56,189,248,.30));
    background:var(--rf-accent-soft, rgba(56,189,248,.10));
  }

  .app-center-page .catalog-facet strong {
    min-width:1.35rem;
    padding:.06rem .34rem;
    border-radius:999px;
    background:var(--rf-hover,var(--hover));
    color:inherit;
    font-size:.7rem;
    text-align:center;
  }

  .app-center-page .catalog-card-compact {
    min-height:0;
  }

  .app-center-page .catalog-card-compact.update-available {
    border-color:rgba(247,185,85,.34);
  }

  .app-center-page .catalog-card-main {
    min-width:0;
    display:grid;
    gap:.58rem;
  }

  .app-center-page .catalog-card-description {
    display:-webkit-box;
    min-height:2.65em;
    margin:.05rem 0;
    overflow:hidden;
    -webkit-box-orient:vertical;
    -webkit-line-clamp:2;
    line-clamp:2;
    color:var(--rf-muted,var(--muted));
    line-height:1.35;
  }

  .app-center-page .catalog-card-meta {
    display:flex;
    align-items:center;
    gap:.38rem;
    flex-wrap:wrap;
  }

  .app-center-page .catalog-meta-chip {
    display:inline-flex;
    align-items:center;
    min-height:24px;
    padding:.18rem .46rem;
    border:1px solid var(--rf-border,var(--border));
    border-radius:999px;
    color:var(--rf-muted,var(--muted));
    background:rgba(255,255,255,.025);
    font-size:.72rem;
    line-height:1.1;
  }

  .app-center-page .catalog-meta-chip.good {
    color:var(--rf-good,#52d273);
    border-color:rgba(82,210,115,.32);
  }

  .app-center-page .catalog-card-compact .compact-foot {
    margin-top:.7rem;
    padding-top:.62rem;
    border-top:1px solid var(--rf-border,var(--border));
  }

  .app-center-page .catalog-card-compact .catalog-actions {
    gap:.38rem;
  }
  .entware-summary { display:flex; gap:1.2rem; flex-wrap:wrap; margin:1rem 0; color:var(--rf-muted,var(--muted)); }
  .entware-package-list { display:grid; gap:.55rem; margin-top:1rem; }
  .entware-package-row { display:flex; justify-content:space-between; gap:1rem; align-items:center; border:1px solid var(--rf-border,var(--border)); border-radius:.7rem; padding:.8rem 1rem; background:var(--rf-panel,var(--panel)); }
  .entware-package-main { min-width:0; }
  .entware-package-main > div { display:flex; align-items:center; gap:.45rem; flex-wrap:wrap; }
  .entware-package-main p { margin:.25rem 0; }
  .entware-pagination { display:flex; justify-content:center; align-items:center; gap:.75rem; margin:1rem 0; }
  .app-action-console, .app-action-history { margin:1rem 0; border:1px solid var(--rf-border,var(--border)); border-radius:.75rem; background:var(--rf-panel,var(--panel)); overflow:hidden; }
  .app-action-console-head { display:flex; justify-content:space-between; gap:1rem; align-items:center; padding:.8rem 1rem; border-bottom:1px solid var(--rf-border,var(--border)); }
  .app-action-console-head > div:first-child { display:grid; gap:.2rem; }
  .app-action-log { min-height:90px; max-height:310px; overflow:auto; margin:0; padding:1rem; white-space:pre-wrap; word-break:break-word; font-size:.78rem; }
  .app-action-history-list { display:grid; }
  .app-action-history-row { display:flex; justify-content:space-between; gap:1rem; align-items:center; padding:.65rem 1rem; border-top:1px solid var(--rf-border,var(--border)); }
  .app-action-history-row > span:first-child { display:grid; gap:.15rem; }
  .app-action-history-row small { color:var(--rf-muted,var(--muted)); }
  .app-center-page .app-action-history-controls {
    display:flex;
    align-items:center;
    gap:.5rem;
    flex-wrap:wrap;
    padding:.65rem 1rem;
    border-top:1px solid var(--rf-border,var(--border));
    background:rgba(255,255,255,.015);
  }
  .app-center-page .app-action-history-controls select {
    min-width:10rem;
  }
  .app-center-page .app-action-history-row {
    width:100%;
    border-left:0;
    border-right:0;
    border-bottom:0;
    background:transparent;
    color:inherit;
    text-align:left;
    font:inherit;
    cursor:pointer;
  }
  .app-center-page .app-action-history-row:hover {
    background:var(--rf-hover,var(--hover));
  }
  .app-center-page .app-action-history-row.nested {
    padding-left:1.65rem;
  }
  .app-center-page .app-action-history-batch {
    display:grid;
    border-top:1px solid var(--rf-border,var(--border));
  }
  .app-center-page .app-action-history-batch-head {
    display:flex;
    justify-content:space-between;
    gap:1rem;
    align-items:center;
    padding:.75rem 1rem;
    background:rgba(255,255,255,.025);
  }
  .app-center-page .app-action-history-batch-head > span:first-child {
    min-width:0;
    display:grid;
    gap:.2rem;
  }
  .app-center-page .app-action-history-more {
    display:flex;
    justify-content:center;
    padding:.7rem 1rem;
    border-top:1px solid var(--rf-border,var(--border));
  }
  .app-history-sheet-backdrop {
    position:fixed;
    top:41px;
    left:241px;
    right:0;
    bottom:0;
    z-index:998;
    background:rgba(0,0,0,.58);
    backdrop-filter:blur(1.5px);
    animation:app-history-backdrop-in .30s ease both;
  }
  .app-history-sheet {
    position:fixed;
    z-index:999;
    top:41px;
    left:241px;
    right:0;
    bottom:0;
    height:auto;
    min-height:0;
    display:grid;
    grid-template-rows:auto auto minmax(0,1fr) auto;
    overflow:hidden;
    background:var(--rf-bg,#0b0d10);
    color:var(--rf-text,#f5f7fa);
    border-bottom:1px solid var(--rf-border,#29313a);
    box-shadow:0 24px 65px rgba(0,0,0,.46);
    animation:app-history-sheet-in .32s cubic-bezier(.22,.72,.2,1) both;
  }
  @keyframes app-history-backdrop-in {
    from { opacity:0; }
    to { opacity:1; }
  }
  @keyframes app-history-sheet-in {
    from { transform:translateY(-42px); opacity:0; }
    to { transform:translateY(0); opacity:1; }
  }
  .app-history-sheet-topbar {
    display:flex;
    justify-content:space-between;
    gap:1rem;
    align-items:center;
    padding:.85rem 1rem;
    background:var(--rf-surface,#12151a);
    border-bottom:1px solid var(--rf-border,#29313a);
  }
  .app-history-sheet-title {
    min-width:0;
    display:flex;
    flex-direction:column;
    gap:.16rem;
  }
  .app-history-sheet-title > strong {
    overflow:hidden;
    text-overflow:ellipsis;
    white-space:nowrap;
    font-family:"Roboto Mono","Cascadia Mono",Consolas,monospace;
    font-size:.9rem;
    color:var(--rf-text,#f5f7fa);
  }
  .app-history-sheet-kicker {
    display:flex;
    align-items:center;
    gap:.42rem;
    color:var(--rf-accent,#38bdf8);
    font-size:.66rem;
    font-weight:800;
    letter-spacing:.065em;
    text-transform:uppercase;
  }
  .app-history-sheet-kicker em {
    border:1px solid var(--rf-accent-border,rgba(56,189,248,.30));
    border-radius:var(--rf-radius-control,.32rem);
    padding:.08rem .32rem;
    color:var(--rf-accent,#38bdf8);
    background:var(--rf-accent-soft,rgba(56,189,248,.10));
    font-size:.56rem;
    font-style:normal;
  }
  .app-history-sheet-dot {
    width:.46rem;
    height:.46rem;
    border-radius:50%;
    background:var(--rf-accent,#38bdf8);
  }
  .app-history-sheet-dot.good { background:var(--good,#2ea043); }
  .app-history-sheet-dot.error { background:var(--bad,#f85149); }
  .app-history-sheet-dot.warn { background:var(--warn,#d29922); }
  .app-history-sheet-path {
    overflow:hidden;
    text-overflow:ellipsis;
    white-space:nowrap;
    color:var(--rf-muted,#8d98a4);
    font-family:"Roboto Mono","Cascadia Mono",Consolas,monospace;
    font-size:.65rem;
  }
  .app-history-sheet-actions {
    display:flex;
    align-items:center;
    gap:.42rem;
    flex:none;
  }
  .app-history-sheet-actions button,
  .app-history-sheet-footer button {
    border:1px solid var(--rf-border-strong,#36414d);
    border-radius:var(--rf-radius-control,.4rem);
    background:var(--rf-surface-2,#171b21);
    color:color-mix(in srgb,var(--rf-text,#f5f7fa) 86%,var(--rf-muted,#8d98a4));
    padding:.38rem .58rem;
    font:inherit;
    font-size:.7rem;
    cursor:pointer;
  }
  .app-history-sheet-actions button:hover,
  .app-history-sheet-footer button:hover {
    background:var(--rf-hover,#1d2229);
    border-color:var(--rf-accent-border,rgba(56,189,248,.30));
  }
  .app-history-sheet-actions button.close {
    width:2rem;
    height:2rem;
    padding:0;
    font-size:1.15rem;
    line-height:1;
    border-color:rgba(248,81,73,.38);
    color:var(--bad,#f85149);
  }
  .app-history-sheet-state {
    border:1px solid var(--rf-accent-border,rgba(56,189,248,.30));
    border-radius:var(--rf-radius-control,.34rem);
    padding:.18rem .38rem;
    color:var(--rf-accent,#38bdf8);
    background:var(--rf-accent-soft,rgba(56,189,248,.10));
    font:700 .58rem/1 "Roboto Mono","Cascadia Mono",Consolas,monospace;
    letter-spacing:.04em;
  }
  .app-history-sheet-state.good {
    color:var(--good,#2ea043);
    border-color:color-mix(in srgb,var(--good,#2ea043) 38%,transparent);
    background:color-mix(in srgb,var(--good,#2ea043) 9%,transparent);
  }
  .app-history-sheet-state.error {
    color:var(--bad,#f85149);
    border-color:color-mix(in srgb,var(--bad,#f85149) 38%,transparent);
    background:color-mix(in srgb,var(--bad,#f85149) 9%,transparent);
  }
  .app-history-sheet-state.warn {
    color:var(--warn,#d29922);
    border-color:color-mix(in srgb,var(--warn,#d29922) 38%,transparent);
    background:color-mix(in srgb,var(--warn,#d29922) 9%,transparent);
  }
  .app-history-sheet-meta,
  .app-history-sheet-footer {
    min-height:1.85rem;
    display:flex;
    align-items:center;
    gap:.85rem;
    padding:0 .85rem;
    background:var(--rf-surface-2,#171b21);
    color:var(--rf-muted,#8d98a4);
    border-bottom:1px solid var(--rf-border,#29313a);
    font:.61rem/1 "Roboto Mono","Cascadia Mono",Consolas,monospace;
  }
  .app-history-sheet-footer {
    min-height:2.2rem;
    border-top:1px solid var(--rf-border,#29313a);
    border-bottom:0;
  }
  .app-history-sheet-meta .spacer,
  .app-history-sheet-footer .spacer { flex:1; }
  .app-history-sheet-surface {
    min-height:0;
    display:grid;
    grid-template-columns:minmax(300px,28%) minmax(0,1fr);
    background:var(--rf-bg,#0b0d10);
    overflow:hidden;
  }

  .app-history-sheet-summary {
    min-width:0;
    min-height:0;
    overflow:auto;
    padding:.75rem;
    border-right:1px solid var(--rf-border,#29313a);
    background:var(--rf-surface,#12151a);
    scrollbar-width:thin;
  }
  .app-history-sheet-summary > div {
    min-width:0;
    display:grid;
    gap:.18rem;
    padding:.52rem .45rem;
    border-bottom:1px solid var(--rf-border,#29313a);
  }
  .app-history-sheet-summary span {
    color:var(--rf-muted,#8d98a4);
    font-size:.62rem;
  }
  .app-history-sheet-summary strong {
    min-width:0;
    color:var(--rf-text,#f5f7fa);
    font-size:.72rem;
    line-height:1.35;
    overflow-wrap:anywhere;
  }
  .app-history-sheet-log {
    min-width:0;
    min-height:0;
    display:grid;
    grid-template-rows:auto minmax(0,1fr);
    overflow:hidden;
    background:var(--rf-bg,#0b0d10);
  }
  .app-history-sheet-log-head {
    min-height:2.15rem;
    display:flex;
    align-items:center;
    gap:.65rem;
    padding:0 .8rem;
    border-bottom:1px solid var(--rf-border,#29313a);
    background:var(--rf-surface,#12151a);
  }
  .app-history-sheet-log-head strong {
    color:var(--rf-text,#f5f7fa);
    font-size:.72rem;
  }
  .app-history-sheet-log-head span {
    color:var(--rf-muted,#8d98a4);
    font-size:.64rem;
  }
  .app-history-sheet-log-body.error-log {
    color:color-mix(in srgb,var(--bad,#f85149) 62%,var(--rf-text,#f5f7fa));
  }
  .app-history-sheet-log-body {
    box-sizing:border-box;
    min-width:0;
    min-height:0;
    width:100%;
    height:100%;
    margin:0;
    padding:.9rem 1rem;
    overflow:auto;
    border:0;
    background:var(--rf-bg,#0b0d10);
    color:color-mix(in srgb,var(--rf-text,#f5f7fa) 88%,var(--rf-muted,#8d98a4));
    white-space:pre-wrap;
    word-break:break-word;
    font:12.5px/1.55 "Roboto Mono","Cascadia Mono",Consolas,monospace;
    scrollbar-width:thin;
  }
  @media(max-width:900px) {
    .app-history-sheet-backdrop,
    .app-history-sheet {
      left:0;
    }
  }
  @media(max-width:760px) {
    .app-history-sheet { height:78vh; }
    .app-history-sheet-meta span:nth-child(2),
    .app-history-sheet-meta span:nth-child(3) { display:none; }
    .app-history-sheet-surface {
      grid-template-columns:minmax(0,1fr);
      grid-template-rows:auto minmax(220px,1fr);
      overflow:auto;
    }
    .app-history-sheet-summary {
      overflow:visible;
      border-right:0;
      border-bottom:1px solid var(--rf-border,#29313a);
    }
  }
  @media(prefers-reduced-motion:reduce) {
    .app-history-sheet,
    .app-history-sheet-backdrop { animation-duration:.01ms; }
  }
  .app-detail-backdrop { position:fixed; inset:0; z-index:1000; display:grid; place-items:center; padding:1rem; background:rgba(0,0,0,.55); }
  .app-detail-modal { width:min(720px,100%); max-height:85vh; overflow:auto; padding:1rem; border:1px solid var(--rf-border,var(--border)); border-radius:.85rem; background:var(--rf-panel,var(--panel)); box-shadow:0 24px 80px rgba(0,0,0,.35); }
  @media (max-width: 760px) {
    .entware-package-row { align-items:flex-start; flex-direction:column; }
  }

  /* 0.6.0 release-candidate UI fixes: action history and catalog card wrapping. */
  .app-center-page .app-action-history-toggle {
    width:100%;
    min-height:64px;
    display:flex;
    justify-content:space-between;
    align-items:center;
    gap:1rem;
    padding:.85rem 1rem;
    border:0;
    background:transparent;
    color:inherit;
    text-align:left;
    cursor:pointer;
  }
  .app-center-page .app-action-history-toggle:hover {
    background:var(--rf-hover,var(--hover));
  }
  .app-center-page .app-action-history-title {
    min-width:0;
    display:grid;
    gap:.28rem;
  }
  .app-center-page .app-action-history-title > strong {
    color:var(--rf-text,var(--text));
    font-size:1rem;
    line-height:1.2;
  }
  .app-center-page .app-action-history-title > small {
    color:var(--rf-muted,var(--muted));
    font-size:.78rem;
    line-height:1.4;
  }
  .app-center-page .app-action-history-meta {
    flex:0 0 auto;
    display:flex;
    align-items:center;
    gap:.55rem;
  }
  .app-center-page .app-action-history-chevron {
    display:inline-grid;
    place-items:center;
    width:1.5rem;
    height:1.5rem;
    color:var(--rf-muted,var(--muted));
    font-size:.85rem;
    line-height:1;
    transition:transform .15s ease;
  }
  .app-center-page .app-action-history-chevron.expanded {
    transform:rotate(180deg);
  }
  .app-center-page .app-action-history-list {
    display:grid;
    max-height:min(34rem,60vh);
    overflow-y:auto;
    scrollbar-width:thin;
    border-top:1px solid var(--rf-border,var(--border));
  }
  .app-center-page .app-action-history-row {
    min-width:0;
    display:flex;
    justify-content:space-between;
    align-items:center;
    gap:1rem;
    padding:.78rem 1rem;
    border-top:0;
  }
  .app-center-page .app-action-history-row + .app-action-history-row {
    border-top:1px solid var(--rf-border,var(--border));
  }
  .app-center-page .app-action-history-copy {
    min-width:0;
    display:grid;
    gap:.22rem;
  }
  .app-center-page .app-action-history-copy strong,
  .app-center-page .app-action-history-copy small {
    min-width:0;
    overflow-wrap:anywhere;
  }

  .app-center-page .catalog-grid-v2 .catalog-card {
    min-height:100%;
  }
  .app-center-page .catalog-grid-v2 .catalog-card > div:first-child,
  .app-center-page .catalog-grid-v2 .catalog-card-head,
  .app-center-page .catalog-grid-v2 .catalog-identity,
  .app-center-page .catalog-grid-v2 .catalog-identity > div:last-child {
    min-width:0;
  }
  .app-center-page .catalog-grid-v2 .catalog-card > div > p,
  .app-center-page .catalog-grid-v2 .catalog-identity h3,
  .app-center-page .catalog-grid-v2 .catalog-identity span {
    overflow-wrap:anywhere;
  }
  .app-center-page .catalog-grid-v2 .catalog-state-stack {
    flex:0 0 auto;
    display:flex;
    flex-direction:column;
    align-items:flex-end;
    gap:.35rem;
  }
  .app-center-page .catalog-grid-v2 .tech-box > div {
    min-height:24px;
    grid-template-columns:minmax(104px,34%) minmax(0,1fr);
    gap:12px;
    align-items:start;
    padding:3px 0;
  }
  .app-center-page .catalog-grid-v2 .tech-box span,
  .app-center-page .catalog-grid-v2 .tech-box strong {
    min-width:0;
    line-height:1.35;
    white-space:normal;
    overflow-wrap:anywhere;
    word-break:break-word;
  }
  .app-center-page .catalog-grid-v2 .tech-box strong {
    overflow:visible;
    text-overflow:clip;
  }
  .app-center-page .catalog-grid-v2 .catalog-card-foot {
    margin-top:auto;
    align-items:flex-end;
  }
  .app-center-page .catalog-grid-v2 .catalog-card-foot > span {
    min-width:0;
    margin-left:auto;
    overflow-wrap:anywhere;
    text-align:right;
  }

  @media (max-width:1400px) {
    .app-center-page .catalog-toolbar-v4.routerforge {
      grid-template-columns:1fr;
    }
    .app-center-page .catalog-toolbar-v4.routerforge .catalog-control-group {
      justify-content:flex-start;
    }
  }

  @media (max-width:980px) {
    .app-center-page .catalog-toolbar-v4 {
      grid-template-columns:1fr;
    }
    .app-center-page .catalog-control-group {
      justify-content:flex-start;
    }
  }

  @media (max-width:760px) {
    .app-center-page .page-head-actions {
      justify-content:flex-start;
    }
    .app-center-page .catalog-search-group {
      align-items:stretch;
    }
    .app-center-page .catalog-control-group {
      display:grid;
      grid-template-columns:1fr;
      align-items:stretch;
    }
    .app-center-page .catalog-control-group > .button,
    .app-center-page .catalog-control-group > select {
      width:100%;
    }
    .app-center-page .channel-select {
      min-width:0;
    }
    .app-center-page .app-action-history-toggle,
    .app-center-page .app-action-history-row {
      align-items:flex-start;
    }
    .app-center-page .catalog-grid-v2 .catalog-card-head {
      flex-direction:column;
    }
    .app-center-page .catalog-grid-v2 .catalog-state-stack {
      flex-direction:row;
      align-items:center;
      flex-wrap:wrap;
    }
    .app-center-page .catalog-grid-v2 .tech-box > div {
      grid-template-columns:minmax(104px,40%) minmax(0,1fr);
    }
    .app-center-page .catalog-grid-v2 .catalog-card-foot {
      align-items:flex-start;
      flex-direction:column;
    }
    .app-center-page .catalog-grid-v2 .catalog-card-foot > span {
      margin-left:0;
      text-align:left;
    }
  }

.page-head-actions {
  flex-wrap: wrap;
  align-items: flex-start;
  row-gap: .45rem;
}
.page-head-sources-row {
  flex: 0 0 100%;
  display: flex;
  justify-content: flex-end;
}
.page-head-sources-row .button {
  min-width: 0;
}

.app-center-page .catalog-group-row {
  grid-column: 1 / -1;
  margin-top: .45rem;
  border-bottom: 1px solid var(--rf-border,var(--border));
}
.app-center-page .catalog-group-row:first-child {
  margin-top: 0;
}
.app-center-page .catalog-group-row > div {
  min-height: 34px;
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: .75rem;
  padding: 0 .15rem .4rem;
}
.app-center-page .catalog-group-row strong {
  color: var(--rf-text,var(--text));
  font-size: .84rem;
  letter-spacing: .01em;
}
.app-center-page .catalog-group-row span {
  min-width: 1.7rem;
  padding: .12rem .4rem;
  border: 1px solid var(--rf-border,var(--border));
  border-radius: 999px;
  color: var(--rf-muted,var(--muted));
  font: 600 .64rem/1 "Roboto Mono","Cascadia Mono",Consolas,monospace;
  text-align: center;
}
.app-center-page .catalog-order-select,
.app-center-page .catalog-group-select {
  min-width: 150px;
}
  /* Official and integration cards: compact default, details on demand. */
  .app-center-page .rf-view-controls{display:flex;flex-wrap:wrap;align-items:center;gap:.35rem;margin:.45rem 0}
  .app-center-page .rf-view-controls [aria-pressed="true"]{border-color:var(--rf-accent,var(--accent));color:var(--rf-accent,var(--accent))}
  .app-center-page .rf-update-link{margin:.45rem 0}
  .app-center-page .catalog-grid-v2.rf-compact-grid{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:.6rem;align-items:start}
  .app-center-page .catalog-grid-v2.rf-compact-grid.rf-list-view{grid-template-columns:minmax(0,1fr)}
  .app-center-page .rf-compact-grid .catalog-group-row{grid-column:1/-1}
  .app-center-page .catalog-grid-v2 .rf-compact-card{min-height:0;min-width:0;padding:.55rem .65rem;gap:.25rem;overflow:visible}
  .app-center-page .rf-compact-card .catalog-card-main{gap:.3rem}
  .app-center-page .rf-compact-card .catalog-card-head{display:flex;flex-direction:row;align-items:center;gap:.35rem}
  .app-center-page .rf-compact-card .catalog-identity{display:flex;min-width:0;gap:.42rem;align-items:center}
  .app-center-page .rf-compact-card .catalog-identity h3{font-size:.94rem;line-height:1.15;margin:0}
  .app-center-page .rf-compact-card .catalog-identity span{font-size:.67rem;display:none}
  .app-center-page .rf-compact-card .catalog-icon{width:32px;height:32px;min-width:32px;font-size:.68rem}
  .app-center-page .catalog-grid-v2 .rf-compact-card .catalog-state-stack{gap:.22rem;flex-direction:row;flex-wrap:wrap;justify-content:flex-end;align-items:center;max-width:52%}
  .app-center-page .rf-compact-card .catalog-state-stack input{width:auto;margin:0}
  .app-center-page .rf-compact-card .catalog-state-stack .state-chip{font-size:.66rem;min-height:19px;padding:.1rem .32rem}
  .app-center-page .rf-compact-card .catalog-card-description{min-height:0;display:block;white-space:nowrap;text-overflow:ellipsis;overflow:hidden;font-size:.75rem;margin:0}
  .app-center-page .rf-compact-card .catalog-card-meta{gap:.25rem;flex-wrap:wrap}
  .app-center-page .rf-compact-card .catalog-meta-chip{min-height:19px;font-size:.67rem;padding:.12rem .34rem;max-width:100%;overflow-wrap:anywhere}
  .app-center-page .catalog-grid-v2 .rf-compact-card .compact-foot{margin-top:.25rem;padding-top:.28rem;display:flex;flex-direction:row;align-items:center}
  .app-center-page .rf-compact-card .catalog-actions{display:flex;flex-wrap:wrap;align-items:center;gap:.25rem;width:100%}
  .app-center-page .rf-compact-card .catalog-actions>.button{font-size:.72rem;padding:.25rem .45rem;min-height:24px}
  .app-center-page .rf-card-more{margin-left:auto;max-width:100%}
  .app-center-page .rf-card-more[open]{width:auto;margin-left:auto}
  .app-center-page .rf-card-more summary{cursor:pointer;list-style:none;display:inline-block;min-width:26px;text-align:center;border:1px solid var(--rf-border,var(--border));border-radius:5px;line-height:1.3;font-size:1rem;padding:0 .2rem}
  .app-center-page .rf-card-more summary::-webkit-details-marker{display:none}
  .app-center-page .rf-more-actions{display:flex;flex-wrap:wrap;gap:.3rem;margin-top:.35rem;align-items:center}
  .app-center-page .rf-list-view .rf-compact-card{display:grid;grid-template-columns:minmax(0,1fr) minmax(150px,auto);align-items:center;gap:.75rem}
  .app-center-page .rf-list-view .rf-compact-card .compact-foot{border:0;margin:0;padding:0}
  @media(max-width:1599px){.app-center-page .catalog-grid-v2.rf-compact-grid{grid-template-columns:repeat(3,minmax(0,1fr))}}
  @media(max-width:1110px){.app-center-page .catalog-grid-v2.rf-compact-grid{grid-template-columns:repeat(2,minmax(0,1fr))}}
  @media(max-width:640px){.app-center-page .catalog-grid-v2.rf-compact-grid{grid-template-columns:minmax(0,1fr)}.app-center-page .rf-list-view .rf-compact-card{grid-template-columns:minmax(0,1fr)}}

  .app-center-page .rf-compact-grid .rf-compact-card{min-height:116px;display:flex;flex-direction:column;justify-content:space-between}
  .app-center-page .catalog-grid-v2.rf-compact-grid{align-items:stretch}
  .app-center-page .rf-compact-card .catalog-identity h3{white-space:nowrap;overflow:hidden;text-overflow:ellipsis}
  .app-center-page .rf-compact-card .catalog-identity{flex:1}
  .app-center-page .rf-compact-card .catalog-state-stack input{accent-color:var(--rf-good,#52d273);width:16px;height:16px;cursor:pointer}
  .app-center-page .rf-compact-card.rf-selected{border-color:var(--rf-good,#52d273);background:color-mix(in srgb,var(--rf-panel,var(--panel)) 94%,var(--rf-good,#52d273))}
  .app-center-page .rf-view-controls .button:disabled{opacity:.55;cursor:not-allowed}
  .app-center-page .rf-view-controls .button.primary:disabled{background:var(--rf-hover,var(--hover));color:var(--rf-muted,var(--muted))}
  .app-center-page .rf-warning-mark{color:var(--rf-warn,#f7b955);font-weight:700;margin-right:.2rem}
  .app-center-page .rf-detail-warning{width:100%;font-size:.72rem;margin:0}
  .app-center-page .rf-list-view .rf-compact-card{display:grid;min-height:0}
  .app-center-page .rf-compact-card .catalog-card-description{display:-webkit-box;-webkit-box-orient:vertical;-webkit-line-clamp:2;line-clamp:2;white-space:normal;min-height:2.7em;line-height:1.35;overflow:hidden;text-overflow:ellipsis;overflow-wrap:anywhere}
  .app-center-page .rf-compact-card .rf-app-icon{color:var(--rf-accent,var(--accent));background:color-mix(in srgb,var(--rf-panel,var(--panel)) 90%,var(--rf-accent,var(--accent)));border-color:var(--rf-border,var(--border))}
  .app-center-page .rf-app-title{appearance:none;display:block;max-width:100%;overflow:hidden;text-overflow:ellipsis;white-space:nowrap;font:inherit;font-weight:inherit;text-align:left;color:inherit;border:0;padding:0;background:transparent;cursor:pointer}
  .app-center-page .rf-app-title:hover{color:var(--rf-accent,var(--accent));text-decoration:underline}
  .app-center-page .rf-compact-card .catalog-identity>div:last-child{min-width:0;flex:1}
  .app-center-page .rf-compact-card:has(.rf-card-more[open]){position:relative;z-index:15}
  .app-center-page .rf-card-more{position:relative;flex:none}
  .app-center-page .rf-card-more .rf-more-actions{position:absolute;right:0;top:calc(100% + 5px);z-index:40;width:min(230px,calc(100vw - 36px));display:grid;justify-items:stretch;gap:4px;margin:0;padding:8px;border:1px solid var(--rf-border,var(--border));border-radius:9px;background:var(--rf-panel,var(--panel));box-shadow:0 12px 26px #0005}
  .app-center-page .rf-card-more.rf-menu-up .rf-more-actions{top:auto;bottom:calc(100% + 5px)}
  .app-center-page .rf-more-actions>.button{text-align:left;justify-content:flex-start;font-size:.78rem;white-space:normal}
  .app-center-page .rf-details-button{color:var(--rf-muted,var(--muted))}
  .rf-detail-action-slot{display:flex;align-items:center;flex-wrap:wrap;gap:8px}
  .app-center-page .rf-list-view .rf-compact-card .catalog-card-description{min-height:0}
</style>
