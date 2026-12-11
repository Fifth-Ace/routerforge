<script>
  import { rfUi } from './rf-localization.js';
  import { onMount } from 'svelte';
  import HistoryChart from '$lib/components/HistoryChart.svelte';
  import { withRequestTimeout } from '$lib/http.js';
  import { createReadSessions } from '$lib/readSessions.js';
  import { deriveDNSRouterAwareness } from './dnsRouterAwareness.js';
  import { evidenceCounts, qualityText } from './dnsHealthEvidence.js';
  import DnsBenchmark from './DnsBenchmark.svelte';

  const API = '/api/modules/dns';
  const DNS_READ_TIMEOUT_MS = 12000;
  const DNS_ROUTER_STATUS_API = '/api/modules/dns-router/service/status';
  const DNS_ROUTER_STATUS_TIMEOUT_MS = 3500;
  const reads = createReadSessions();

  const query = new URLSearchParams(window.location.search);
  const topTabs = ['overview','resolvers','rules','traffic','diagnostics'];
  const trafficTabs = ['traffic','flow','devices','interfaces','domains'];
  const diagnosticTabs = ['journal','connections','dns','system'];

  let locale = query.get('locale') === 'en' ? 'en' : 'ru';
  let tab = topTabs.includes(query.get('view')) ? query.get('view') : 'overview';
  let loading = true;
  let error = '';
  let success = '';
  let dnsRouterAwareness = null;
  let dnsRouterAwarenessTimer = null;
  let dnsRouterAwarenessBusy = false;
  let info = null;
  let resolverState = { resolvers: [], active_count: 0, disabled_count: 0, dynamic_count: 0, physical_entries: 0, dot_physical_entries: 0, dot_physical_limit: 0, doh_physical_entries: 0, doh_physical_limit: 0, secure_physical_entries: 0, secure_physical_limit: 0, plain_dns_domain_limit: 16 };
  let snapshot = {};
  let observationClock = Date.now(), overviewReceived = 0, plainReceived = 0;
  let overviewReadError = '', plainReadError = '';
  $: overviewFresh = overviewReceived > 0 && !overviewReadError && observationClock >= overviewReceived && observationClock - overviewReceived <= 30000;
  $: plainFresh = plainReceived > 0 && !plainReadError && observationClock >= plainReceived && observationClock - plainReceived <= 30000;
  let plain = { resolvers: [], recent: [], pending: 0, mode: '', note: '' };
  let history = { minutes: 5, points: [] };
  let fallbacks = { minutes: 60, edges: [] };
  let clients = [];
  let interfaces = [];
  let controlInterfaces = [];
  let controlInterfacesLoading = false;
  let controlInterfacesError = '';
  let systemInfo = {};
  let errorBursts = { minutes: 60, bursts: [] };
  let f10CompareIDs=[];
  $: f10CompareRows=configuredResolvers.filter(r=>f10CompareIDs.includes(r.id)).slice(0,8).map(resolver=>({resolver,runtime:buildResolverRuntime(resolver,allUpstreams,plainResolvers)}));
  function toggleF10Compare(id,checked){const valid=f10CompareIDs.filter(x=>configuredResolvers.some(r=>r.id===x));f10CompareIDs=checked?[...new Set([...valid,id])].slice(0,8):valid.filter(x=>x!==id);}

  let editorOpen = false;
  let editorClosing = false;
  let editorCloseTimer = null;
  let detailsOpen = false;
  let detailsClosing = false;
  let detailsCloseTimer = null;
  let parentScrollLocks = [];
  let editing = null;
  let saving = false;
  let form = blankForm();
  let advanced = false;
  let refreshTimer = null;
  let frameSyncTimer = null;
  let frameSyncRaf = null;
  let sectionAnimationUntil = 0;
  const resolverSectionCloseTimers = new Map();
  const resolverSectionOpenTimers = new Map();
  let closingResolverSections = {};
  let openingResolverSections = {};
  let refreshBusy = false;
  let healthHelp = null;

  let overviewSearch = '';
  let overviewActiveOnly = false;

  let resolverSearch = '';
  let resolverProtocol = 'all';
  let resolverStatus = 'all';
  let resolverView = (() => {
    try { return localStorage.getItem('routerforge:dns:resolver-view') === 'cards' ? 'cards' : 'detail'; }
    catch { return 'detail'; }
  })();
  let selectedResolverId = '';

  let rulesProfile = 'all';
  let rulesMinutes = 60;

  let trafficTab = 'traffic';
  let historyMinutes = 5;
  let flowSearch = '';
  let flowProfile = 'all';
  let fallbackOnly = false;
  let flowPaused = false;
  let frozenFlow = [];
  let clientSearch = '';
  let selectedIP = '';
  let clientDetail = null;
  let clientPaused = false;
  let frozenClientEvents = [];
  let clientFlowSearch = '';
  let clientOutcome = 'all';

  let diagnosticsTab = 'journal';
  let diagKind = 'all';
  let diagSearch = '';
  let diagPaused = false;
  let frozenErrors = [];
  let frozenBursts = [];
  let diagMinutes = 60;

  const strings = {
    ru: {
      title:'DNS', subtitle:rfUi('Резолверы Keenetic, маршрутизация, трафик и диагностика.',"Keenetic resolvers, routing, traffic, and diagnostics."),
      overview:'Обзор', resolvers:'Резолверы', rules:'Правила', traffic:'Трафик', diagnostics:'Диагностика',
      refresh:'Обновить', add:'Добавить DNS', edit:'Настроить', disable:'Отключить', enable:'Включить', remove:'Удалить',
      active:'АКТИВЕН', disabled:'ОТКЛЮЧЕН', dynamic:'ДИНАМИЧЕСКИЙ', global:'Все домены', scope:'Область запросов',
      requests:'Запросы', responses:'Ответы', sent:'Передано', avg:'Среднее', median:'Медиана', errors:'Ошибки', cache:'Ответы из кэша',
      activeResolvers:'Активные', disabledResolvers:'Отключённые', dynamicResolvers:'Динамические', physical:'Физические записи',
      native:'Штатный режим', nativeHint:'Один логический резолвер может разворачиваться в несколько нативных записей Keenetic.',
      noResolvers:'Резолверы не найдены.', noData:'Данных пока нет.', localRecords:'Локальные записи', rebind:'Защита DNS',
      policy:'DNS-контекст', upstreams:'Работа резолверов', advanced:'Расширенные', copy:'Копировать отчёт', saveReport:'Сохранить отчёт',
      protocol:'Протокол', address:'Адрес', uri:'DoH URL', port:'Порт', sni:'SNI / FQDN', iface:'Интерфейс', domains:'Домены',
      domainsHint:'По одному домену в строке. Пусто — для всех доменов.', spki:'SPKI', format:'Формат', cancel:'Отмена', save:'Сохранить',
      confirmDelete:'Удалить этот резолвер из конфигурации Keenetic?', confirmDisable:'Временно отключить этот резолвер?', confirmEnable:'Вернуть этот резолвер в активную конфигурацию?',
      readOnly:'Управляется Keenetic автоматически', physicalCount:'Нативных записей', moduleError:'Не удалось загрузить данные DNS',
      system:'Системный', copied:'Отчёт скопирован.', saved:'Изменение сохранено и подтверждено повторным чтением настроек.',
      rollbackNote:'Перед изменением сохраняется текущее состояние. После записи настройки проверяются; при ошибке возвращаются прежние значения.',
      topDomains:'Популярные домены', recentFlow:'Последние DNS-события', status:'Состояние', memory:'Память', rank:'Место',
      rebindOn:'Включена', rebindOff:'Выключена', protectedNets:'Защищённые сети', exclusions:'Исключения',
      editTitle:'Настройка резолвера', addTitle:'Новый резолвер', all:'Все', moduleVersion:'Версия модуля',
      secureSlots:'DoT/DoH-слоты', dnsDomainLimit:'Домены DNS', afterSave:'После сохранения', limitExceeded:'Превышен лимит Keenetic',
      mainDns:'Основной DNS', protectedDns:'Защищённые DNS', problems:'Проблемы', quality:'Качество', latency:'Задержка', fallback:'Резервный переход',
      searchDns:'Поиск DNS…', activeOnly:'Активные', currentUse:'используется сейчас', detected:'Доступен', unavailable:'Недоступен', degraded:'Есть проблемы', hadIssues:'Были сбои',      trafficShare:'трафика', timeouts:'Таймауты', policyContexts:'Маршрутные DNS-контексты', route:'Маршрут', resolverCount:'Резолверы', markTable:'MARK / TABLE',
      bindings:'Доменные привязки', bindingsHint:'Нативные domain bindings активных резолверов Keenetic.', fallbackRoutes:'Fallback-маршруты', fallbackHint:'Фактические переходы между DNS upstream за выбранный период.', keeneticProfiles:'Профили Keenetic', discoveryData:'Текущие discovery-данные', triggers:'Срабатывания', from:'Откуда', to:'Куда', allProfiles:'Все профили',
      trafficGraph:'DNS-трафик', buckets:'интервалов', flow:'DNS Flow', devices:'Устройства', interfaces:'Интерфейсы', domainsTab:'Домены',
      domainOrDevice:'Домен или устройство…', fallbackOnly:'Только fallback', pause:'Пауза', continue:'Продолжить', live:'LIVE', frozen:'ЗАМОРОЖЕНО', noMatching:'Ничего не найдено.',
      device:'Устройство', type:'Тип', profile:'Профиль', allDevices:'Все устройства', activeDevice:'Активен', offline:'Не в сети', clientState:'DNS состояние клиента', policyRoute:'Маршрут Policy', systemDefault:'Системный маршрут по умолчанию', noPolicyRoute:'Специальный маршрут Policy не обнаружен.',
      forwarded:'Forwarded', cacheLocal:'Cache local', clientAvg:'Client avg', clientP95:'Client p95', outcome:'Результат', allOutcomes:'Все результаты',
      interfaceName:'Интерфейс', network:'Сеть', topClients:'Топ клиентов', qtypes:'Типы запросов',
      journal:'Журнал', connections:'Соединения', dnsInfo:'Сведения о DNS', systemTab:'Система', errorSummary:'Сводка ошибок', examples:'Примеры доменов', localProxies:'Локальные DNS proxy', target:'Назначение',
      discovery:'Discovery', counters:'Счётчики', lastDiscovery:'Последний discovery', discoveryError:'Ошибка discovery', captureError:'Ошибка capture', clientCaptureError:'Ошибка client capture', none:'нет', runtime:'Runtime', process:'Процесс',
      health:'Состояние', issues:'Проблемы', lastUse:'Последнее использование', noFallbacks:'Fallback-переходов за период нет.', mainRecent:'Последние запросы основного DNS',
      filterProtocol:'Протокол', filterStatus:'Статус', configured:'Настроенные', routeOk:'Есть default route', routeMissing:'Нет default route',
      diagnosticsRuntime:'Диагностика сервиса', stage:'Этап', assessment:'Оценка', healthError:'Ошибка проверки'
    },
    en: {
      title:'DNS', subtitle:'Keenetic resolvers, routing, traffic and diagnostics.',
      overview:'Overview', resolvers:'Resolvers', rules:'Rules', traffic:'Traffic', diagnostics:'Diagnostics',
      refresh:'Refresh', add:'Add DNS', edit:'Configure', disable:'Disable', enable:'Enable', remove:'Delete',
      active:'ACTIVE', disabled:'DISABLED', dynamic:'DYNAMIC', global:'All domains', scope:'Query scope',
      requests:'Requests', responses:'Responses', sent:'Sent', avg:'Average', median:'Median', errors:'Errors', cache:'Cache answers',
      activeResolvers:'Active', disabledResolvers:'Disabled', dynamicResolvers:'Dynamic', physical:'Physical entries',
      native:'Native mode', nativeHint:'One logical resolver can expand into multiple native Keenetic entries.',
      noResolvers:'No resolvers found.', noData:'No data yet.', localRecords:'Local records', rebind:'DNS protection',
      policy:'DNS context', upstreams:'Resolver runtime', advanced:'Advanced', copy:'Copy report', saveReport:'Save report',
      protocol:'Protocol', address:'Address', uri:'DoH URL', port:'Port', sni:'SNI / FQDN', iface:'Interface', domains:'Domains',
      domainsHint:'One domain per line. Empty means all domains.', spki:'SPKI', format:'Format', cancel:'Cancel', save:'Save',
      confirmDelete:'Delete this resolver from Keenetic configuration?', confirmDisable:'Temporarily disable this resolver?', confirmEnable:'Restore this resolver to active configuration?',
      readOnly:'Managed automatically by Keenetic', physicalCount:'Native entries', moduleError:'Could not load DNS data',
      system:'System', copied:'Report copied.', saved:'Change applied and confirmed by readback verification.',
      rollbackNote:'Settings are backed up before changes, verified after saving, and restored on failure.',
      topDomains:'Top domains', recentFlow:'Recent DNS events', status:'Status', memory:'Memory', rank:'Rank',
      rebindOn:'Enabled', rebindOff:'Disabled', protectedNets:'Protected networks', exclusions:'Exclusions',
      editTitle:'Configure resolver', addTitle:'New resolver', all:'All', moduleVersion:'Module version',
      secureSlots:'DoT/DoH slots', dnsDomainLimit:'DNS domains', afterSave:'After save', limitExceeded:'Keenetic limit exceeded',
      mainDns:'Main DNS', protectedDns:'Protected DNS', problems:'Problems', quality:'Quality', latency:'Latency', fallback:'Fallback',
      searchDns:'Search DNS…', activeOnly:'Active', currentUse:'in use now', detected:'Detected', unavailable:'Unavailable', degraded:'Degraded', hadIssues:'Had issues',      trafficShare:'traffic', timeouts:'Timeouts', policyContexts:'Policy DNS contexts', route:'Route', resolverCount:'Resolvers', markTable:'MARK / TABLE',
      bindings:'Domain bindings', bindingsHint:'Native domain bindings of active Keenetic resolvers.', fallbackRoutes:'Fallback routes', fallbackHint:'Observed transitions between DNS upstreams in the selected period.', keeneticProfiles:'Keenetic profiles', discoveryData:'Current discovery data', triggers:'Triggers', from:'From', to:'To', allProfiles:'All profiles',
      trafficGraph:'DNS traffic', buckets:'buckets', flow:'DNS Flow', devices:'Devices', interfaces:'Interfaces', domainsTab:'Domains',
      domainOrDevice:'Domain or device…', fallbackOnly:'Fallback only', pause:'Pause', continue:'Continue', live:'LIVE', frozen:'FROZEN', noMatching:'No matching events.',
      device:'Device', type:'Type', profile:'Profile', allDevices:'All devices', activeDevice:'Active', offline:'Offline', clientState:'Client DNS state', policyRoute:'Policy route', systemDefault:'System default route', noPolicyRoute:'No dedicated policy route discovered.',
      forwarded:'Forwarded', cacheLocal:'Cache local', clientAvg:'Client avg', clientP95:'Client p95', outcome:'Outcome', allOutcomes:'All outcomes',
      interfaceName:'Interface', network:'Network', topClients:'Top clients', qtypes:'Query types',
      journal:'Journal', connections:'Connections', dnsInfo:'DNS info', systemTab:'System', errorSummary:'Error summary', examples:'Example domains', localProxies:'Local DNS proxies', target:'Target',
      discovery:'Discovery', counters:'Counters', lastDiscovery:'Last discovery', discoveryError:'Discovery error', captureError:'Capture error', clientCaptureError:'Client capture error', none:'none', runtime:'Runtime', process:'Process',
      health:'Health', issues:'Issues', lastUse:'Last use', noFallbacks:'No fallback transitions for this period.', mainRecent:'Recent main DNS queries',
      filterProtocol:'Protocol', filterStatus:'Status', configured:'Configured', routeOk:'Default route available', routeMissing:'No default route',
      diagnosticsRuntime:'Runtime diagnostics', stage:'Stage', assessment:'Assessment', healthError:'Health error'
    }
  };

  $: L = strings[locale];
  $: resolvers = resolverState?.resolvers || [];
  $: activeResolvers = resolvers.filter((r) => !r.disabled && !r.dynamic);
  $: disabledResolvers = resolvers.filter((r) => r.disabled && !r.preset);
  $: dynamicResolvers = resolvers.filter((r) => r.dynamic);
  $: presetResolvers = resolvers.filter((r) => r.preset);
  $: availablePresets = presetResolvers.filter((r) => r.disabled);
  $: configuredResolvers = resolvers.filter((r) => !r.preset || !r.disabled);
  $: allUpstreams = snapshot?.upstreams || [];
  $: systemUpstreams = allUpstreams.filter((u) => u.profile === 'System');
  $: protectedUpstreams = systemUpstreams.length ? systemUpstreams : allUpstreams;
  $: policyUpstreams = allUpstreams.filter((u) => u.profile !== 'System');
  $: profiles = [...new Set(allUpstreams.map((u) => u.profile).filter(Boolean))].sort((a,b) => a.localeCompare(b, locale, { numeric:true }));
  $: plainResolvers = [...(plain?.resolvers || [])].sort((a,b) => String(a.address || '').localeCompare(String(b.address || ''), undefined, { numeric:true }));
  $: totalRequests = Number(snapshot?.total_requests || 0) + plainResolvers.reduce((sum,r) => sum + Number(r.requests || 0), 0);
  $: totalResponses = Number(snapshot?.total_responses || 0) + plainResolvers.reduce((sum,r) => sum + Number(r.responses || 0), 0);
  $: totalFallbacks = Number(snapshot?.total_fallbacks || 0);
  $: totalTimeouts = Number(snapshot?.total_timeouts || 0) + plainResolvers.reduce((sum,r) => sum + Number(r.timeouts || 0), 0);
  $: totalErrors = allUpstreams.reduce((sum,u) => sum + Number(u.servfail || 0) + Number(u.refused || 0) + Number(u.other_errors || 0) + Number(u.timeouts || 0), 0) + plainResolvers.reduce((sum,r) => sum + Number(r.errors || 0) + Number(r.timeouts || 0), 0);
  $: topDomains = snapshot?.top_domains || [];
  $: liveFlow = snapshot?.flow || [];
  $: dotSlotsUsed = Number(resolverState?.dot_physical_entries || 0);
  $: dohSlotsUsed = Number(resolverState?.doh_physical_entries || 0);
  $: dotSlotLimit = Number(resolverState?.dot_physical_limit || 8);
  $: dohSlotLimit = Number(resolverState?.doh_physical_limit || 8);
  $: secureSlotsUsed = dotSlotsUsed + dohSlotsUsed;
  $: secureSlotLimit = dotSlotLimit + dohSlotLimit;
  $: plainDnsDomainLimit = Number(resolverState?.plain_dns_domain_limit || 16);
  $: formDomainCount = form.domains.split(/\r?\n|,/).map((v) => v.trim()).filter(Boolean).length;
  $: formPhysicalCount = formDomainCount || 1;
  $: editorAffectsActive = !editing || (!editing.disabled && !editing.dynamic);
  $: editingActiveDoTSlots = editing && editorAffectsActive && editing.protocol === 'DoT' ? Number(editing.physical_count || 1) : 0;
  $: editingActiveDoHSlots = editing && editorAffectsActive && editing.protocol === 'DoH' ? Number(editing.physical_count || 1) : 0;
  $: formActiveDoTSlots = editorAffectsActive && form.protocol === 'DoT' ? formPhysicalCount : 0;
  $: formActiveDoHSlots = editorAffectsActive && form.protocol === 'DoH' ? formPhysicalCount : 0;
  $: projectedDoTSlots = Math.max(0, dotSlotsUsed - editingActiveDoTSlots + formActiveDoTSlots);
  $: projectedDoHSlots = Math.max(0, dohSlotsUsed - editingActiveDoHSlots + formActiveDoHSlots);
  $: dotCapacityExceeded = dotSlotLimit > 0 && projectedDoTSlots > dotSlotLimit;
  $: dohCapacityExceeded = dohSlotLimit > 0 && projectedDoHSlots > dohSlotLimit;
  $: plainDomainExceeded = form.protocol === 'DNS' && formDomainCount > plainDnsDomainLimit;
  $: editorLimitExceeded = dotCapacityExceeded || dohCapacityExceeded || plainDomainExceeded;

  $: filteredPlain = plainResolvers.filter((r) => {
    if (overviewActiveOnly && !plainRecentlyActive(r)) return false;
    const q = overviewSearch.trim().toLowerCase();
    return !q || `${r.name || ''} ${r.address || ''} ${r.source || ''} ${r.interface || ''} ${(r.domains || []).join(' ')}`.toLowerCase().includes(q);
  });
  $: filteredProtected = protectedUpstreams.filter((u) => {
    if (overviewActiveOnly && !u.active) return false;
    const q = overviewSearch.trim().toLowerCase();
    return !q || `${u.name || ''} ${u.target || ''} ${u.sni || ''} ${u.domain || ''}`.toLowerCase().includes(q);
  });
  $: problematicPlain = plainResolvers.filter((r) => ['warn','error'].includes(plainStatus(r).cls));
  $: problematicProtected = protectedUpstreams.filter((u) => ['warn','error'].includes(upstreamStatus(u).cls));
  $: serverCount = protectedUpstreams.length + plainResolvers.length;
  $: problemResolverCount = problematicPlain.length + problematicProtected.length;
  $: healthEvidence = evidenceCounts(protectedUpstreams, plainResolvers, plainResolvers.map(plainStatus), observationClock, dnsHealthConfig().windowMin, overviewFresh, plainFresh);
  $: healthyCount = healthEvidence.healthy;
  $: activeCount = protectedUpstreams.filter((u) => u.active).length + plainResolvers.filter(plainRecentlyActive).length;
  $: downCount = protectedUpstreams.filter((u) => upstreamStatus(u).cls === 'error').length + plainResolvers.filter((r) => plainStatus(r).cls === 'error').length;
  $: degradedCount = protectedUpstreams.filter((u) => upstreamStatus(u).cls === 'warn').length + plainResolvers.filter((r) => plainStatus(r).cls === 'warn').length;
  $: problemResolverPreview = [
    ...problematicPlain.map((r) => `${r.name || r.address}: ${plainStatus(r).detail || plainStatus(r).label}`),
    ...problematicProtected.map((u) => `${u.name || u.target || u.sni || `:${u.port}`}: ${protectedHealthDetail(u)}`)
  ].slice(0, 3).join(' · ');

  $: filteredResolvers = resolvers.filter((r) => {
    const q = resolverSearch.trim().toLowerCase();
    const status = r.dynamic ? 'dynamic' : r.disabled ? 'disabled' : 'active';
    if (resolverProtocol !== 'all' && r.protocol !== resolverProtocol) return false;
    if (resolverStatus === 'preset' && !r.preset) return false;
    if (resolverStatus !== 'all' && resolverStatus !== 'preset' && status !== resolverStatus) return false;
    return !q || `${r.name || ''} ${r.provider || ''} ${r.variant || ''} ${r.protocol || ''} ${r.address || ''} ${r.uri || ''} ${r.sni || ''} ${(r.domains || []).join(' ')}`.toLowerCase().includes(q);
  });

  let resolverSections = [];
  let collapsedResolverSections = {};

  $: resolverSections = buildResolverSections(filteredResolvers, locale);
  $: if (filteredResolvers.length && !filteredResolvers.some((r) => r.id === selectedResolverId)) selectedResolverId = filteredResolvers[0].id;
  $: if (!filteredResolvers.length && selectedResolverId) selectedResolverId = '';
  $: selectedResolver = filteredResolvers.find((r) => r.id === selectedResolverId) || null;
  $: selectedRuntime = selectedResolver ? buildResolverRuntime(selectedResolver, allUpstreams, plainResolvers) : null;
  $: selectedRecent = selectedResolver ? resolverRecentEvents(selectedResolver, selectedRuntime, liveFlow, plain?.recent || []) : [];

  $: ruleEdges = (fallbacks?.edges || []).filter((e) => rulesProfile === 'all' || e.from_profile === rulesProfile);
  $: ruleEdgeCount = ruleEdges.reduce((sum,e) => sum + Number(e.count || 0), 0);
  $: profileStats = profiles.map((name) => {
    const rows = allUpstreams.filter((u) => u.profile === name);
    return { name, count:rows.length, active:rows.filter((u) => u.active).length, requests:rows.reduce((sum,u) => sum + Number(u.requests || 0), 0), first:rows[0] || {} };
  });

  $: flowSource = flowPaused ? frozenFlow : liveFlow;
  $: flowRows = flowSource.slice().reverse().filter((x) => {
    const q = flowSearch.trim().toLowerCase();
    if (q && !`${x.domain || ''} ${x.client_name || ''} ${x.client_hostname || ''} ${x.client_ip || ''} ${x.upstream || ''}`.toLowerCase().includes(q)) return false;
    if (flowProfile !== 'all' && x.profile !== flowProfile) return false;
    if (fallbackOnly && !x.fallback) return false;
    return true;
  }).slice(0,500);
  $: filteredClients = clients.filter((c) => {
    const q = clientSearch.trim().toLowerCase();
    return !q || `${c.name || ''} ${c.hostname || ''} ${c.ip || ''} ${c.mac || ''} ${c.policy || ''} ${c.access || ''} ${c.ssid || ''}`.toLowerCase().includes(q);
  }).sort((a,b) => {
    if (Boolean(a.active) !== Boolean(b.active)) return a.active ? -1 : 1;
    return String(a.name || a.hostname || a.ip || '').localeCompare(String(b.name || b.hostname || b.ip || ''), locale, { numeric:true, sensitivity:'base' });
  });
  $: clientEventSource = clientPaused ? frozenClientEvents : (clientDetail?.events || []);
  $: clientEvents = clientEventSource.filter((e) => {
    const q = clientFlowSearch.trim().toLowerCase();
    if (q && !`${e.domain || ''} ${e.resolver || ''} ${e.rcode || ''}`.toLowerCase().includes(q)) return false;
    if (clientOutcome !== 'all' && e.outcome !== clientOutcome) return false;
    return true;
  });
  $: qtypeGroups = Object.entries(liveFlow.reduce((acc,row) => { const key = row.qtype || '—'; acc[key] = (acc[key] || 0) + 1; return acc; }, {})).sort((a,b) => b[1] - a[1]);

  $: diagErrorsSource = diagPaused ? frozenErrors : (snapshot?.errors || []);
  $: diagRows = diagErrorsSource.slice().reverse().filter((x) => {
    if (diagKind !== 'all' && x.kind !== diagKind) return false;
    const q = diagSearch.trim().toLowerCase();
    return !q || `${x.kind || ''} ${x.profile || ''} ${x.upstream || ''} ${x.domain || ''} ${x.message || ''}`.toLowerCase().includes(q);
  }).slice(0,500);
  $: diagBursts = (diagPaused ? frozenBursts : (errorBursts?.bursts || snapshot?.error_bursts || [])).slice(0,20);

  $: historyPoints = history?.points || [];

  function blankForm() {
    return { protocol:'DoT', address:'', uri:'', port:853, sni:'', interface:'', domains:'', spki:'', format:'' };
  }

  function editorInterfaceOptions() {
    const rows = [...(controlInterfaces || [])];
    const current = String(form.interface || '').trim();
    if (current && !rows.some((item) => item.id === current)) {
      rows.unshift({ id:current, description:locale === 'en' ? 'Current configuration' : 'Текущая конфигурация', type:'', address:'', linux:'' });
    }
    return rows;
  }

  function num(value) { return Number(value || 0); }
  function fmtInt(value) { return new Intl.NumberFormat(locale === 'en' ? 'en-GB' : 'ru-RU').format(num(value)); }
  function fmtPct(value, digits = 1) { return `${num(value).toFixed(digits)}%`; }
  function fmtMs(value) { const n = num(value); return n ? `${n < 10 ? n.toFixed(1) : n.toFixed(0)} ms` : '—'; }
  function timeOnly(value) { const d = new Date(value); return Number.isNaN(d.getTime()) ? '—' : d.toLocaleTimeString(locale === 'en' ? 'en-GB' : 'ru-RU'); }
  function fmtAgo(value) {
    if (!value || String(value).startsWith('0001-')) return '—';
    const ms = Date.now() - new Date(value).getTime();
    if (!Number.isFinite(ms)) return '—';
    if (ms < 60_000) return locale === 'en' ? 'now' : 'сейчас';
    const m = Math.floor(ms / 60_000);
    if (m < 60) return locale === 'en' ? `${m}m ago` : `${m} мин назад`;
    const h = Math.floor(m / 60);
    if (h < 24) return locale === 'en' ? `${h}h ago` : `${h} ч назад`;
    const d = Math.floor(h / 24);
    return locale === 'en' ? `${d}d ago` : `${d} дн назад`;
  }
  function plainRecentlyActive(r = {}) {
    const iso = String(r.last_request || '');
    if (!iso || iso.startsWith('0001-')) return false;
    const ts = new Date(iso).getTime();
    return Number.isFinite(ts) && Date.now() - ts < 5 * 60 * 1000;
  }
  function boundedHealthNumber(value, fallback, min, max) {
    const parsed = Number(value);
    if (!Number.isFinite(parsed)) return fallback;
    return Math.min(max, Math.max(min, parsed));
  }

  function dnsHealthConfig() {
    const defaults = {
      windowMin:5, failCount:10, failRate:2, latencyP95Ms:1500, latencySamples:20,
      downRequests:5, downWindowSec:60, historyMin:60
    };
    try {
      const raw = JSON.parse(localStorage.getItem('routerforge.settings') || '{}');
      return {
        windowMin: Math.round(boundedHealthNumber(raw.dnsHealthWindowMin, defaults.windowMin, 1, 15)),
        failCount: Math.round(boundedHealthNumber(raw.dnsHealthFailCount, defaults.failCount, 1, 1000)),
        failRate: boundedHealthNumber(raw.dnsHealthFailRate, defaults.failRate, .1, 50),
        latencyP95Ms: Math.round(boundedHealthNumber(raw.dnsHealthLatencyP95Ms, defaults.latencyP95Ms, 100, 10000)),
        latencySamples: Math.round(boundedHealthNumber(raw.dnsHealthLatencySamples, defaults.latencySamples, 1, 1000)),
        downRequests: Math.round(boundedHealthNumber(raw.dnsHealthDownRequests, defaults.downRequests, 1, 100)),
        downWindowSec: Math.round(boundedHealthNumber(raw.dnsHealthDownWindowSec, defaults.downWindowSec, 30, 300)),
        historyMin: Math.round(boundedHealthNumber(raw.dnsHealthHistoryMin, defaults.historyMin, 15, 60))
      };
    } catch {
      return defaults;
    }
  }

  function mergePlainHealthBuckets(rows = []) {
    const merged = new Map();
    for (const row of rows) {
      for (const bucket of row?.health_buckets || []) {
        const minute = Number(bucket?.minute);
        if (!Number.isFinite(minute)) continue;
        const current = merged.get(minute) || { minute, requests:0, responses:0, errors:0, timeouts:0, nxdomain:0, p95_latency_ms:0 };
        current.requests += num(bucket.requests);
        current.responses += num(bucket.responses);
        current.errors += num(bucket.errors);
        current.timeouts += num(bucket.timeouts);
        current.nxdomain += num(bucket.nxdomain);
        current.p95_latency_ms = Math.max(current.p95_latency_ms, num(bucket.p95_latency_ms));
        merged.set(minute, current);
      }
    }
    return merged;
  }

  function plainHealthWindow(bucketMap, endMinute, minutes) {
    const start = endMinute - Math.max(1, minutes) + 1;
    const out = { requests:0, responses:0, errors:0, timeouts:0, nxdomain:0, p95_latency_ms:0, failures:0, fail_rate:0, successes:0 };
    for (const [minute, bucket] of bucketMap) {
      if (minute < start || minute > endMinute) continue;
      out.requests += num(bucket.requests);
      out.responses += num(bucket.responses);
      out.errors += num(bucket.errors);
      out.timeouts += num(bucket.timeouts);
      out.nxdomain += num(bucket.nxdomain);
      out.p95_latency_ms = Math.max(out.p95_latency_ms, num(bucket.p95_latency_ms));
    }
    out.failures = out.errors + out.timeouts;
    const attempts = out.responses + out.timeouts;
    out.successes = Math.max(0, out.responses - out.errors);
    out.fail_rate = attempts > 0 ? out.failures / attempts * 100 : 0;
    return out;
  }

  function healthWindowState(metrics, cfg, allowDown = true) {
    const attempts = metrics.responses + metrics.timeouts;
    if (allowDown && attempts >= cfg.downRequests && metrics.successes === 0) return 'down';
    const failureProblem = metrics.failures >= cfg.failCount && metrics.fail_rate >= cfg.failRate;
    const latencyProblem = metrics.responses >= cfg.latencySamples && metrics.p95_latency_ms >= cfg.latencyP95Ms;
    if (failureProblem || latencyProblem) return 'degraded';
    return 'healthy';
  }

  function healthDetail(metrics, cfg, state) {
    if (state === 'down') {
      return locale === 'en'
        ? `${metrics.responses + metrics.timeouts} attempts · no successful replies`
        : `${metrics.responses + metrics.timeouts} попыток · нет успешных ответов`;
    }
    if (state === 'degraded') {
      if (metrics.responses >= cfg.latencySamples && metrics.p95_latency_ms >= cfg.latencyP95Ms) {
        return `p95 ${Math.round(metrics.p95_latency_ms)} ms · ${metrics.responses} ${locale === 'en' ? 'replies' : 'ответов'}`;
      }
      return `${metrics.failures} ${locale === 'en' ? 'failures' : 'сбоев'} · ${metrics.fail_rate.toFixed(2)}%`;
    }
    return '';
  }

  function plainHealthState(rows = []) {
    if (!rows.length) return { cls:'neutral', label:L.detected, detail:'', failures:0, failRate:0, errors:0, timeouts:0, nxdomain:0, quality:null };
    const buckets = mergePlainHealthBuckets(rows);
    const active = rows.some(plainRecentlyActive);
    if (!buckets.size) {
      return { cls:active ? 'good' : 'neutral', label:active ? L.active : L.detected, detail:'', failures:0, failRate:0, errors:0, timeouts:0, nxdomain:0, quality:null };
    }

    const cfg = dnsHealthConfig();
    const nowMinute = Math.floor(Date.now() / 60000);
    const current = plainHealthWindow(buckets, nowMinute, cfg.windowMin);
    const downMinutes = Math.max(1, Math.ceil(cfg.downWindowSec / 60));
    const down = plainHealthWindow(buckets, nowMinute, downMinutes);
    const downState = healthWindowState(down, cfg, true);
    const currentState = downState === 'down' ? 'down' : healthWindowState(current, cfg, false);
    const quality = current.responses + current.timeouts > 0 ? Math.max(0, 100 - current.fail_rate) : null;

    if (currentState === 'down') {
      return { cls:'error', label:L.unavailable, detail:healthDetail(down, cfg, 'down'), failures:down.failures, failRate:down.fail_rate, errors:down.errors, timeouts:down.timeouts, nxdomain:down.nxdomain, quality };
    }
    if (currentState === 'degraded') {
      return { cls:'warn', label:L.degraded, detail:healthDetail(current, cfg, 'degraded'), failures:current.failures, failRate:current.fail_rate, errors:current.errors, timeouts:current.timeouts, nxdomain:current.nxdomain, quality };
    }

    const oldest = nowMinute - cfg.historyMin + 1;
    let lastIssueEnd = null;
    for (let end = nowMinute - 1; end >= oldest; end--) {
      const historic = plainHealthWindow(buckets, end, cfg.windowMin);
      const historicDown = plainHealthWindow(buckets, end, downMinutes);
      if (healthWindowState(historicDown, cfg, true) === 'down' || healthWindowState(historic, cfg, false) === 'degraded') {
        lastIssueEnd = end;
        break;
      }
    }
    if (lastIssueEnd !== null) {
      const ago = Math.max(1, nowMinute - lastIssueEnd);
      return {
        cls:'neutral', label:L.hadIssues,
        detail:locale === 'en' ? `${ago} min ago · current window is healthy` : `${ago} мин назад · сейчас всё нормально`,
        failures:current.failures, failRate:current.fail_rate, errors:current.errors, timeouts:current.timeouts, nxdomain:current.nxdomain, quality
      };
    }

    return {
      cls:active ? 'good' : 'neutral', label:active ? L.active : L.detected,
      detail:'', failures:current.failures, failRate:current.fail_rate,
      errors:current.errors, timeouts:current.timeouts, nxdomain:current.nxdomain, quality
    };
  }

  function plainStatus(r = {}) {
    return plainHealthState([r]);
  }
  function upstreamStatus(u = {}) {
    if (u.health_status === 'DOWN') return { cls:'error', label:'DOWN' };
    if (u.health_status === 'DEGRADED') return { cls:'warn', label:'DEGRADED' };
    if (u.active) return { cls:'good', label:L.active };
    if (u.health_status === 'UP') return { cls:'neutral', label:'UP' };
    return { cls:'neutral', label:u.health_status || L.detected };
  }

  function protectedHealthDetail(u = {}) {
    const state = upstreamStatus(u);
    const w = u.stats_5m || {};
    const failures = num(w.errors) + num(w.timeouts);
    const p95 = num(w.p95_latency_ms);
    const quality = qualityText(w, locale);
    if (state.cls === 'error') {
      if (failures) return locale === 'en' ? `${failures} failures in 5 min · resolver is down` : `${failures} сбоев за 5 мин · резолвер недоступен`;
      return locale === 'en' ? 'runtime health reports no replies' : 'runtime health сообщает, что ответов нет';
    }
    if (state.cls === 'warn') {
      if (failures) return locale === 'en' ? `${failures} failures in 5 min · quality ${quality}` : `${failures} сбоев за 5 мин · качество ${quality}`;
      if (p95) return locale === 'en' ? `runtime degraded · p95 ${Math.round(p95)} ms` : `runtime DEGRADED · p95 ${Math.round(p95)} мс`;
      return locale === 'en' ? 'runtime health marked this resolver degraded' : 'runtime health пометил этот резолвер как DEGRADED';
    }
    return state.label;
  }

  function healthSeverityText(state = {}) {
    if (state.cls === 'error') return locale === 'en'
      ? 'Critical: this DNS is currently unavailable. Requests may move to another resolver.'
      : 'Критично: этот DNS сейчас недоступен. Запросы могут уйти на другой резолвер.';
    if (state.cls === 'warn') return locale === 'en'
      ? 'Warning: DNS still works, but failures or latency exceed the configured threshold.'
      : 'Предупреждение: DNS ещё работает, но ошибки или задержка превысили настроенный порог.';
    if (state.label === L.hadIssues) return locale === 'en'
      ? 'Informational: there were problems recently, but the current health window is normal.'
      : 'Информация: недавно были сбои, но текущее окно уже в норме.';
    return locale === 'en'
      ? 'Normal: no current health trigger requires attention.'
      : 'Норма: сейчас ни один health-порог не требует внимания.';
  }

  function plainHealthTooltip(r = {}) {
    const state = plainStatus(r);
    const cfg = dnsHealthConfig();
    const reason = state.detail ? `${state.detail}. ` : '';
    return locale === 'en'
      ? `${healthSeverityText(state)}\n${reason}Plain DNS uses a ${cfg.windowMin}-minute rolling window. Degraded requires at least ${cfg.failCount} failures AND ${cfg.failRate}% failure rate, or p95 ≥ ${cfg.latencyP95Ms} ms after ${cfg.latencySamples} replies. NXDOMAIN is a normal “name not found” reply and does not count as a failure.`
      : `${healthSeverityText(state)}\n${reason}Обычный DNS оценивается по скользящему окну ${cfg.windowMin} мин. Для «Есть проблемы» нужно одновременно минимум ${cfg.failCount} сбоев И ${cfg.failRate}% ошибок, либо p95 ≥ ${cfg.latencyP95Ms} мс после ${cfg.latencySamples} ответов. NXDOMAIN — нормальный ответ «имя не найдено» и ошибкой не считается.`;
  }

  function protectedHealthTooltip(u = {}) {
    const state = upstreamStatus(u);
    const w = u.stats_5m || {};
    const failures = num(w.errors) + num(w.timeouts);
    const p95 = num(w.p95_latency_ms);
    const quality = qualityText(w, locale);
    return locale === 'en'
      ? `${healthSeverityText(state)}\nCurrent 5 min: ${failures} failures, p95 ${p95 ? `${Math.round(p95)} ms` : '—'}, quality ${quality}. Protected DoT/DoH health also uses RouterForge runtime probes, so DEGRADED/DOWN can appear even when the historical journal is empty.`
      : `${healthSeverityText(state)}\nТекущие 5 мин: ${failures} сбоев, p95 ${p95 ? `${Math.round(p95)} мс` : '—'}, качество ${quality}. Для защищённых DoT/DoH учитываются также runtime-проверки RouterForge, поэтому DEGRADED/DOWN может появиться даже без записи в историческом журнале.`;
  }

  function overviewHealthTooltip() {
    return locale === 'en'
      ? 'Positive count requires a fresh snapshot plus recent health evidence. Protected DNS: UP with a check or observation within 3 minutes. Plain DNS: a successful reply within the configured health window and no current failure trigger. Unknown is not healthy.'
      : 'В числитель входят только DNS со свежим снимком и наблюдениями: UP и проверка/наблюдение за 3 минуты для защищённых DNS; успешный ответ в health-окне без текущего триггера для обычных. Неизвестный статус не считается здоровым.';
  }

  function problemsTooltip() {
    return locale === 'en'
      ? 'Shows how many resolvers need attention now. The diagnostics journal is historical and can contain old Quad9 errors while another resolver is currently healthy. Plain DNS timeouts are also visible in Traffic → recent DNS requests.'
      : 'Показывает, сколько резолверов требуют внимания прямо сейчас. Журнал диагностики исторический: в нём могут оставаться старые ошибки Quad9, пока другой DNS уже полностью здоров. Таймауты обычного DNS также видны в «Трафик → последние DNS-запросы».';
  }

  function latencyTooltip() {
    return locale === 'en'
      ? 'p95 means 95% of replies were this fast or faster. It exposes occasional slow replies better than the average. Very high p95 can mark DNS degraded even with zero packet errors.'
      : 'p95 означает: 95% ответов пришли не медленнее этого значения. Он лучше среднего показывает редкие долгие ответы. Поэтому DNS может получить «Есть проблемы» из-за высокой задержки даже при нуле сетевых ошибок.';
  }

  function qualityTooltip() {
    return locale === 'en'
      ? 'Quality reflects successful replies in the current health window. 100% does not guarantee low latency: a slow resolver can still be degraded.'
      : 'Качество показывает долю успешных ответов в текущем health-окне. 100% не означает низкую задержку: медленный DNS всё равно может быть отмечен как проблемный.';
  }

  function showHealthHelp(event, text, title = '') {
    const rect = event.currentTarget.getBoundingClientRect();
    const width = Math.min(360, Math.max(260, window.innerWidth - 24));
    const left = Math.max(12, Math.min(window.innerWidth - width - 12, rect.left + rect.width / 2 - width / 2));
    const below = rect.bottom + 8;
    const top = below + 170 < window.innerHeight ? below : Math.max(12, rect.top - 178);
    healthHelp = { text, title, left, top, width };
  }
  function hideHealthHelp() { healthHelp = null; }
  function toggleHealthHelp(event, text, title = '') {
    event.preventDefault();
    event.stopPropagation();
    if (healthHelp?.text === text) hideHealthHelp();
    else showHealthHelp(event, text, title);
  }

  function qualityClass(w = {}) {
    if (![w?.success,w?.errors,w?.timeouts].some(v=>typeof v==='number'&&Number.isFinite(v)&&v>0) || !Number.isFinite(w?.quality_pct)) return '';
    const q = w.quality_pct;
    if (w.quality_status === 'BAD' || q < 90) return 'bad-text';
    if (w.quality_status === 'WARN' || q < 98) return 'warn-text';
    return 'good-text';
  }
  function latencyClass(value) { const n = num(value); return n >= 500 ? 'bad' : n >= 200 ? 'warn' : 'good'; }
  function share(value) { return totalRequests ? num(value) / totalRequests * 100 : 0; }
  function scopes(resolver) { return resolver?.domains?.length ? resolver.domains : []; }
  function displayDomain(domain) { if (domain === 'xn--p1ai') return '.рф'; return domain ? `.${domain}` : L.global; }
  function endpoint(resolver) {
    if (resolver.protocol === 'DoH') return resolver.uri || '—';
    const port = resolver.port || (resolver.protocol === 'DoT' ? 853 : 53);
    return `${resolver.address || '—'}:${port}`;
  }
  function resolverStatusClass(resolver) { if (resolver.disabled) return resolver.preset ? 'info' : 'warn'; if (resolver.dynamic) return 'neutral'; return 'good'; }
  function resolverStatusText(resolver) { if (resolver.disabled) return L.disabled; if (resolver.dynamic) return L.dynamic; return L.active; }
  function resolverScopeSummary(resolver) {
    const count = scopes(resolver).length;
    if (!count) return L.global;
    return locale === 'en' ? `${count} domain${count === 1 ? '' : 's'}` : `${count} ${count === 1 ? 'домен' : count > 1 && count < 5 ? 'домена' : 'доменов'}`;
  }
  const PRIVATE_DNS_PROVIDERS = new Set(['Comss.one','Xbox DNS','AstraCat','MALW','Mafioznik']);
  const DNS_PROVIDER_HINTS = [
    { provider:'Cloudflare', addresses:['1.1.1.1'], hosts:['one.one.one.one','cloudflare-dns.com'] },
    { provider:'Google', addresses:['8.8.8.8','8.8.4.4'], hosts:['dns.google'] },
    { provider:'Quad9', addresses:['9.9.9.9'], hosts:['dns.quad9.net'] },
    { provider:'AdGuard', addresses:['94.140.14.14'], hosts:['dns.adguard-dns.com'] },
    { provider:'Yandex', addresses:['77.88.8.8'], hosts:['common.dot.dns.yandex.net'] },
    { provider:'Control D', addresses:['76.76.2.0'], hosts:['p0.freedns.controld.com','freedns.controld.com'] },
    { provider:'DNS4EU', addresses:['86.54.11.100'], hosts:['unfiltered.joindns4.eu'] },
    { provider:'Comss.one', addresses:['195.133.25.16'], hosts:['dns.comss.one'] },
    { provider:'Xbox DNS', addresses:[], hosts:['xbox-dns.ru'] },
    { provider:'AstraCat', addresses:[], hosts:['dns.astracat.ru','dns.astracat.network'] },
    { provider:'MALW', addresses:[], hosts:['dns.malw.link'] },
    { provider:'Mafioznik', addresses:[], hosts:['dns.mafioznik.xyz'] }
  ];

  function canonicalResolverHint(value) {
    return String(value || '').trim().toLowerCase().replace(/^\[|\]$/g, '').replace(/\.$/, '');
  }

  function resolverDoHHostname(resolver) {
    try { return canonicalResolverHint(new URL(String(resolver?.uri || '')).hostname); }
    catch { return ''; }
  }

  function inferKnownResolverProvider(resolver) {
    if (!resolver || resolver.dynamic || !resolver.disabled || resolver.protocol === 'DNS') return '';
    const candidates = new Set();
    const address = canonicalResolverHint(resolver.address);
    const sni = canonicalResolverHint(resolver.sni);
    const dohHost = resolver.protocol === 'DoH' ? resolverDoHHostname(resolver) : '';
    if (address) candidates.add(address);
    if (sni) candidates.add(sni);
    if (dohHost) candidates.add(dohHost);

    for (const hint of DNS_PROVIDER_HINTS) {
      if (hint.addresses.some((value) => candidates.has(value)) || hint.hosts.some((value) => candidates.has(value))) {
        return hint.provider;
      }
    }
    return '';
  }

  function resolverSectionProvider(resolver) {
    const explicit = String(resolver?.provider || '').trim();
    if (resolver?.preset) return explicit;
    if (!resolver?.disabled || resolver?.dynamic || resolver?.protocol === 'DNS') return '';
    return explicit || inferKnownResolverProvider(resolver);
  }

  function isPrivatePresetProvider(provider) {
    return PRIVATE_DNS_PROVIDERS.has(String(provider || '').trim());
  }

  function resolverSectionKind(resolver) {
    const provider = resolverSectionProvider(resolver);
    if (!provider) return 'custom';
    return isPrivatePresetProvider(provider) ? 'private' : 'public';
  }

  function resolverProviderBadge(resolver) {
    const kind = resolverSectionKind(resolver);
    return kind === 'private' ? 'PRIVATE' : kind === 'public' ? 'PUBLIC' : '';
  }

  function resolverProviderKey(resolver) {
    const provider = resolverSectionProvider(resolver);
    return provider ? `${provider.toLowerCase()}\u0000${String(resolver?.protocol || '').toLowerCase()}` : '';
  }

  function dedupeProviderRows(rows = []) {
    const manualKeys = new Set(
      rows
        .filter((resolver) => !resolver?.preset && resolver?.disabled)
        .map(resolverProviderKey)
        .filter(Boolean)
    );
    return rows.filter((resolver) => {
      if (!resolver?.preset || !resolver?.disabled) return true;
      const key = resolverProviderKey(resolver);
      return !key || !manualKeys.has(key);
    });
  }

  function buildProviderResolverGroups(rows = [], currentLocale = 'ru') {
    const byProvider = new Map();
    for (const resolver of rows) {
      const provider = resolverSectionProvider(resolver) || (currentLocale === 'en' ? 'Provider DNS' : 'DNS провайдера');
      if (!byProvider.has(provider)) byProvider.set(provider, []);
      byProvider.get(provider).push(resolver);
    }

    const rank = { DoT:0, DoH:1, DNS:2 };
    return [...byProvider.keys()]
      .sort((a,b) => a.localeCompare(b, currentLocale === 'en' ? 'en' : 'ru', { numeric:true, sensitivity:'base' }))
      .map((provider) => {
        const providerRows = byProvider.get(provider).slice().sort((a,b) => {
          const aRank = Object.prototype.hasOwnProperty.call(rank, a.protocol) ? rank[a.protocol] : 9;
          const bRank = Object.prototype.hasOwnProperty.call(rank, b.protocol) ? rank[b.protocol] : 9;
          if (aRank !== bRank) return aRank - bRank;
          return endpoint(a).localeCompare(endpoint(b), undefined, { numeric:true, sensitivity:'base' });
        });
        return {
          key:`provider:${provider}`,
          label:provider,
          subtitle:currentLocale === 'en' ? 'Provider resolvers · DoT + DoH' : rfUi('Резолверы провайдера · DoT + DoH',"Provider resolvers · DoT + DoH"),
          preset:true,
          resolvers:providerRows
        };
      });
  }

  function buildResolverSections(rows = [], currentLocale = 'ru') {
    const sections = [];
    const custom = rows.filter((resolver) => resolverSectionKind(resolver) === 'custom');
    if (custom.length) {
      sections.push({
        key:'custom',
        label:currentLocale === 'en' ? 'Keenetic / custom' : 'Keenetic / свои',
        subtitle:currentLocale === 'en' ? 'Configured, active and dynamic resolvers' : rfUi('Настроенные, активные и динамические резолверы',"Configured, active, and dynamic resolvers"),
        kind:'custom',
        badge:'LOCAL',
        total:custom.length,
        groups:[{
          key:'custom',
          label:currentLocale === 'en' ? 'Keenetic / custom' : 'Keenetic / свои',
          subtitle:currentLocale === 'en' ? 'Configured, active and dynamic resolvers' : rfUi('Настроенные, активные и динамические резолверы',"Configured, active, and dynamic resolvers"),
          preset:false,
          resolvers:custom
        }]
      });
    }

    const publicRows = dedupeProviderRows(rows.filter((resolver) => resolverSectionKind(resolver) === 'public'));
    if (publicRows.length) {
      sections.push({
        key:'public-presets',
        label:currentLocale === 'en' ? 'Public DNS' : 'Публичные DNS',
        subtitle:currentLocale === 'en' ? 'Public provider resolvers · built-in and disabled' : rfUi('Публичные провайдеры · встроенные и отключённые',"Public providers · built-in and disabled"),
        kind:'public',
        badge:'PUBLIC',
        total:publicRows.length,
        groups:buildProviderResolverGroups(publicRows, currentLocale)
      });
    }

    const privateRows = dedupeProviderRows(rows.filter((resolver) => resolverSectionKind(resolver) === 'private'));
    if (privateRows.length) {
      sections.push({
        key:'private-presets',
        label:currentLocale === 'en' ? 'Private DNS' : 'Частные DNS',
        subtitle:currentLocale === 'en' ? 'Private provider resolvers · built-in and disabled' : rfUi('Частные провайдеры · встроенные и отключённые',"Private providers · built-in and disabled"),
        kind:'private',
        badge:'PRIVATE',
        total:privateRows.length,
        groups:buildProviderResolverGroups(privateRows, currentLocale)
      });
    }

    return sections;
  }
  function resolverListTitle(resolver) {
    if (resolver?.preset) return resolver.variant || resolver.protocol || 'DNS';
    return resolver?.name || resolver?.protocol || 'DNS';
  }

  function resolverPresetKind(resolver) {
    return resolverProviderBadge(resolver);
  }

  function resolverStatusPillClass(resolver) {
    const base = resolverStatusClass(resolver);
    return resolver?.disabled ? `${base} is-disabled` : base;
  }

  function isResolverSectionCollapsed(key) {
    return !!collapsedResolverSections[key];
  }

  function isResolverSectionClosing(key) {
    return !!closingResolverSections[key];
  }

  function isResolverSectionOpening(key) {
    return !!openingResolverSections[key];
  }

  function isResolverSectionVisuallyCollapsed(key) {
    return isResolverSectionCollapsed(key) || isResolverSectionClosing(key);
  }

  function shouldRenderResolverSection(key) {
    return !isResolverSectionCollapsed(key) || isResolverSectionClosing(key);
  }

  function resolverSectionMotionMs() {
    try { return window.matchMedia('(prefers-reduced-motion: reduce)').matches ? 0 : 220; }
    catch { return 220; }
  }

  function clearResolverSectionTimer(timers, key) {
    const timer = timers.get(key);
    if (timer !== undefined) {
      clearTimeout(timer);
      timers.delete(key);
    }
  }

  function clearResolverSectionFlag(flags, key) {
    if (!flags[key]) return flags;
    const next = { ...flags };
    delete next[key];
    return next;
  }

  function startResolverSectionOpening(key, duration) {
    clearResolverSectionTimer(resolverSectionOpenTimers, key);
    openingResolverSections = { ...openingResolverSections, [key]: true };
    if (duration <= 0) {
      openingResolverSections = clearResolverSectionFlag(openingResolverSections, key);
      return;
    }
    const timer = setTimeout(() => {
      openingResolverSections = clearResolverSectionFlag(openingResolverSections, key);
      resolverSectionOpenTimers.delete(key);
    }, duration);
    resolverSectionOpenTimers.set(key, timer);
  }

  function toggleResolverSection(key) {
    const duration = resolverSectionMotionMs();

    // direct collapse state binding keeps the template reactive without relying
    // on unrelated resolver polling to trigger a later DOM update.
    // Re-open a section while its cheap close animation is still running.
    if (isResolverSectionClosing(key)) {
      clearResolverSectionTimer(resolverSectionCloseTimers, key);
      closingResolverSections = clearResolverSectionFlag(closingResolverSections, key);
      collapsedResolverSections = { ...collapsedResolverSections, [key]: false };
      startResolverSectionOpening(key, duration);
      sectionAnimationUntil = performance.now() + duration;
      queueFrameHeightSync();
      return;
    }

    // Opening mounts once, then only opacity/transform are animated.
    if (isResolverSectionCollapsed(key)) {
      collapsedResolverSections = { ...collapsedResolverSections, [key]: false };
      startResolverSectionOpening(key, duration);
      sectionAnimationUntil = performance.now() + duration;
      queueFrameHeightSync();
      return;
    }

    // Closing keeps layout stable during the visual animation. The subtree is
    // removed once at the end, avoiding per-frame layout recalculation.
    clearResolverSectionTimer(resolverSectionOpenTimers, key);
    openingResolverSections = clearResolverSectionFlag(openingResolverSections, key);
    closingResolverSections = { ...closingResolverSections, [key]: true };
    sectionAnimationUntil = performance.now() + duration;

    const finishClose = () => {
      collapsedResolverSections = { ...collapsedResolverSections, [key]: true };
      closingResolverSections = clearResolverSectionFlag(closingResolverSections, key);
      resolverSectionCloseTimers.delete(key);
      queueFrameHeightSync();
    };

    if (duration <= 0) finishClose();
    else {
      const timer = setTimeout(finishClose, duration);
      resolverSectionCloseTimers.set(key, timer);
      queueFrameHeightSync();
    }
  }

  function setResolverView(value) {
    if (!['detail','cards'].includes(value)) return;
    resolverView = value;
    try { localStorage.setItem('routerforge:dns:resolver-view', value); } catch {}
    queueFrameHeightSync();
  }
  function selectResolver(id) { selectedResolverId = id; }

  function resetDetailsTransition() {
    clearTimeout(detailsCloseTimer);
    detailsClosing = false;
  }

  function openResolverDetails(id) {
    selectResolver(id);
    resetDetailsTransition();
    prepareEditorViewport();
    detailsOpen = true;
  }

  function closeResolverDetails() {
    if (!detailsOpen || detailsClosing) return;
    detailsClosing = true;
    clearTimeout(detailsCloseTimer);
    detailsCloseTimer = setTimeout(() => {
      detailsOpen = false;
      detailsClosing = false;
      unlockParentScroll();
    }, 260);
  }

  function openEditFromDetails(resolver) {
    clearTimeout(detailsCloseTimer);
    detailsOpen = false;
    detailsClosing = false;
    openEdit(resolver);
  }

  function normHost(value) { return String(value || '').trim().toLowerCase().replace(/^\[|\]$/g, '').replace(/\.$/, ''); }
  function normURL(value) {
    const raw = String(value || '').trim();
    if (!raw) return '';
    try {
      const u = new URL(raw);
      const pathname = u.pathname === '/' ? '' : u.pathname.replace(/\/+$/, '');
      return `${u.protocol.toLowerCase()}//${u.host.toLowerCase()}${pathname}${u.search}`;
    } catch { return raw.toLowerCase().replace(/\/+$/, ''); }
  }
  function resolverUpstreamRows(resolver, rows = []) {
    if (!resolver || resolver.protocol === 'DNS') return [];
    const protocol = String(resolver.protocol || '').toLowerCase();
    if (protocol === 'doh') {
      const uri = normURL(resolver.uri);
      return rows.filter((u) => String(u.protocol || '').toLowerCase() === protocol && normURL(u.target) === uri);
    }
    const address = normHost(resolver.address);
    const sni = normHost(resolver.sni);
    return rows.filter((u) => {
      if (String(u.protocol || '').toLowerCase() !== protocol || normHost(u.target) !== address) return false;
      const upstreamSNI = normHost(u.sni);
      return sni ? upstreamSNI === sni : !upstreamSNI;
    });
  }
  function resolverPlainRows(resolver, rows = []) {
    if (!resolver || resolver.protocol !== 'DNS') return [];
    const address = normHost(resolver.address);
    const port = num(resolver.port || 53);
    return rows.filter((r) => normHost(r.address) === address && num(r.port || 53) === port);
  }
  function latestISO(rows = [], key = 'last_request') {
    let latest = '';
    let latestMS = 0;
    for (const row of rows) {
      const value = String(row?.[key] || '');
      const ms = new Date(value).getTime();
      if (Number.isFinite(ms) && ms > latestMS) { latestMS = ms; latest = value; }
    }
    return latest;
  }
  function aggregateWindow(rows = [], key = 'stats_5m') {
    const out = { requests:0, responses:0, late_responses:0, pending:0, success:0, errors:0, timeouts:0, fallbacks:0, avg_latency_ms:0, p95_latency_ms:0, max_latency_ms:0, quality_pct:null, fallback_pct:0, quality_status:'OK' };
    let latencyWeighted = 0;
    let latencyWeight = 0;
    for (const row of rows) {
      const w = row?.[key] || {};
      out.requests += num(w.requests);
      out.responses += num(w.responses);
      out.late_responses += num(w.late_responses);
      out.pending += num(w.pending);
      out.success += num(w.success);
      out.errors += num(w.errors);
      out.timeouts += num(w.timeouts);
      out.fallbacks += num(w.fallbacks);
      out.p95_latency_ms = Math.max(out.p95_latency_ms, num(w.p95_latency_ms));
      out.max_latency_ms = Math.max(out.max_latency_ms, num(w.max_latency_ms));
      const weight = num(w.responses) || num(w.requests);
      if (weight > 0 && num(w.avg_latency_ms) > 0) { latencyWeighted += num(w.avg_latency_ms) * weight; latencyWeight += weight; }
    }
    if (latencyWeight) out.avg_latency_ms = latencyWeighted / latencyWeight;
    const attempts = out.success + out.errors + out.timeouts;
    if (attempts > 0) out.quality_pct = out.success / attempts * 100;
    if (out.requests > 0) out.fallback_pct = out.fallbacks / out.requests * 100;
    out.quality_status = out.quality_pct === null ? 'UNKNOWN' : out.quality_pct < 90 ? 'BAD' : out.quality_pct < 98 ? 'WARN' : 'OK';
    return out;
  }
  function aggregatePlain(rows = []) {
    const out = { requests:0, responses:0, errors:0, timeouts:0, nxdomain:0, fallbacks:0, avg_latency_ms:0, p95_latency_ms:0, quality_pct:null, fallback_pct:0 };
    let latencyWeighted = 0;
    let latencyWeight = 0;
    for (const row of rows) {
      out.requests += num(row.requests);
      out.responses += num(row.responses);
      out.errors += num(row.errors);
      out.timeouts += num(row.timeouts);
      out.nxdomain += num(row.nxdomain);
      out.p95_latency_ms = Math.max(out.p95_latency_ms, num(row.p95_latency_ms));
      const weight = num(row.responses) || num(row.requests);
      if (weight > 0 && num(row.avg_latency_ms) > 0) { latencyWeighted += num(row.avg_latency_ms) * weight; latencyWeight += weight; }
    }
    if (latencyWeight) out.avg_latency_ms = latencyWeighted / latencyWeight;
    if (out.requests > 0) out.quality_pct = Math.min(100, out.responses / out.requests * 100);
    return out;
  }
  function runtimeStateForRows(rows = []) {
    if (!rows.length) return { cls:'neutral', label:locale === 'en' ? 'NO RUNTIME' : 'НЕТ RUNTIME' };
    if (rows.some((u) => u.health_status === 'DOWN')) return { cls:'error', label:'DOWN' };
    if (rows.some((u) => u.health_status === 'DEGRADED')) return { cls:'warn', label:'DEGRADED' };
    if (rows.some((u) => u.active)) return { cls:'good', label:L.active };
    if (rows.some((u) => u.health_status === 'UP')) return { cls:'neutral', label:'UP' };
    return { cls:'neutral', label:L.detected };
  }
  function pickDiagnostic(rows = []) {
    const withDiagnostics = rows.filter((u) => u?.diagnostic?.ran);
    if (!withDiagnostics.length) return null;
    return withDiagnostics.sort((a,b) => {
      const rank = (u) => u.diagnostic?.status === 'FAIL' ? 3 : u.health_status === 'DOWN' ? 2 : u.health_status === 'DEGRADED' ? 1 : 0;
      return rank(b) - rank(a);
    })[0]?.diagnostic || null;
  }
  function buildResolverRuntime(resolver, upstreamRows = [], plainRows = []) {
    if (!resolver) return null;
    if (resolver.protocol === 'DNS') {
      const rows = resolverPlainRows(resolver, plainRows);
      const summary = aggregatePlain(rows);
      const active = rows.some(plainRecentlyActive);
      let state = { cls:'neutral', label:rows.length ? L.detected : (locale === 'en' ? 'NO RUNTIME' : 'НЕТ RUNTIME') };
      if (rows.length) state = plainHealthState(rows);
      else if (active) state = { cls:'good', label:L.active };
      return { kind:'plain', rows, summary, state, windows:null, diagnostic:null, ports:[num(resolver.port || 53)], last_request:latestISO(rows) };
    }
    const rows = resolverUpstreamRows(resolver, upstreamRows);
    const windows = {
      stats_5m:aggregateWindow(rows, 'stats_5m'),
      stats_1h:aggregateWindow(rows, 'stats_1h'),
      stats_24h:aggregateWindow(rows, 'stats_24h')
    };
    return {
      kind:'secure', rows, summary:windows.stats_5m, state:runtimeStateForRows(rows), windows,
      diagnostic:pickDiagnostic(rows),
      ports:[...new Set(rows.map((u) => num(u.port)).filter(Boolean))].sort((a,b) => a - b),
      profilePorts:[...new Set(rows.map((u) => num(u.profile_dns_port)).filter(Boolean))].sort((a,b) => a - b),
      last_request:latestISO(rows)
    };
  }
  function resolverRecentEvents(resolver, runtime, flowRows = [], plainRecent = []) {
    if (!resolver || !runtime) return [];
    if (resolver.protocol === 'DNS') {
      const address = normHost(resolver.address);
      const port = num(resolver.port || 53);
      return plainRecent.filter((e) => normHost(e.resolver) === address && num(e.port || 53) === port).slice(0, 40).map((e) => ({
        time:e.time, domain:e.domain, qtype:e.qtype, fallback:false, status:e.status || e.rcode || '—', rcode:e.rcode || ''
      }));
    }
    const ports = new Set(runtime.ports || []);
    return flowRows.slice().reverse().filter((e) => ports.has(num(e.port))).slice(0, 40).map((e) => ({
      time:e.time, domain:e.domain, qtype:e.qtype, fallback:Boolean(e.fallback), status:e.fallback ? 'FALLBACK' : 'OK', rcode:''
    }));
  }
  function runtimeWindowLabel(key) {
    if (key === 'stats_5m') return locale === 'en' ? '5 minutes' : '5 минут';
    if (key === 'stats_1h') return locale === 'en' ? '1 hour' : '1 час';
    return locale === 'en' ? '24 hours' : '24 часа';
  }
  function proxyName(proxy) { return proxy.display_name || (proxy.name === 'System' ? L.system : proxy.name); }
  function outcomeClass(value) { return value === 'FORWARDED' ? 'good' : value === 'ERROR' || value === 'CLIENT_TIMEOUT' ? 'error' : value === 'CACHE_LOCAL' ? 'info' : 'neutral'; }

  async function request(path, options = {}) {
    const headers = { Accept:'application/json', ...(options.headers || {}) };
    if (options.body !== undefined) {
      headers['Content-Type'] = 'application/json';
      headers['X-RouterForge-Action'] = 'dns-control';
    }
    const method = String(options.method || 'GET').toUpperCase();
    const perform = async (signal) => {
      const requestOptions = { ...options, headers, cache:'no-store' };
      if (signal) requestOptions.signal = signal;
      const response = await fetch(`${API}${path}`, requestOptions);
      const text = await response.text();
      let data = null;
      try { data = text ? JSON.parse(text) : {}; } catch { data = { error:text || `HTTP ${response.status}` }; }
      if (!response.ok) throw new Error(data?.error || `HTTP ${response.status}`);
      return data;
    };
    if (method === 'GET' || method === 'HEAD') {
      return withRequestTimeout(`${API}${path}`, DNS_READ_TIMEOUT_MS, perform, options.signal);
    }
    return perform(undefined);
  }

  async function refreshDNSRouterAwareness() {
    if (dnsRouterAwarenessBusy || document.hidden) return;
    const read = reads.begin('awareness');
    dnsRouterAwarenessBusy = true;
    try {
      const status = await withRequestTimeout(DNS_ROUTER_STATUS_API, DNS_ROUTER_STATUS_TIMEOUT_MS, async (signal) => {
        const response = await fetch(DNS_ROUTER_STATUS_API, {
          method:'GET',
          headers:{ Accept:'application/json' },
          cache:'no-store',
          credentials:'same-origin',
          signal
        });
        if (!response.ok) throw new Error('HTTP ' + response.status);
        return response.json();
      }, read.signal);
      if (read.isCurrent()) dnsRouterAwareness = deriveDNSRouterAwareness(status);
    } catch {
      if (read.isCurrent()) dnsRouterAwareness = null;
    } finally {
      if (read.isCurrent()) dnsRouterAwarenessBusy = false;
      read.finish();
    }
  }

  function onDNSRouterVisibilityChange() {
    if (!document.hidden) refreshDNSRouterAwareness();
  }

  async function loadAll(quiet = false) {
    const read = reads.begin('overview');
    if (!quiet) { loading = true; error = ''; }
    try {
      const [nextInfo, nextResolvers, nextSnapshot] = await Promise.all([
        request('/info', { signal: read.signal }),
        request('/resolvers', { signal: read.signal }),
        request('/snapshot', { signal: read.signal })
      ]);
      if (!read.isCurrent()) return;
      info = nextInfo;
      resolverState = nextResolvers;
      snapshot = nextSnapshot;
      overviewReceived = observationClock = Date.now(); overviewReadError = '';
      try {
        const nextPlain = await request('/plain-dns?limit=160', { signal: read.signal });
        if (read.isCurrent()) { plain = nextPlain; plainReceived = observationClock = Date.now(); plainReadError = ''; }
      } catch (e) { if (read.isCurrent()) { plainReadError = String(e?.message || e); observationClock = Date.now(); } }
    } catch (e) {
      if (read.isCurrent()) { overviewReadError = String(e?.message || e); observationClock = Date.now(); }
    } finally {
      if (read.isCurrent()) loading = false;
      read.finish();
    }
  }

  async function loadReadView(key, path, apply) {
    const read = reads.begin(key);
    try {
      const result = await request(path, { signal: read.signal });
      if (read.isCurrent()) apply(result);
    } catch (e) {
      if (read.isCurrent()) error = e?.message || String(e);
    } finally {
      read.finish();
    }
  }

  async function loadHistory() {
    const minutes = historyMinutes;
    return loadReadView('history', `/history?minutes=${minutes}`, (result) => { history = result; });
  }
  async function loadFallbacks() {
    const minutes = rulesMinutes;
    return loadReadView('fallbacks', `/fallbacks?minutes=${minutes}`, (result) => { fallbacks = result; });
  }
  async function loadClients() {
    return loadReadView('clients', '/clients', (result) => { clients = result.clients || []; });
  }
  async function loadInterfaces() {
    return loadReadView('interfaces', '/interfaces', (result) => { interfaces = result.interfaces || []; });
  }
  async function loadControlInterfaces() {
    const read = reads.begin('control-interfaces');
    controlInterfacesLoading = true;
    controlInterfacesError = '';
    try {
      const result = await request('/control-interfaces', { signal: read.signal });
      if (read.isCurrent()) controlInterfaces = result.interfaces || [];
    } catch (e) {
      if (read.isCurrent()) controlInterfacesError = e?.message || String(e);
    } finally {
      if (read.isCurrent()) controlInterfacesLoading = false;
      read.finish();
    }
  }
  async function loadSelectedClient() {
    if (!selectedIP || clientPaused) return;
    const ip = selectedIP;
    return loadReadView('client', `/client?ip=${encodeURIComponent(ip)}&limit=800`, (result) => {
      if (selectedIP === ip && !clientPaused) clientDetail = result;
    });
  }
  async function loadSystem() {
    return loadReadView('system', '/system', (result) => { systemInfo = result; });
  }
  async function loadBursts() {
    const minutes = diagMinutes;
    return loadReadView('bursts', `/error-bursts?minutes=${minutes}`, (result) => { errorBursts = result; });
  }

  async function ensureViewData(nextTab = tab) {
    if (nextTab === 'rules') await loadFallbacks();
    if (nextTab === 'traffic') await ensureTrafficData();
    if (nextTab === 'diagnostics') await ensureDiagnosticsData();
  }
  async function ensureTrafficData() {
    if (trafficTab === 'traffic') await loadHistory();
    else if (trafficTab === 'devices') selectedIP ? await loadSelectedClient() : await loadClients();
    else if (trafficTab === 'interfaces') await loadInterfaces();
  }
  async function ensureDiagnosticsData() {
    if (diagnosticsTab === 'journal') await loadBursts();
    else if (diagnosticsTab === 'system') await loadSystem();
  }

  async function refreshCurrent() {
    observationClock = Date.now();
    if (refreshBusy || document.hidden) return;

    // Resolver management is interaction-heavy. A full 5s refresh replaces
    // resolverState + snapshot + plain DNS data and can keep the main thread
    // busy while users expand/collapse resolver groups. The resolver page is
    // already refreshed on initial load, manual Refresh, and every mutation.
    // Keep automatic polling for the live telemetry tabs only.
    if (tab === 'resolvers') return;

    refreshBusy = true;
    try {
      await loadAll(true);
      await ensureViewData(tab);
    } finally { refreshBusy = false; }
  }

  function setTab(value) {
    tab = value;
    const next = new URL(window.location.href);
    next.searchParams.set('view', value);
    window.history.replaceState(window.history.state, '', next);
    const parentRoutes = { overview:'/dns', resolvers:'/dns/servers', rules:'/dns/routing', traffic:'/dns/traffic', diagnostics:'/dns/tools' };
    try {
      if (window.parent !== window && window.parent.location.pathname.startsWith('/dns')) {
        const target = parentRoutes[value] || '/dns';
        if (window.parent.location.pathname !== target) window.parent.history.replaceState(window.parent.history.state, '', target);
      }
    } catch {}
    ensureViewData(value);
  }
  function setTrafficTab(value) { if (!trafficTabs.includes(value)) return; trafficTab = value; ensureTrafficData(); }
  function setDiagnosticsTab(value) { if (!diagnosticTabs.includes(value)) return; diagnosticsTab = value; ensureDiagnosticsData(); }
  function selectHistory(value) { historyMinutes = value; loadHistory(); }
  function selectRulesMinutes(value) { rulesMinutes = value; loadFallbacks(); }
  function selectDiagMinutes(value) { diagMinutes = value; loadBursts(); }

  function toggleFlowPause() { if (!flowPaused) { frozenFlow = liveFlow.slice(); flowPaused = true; } else { flowPaused = false; frozenFlow = []; } }
  function toggleClientPause() { if (!clientPaused) { frozenClientEvents = (clientDetail?.events || []).slice(); clientPaused = true; } else { clientPaused = false; frozenClientEvents = []; loadSelectedClient(); } }
  function toggleDiagPause() { if (!diagPaused) { frozenErrors = (snapshot?.errors || []).slice(); frozenBursts = (errorBursts?.bursts || snapshot?.error_bursts || []).slice(); diagPaused = true; } else { diagPaused = false; frozenErrors = []; frozenBursts = []; loadBursts(); } }
  function openClient(ip) { selectedIP = ip; clientPaused = false; frozenClientEvents = []; clientDetail = null; loadSelectedClient(); }
  function closeClient() { reads.cancel('client'); selectedIP = ''; clientPaused = false; frozenClientEvents = []; clientDetail = null; loadClients(); }

  function resetEditorTransition() {
    clearTimeout(editorCloseTimer);
    editorClosing = false;
  }

  function lockParentScroll() {
    try {
      if (window.parent === window || parentScrollLocks.length) return;
      const doc = window.parent.document;
      const candidates = [];
      const seen = new Set();

      let node = window.frameElement?.parentElement || null;
      while (node) {
        const style = window.parent.getComputedStyle(node);
        if (/(auto|scroll|overlay)/.test(style.overflowY) && node.scrollHeight > node.clientHeight) {
          candidates.push(node);
        }
        node = node.parentElement;
      }

      if (doc.scrollingElement) candidates.push(doc.scrollingElement);
      if (doc.documentElement) candidates.push(doc.documentElement);
      if (doc.body) candidates.push(doc.body);

      parentScrollLocks = candidates
        .filter((element) => element && !seen.has(element) && seen.add(element))
        .map((element) => ({
          element,
          overflowY:element.style.overflowY,
          overscrollBehaviorY:element.style.overscrollBehaviorY
        }));

      for (const lock of parentScrollLocks) {
        lock.element.style.overflowY = 'hidden';
        lock.element.style.overscrollBehaviorY = 'none';
      }
    } catch {
      parentScrollLocks = [];
    }
  }

  function unlockParentScroll() {
    for (const lock of parentScrollLocks) {
      try {
        lock.element.style.overflowY = lock.overflowY;
        lock.element.style.overscrollBehaviorY = lock.overscrollBehaviorY;
      } catch {}
    }
    parentScrollLocks = [];
  }

  function prepareEditorViewport() {
    syncResolverEditorViewport();
    lockParentScroll();
    syncResolverEditorViewport();
  }

  function closeEditor() {
    if (!editorOpen || editorClosing) return;
    editorClosing = true;
    clearTimeout(editorCloseTimer);
    editorCloseTimer = setTimeout(() => {
      editorOpen = false;
      editorClosing = false;
      unlockParentScroll();
    }, 260);
  }

  function openAdd() {
    resetEditorTransition();
    editing = null;
    form = blankForm();
    loadControlInterfaces();
    prepareEditorViewport();
    editorOpen = true;
  }
  function openEdit(resolver) {
    resetEditorTransition();
    editing = resolver;
    form = {
      protocol:resolver.protocol || 'DoT', address:resolver.address || '', uri:resolver.uri || '',
      port:resolver.port || (resolver.protocol === 'DoH' ? 443 : resolver.protocol === 'DNS' ? 53 : 853),
      sni:resolver.sni || '', interface:resolver.interface || '', domains:(resolver.domains || []).join('\n'), spki:resolver.spki || '', format:resolver.format || ''
    };
    loadControlInterfaces();
    prepareEditorViewport();
    editorOpen = true;
  }
  function payloadFromForm() {
    return {
      protocol:form.protocol,
      address:form.protocol === 'DoH' ? '' : form.address.trim(),
      uri:form.protocol === 'DoH' ? form.uri.trim() : '',
      port:Number(form.port || 0),
      sni:form.protocol === 'DoT' ? form.sni.trim() : '',
      interface:form.interface.trim(),
      domains:form.domains.split(/\r?\n|,/).map((v) => v.trim()).filter(Boolean),
      spki:['DoT','DoH'].includes(form.protocol) ? form.spki.trim() : '',
      format:form.protocol === 'DoH' ? form.format.trim() : ''
    };
  }
  async function previewNativeSPKI() {
    if(saving)return;
    const before=JSON.stringify(payloadFromForm());
    const previous=payloadFromForm();
    let host,address,port;
    try {
      if(previous.protocol==='DoH'){
        const url=new URL(previous.uri);
        if(url.protocol!=='https:'||url.username||url.password||url.hash)throw Error('Invalid HTTPS endpoint');
        host=url.hostname.toLowerCase();address=host;port=Number(url.port||443);
      }else if(previous.protocol==='DoT'){
        host=previous.sni.toLowerCase();address=previous.address.toLowerCase();port=Number(previous.port||853);
        if(!host)throw Error(locale==='en'?'Set TLS SNI first':'Сначала укажи SNI / FQDN');
      }else return;
      saving=true;error='';success='';
      const response=await fetch('/api/platform/dns-tls-preview',{method:'POST',credentials:'same-origin',cache:'no-store',redirect:'error',signal:AbortSignal.timeout(12000),headers:{'Content-Type':'application/json','Accept':'application/json'},body:JSON.stringify({transport:previous.protocol.toLowerCase(),host,address,port})});
      if(!response.ok)throw Error('TLS preview HTTP '+response.status);
      const result=await response.json();
      if(!editorOpen||editorClosing||before!==JSON.stringify(payloadFromForm()))throw Error(locale==='en'?'DNS draft changed; preview again':'Черновик DNS изменён; повтори проверку');
      if(result.verified!==true||result.changes_applied!==false||result.host!==host||result.port!==port||!/^[A-Za-z0-9+/]{43}=$/.test(result.spki||''))throw Error('TLS preview not verified');
      const msg=(locale==='en'?'Certificate verified by Core. Compare the pin with an independent trusted source. Native firmware determines runtime authentication; it may not combine CA and SPKI. Copy into draft?':'Core проверил сертификат. Сверь SPKI с независимым источником. Правила проверки рабочего TLS определяет прошивка; CA и SPKI могут быть альтернативами. Поместить pin в черновик?')+'\nIP: '+result.address+'\n'+(result.certificate?.subject||'')+'\n'+(result.certificate?.issuer||'')+'\n'+(result.certificate?.not_after||'')+'\nOLD: '+(previous.spki||'—')+'\nNEW: '+result.spki;
      if(confirm(msg)){form={...form,spki:result.spki};success=locale==='en'?'Pin copied to draft; not applied':'SPKI помещён в черновик; не применён';}
    }catch(e){error=String(e?.message||e);}
    finally{saving=false;}
  }
  async function saveEditor() {
    saving = true; error = ''; success = '';
    try {
      const payload = payloadFromForm();
      const result = editing
        ? await request(`/resolvers/${encodeURIComponent(editing.id)}`, { method:'PATCH', body:JSON.stringify(payload) })
        : await request('/resolvers', { method:'POST', body:JSON.stringify(payload) });
      if (result?.resolver?.id) selectedResolverId = result.resolver.id;
      closeEditor();
      success = L.saved;
      await loadAll(true);
    } catch (e) { error = e?.message || String(e); }
    finally { saving = false; }
  }
  async function resolverAction(resolver, action) {
    const prompts = { delete:L.confirmDelete, disable:L.confirmDisable, enable:resolver.preset ? (locale === 'en' ? 'Enable this built-in public DNS in Keenetic?' : 'Включить этот встроенный публичный DNS в Keenetic?') : L.confirmEnable };
    if (!confirm(prompts[action])) return false;
    error = ''; success = '';
    try {
      if (action === 'delete') await request(`/resolvers/${encodeURIComponent(resolver.id)}`, { method:'DELETE', body:null });
      else await request(`/resolvers/${encodeURIComponent(resolver.id)}/${action}`, { method:'POST', body:'{}' });
      success = L.saved;
      await loadAll(true);
      return true;
    } catch (e) {
      error = e?.message || String(e);
      return false;
    }
  }

  async function deleteEditedResolver() {
    if (!editing || editing.dynamic || editing.preset || saving) return;
    saving = true;
    try {
      const removed = await resolverAction(editing, 'delete');
      if (removed) closeEditor();
    } finally {
      saving = false;
    }
  }

  function reportText() {
    const lines = ['RouterForge DNS', new Date().toISOString(), `module=${snapshot?.version || '—'}`, ''];
    lines.push(`requests=${totalRequests} responses=${totalResponses} fallbacks=${totalFallbacks} timeouts=${totalTimeouts} errors=${totalErrors}`);
    lines.push(`resolvers=${configuredResolvers.length} public_presets=${availablePresets.length}/${presetResolvers.length} catalog=${resolverState?.preset_catalog_revision || '—'} secure_slots=${secureSlotsUsed}/${secureSlotLimit || 'unknown'}`, '');
    for (const u of allUpstreams) lines.push(`[${u.profile}] ${u.name} ${u.protocol} ${u.target || ''} port=${u.port} health=${u.health_status || ''} requests=${u.requests || 0} fallbacks=${u.fallbacks || 0}`);
    lines.push('', `resolver_control=${JSON.stringify(resolverState, null, 2)}`);
    return lines.join('\n');
  }
  async function copyReport() {
    const text = reportText();
    try { await navigator.clipboard.writeText(text); }
    catch { const area = document.createElement('textarea'); area.value = text; document.body.appendChild(area); area.select(); document.execCommand('copy'); area.remove(); }
    success = L.copied;
  }
  function saveReport() {
    const blob = new Blob([reportText()], { type:'text/plain;charset=utf-8' });
    const href = URL.createObjectURL(blob);
    const a = document.createElement('a'); a.href = href; a.download = `routerforge-dns-${new Date().toISOString().replace(/[:.]/g,'-')}.txt`; a.click();
    setTimeout(() => URL.revokeObjectURL(href), 1000);
  }

  function syncCoreVisualTokens() {
    try {
      if (window.parent === window) return;
      const parentRoot = window.parent.document.documentElement;
      const source = window.parent.getComputedStyle(parentRoot);
      const targetRoot = document.documentElement;
      const target = targetRoot.style;
      const tokens = [
        '--page-pad','--ui-body','--ui-small','--ui-xs','--ui-micro','--ui-title','--ui-panel-title','--ui-control-h',
        '--concept-bg','--concept-surface','--concept-panel','--concept-panel-2','--concept-hover','--concept-border','--concept-border-soft',
        '--accent','--bg','--surface','--surface-2','--hover','--text','--muted','--border','--good','--warn','--bad',
        '--rf-bg','--rf-surface','--rf-surface-2','--rf-hover','--rf-text','--rf-muted','--rf-border','--rf-border-strong',
        '--rf-accent','--rf-accent-soft','--rf-accent-hover','--rf-accent-border','--rf-brand','--rf-brand-ui','--rf-brand-soft','--rf-brand-border',
        '--rf-radius-panel','--rf-radius-control','--rf-radius-card','--rf-panel-head-h','--font-sans','--font-mono'
      ];
      for (const token of tokens) {
        const value = source.getPropertyValue(token).trim();
        if (value) target.setProperty(token, value);
      }
      for (const key of ['theme','density','radius','brandMode','uiLevel','uiScale','locale']) {
        const value = parentRoot.dataset[key];
        if (value) targetRoot.dataset[key] = value;
        else delete targetRoot.dataset[key];
      }
    } catch {}
  }

  function syncResolverEditorViewport() {
    try {
      const root = document.documentElement;
      if (window.parent === window || !window.frameElement) {
        root.style.setProperty('--resolver-drawer-top', '0px');
        root.style.setProperty('--resolver-drawer-height', `${window.innerHeight}px`);
        return;
      }
      const frameRect = window.frameElement.getBoundingClientRect();
      const parentHeight = Math.max(1, window.parent.innerHeight || 0);
      const visibleTop = Math.max(0, frameRect.top);
      const visibleBottom = Math.min(parentHeight, frameRect.bottom);
      const visibleHeight = Math.max(1, visibleBottom - visibleTop);
      const childTop = Math.max(0, -frameRect.top);
      root.style.setProperty('--resolver-drawer-top', `${Math.round(childTop)}px`);
      root.style.setProperty('--resolver-drawer-height', `${Math.round(visibleHeight)}px`);
    } catch {}
  }

  function syncFrameHeight() {
    try {
      if (window.parent === window || !window.frameElement) return;
      const frame = window.frameElement;
      const root = document.querySelector('.dns-module');
      if (!root) return;

      // ModuleFrame historically owns a viewport-sized iframe. Once the DNS
      // page became feature-rich again that produced a second, inner scrollbar
      // even when the Core page itself still had plenty of room. Because the
      // module is same-origin, size the iframe to its real content and let the
      // RouterForge shell/browser own vertical scrolling.
      const contentHeight = Math.ceil(root.getBoundingClientRect().height) + 4;
      const frameRect = frame.getBoundingClientRect();
      const viewportFloor = Math.max(720, Math.floor(window.parent.innerHeight - frameRect.top - 2));
      const nextHeight = Math.max(contentHeight, viewportFloor);

      frame.style.minHeight = '0px';
      if (Math.abs(frameRect.height - nextHeight) > 1) {
        frame.style.height = `${nextHeight}px`;
      }
    } catch {}
  }

  function queueFrameHeightSync() {
    try {
      if (frameSyncTimer !== null) clearTimeout(frameSyncTimer);
      const animationWait = Math.max(0, sectionAnimationUntil - performance.now());
      const wait = Math.max(24, Math.ceil(animationWait) + 12);
      frameSyncTimer = setTimeout(() => {
        frameSyncTimer = null;
        frameSyncRaf = window.requestAnimationFrame(() => { frameSyncRaf = null; syncFrameHeight(); });
      }, wait);
    } catch {
      syncFrameHeight();
    }
  }

  onMount(() => {
    const syncShell = () => {
      syncCoreVisualTokens();
      syncResolverEditorViewport();
      syncFrameHeight();
    };

    syncShell();

    const root = document.querySelector('.dns-module');
    const resizeObserver = typeof ResizeObserver !== 'undefined' && root
      ? new ResizeObserver(() => queueFrameHeightSync())
      : null;
    resizeObserver?.observe(root);

    let parentThemeObserver = null;
    try {
      const parentRoot = window.parent.document.documentElement;
      parentThemeObserver = new MutationObserver(syncShell);
      parentThemeObserver.observe(parentRoot, {
        attributes:true,
        attributeFilter:['style','data-theme','data-density','data-radius','data-brand-mode','data-ui-level','data-ui-scale','data-locale']
      });
    } catch {}

    window.addEventListener('resize', syncShell);
    try {
      window.parent.addEventListener('resize', queueFrameHeightSync);
      window.parent.addEventListener('resize', syncResolverEditorViewport);
    } catch {}

    loadAll().then(() => {
      ensureViewData(tab);
      queueFrameHeightSync();
    });
    refreshDNSRouterAwareness();
    dnsRouterAwarenessTimer = setInterval(refreshDNSRouterAwareness, 15000);
    document.addEventListener('visibilitychange', onDNSRouterVisibilityChange);
    refreshTimer = setInterval(refreshCurrent, 5000);

    return () => {
      clearInterval(refreshTimer);
      clearInterval(dnsRouterAwarenessTimer);
      document.removeEventListener('visibilitychange', onDNSRouterVisibilityChange);
      if (frameSyncTimer !== null) clearTimeout(frameSyncTimer);
      if (frameSyncRaf !== null) cancelAnimationFrame(frameSyncRaf);
      if (editorCloseTimer !== null) clearTimeout(editorCloseTimer);
      if (detailsCloseTimer !== null) clearTimeout(detailsCloseTimer);
      reads.dispose();
      for (const timer of resolverSectionCloseTimers.values()) clearTimeout(timer);
      for (const timer of resolverSectionOpenTimers.values()) clearTimeout(timer);
      resolverSectionCloseTimers.clear();
      resolverSectionOpenTimers.clear();
      resizeObserver?.disconnect();
      parentThemeObserver?.disconnect();
      window.removeEventListener('resize', syncShell);
      unlockParentScroll();
      try {
        window.parent.removeEventListener('resize', queueFrameHeightSync);
        window.parent.removeEventListener('resize', syncResolverEditorViewport);
      } catch {}
    };
  });
</script>

<div class="dns-module page">
  <div class="page-head">
    <div><h1>{L.title}</h1><p>{L.subtitle}</p></div>
    <div class="toolbar-actions">
      <span class="page-kicker mono">DNS {snapshot?.version ? `· ${snapshot.version}` : ''}</span>
      <button class="action" type="button" onclick={() => { loadAll(); ensureViewData(tab); }}>{L.refresh}</button>
      {#if tab === 'overview' || tab === 'resolvers'}<button class="action primary" type="button" onclick={openAdd}>+ {L.add}</button>{/if}
    </div>
  </div>

  <div class="module-tabs">
    {#each [['overview',L.overview],['resolvers',L.resolvers],['rules',L.rules],['traffic',L.traffic],['diagnostics',L.diagnostics]] as item}
      <button class:active={tab === item[0]} type="button" onclick={() => setTab(item[0])}>{item[1]}</button>
    {/each}
  </div>

  {#if dnsRouterAwareness?.kind === 'intercepting'}
    <section class="dns-router-awareness warning" role="status" aria-live="polite">
      <div class="dns-router-awareness-content">
        <span class="dns-router-awareness-kicker">DNS ROUTER · ACTIVE GATE</span>
        <strong>{locale === 'en' ? 'DNS Router is handling plain DNS for covered LAN prefixes' : 'DNS Router обрабатывает DNS-запросы охваченных подсетей LAN'}</strong>
        {#if dnsRouterAwareness.hasActiveScope}
          <p>{locale === 'en' ? 'UDP/TCP port 53 from these prefixes is redirected to DNS Router. Keenetic DNS profiles do not process these requests.' : 'Запросы UDP/TCP 53 из этих подсетей перенаправляются в DNS Router. Штатные DNS-профили Keenetic эти запросы не обрабатывают.'}</p>
          <div class="dns-router-awareness-scope">
            {#each dnsRouterAwareness.ipv4Prefixes as prefix}<span>IPv4 · {prefix}</span>{/each}
            {#each dnsRouterAwareness.ipv6RoutedPrefixes as prefix}<span>IPv6 · {prefix}</span>{/each}
            {#if !dnsRouterAwareness.ipv6RoutedPrefixes.length}<span>{locale === 'en' ? 'Routed IPv6 · not covered' : 'Маршрутизируемый IPv6 · не охвачен'}</span>{/if}
            {#if dnsRouterAwareness.ipv6LinkLocalExcluded}<span>{locale === 'en' ? 'IPv6 link-local · not covered' : 'IPv6 link-local · не охвачен'}</span>{/if}
          </div>
        {:else}
          <p>{locale === 'en' ? 'Gate reports active, but active LAN prefixes were not provided. Exact client coverage is unknown.' : 'Gate сообщает об активном состоянии, но не вернул охваченные LAN-подсети. Фактический охват клиентов неизвестен.'}</p>
        {/if}
        <small>{locale === 'en' ? 'Only plain DNS (UDP/TCP 53) is intercepted. Client-side DoH/DoT is outside this Gate; hardware end-to-end verification is pending.' : 'Перехватывается только обычный DNS (UDP/TCP 53). Клиентский DoH/DoT не охватывается; полная аппаратная E2E-проверка ещё не выполнена.'}</small>
      </div>
      <a class="dns-router-awareness-link" href="/modules?module=dns-router" target="_top">{locale === 'en' ? 'Open DNS Router →' : 'Открыть DNS Router →'}</a>
    </section>
  {:else if dnsRouterAwareness?.kind === 'engine-only'}
    <section class="dns-router-awareness info" role="status" aria-live="polite">
      <div class="dns-router-awareness-content">
        <span class="dns-router-awareness-kicker">DNS ROUTER · ENGINE ACTIVE</span>
        <strong>{locale === 'en' ? 'DNS Router is running; LAN Gate is OFF' : 'DNS Router запущен, но DNS Gate выключен'}</strong>
        <p>{locale === 'en' ? 'DNS Router is not redirecting LAN DNS traffic. The stock Keenetic DNS configuration has not been changed by this module.' : 'DNS Router не перенаправляет DNS-трафик LAN. Штатная конфигурация DNS Keenetic этим модулем не изменялась.'}</p>
      </div>
      <a class="dns-router-awareness-link" href="/modules?module=dns-router" target="_top">{locale === 'en' ? 'Open DNS Router →' : 'Открыть DNS Router →'}</a>
    </section>
  {:else if dnsRouterAwareness?.kind === 'degraded'}
    <section class="dns-router-awareness warning" role="status" aria-live="polite">
      <div class="dns-router-awareness-content">
        <span class="dns-router-awareness-kicker">DNS ROUTER · GATE STATUS</span>
        <strong>{locale === 'en' ? 'DNS Router Gate is not confirmed active' : 'Активность DNS Router Gate не подтверждена'}</strong>
        <p>{dnsRouterAwareness.lastError || (locale === 'en' ? 'The Gate is desired but its active state is not verified. No traffic-routing claim is made.' : 'Gate должен быть активен, но его состояние не подтверждено. Перенаправление трафика не заявляется.')}</p>
      </div>
      <a class="dns-router-awareness-link" href="/modules?module=dns-router" target="_top">{locale === 'en' ? 'Inspect DNS Router →' : 'Проверить DNS Router →'}</a>
    </section>
  {:else if dnsRouterAwareness?.kind === 'problem'}
    <section class="dns-router-awareness danger" role="alert" aria-live="assertive">
      <div class="dns-router-awareness-content">
        <span class="dns-router-awareness-kicker">DNS ROUTER · ATTENTION</span>
        <strong>{locale === 'en' ? 'DNS Gate reports active while the DNS engine is not running' : 'DNS Gate активен, но DNS-движок не запущен'}</strong>
        <p>{locale === 'en' ? 'DNS requests may be redirected to an unavailable resolver. Check DNS Router before changing the stock DNS configuration.' : 'DNS-запросы могут перенаправляться в недоступный обработчик. Проверь DNS Router до изменения штатной DNS-конфигурации.'}</p>
        {#if dnsRouterAwareness.lastError}<small>{dnsRouterAwareness.lastError}</small>{/if}
      </div>
      <a class="dns-router-awareness-link" href="/modules?module=dns-router" target="_top">{locale === 'en' ? 'Open DNS Router →' : 'Открыть DNS Router →'}</a>
    </section>
  {/if}

  {#if error}<div class="error-box"><strong>{L.moduleError}:</strong> {error}</div>{/if}
  {#if !loading && (!overviewFresh || !plainFresh)}
    <div class="error-box" role="status">
      <strong>{rfUi('Последний снимок / неполные данные','Last snapshot / incomplete data')}</strong>
      {#if !overviewFresh}<div>{rfUi('Защищённые DNS и инвентаризация: нет свежего снимка.','Protected DNS and inventory: no fresh snapshot.')} {overviewReadError}</div>{/if}
      {#if !plainFresh}<div>{rfUi('Обычный DNS: нет свежего снимка.','Plain DNS: no fresh snapshot.')} {plainReadError}</div>{/if}
      <small>{rfUi('Сохранённые показатели ниже могут быть историческими; обнови данные вручную.','Displayed counters may be historical; refresh manually.')}</small>
    </div>
  {/if}
  {#if success}<div class="success-box">{success}</div>{/if}

  {#if loading}
    <div class="empty-box">…</div>

  {:else if tab === 'overview'}
    <div class="toolbar parity-toolbar">
      <div class="search-control"><span>⌕</span><input bind:value={overviewSearch} placeholder={L.searchDns}/></div>
      <div class="segmented"><button class:active={overviewActiveOnly} type="button" onclick={() => overviewActiveOnly = true}>{L.activeOnly}</button><button class:active={!overviewActiveOnly} type="button" onclick={() => overviewActiveOnly = false}>{L.all}</button></div>
    </div>

    <section class="metric-grid four">
      <div class="metric-card">
        <span class="metric-label-help">{rfUi("DNS-СЕРВЕРЫ","DNS SERVERS")} <button class="health-help" type="button" aria-label={locale === 'en' ? 'Explain DNS server health' : 'Объяснить состояние DNS-серверов'} onmouseenter={(e) => showHealthHelp(e, overviewHealthTooltip(), locale === 'en' ? 'Current DNS health' : 'Текущее состояние DNS')} onmouseleave={hideHealthHelp} onfocus={(e) => showHealthHelp(e, overviewHealthTooltip(), locale === 'en' ? 'Current DNS health' : 'Текущее состояние DNS')} onblur={hideHealthHelp} onclick={(e) => toggleHealthHelp(e, overviewHealthTooltip(), locale === 'en' ? 'Current DNS health' : 'Текущее состояние DNS')}>?</button></span>
        <strong>{healthyCount}/{serverCount}</strong>
        <small>{rfUi('Подтверждено наблюдениями','Supported by observations')} · {rfUi('нет свежего подтверждения','unconfirmed')} {healthEvidence.unknown}</small>
        <small>{activeCount} {locale === 'en' ? 'active' : 'активны'} · DOWN {downCount} · DEGRADED {degradedCount}</small>
      </div>
      <div class="metric-card"><span>{L.requests}</span><strong>{fmtInt(totalRequests)}</strong><small>{fmtInt(totalResponses)} {locale === 'en' ? 'responses' : 'ответов'}</small></div>
      <div class="metric-card"><span>{L.fallback}</span><strong>{fmtInt(totalFallbacks)}</strong><small>{fmtPct(totalRequests ? totalFallbacks / totalRequests * 100 : 0, 2)}</small></div>
      <div class="metric-card" class:metric-warning={problemResolverCount > 0}>
        <span class="metric-label-help">{L.problems} <button class="health-help" type="button" aria-label={locale === 'en' ? 'Explain DNS problems' : 'Объяснить, что считается проблемой DNS'} onmouseenter={(e) => showHealthHelp(e, problemsTooltip(), locale === 'en' ? 'Problems now' : 'Проблемы сейчас')} onmouseleave={hideHealthHelp} onfocus={(e) => showHealthHelp(e, problemsTooltip(), locale === 'en' ? 'Problems now' : 'Проблемы сейчас')} onblur={hideHealthHelp} onclick={(e) => toggleHealthHelp(e, problemsTooltip(), locale === 'en' ? 'Problems now' : 'Проблемы сейчас')}>?</button></span>
        <strong>{problemResolverCount}</strong>
        <small>{problemResolverCount ? (locale === 'en' ? `${problemResolverCount} of ${serverCount} need attention` : `${problemResolverCount} из ${serverCount} требуют внимания`) : (healthEvidence.unknown || !overviewFresh || !plainFresh ? rfUi('Нет подтверждённых проблем; данные неполные','No confirmed problems; evidence incomplete') : rfUi('Нет текущих триггеров','No current health triggers'))}</small>
      </div>
    </section>

    {#if problemResolverCount}
      <section class="dns-health-callout warn">
        <div>
          <span class="dns-health-callout-kicker">{locale === 'en' ? 'ATTENTION NOW' : 'СЕЙЧАС ТРЕБУЕТ ВНИМАНИЯ'}</span>
          <strong>{locale === 'en' ? `${problemResolverCount} of ${serverCount} DNS resolvers have problems` : `Проблемы у ${problemResolverCount} из ${serverCount} DNS-резолверов`}</strong>
          <p>{problemResolverPreview || (locale === 'en' ? 'Open resolver rows below for details.' : 'Причина показана у конкретного резолвера ниже.')}</p>
        </div>
        <button class="health-help callout-help" type="button" aria-label={locale === 'en' ? 'Explain severity' : 'Объяснить серьёзность'} onmouseenter={(e) => showHealthHelp(e, problemsTooltip(), locale === 'en' ? 'How bad is this?' : 'Насколько это плохо?')} onmouseleave={hideHealthHelp} onfocus={(e) => showHealthHelp(e, problemsTooltip(), locale === 'en' ? 'How bad is this?' : 'Насколько это плохо?')} onblur={hideHealthHelp} onclick={(e) => toggleHealthHelp(e, problemsTooltip(), locale === 'en' ? 'How bad is this?' : 'Насколько это плохо?')}>?</button>
      </section>
    {/if}

    {#if filteredPlain.length}
      <section class="panel table-panel">
        <div class="panel-head"><div><strong>{L.mainDns}</strong><span>show ip name-server · passive request/response correlation</span></div><span class="state-pill info">{filteredPlain.length} DNS</span></div>
        <div class="table-wrap"><table><thead><tr><th>DNS</th><th>{L.status}</th><th>{L.requests}</th><th><span class="th-help">{L.latency}<button class="health-help tiny" type="button" aria-label={locale === 'en' ? 'Explain p95 latency' : 'Что означает p95'} onmouseenter={(e) => showHealthHelp(e, latencyTooltip(), 'p95')} onmouseleave={hideHealthHelp} onfocus={(e) => showHealthHelp(e, latencyTooltip(), 'p95')} onblur={hideHealthHelp} onclick={(e) => toggleHealthHelp(e, latencyTooltip(), 'p95')}>?</button></span></th><th><span class="th-help">{L.problems}<button class="health-help tiny" type="button" aria-label={locale === 'en' ? 'Explain DNS problems' : 'Что считается проблемой'} onmouseenter={(e) => showHealthHelp(e, problemsTooltip(), L.problems)} onmouseleave={hideHealthHelp} onfocus={(e) => showHealthHelp(e, problemsTooltip(), L.problems)} onblur={hideHealthHelp} onclick={(e) => toggleHealthHelp(e, problemsTooltip(), L.problems)}>?</button></span></th><th><span class="th-help">{L.quality}<button class="health-help tiny" type="button" aria-label={locale === 'en' ? 'Explain DNS quality' : 'Что означает качество DNS'} onmouseenter={(e) => showHealthHelp(e, qualityTooltip(), L.quality)} onmouseleave={hideHealthHelp} onfocus={(e) => showHealthHelp(e, qualityTooltip(), L.quality)} onblur={hideHealthHelp} onclick={(e) => toggleHealthHelp(e, qualityTooltip(), L.quality)}>?</button></span></th><th>{L.iface}</th></tr></thead><tbody>
          {#each filteredPlain as r (`${r.address}:${r.port || 53}`)}
            <tr>
              <td><div class="cell-title">{r.name || r.address}</div><div class="cell-sub mono">{r.address}:{r.port || 53}{r.source ? ` · ${r.source}` : ''}</div></td>
              <td><div class="status-help-wrap"><span class="state-chip {plainStatus(r).cls}">{plainStatus(r).label}</span><button class="health-help tiny" type="button" aria-label={locale === 'en' ? 'Explain this DNS status' : 'Объяснить статус этого DNS'} onmouseenter={(e) => showHealthHelp(e, plainHealthTooltip(r), r.name || r.address)} onmouseleave={hideHealthHelp} onfocus={(e) => showHealthHelp(e, plainHealthTooltip(r), r.name || r.address)} onblur={hideHealthHelp} onclick={(e) => toggleHealthHelp(e, plainHealthTooltip(r), r.name || r.address)}>?</button></div><div class="cell-sub">{plainStatus(r).detail || (plainRecentlyActive(r) ? L.currentUse : fmtAgo(r.last_request))}</div></td>
              <td><strong>{fmtInt(r.requests)}</strong><div class="cell-sub">{fmtPct(share(r.requests), 2)} {L.trafficShare}</div></td>
              <td>{#if num(r.p95_latency_ms)}<span class="latency {latencyClass(r.p95_latency_ms)}">p95 {fmtMs(r.p95_latency_ms)}</span><div class="cell-sub">avg {fmtMs(r.avg_latency_ms)}</div>{:else}—{/if}</td>
              <td><strong class={plainStatus(r).failures > 0 ? 'warn-text' : ''}>{fmtInt(plainStatus(r).failures)}</strong><div class="cell-sub">{fmtInt(plainStatus(r).timeouts)} timeout · {fmtInt(plainStatus(r).errors)} error · {fmtInt(r.nxdomain)} NX</div></td>
              <td><strong class={!plainFresh||plainStatus(r).quality===null?'':plainStatus(r).quality < 98 ? 'warn-text' : 'good-text'}>{plainFresh&&plainStatus(r).quality!==null?fmtPct(plainStatus(r).quality):L.noData}</strong><div class="cell-sub">{locale === 'en' ? 'current window' : 'текущее окно'}</div></td>
              <td>{r.interface || '—'}</td>
            </tr>
          {/each}
        </tbody></table></div>
      </section>
    {/if}

    {#if filteredProtected.length}
      <section class="panel table-panel">
        <div class="panel-head"><div><strong>{L.protectedDns}</strong><span>{rfUi("System DoT/DoH runtime · без policy-дублей","System DoT/DoH activity · no duplicate policy entries")}</span></div><span class="state-pill info">{filteredProtected.length}</span></div>
        <div class="table-wrap"><table><thead><tr><th>DNS</th><th>{L.type}</th><th>{L.status}</th><th>{L.requests}</th><th><span class="th-help">{L.latency}<button class="health-help tiny" type="button" aria-label={locale === 'en' ? 'Explain p95 latency' : 'Что означает p95'} onmouseenter={(e) => showHealthHelp(e, latencyTooltip(), 'p95')} onmouseleave={hideHealthHelp} onfocus={(e) => showHealthHelp(e, latencyTooltip(), 'p95')} onblur={hideHealthHelp} onclick={(e) => toggleHealthHelp(e, latencyTooltip(), 'p95')}>?</button></span></th><th><span class="th-help">{L.problems}<button class="health-help tiny" type="button" aria-label={locale === 'en' ? 'Explain DNS problems' : 'Что считается проблемой'} onmouseenter={(e) => showHealthHelp(e, problemsTooltip(), L.problems)} onmouseleave={hideHealthHelp} onfocus={(e) => showHealthHelp(e, problemsTooltip(), L.problems)} onblur={hideHealthHelp} onclick={(e) => toggleHealthHelp(e, problemsTooltip(), L.problems)}>?</button></span></th><th>{L.fallback}</th><th><span class="th-help">{L.quality}<button class="health-help tiny" type="button" aria-label={locale === 'en' ? 'Explain DNS quality' : 'Что означает качество DNS'} onmouseenter={(e) => showHealthHelp(e, qualityTooltip(), L.quality)} onmouseleave={hideHealthHelp} onfocus={(e) => showHealthHelp(e, qualityTooltip(), L.quality)} onblur={hideHealthHelp} onclick={(e) => toggleHealthHelp(e, qualityTooltip(), L.quality)}>?</button></span></th><th>{L.port}</th></tr></thead><tbody>
          {#each filteredProtected as u (u.port)}
            <tr>
              <td><div class="cell-title">{u.name}</div><div class="cell-sub">{u.target || u.sni || '—'}{u.domain ? ` · ${u.domain}` : ''}</div></td>
              <td><span class="pill accent">{u.protocol}</span></td>
              <td><div class="status-help-wrap"><span class="state-chip {upstreamStatus(u).cls}">{upstreamStatus(u).label}</span><button class="health-help tiny" type="button" aria-label={locale === 'en' ? 'Explain this DNS status' : 'Объяснить статус этого DNS'} onmouseenter={(e) => showHealthHelp(e, protectedHealthTooltip(u), u.name || u.target || 'DNS')} onmouseleave={hideHealthHelp} onfocus={(e) => showHealthHelp(e, protectedHealthTooltip(u), u.name || u.target || 'DNS')} onblur={hideHealthHelp} onclick={(e) => toggleHealthHelp(e, protectedHealthTooltip(u), u.name || u.target || 'DNS')}>?</button></div><div class="cell-sub">{['warn','error'].includes(upstreamStatus(u).cls) ? protectedHealthDetail(u) : (u.active ? L.currentUse : fmtAgo(u.last_request))}</div></td>
              <td><strong>{fmtInt(u.requests)}</strong><div class="cell-sub">{fmtPct(share(u.requests), 2)} {L.trafficShare}</div></td>
              <td>{#if num(u.stats_5m?.p95_latency_ms)}<span class="latency {latencyClass(u.stats_5m?.p95_latency_ms)}">p95 {fmtMs(u.stats_5m?.p95_latency_ms)}</span><div class="cell-sub">avg {fmtMs(u.stats_5m?.avg_latency_ms)}</div>{:else}—{/if}</td>
              <td><strong class={num(u.stats_5m?.errors) + num(u.stats_5m?.timeouts) > 0 ? 'warn-text' : ''}>{fmtInt(num(u.stats_5m?.errors) + num(u.stats_5m?.timeouts))}</strong><div class="cell-sub">{fmtInt(u.stats_5m?.timeouts)} timeout</div></td>
              <td><strong class={num(u.stats_5m?.fallbacks) > 0 ? 'warn-text' : ''}>{fmtInt(u.stats_5m?.fallbacks)}</strong><div class="cell-sub">{fmtPct(u.stats_5m?.fallback_pct || 0)}</div></td>
              <td><strong class={overviewFresh?qualityClass(u.stats_5m):''}>{overviewFresh?qualityText(u.stats_5m,locale):L.noData}</strong></td>
              <td class="mono">{u.port}</td>
            </tr>
          {/each}
        </tbody></table></div>
      </section>
    {/if}

    {#if !filteredPlain.length && !filteredProtected.length}<section class="panel"><div class="empty-box">{L.noMatching}</div></section>{/if}

    {#if profileStats.filter((p) => p.name !== 'System').length}
      <section class="panel table-panel">
        <div class="panel-head"><div><strong>{L.policyContexts}</strong><span>{locale === 'en' ? 'Service Keenetic policy contexts are separate from main DNS health.' : 'Служебные Policy Keenetic — отдельно от основного DNS.'}</span></div><span class="state-pill info">{L.advanced}</span></div>
        <div class="table-wrap"><table><thead><tr><th>POLICY</th><th>{L.route}</th><th>DNS PROXY</th><th>{L.resolverCount}</th><th>{L.requests}</th><th>{L.markTable}</th></tr></thead><tbody>
          {#each profileStats.filter((p) => p.name !== 'System') as p}
            <tr><td><div class="cell-title">{p.first.policy_description || p.name}</div><div class="cell-sub mono">{p.name}</div></td><td>{#if p.first.policy_has_default}<span class="state-chip good">{L.routeOk}</span>{:else}<span class="state-chip neutral">{L.routeMissing}</span>{/if}</td><td class="mono">:{p.first.profile_dns_port || '—'}</td><td>{p.count} · {p.active} active</td><td>{fmtInt(p.requests)}</td><td class="mono">0x{num(p.first.policy_mark).toString(16)} · {p.first.policy_table || '—'}</td></tr>
          {/each}
        </tbody></table></div>
      </section>
    {/if}

  {:else if tab === 'resolvers'}
    <div class="toolbar parity-toolbar resolver-toolbar">
      <div class="search-control"><span>⌕</span><input bind:value={resolverSearch} placeholder={L.searchDns}/></div>
      <select bind:value={resolverProtocol}><option value="all">{L.filterProtocol}: {L.all}</option><option value="DNS">DNS</option><option value="DoT">DoT</option><option value="DoH">DoH</option></select>
      <select bind:value={resolverStatus}><option value="all">{L.filterStatus}: {L.all}</option><option value="active">{L.active}</option><option value="disabled">{L.disabled}</option><option value="preset">{locale === 'en' ? 'Catalog presets' : 'Пресеты каталога'}</option><option value="dynamic">{L.dynamic}</option></select>
      <div class="toolbar-spacer"></div>
      <div class="segmented resolver-view-switch" aria-label={locale === 'en' ? 'Resolver view' : 'Вид резолверов'}>
        <button class:active={resolverView === 'detail'} type="button" aria-pressed={resolverView === 'detail'} onclick={() => setResolverView('detail')}>{locale === 'en' ? 'List' : 'Список'}</button>
        <button class:active={resolverView === 'cards'} type="button" aria-pressed={resolverView === 'cards'} onclick={() => setResolverView('cards')}>{locale === 'en' ? 'Cards' : 'Карточки'}</button>
      </div>
      <span class="state-pill capacity" class:warn={dotSlotLimit && dotSlotsUsed >= dotSlotLimit}>DoT: {dotSlotsUsed}/{dotSlotLimit || '—'}</span>
      <span class="state-pill capacity" class:warn={dohSlotLimit && dohSlotsUsed >= dohSlotLimit}>DoH: {dohSlotsUsed}/{dohSlotLimit || '—'}</span>
    </div>

    <div class="resolver-summary-strip">
      <div><span>{L.configured}</span><strong>{configuredResolvers.length}</strong></div>
      <div><span>{L.activeResolvers}</span><strong class="good-text">{activeResolvers.length}</strong></div>
      <div><span>{L.disabledResolvers}</span><strong class={disabledResolvers.length ? 'warn-text' : ''}>{disabledResolvers.length}</strong></div>
      <div><span>{L.dynamicResolvers}</span><strong>{dynamicResolvers.length}</strong></div>
      <div><span>{locale === 'en' ? 'Catalog presets' : 'Пресеты каталога'}</span><strong>{availablePresets.length}/{presetResolvers.length}</strong></div>
      <div><span>DoT slots</span><strong class={dotSlotLimit && dotSlotsUsed >= dotSlotLimit ? 'warn-text' : ''}>{dotSlotsUsed}/{dotSlotLimit || '—'}</strong></div>
      <div><span>DoH slots</span><strong class={dohSlotLimit && dohSlotsUsed >= dohSlotLimit ? 'warn-text' : ''}>{dohSlotsUsed}/{dohSlotLimit || '—'}</strong></div>
    </div>

    {#if !filteredResolvers.length}
      <section class="panel"><div class="empty-box">{L.noResolvers}</div></section>
    {:else if resolverView === 'cards'}
      <div class="resolver-section-stack">
        {#each resolverSections as section (section.key)}
          <section class="panel resolver-section-panel">
            <button class="resolver-section-toggle" type="button" onclick={() => toggleResolverSection(section.key)} aria-expanded={!(collapsedResolverSections[section.key] || closingResolverSections[section.key])}>
              <div class="resolver-section-heading">
                <strong>{section.label}</strong>
                <span>{section.subtitle}</span>
              </div>
              <div class="resolver-section-meta">
                <span class="state-pill {section.kind === 'private' ? 'warning' : section.kind === 'custom' ? 'accent' : 'info'}">{section.badge}</span>
                <span class="panel-meta">{section.total}</span>
                <span class="resolver-section-chevron" class:collapsed={!!(collapsedResolverSections[section.key] || closingResolverSections[section.key])}>▾</span>
              </div>
            </button>

            {#if !collapsedResolverSections[section.key] || closingResolverSections[section.key]}
            <div class="resolver-section-body" class:closing={!!closingResolverSections[section.key]} class:opening={!!openingResolverSections[section.key]} aria-hidden={!!closingResolverSections[section.key]}>
              <div class="resolver-section-body-inner">
                <div class="resolver-group-grid" class:single-column={section.kind === 'custom'}>
                {#each section.groups as group (group.key)}
                  <section class="panel resolver-group-card" class:custom={!group.preset}>
                    <div class="resolver-group-head">
                      <div><strong>{group.label}</strong><span>{group.subtitle}</span></div>
                      <span class="panel-meta">{group.resolvers.length}</span>
                    </div>
                    <div class="resolver-group-options">
                      {#each group.resolvers as resolver (resolver.id)}
                        <div class="resolver-group-option">
                          <span class="pill accent resolver-group-protocol">{resolver.protocol}</span>
                          <button class="resolver-group-main" type="button" onclick={() => openResolverDetails(resolver.id)}>
                            <strong>{resolverListTitle(resolver)}</strong>
                            <span class="mono" title={endpoint(resolver)}>{endpoint(resolver)}</span>
                          </button>
                          <div class="resolver-group-state">
                            {#if resolverProviderBadge(resolver)}<span class="state-pill {resolverSectionKind(resolver) === 'private' ? 'warning' : 'info'}">{resolverProviderBadge(resolver)}</span>{/if}
                            <span class="state-pill {resolverStatusPillClass(resolver)}">{resolverStatusText(resolver)}</span>
                          </div>
                          <div class="resolver-group-actions">
                            <button class="action" type="button" onclick={() => openResolverDetails(resolver.id)}>{locale === 'en' ? 'Details' : 'Сведения'}</button>
                            {#if !resolver.preset && !resolver.dynamic}<button class="action" type="button" onclick={() => openEdit(resolver)}>{L.edit}</button>{/if}
                            {#if resolver.disabled}<button class="action primary" type="button" onclick={() => resolverAction(resolver,'enable')}>{L.enable}</button>{:else if !resolver.dynamic}<button class="action" type="button" onclick={() => resolverAction(resolver,'disable')}>{L.disable}</button>{/if}

                          </div>
                        </div>
                      {/each}
                    </div>
                  </section>
                {/each}
                </div>
              </div>
            </div>
            {/if}
          </section>
        {/each}
      </div>
    {:else}
      <div class="resolver-master-detail">
        <aside class="panel resolver-master-panel">
          <div class="panel-head"><div><strong>{L.configured}</strong><span>{filteredResolvers.length}/{resolvers.length} · {L.nativeHint}</span></div></div>
          <div class="resolver-master-list">
            {#each resolverSections as section (section.key)}
              <div class="resolver-master-section">
                <button class="resolver-master-section-head" type="button" onclick={() => toggleResolverSection(section.key)} aria-expanded={!(collapsedResolverSections[section.key] || closingResolverSections[section.key])}>
                  <span class="resolver-master-section-copy">
                    <strong>{section.label}</strong>
                    <small>{section.subtitle}</small>
                  </span>
                  <span class="resolver-master-section-meta">
                    <span class="state-pill {section.kind === 'private' ? 'warning' : section.kind === 'custom' ? 'accent' : 'info'}">{section.badge}</span>
                    <strong>{section.total}</strong>
                    <span class="resolver-section-chevron" class:collapsed={!!(collapsedResolverSections[section.key] || closingResolverSections[section.key])}>▾</span>
                  </span>
                </button>

                {#if !collapsedResolverSections[section.key] || closingResolverSections[section.key]}
                <div class="resolver-master-section-body" class:closing={!!closingResolverSections[section.key]} class:opening={!!openingResolverSections[section.key]} aria-hidden={!!closingResolverSections[section.key]}>
                  <div class="resolver-master-section-body-inner">
                    {#each section.groups as group (group.key)}
                    <div class="resolver-master-group">
                      <div class="resolver-master-group-head"><span>{group.label}</span><strong>{group.resolvers.length}</strong></div>
                      {#each group.resolvers as resolver (resolver.id)}
                        <div class="resolver-master-tile" class:active={resolver.id === selectedResolverId}>
                          <button class="resolver-master-item" type="button" onclick={() => openResolverDetails(resolver.id)}>
                            <span class="resolver-master-dot {resolverStatusClass(resolver)}"></span>
                            <span class="resolver-master-copy">
                              <span class="resolver-master-title"><strong>{resolverListTitle(resolver)}</strong><span class="pill accent">{resolver.protocol}</span></span>
                              <span class="resolver-master-endpoint mono" title={endpoint(resolver)}>{endpoint(resolver)}</span>
                              <span class="resolver-master-meta">{resolverScopeSummary(resolver)} · {resolver.physical_count || 1} {locale === 'en' ? 'native' : 'нативн.'}{resolver.dynamic ? ` · ${resolver.service || 'DHCP'}` : ''}</span>
                            </span>
                            <span class="resolver-master-state-wrap">
                              {#if resolverProviderBadge(resolver)}<span class="state-pill {resolverSectionKind(resolver) === 'private' ? 'warning' : 'info'}">{resolverProviderBadge(resolver)}</span>{/if}
                              <span class="state-pill {resolverStatusPillClass(resolver)} resolver-master-state">{resolverStatusText(resolver)}</span>
                            </span>
                          </button>
                          <div class="resolver-master-tile-actions">
                            {#if !resolver.preset && !resolver.dynamic}<button class="action" type="button" onclick={() => openEdit(resolver)}>{L.edit}</button>{/if}
                            {#if resolver.disabled}<button class="action primary" type="button" onclick={() => resolverAction(resolver,'enable')}>{L.enable}</button>{:else if !resolver.dynamic}<button class="action" type="button" onclick={() => resolverAction(resolver,'disable')}>{L.disable}</button>{/if}
                          </div>
                        </div>
                      {/each}
                    </div>
                    {/each}
                  </div>
                </div>
                {/if}
              </div>
            {/each}
          </div>        </aside>

      </div>
    {/if}

    {#if selectedResolver && detailsOpen}
      <div
        class="resolver-details-backdrop"
        class:closing={detailsClosing}
        role="presentation"
        onclick={(event) => { if (event.target === event.currentTarget) closeResolverDetails(); }}
      >
        <section
          class="resolver-details-sheet"
          class:closing={detailsClosing}
          role="dialog"
          aria-modal="true"
          aria-label={locale === 'en' ? 'Resolver details' : 'Сведения о резолвере'}
        >
          <header class="resolver-details-sheet-header">
            <div>
              <span class="resolver-details-kicker">{locale === 'en' ? 'Resolver details' : 'Сведения о резолвере'}</span>
              <strong>{selectedResolver.name}</strong>
              <span class="mono">{endpoint(selectedResolver)}</span>
            </div>
            <button class="resolver-editor-close" type="button" aria-label={L.cancel} onclick={closeResolverDetails}>&times;</button>
          </header>
          <div class="resolver-details-scroll">
            <div class="resolver-detail-stack">
        <section class="panel resolver-detail-hero">
          <div class="resolver-detail-head">
            <div class="resolver-detail-title">
              <div class="resolver-title-line"><h2>{selectedResolver.name}</h2><span class="pill accent">{selectedResolver.protocol}</span></div>
              <p class="mono" title={endpoint(selectedResolver)}>{endpoint(selectedResolver)}{selectedResolver.source ? ` · ${selectedResolver.source}` : ''}</p>
            </div>
            <div class="resolver-detail-actions">
              <span class="state-pill {resolverStatusClass(selectedResolver)}">{resolverStatusText(selectedResolver)}</span>
              <button class="action" type="button" disabled={selectedResolver.dynamic || selectedResolver.preset} onclick={() => openEditFromDetails(selectedResolver)}>{L.edit}</button>
              {#if selectedResolver.disabled}<button class="action primary" type="button" onclick={() => resolverAction(selectedResolver,'enable')}>{L.enable}</button>{:else if !selectedResolver.dynamic}<button class="action" type="button" onclick={() => resolverAction(selectedResolver,'disable')}>{L.disable}</button>{/if}

            </div>
          </div>
          {#if selectedResolver.preset}<div class="resolver-dynamic-banner"><span class="state-pill {resolverSectionKind(selectedResolver) === 'private' ? 'warning' : 'info'}">{resolverProviderBadge(selectedResolver)} PRESET</span><span>{selectedResolver.provider} · {selectedResolver.variant} · {selectedResolver.disabled ? (locale === 'en' ? 'inert until enabled' : 'не меняет Keenetic до включения') : (locale === 'en' ? 'enabled in Keenetic' : 'включён в Keenetic')}</span></div>{/if}
          {#if selectedResolver.dynamic}<div class="resolver-dynamic-banner"><span class="state-pill neutral">READ ONLY</span><span>{L.readOnly}{selectedResolver.service ? ` · ${selectedResolver.service}` : ''}</span></div>{/if}
          <div class="resolver-detail-metrics">
            <div><strong>{fmtInt(selectedRuntime?.summary?.requests || 0)}</strong><span>{L.requests}{selectedRuntime?.kind === 'secure' ? ' · 5m' : ''}</span></div>
            <div><strong>{num(selectedRuntime?.summary?.p95_latency_ms) ? fmtMs(selectedRuntime.summary.p95_latency_ms) : '—'}</strong><span>{locale === 'en' ? 'p95 latency' : 'Задержка p95'}{selectedRuntime?.kind === 'secure' ? ' · 5m' : ''}</span></div>
            <div><strong>{fmtPct(selectedRuntime?.summary?.fallback_pct || 0, 2)}</strong><span>{L.fallback}{selectedRuntime?.kind === 'secure' ? ' · 5m' : ''}</span></div>
            <div><strong class={selectedRuntime?.kind==='secure'&&overviewFresh?qualityClass(selectedRuntime?.summary||{}):''}>{selectedRuntime?.kind==='secure'?(overviewFresh?qualityText(selectedRuntime.summary,locale):L.noData):selectedRuntime?.kind==='plain'&&plainFresh&&selectedRuntime.summary.quality_pct!==null?fmtPct(selectedRuntime.summary.quality_pct,1):L.noData}</strong><span>{L.quality}{selectedRuntime?.kind === 'secure' ? ' · 5m' : ''}</span></div>
          </div>
          <div class="resolver-runtime-line"><span>{locale === 'en' ? 'Runtime state' : 'Состояние runtime'}</span><span class="state-chip {selectedRuntime?.state?.cls || 'neutral'}">{selectedRuntime?.state?.label || '—'}</span><span>{selectedRuntime?.last_request ? fmtAgo(selectedRuntime.last_request) : (locale === 'en' ? 'no observed queries' : 'запросы не наблюдались')}</span></div>
        </section>

        {#if selectedRuntime?.kind === 'secure' && selectedRuntime?.rows?.length}
          <section class="panel resolver-quality-panel">
            <div class="panel-head"><div><strong>{locale === 'en' ? 'Resolver quality' : 'Качество resolver'}</strong><span>{locale === 'en' ? 'Aggregated windows across native entries' : 'Агрегированные окна по нативным записям'}</span></div><span class="state-pill info">{selectedRuntime.rows.length} native</span></div>
            {#each ['stats_5m','stats_1h','stats_24h'] as key}
              {@const w = selectedRuntime.windows[key]}
              <div class="info-row resolver-window-row"><div><strong>{runtimeWindowLabel(key)}</strong><span>{fmtInt(w.requests)} {locale === 'en' ? 'requests' : 'запросов'} · {fmtInt(w.errors)} DNS errors · {fmtInt(w.timeouts)} timeout</span></div><div class="info-value"><strong class={overviewFresh?qualityClass(w):''}>{overviewFresh?qualityText(w,locale):L.noData}</strong> · p95 {num(w.p95_latency_ms) ? fmtMs(w.p95_latency_ms) : '—'} · fallback {fmtPct(w.fallback_pct || 0, 2)}</div></div>
            {/each}
          </section>
        {:else if selectedRuntime?.kind === 'plain'}
          <section class="panel resolver-quality-panel">
            <div class="panel-head"><div><strong>{locale === 'en' ? 'Plain DNS statistics' : 'Статистика обычного DNS'}</strong><span>Passive request → response correlation</span></div></div>
            <div class="info-row"><div><strong>{L.responses}</strong><span>{locale === 'en' ? 'Matched responses' : 'Сопоставленные ответы'}</span></div><div class="info-value">{fmtInt(selectedRuntime.summary.responses)}</div></div>
            <div class="info-row"><div><strong>{L.timeouts}</strong><span>{locale === 'en' ? 'No response before timeout' : 'Ответ не получен до таймаута'}</span></div><div class="info-value {num(selectedRuntime.summary.timeouts) ? 'warn-text' : ''}">{fmtInt(selectedRuntime.summary.timeouts)}</div></div>
            <div class="info-row"><div><strong>NXDOMAIN</strong><span>DNS RCODE</span></div><div class="info-value">{fmtInt(selectedRuntime.summary.nxdomain)}</div></div>
          </section>
        {/if}

        {#if selectedResolver.protocol !== 'DNS'}
          <section class="panel resolver-diagnostic-panel">
            <div class="panel-head"><div><strong>{locale === 'en' ? 'DoT/DoH diagnostics' : 'Диагностика DoT/DoH'}</strong><span>{locale === 'en' ? 'Automatic runtime probe / health state' : 'Автоматический runtime probe / health'}</span></div>{#if selectedRuntime?.diagnostic?.ran}<span class="state-chip {selectedRuntime.diagnostic.status === 'FAIL' ? 'error' : 'good'}">{selectedRuntime.diagnostic.status || '—'}</span>{/if}</div>
            {#if selectedRuntime?.diagnostic?.ran}
              {@const d = selectedRuntime.diagnostic}
              <div class="info-row"><div><strong>{L.stage}</strong><span>{locale === 'en' ? 'Last reached stage' : 'Последний достигнутый этап'}</span></div><div class="info-value">{d.stage || '—'}</div></div>
              <div class="info-row"><div><strong>Target IP</strong><span>{locale === 'en' ? 'Direct probe target' : 'IP прямой проверки'}</span></div><div class="info-value mono">{d.target_ip || '—'}</div></div>
              <div class="info-row"><div><strong>Resolve / TCP / TLS</strong><span>{locale === 'en' ? 'Connection stages' : 'Этапы соединения'}</span></div><div class="info-value mono">{fmtMs(d.resolve_ms)} · {fmtMs(d.tcp_ms)} · {fmtMs(d.tls_ms)}</div></div>
              <div class="info-row"><div><strong>{selectedResolver.protocol === 'DoH' ? 'HTTP / DNS' : 'DNS'}</strong><span>{locale === 'en' ? 'Protocol check' : 'Протокольная проверка'}</span></div><div class="info-value">{num(d.protocol_ms) ? fmtMs(d.protocol_ms) : '—'}{selectedResolver.protocol === 'DoH' && d.http_status ? ` · HTTP ${d.http_status}` : ''}</div></div>
              <div class="info-row"><div><strong>DNS RCODE</strong><span>{locale === 'en' ? 'Direct DNS probe result' : 'Ответ прямого DNS probe'}</span></div><div class="info-value">{d.dns_rcode || '—'}</div></div>
              <div class="info-row"><div><strong>{L.assessment}</strong><span>{d.route_scope || 'default-route'}</span></div><div class="info-value {d.status === 'FAIL' ? 'warn-text' : 'good-text'}">{d.assessment || (d.status === 'FAIL' ? (locale === 'en' ? 'Probe failed' : 'Проверка не пройдена') : 'OK')}</div></div>
              <div class="info-row"><div><strong>{locale === 'en' ? 'Error' : 'Ошибка'}</strong><span>{locale === 'en' ? 'Stop reason' : 'Причина остановки'}</span></div><div class="info-value mono">{d.error || selectedRuntime.rows.find((u) => u.last_health_error)?.last_health_error || '—'}</div></div>
            {:else}<div class="empty-box small">{locale === 'en' ? 'Runtime diagnostics have not run for this resolver yet.' : 'Runtime-диагностика для этого резолвера ещё не запускалась.'}</div>{/if}
          </section>
        {/if}

        <section class="panel resolver-info-panel">
          <div class="panel-head"><div><strong>{locale === 'en' ? 'DNS information' : 'Сведения о DNS'}</strong><span>{locale === 'en' ? 'Configuration + native/runtime metadata' : 'Конфигурация + native/runtime metadata'}</span></div><span class="state-pill info">{selectedResolver.physical_count || 1} native</span></div>
          <div class="info-row"><div><strong>{L.target}</strong><span>{locale === 'en' ? 'Configured resolver endpoint' : 'Настроенный endpoint резолвера'}</span></div><div class="info-value mono">{endpoint(selectedResolver)}</div></div>
          {#if selectedResolver.sni}<div class="info-row"><div><strong>SNI / FQDN</strong><span>TLS Server Name</span></div><div class="info-value mono">{selectedResolver.sni}</div></div>{/if}
          {#if selectedResolver.spki}<div class="info-row"><div><strong>SPKI</strong><span>{locale === 'en' ? 'Certificate pin' : 'Пин сертификата'}</span></div><div class="info-value mono">{selectedResolver.spki}</div></div>{/if}
          {#if selectedResolver.format}<div class="info-row"><div><strong>Format</strong><span>DoH wire format</span></div><div class="info-value mono">{selectedResolver.format}</div></div>{/if}
          <div class="info-row"><div><strong>Domain filter</strong><span>{L.scope}</span></div><div class="info-value resolver-scope-value">{scopes(selectedResolver).length ? scopes(selectedResolver).map(displayDomain).join(' · ') : L.global}</div></div>
          <div class="info-row"><div><strong>{L.iface}</strong><span>{locale === 'en' ? 'Keenetic outgoing interface' : 'Исходящий интерфейс Keenetic'}</span></div><div class="info-value">{selectedResolver.interface || selectedRuntime?.rows?.find((u) => u.interface)?.interface || '—'}</div></div>
          <div class="info-row"><div><strong>{L.physicalCount}</strong><span>{L.nativeHint}</span></div><div class="info-value">{selectedResolver.physical_count || 1}</div></div>
          {#if selectedRuntime?.ports?.length}<div class="info-row"><div><strong>{locale === 'en' ? 'Local port' : 'Локальный порт'}</strong><span>{locale === 'en' ? 'Internal resolver proxy' : 'Внутренний resolver proxy'}</span></div><div class="info-value mono">{selectedRuntime.ports.map((p) => `:${p}`).join(' · ')}</div></div>{/if}
          {#if selectedRuntime?.profilePorts?.length}<div class="info-row"><div><strong>System DNS proxy</strong><span>{locale === 'en' ? 'Profile DNS listener' : 'DNS listener профиля'}</span></div><div class="info-value mono">{selectedRuntime.profilePorts.map((p) => `:${p}`).join(' · ')}</div></div>{/if}
          {#if selectedRuntime?.rows?.[0]?.timeout_ms || selectedRuntime?.rows?.[0]?.proceed_ms}<div class="info-row"><div><strong>Timeout / Proceed</strong><span>Keenetic fallback thresholds</span></div><div class="info-value mono">{selectedRuntime.rows[0].timeout_ms ? `${selectedRuntime.rows[0].timeout_ms} ms` : '—'} / {selectedRuntime.rows[0].proceed_ms ? `${selectedRuntime.rows[0].proceed_ms} ms` : '—'}</div></div>{/if}
          <div class="info-row"><div><strong>{locale === 'en' ? 'Source' : 'Источник'}</strong><span>{selectedResolver.dynamic ? L.readOnly : (locale === 'en' ? 'RouterForge/Keenetic configuration' : 'Конфигурация RouterForge/Keenetic')}</span></div><div class="info-value">{selectedResolver.service || selectedResolver.source || (selectedResolver.dynamic ? 'Keenetic service/DHCP' : 'static')}</div></div>
        </section>

        <section class="panel table-panel resolver-recent-panel">
          <div class="panel-head"><div><strong>{locale === 'en' ? 'Recent queries' : 'Последние запросы'}</strong><span>{selectedRuntime?.last_request ? fmtAgo(selectedRuntime.last_request) : L.noData}</span></div><span class="panel-meta">{selectedRecent.length}</span></div>
          <div class="table-wrap"><table><thead><tr><th>{locale === 'en' ? 'Time' : 'Время'}</th><th>{L.domains}</th><th>{L.type}</th><th>RCODE</th><th>{L.fallback}</th></tr></thead><tbody>
            {#if selectedRecent.length}{#each selectedRecent as e, i (`${e.time}-${e.domain}-${e.qtype}-${i}`)}<tr><td class="mono">{timeOnly(e.time)}</td><td>{e.domain}</td><td><span class="pill">{e.qtype}</span></td><td>{e.rcode || '—'}</td><td>{#if e.fallback}<span class="pill warn">YES</span>{:else}<span class="cell-sub">{e.status || '—'}</span>{/if}</td></tr>{/each}{:else}<tr><td colspan="5" class="empty-row">{locale === 'en' ? 'No live queries for the selected resolver.' : 'Для выбранного резолвера live-запросов пока нет.'}</td></tr>{/if}
          </tbody></table></div>
        </section>
            </div>
          </div>
        </section>
      </div>
    {/if}

    <div class="resolver-safety-note">
      <span class="state-pill good">READBACK / ROLLBACK</span>
      <span>{L.rollbackNote}</span>
    </div>

  {:else if tab === 'rules'}
    <div class="toolbar parity-toolbar">
      <select bind:value={rulesProfile}><option value="all">{L.allProfiles}</option>{#each profiles as p}<option value={p}>{p}</option>{/each}</select>
      <div class="segmented"><button class:active={rulesMinutes === 5} type="button" onclick={() => selectRulesMinutes(5)}>{rfUi("5 мин","5 min")}</button><button class:active={rulesMinutes === 60} type="button" onclick={() => selectRulesMinutes(60)}>{rfUi("1 ч","1 h")}</button><button class:active={rulesMinutes === 1440} type="button" onclick={() => selectRulesMinutes(1440)}>{rfUi("24 ч","24 h")}</button></div>
      <div class="toolbar-spacer"></div><span class="panel-meta">{fmtInt(ruleEdgeCount)} fallback</span>
    </div>

    <div class="two-col parity-two-col routing-grid">
      <section class="panel table-panel">
        <div class="panel-head"><div><strong>{L.fallbackRoutes}</strong><span>{L.fallbackHint}</span></div></div>
        <div class="table-wrap"><table><thead><tr><th>{L.from}</th><th></th><th>{L.to}</th><th>{L.profile}</th><th>{L.triggers}</th></tr></thead><tbody>
          {#if ruleEdges.length}{#each ruleEdges as e (`${e.from_port}-${e.to_port}-${e.from_profile}`)}<tr><td><div class="cell-title">{e.from_upstream}</div><div class="cell-sub mono">:{e.from_port}</div></td><td class="accent-text">→</td><td><div class="cell-title">{e.to_upstream}</div><div class="cell-sub mono">:{e.to_port}</div></td><td>{e.from_profile}</td><td><strong class="good-text">{fmtInt(e.count)}</strong></td></tr>{/each}{:else}<tr><td colspan="5" class="empty-row">{L.noFallbacks}</td></tr>{/if}
        </tbody></table></div>
      </section>

      <section class="panel">
        <div class="panel-head"><div><strong>{L.keeneticProfiles}</strong><span>{L.discoveryData}</span></div></div>
        {#each profileStats as p}<div class="info-row"><div><strong>{p.name}</strong><span>{p.count} DNS · {p.active} active{p.first.policy_description ? ` · ${p.first.policy_description}` : ''}</span></div><div class="info-value accent-text">{fmtInt(p.requests)}</div></div>{/each}
      </section>
    </div>

    <section class="panel table-panel">
      <div class="panel-head"><div><strong>{L.bindings}</strong><span>{L.bindingsHint}</span></div></div>
      <div class="table-wrap"><table><thead><tr><th>{L.resolvers}</th><th>{L.protocol}</th><th>{L.scope}</th><th>{L.physicalCount}</th></tr></thead><tbody>
        {#each activeResolvers as resolver}<tr><td><div class="cell-title">{resolver.name}</div><div class="cell-sub mono">{endpoint(resolver)}</div></td><td><span class="pill accent">{resolver.protocol}</span></td><td>{scopes(resolver).length ? scopes(resolver).map(displayDomain).join(', ') : L.global}</td><td>{resolver.physical_count || 1}</td></tr>{/each}
      </tbody></table></div>
    </section>

    <div class="two-col parity-two-col">
      <section class="panel">
        <div class="panel-head"><div><strong>{L.localRecords}</strong><span>{info?.static_records?.length || 0}</span></div></div>
        {#if info?.static_records?.length}<div class="table-wrap"><table><thead><tr><th>Host</th><th>Type</th><th>Value</th></tr></thead><tbody>{#each info.static_records as r}<tr><td class="mono">{r.host}</td><td>{r.type}</td><td class="mono">{r.value}</td></tr>{/each}</tbody></table></div>{:else}<div class="empty-box">{L.noData}</div>{/if}
      </section>
      <section class="panel">
        <div class="panel-head"><div><strong>{L.rebind}</strong><span>{info?.rebind?.enabled ? L.rebindOn : L.rebindOff}</span></div></div>
        <div class="detail-grid padded"><div class="detail-item"><span>{L.protectedNets}</span><strong>{(info?.rebind?.nets || []).join(', ') || '—'}</strong></div><div class="detail-item"><span>{L.exclusions}</span><strong>{(info?.rebind?.excludes || []).join(', ') || '—'}</strong></div></div>
      </section>
    </div>

  {:else if tab === 'traffic'}
    <div class="subtabs parity-subtabs">
      <button class:active={trafficTab === 'traffic'} type="button" onclick={() => setTrafficTab('traffic')}>{L.traffic}</button>
      <button class:active={trafficTab === 'flow'} type="button" onclick={() => setTrafficTab('flow')}>{L.flow}</button>
      <button class:active={trafficTab === 'devices'} type="button" onclick={() => setTrafficTab('devices')}>{L.devices}</button>
      <button class:active={trafficTab === 'interfaces'} type="button" onclick={() => setTrafficTab('interfaces')}>{L.interfaces}</button>
      <button class:active={trafficTab === 'domains'} type="button" onclick={() => setTrafficTab('domains')}>{L.domainsTab}</button>
    </div>

    {#if trafficTab === 'traffic'}
      <div class="toolbar parity-toolbar"><div class="toolbar-spacer"></div><div class="segmented"><button class:active={historyMinutes === 5} type="button" onclick={() => selectHistory(5)}>{rfUi("5 мин","5 min")}</button><button class:active={historyMinutes === 60} type="button" onclick={() => selectHistory(60)}>{rfUi("1 ч","1 h")}</button><button class:active={historyMinutes === 180} type="button" onclick={() => selectHistory(180)}>{rfUi("3 ч","3 h")}</button><button class:active={historyMinutes === 1440} type="button" onclick={() => selectHistory(1440)}>{rfUi("24 ч","24 h")}</button></div></div>
      <section class="panel">
        <div class="panel-head"><div><strong>{L.trafficGraph}</strong><span>{historyPoints.length} {L.buckets}</span></div></div>
        <HistoryChart {history} {locale} labels={{requests:L.requests,fallback:L.fallback,errors:L.errors,timeouts:L.timeouts}}/>
      </section>
      <section class="metric-grid four compact-metrics"><div class="metric-card"><span>{L.requests}</span><strong>{fmtInt(snapshot?.total_requests)}</strong><small>{fmtInt(snapshot?.total_responses)} {L.responses}</small></div><div class="metric-card"><span>{L.fallback}</span><strong>{fmtInt(snapshot?.total_fallbacks)}</strong><small>{fmtPct(snapshot?.total_requests ? num(snapshot.total_fallbacks) / num(snapshot.total_requests) * 100 : 0,2)}</small></div><div class="metric-card"><span>{L.errors}</span><strong>{fmtInt(snapshot?.active_quality_bad)}</strong><small>quality bad active</small></div><div class="metric-card"><span>{L.timeouts}</span><strong>{fmtInt(snapshot?.total_timeouts)}</strong><small>runtime total</small></div></section>

    {:else if trafficTab === 'flow'}
      <div class="toolbar parity-toolbar">
        <div class="search-control"><span>⌕</span><input bind:value={flowSearch} placeholder={L.domainOrDevice}/></div>
        <select bind:value={flowProfile}><option value="all">{L.allProfiles}</option>{#each profiles as p}<option value={p}>{p}</option>{/each}</select>
        <button class="action" class:active={fallbackOnly} type="button" onclick={() => fallbackOnly = !fallbackOnly}>{L.fallbackOnly}</button>
        <div class="toolbar-spacer"></div><span class="live-chip {flowPaused ? 'paused' : 'running'}">{flowPaused ? `${L.frozen} · ${frozenFlow.length}` : L.live}</span><button class="action" type="button" onclick={toggleFlowPause}>{flowPaused ? L.continue : L.pause}</button>
      </div>
      <section class="panel table-panel live-table"><div class="table-wrap"><table><thead><tr><th>{locale === 'en' ? 'Time' : 'Время'}</th><th>{L.device}</th><th>{L.domains}</th><th>{L.profile}</th><th>DNS</th><th>{L.type}</th><th>{L.fallback}</th></tr></thead><tbody>
        {#if flowRows.length}{#each flowRows as x (`${x.time}|${x.client_ip || ''}|${x.domain}|${x.qtype}|${x.port || ''}`)}<tr><td class="mono">{timeOnly(x.time)}</td><td>{#if x.client_ip}<button class="table-link" type="button" onclick={() => { setTrafficTab('devices'); openClient(x.client_ip); }}><strong>{x.client_name || x.client_hostname || x.client_ip}</strong><span>{x.client_ip}{x.client_access ? ` · ${x.client_access}` : ''}</span></button>{:else}—{/if}</td><td><strong>{x.domain}</strong></td><td>{x.profile}</td><td>{x.upstream}</td><td><span class="pill">{x.qtype}</span></td><td>{#if x.fallback}<span class="pill warn">YES</span>{:else}—{/if}</td></tr>{/each}{:else}<tr><td colspan="7" class="empty-row">{L.noMatching}</td></tr>{/if}
      </tbody></table></div></section>
      {#if plain?.recent?.length}<section class="panel table-panel"><div class="panel-head"><div><strong>{L.mainRecent}</strong><span>{plain.recent.length}</span></div></div><div class="table-wrap"><table><thead><tr><th>{locale === 'en' ? 'Time' : 'Время'}</th><th>DNS</th><th>{L.domains}</th><th>{L.type}</th><th>RCODE</th><th>{L.latency}</th><th>{L.status}</th></tr></thead><tbody>{#each plain.recent.slice(0,80) as e, i (`${e.time}-${e.resolver}-${e.domain}-${i}`)}<tr><td class="mono">{timeOnly(e.time)}</td><td class="mono">{e.resolver}:{e.port || 53}</td><td>{e.domain}</td><td><span class="pill">{e.qtype}</span></td><td>{e.rcode || '—'}</td><td>{fmtMs(e.latency_ms)}</td><td><span class="state-chip {e.status === 'TIMEOUT' ? 'error' : 'good'}">{e.status}</span></td></tr>{/each}</tbody></table></div></section>{/if}

    {:else if trafficTab === 'devices'}
      {#if selectedIP}
        <div class="toolbar parity-toolbar"><button class="action" type="button" onclick={closeClient}>← {L.allDevices}</button><div class="toolbar-spacer"></div><span class="live-chip {clientPaused ? 'paused' : 'running'}">{clientPaused ? L.frozen : L.live}</span><button class="action" type="button" onclick={toggleClientPause}>{clientPaused ? L.continue : L.pause}</button></div>
        {#if clientDetail?.client}
          <section class="hero-card parity-hero">
            <div class="hero-head"><div><h2>{clientDetail.client.name || clientDetail.client.hostname || clientDetail.client.ip}</h2><p>{clientDetail.client.ip} · {clientDetail.client.mac || '—'} · {clientDetail.client.access || clientDetail.client.network || '—'}</p></div><span class="state-chip {clientDetail.client.active ? 'good' : 'neutral'}">{clientDetail.client.active ? L.activeDevice : L.offline}</span></div>
            <div class="hero-metrics six"><div><strong>{fmtInt(clientDetail.client.requests)}</strong><span>{L.requests}</span></div><div><strong>{fmtInt(clientDetail.client.forwarded)}</strong><span>{L.forwarded}</span></div><div><strong>{fmtInt(clientDetail.client.cache_local)}</strong><span>{L.cacheLocal}</span></div><div><strong>{fmtInt(clientDetail.client.fallbacks)}</strong><span>{L.fallback}</span></div><div><strong>{fmtMs(clientDetail.client.avg_client_latency_ms)}</strong><span>{L.clientAvg}</span></div><div><strong>{fmtMs(clientDetail.client.p95_client_latency_ms)}</strong><span>{L.clientP95}</span></div></div>
          </section>
          <div class="two-col parity-two-col">
            <section class="panel"><div class="panel-head"><div><strong>{L.clientState}</strong><span>{clientDetail.client.policy || 'System'}</span></div></div><div class="info-row"><div><strong>{L.errors}</strong><span>upstream</span></div><div class={`info-value ${num(clientDetail.client.errors) > 0 ? 'bad-text' : ''}`}>{fmtInt(clientDetail.client.errors)}</div></div><div class="info-row"><div><strong>{L.timeouts}</strong><span>upstream</span></div><div class={`info-value ${num(clientDetail.client.timeouts) > 0 ? 'bad-text' : ''}`}>{fmtInt(clientDetail.client.timeouts)}</div></div><div class="info-row"><div><strong>Client errors</strong></div><div class="info-value">{fmtInt(clientDetail.client.client_errors)}</div></div><div class="info-row"><div><strong>Client timeouts</strong></div><div class="info-value">{fmtInt(clientDetail.client.client_timeouts)}</div></div></section>
            <section class="panel"><div class="panel-head"><div><strong>{L.policyRoute}</strong><span>{clientDetail.client.route?.mode || L.systemDefault}</span></div></div>{#if clientDetail.client.route?.paths?.length}{#each clientDetail.client.route.paths as path}<div class="route-path"><div><strong>{path.description || path.keenetic_interface || path.linux_interface}</strong><span>{[path.keenetic_interface,path.linux_interface,path.type].filter(Boolean).join(' · ')}</span></div>{#if path.weight}<code>weight {path.weight}</code>{/if}</div>{/each}{:else}<div class="empty-box small">{L.noPolicyRoute}</div>{/if}</section>
          </div>
          <div class="toolbar parity-toolbar"><div class="search-control"><span>⌕</span><input bind:value={clientFlowSearch} placeholder={L.domainOrDevice}/></div><select bind:value={clientOutcome}><option value="all">{L.allOutcomes}</option><option value="FORWARDED">FORWARDED</option><option value="CACHE_LOCAL">CACHE_LOCAL</option><option value="ERROR">ERROR</option><option value="CLIENT_TIMEOUT">CLIENT_TIMEOUT</option></select><div class="toolbar-spacer"></div><span class="panel-meta">{clientEvents.length}</span></div>
          <section class="panel table-panel"><div class="table-wrap"><table><thead><tr><th>{locale === 'en' ? 'Time' : 'Время'}</th><th>{L.domains}</th><th>{L.outcome}</th><th>RCODE</th><th>{L.latency}</th><th>DNS</th><th>{L.fallback}</th></tr></thead><tbody>{#if clientEvents.length}{#each clientEvents as e (`${e.time}|${e.domain}|${e.outcome}|${e.resolver_port || ''}`)}<tr><td class="mono">{timeOnly(e.time)}</td><td>{e.domain}</td><td><span class="state-chip {outcomeClass(e.outcome)}">{e.outcome}</span></td><td>{e.rcode || '—'}</td><td>{fmtMs(e.latency_ms)}</td><td>{e.resolver || '—'}{e.resolver_port ? ` :${e.resolver_port}` : ''}</td><td>{e.fallback ? 'YES' : '—'}</td></tr>{/each}{:else}<tr><td colspan="7" class="empty-row">{L.noData}</td></tr>{/if}</tbody></table></div></section>
        {:else}<div class="empty-box">…</div>{/if}
      {:else}
        <div class="toolbar parity-toolbar"><div class="search-control"><span>⌕</span><input bind:value={clientSearch} placeholder={L.domainOrDevice}/></div><div class="toolbar-spacer"></div><span class="panel-meta">{filteredClients.length}</span></div>
        <section class="panel table-panel"><div class="table-wrap"><table><thead><tr><th>{L.device}</th><th>IP / MAC</th><th>Policy</th><th>{L.network}</th><th>{L.status}</th><th>{L.requests}</th><th>{L.problems}</th><th>{L.fallback}</th></tr></thead><tbody>{#if filteredClients.length}{#each filteredClients as c (c.ip)}<tr><td><button class="table-link" type="button" onclick={() => openClient(c.ip)}><strong>{c.name || c.hostname || c.ip}</strong><span>{c.access || c.ssid || c.port || '—'}</span></button></td><td><div class="cell-title mono">{c.ip}</div><div class="cell-sub mono">{c.mac || '—'}</div></td><td>{c.policy || 'System'}</td><td>{c.network || c.network_id || '—'}</td><td><span class="state-chip {c.active ? 'good' : 'neutral'}">{c.active ? L.activeDevice : L.offline}</span></td><td>{fmtInt(c.requests)}</td><td>{fmtInt(num(c.errors) + num(c.timeouts))}</td><td>{fmtInt(c.fallbacks)}</td></tr>{/each}{:else}<tr><td colspan="8" class="empty-row">{L.noData}</td></tr>{/if}</tbody></table></div></section>
      {/if}

    {:else if trafficTab === 'interfaces'}
      <section class="panel table-panel"><div class="panel-head"><div><strong>{L.interfaces}</strong><span>{interfaces.length}</span></div></div><div class="table-wrap"><table><thead><tr><th>{L.interfaceName}</th><th>{L.network}</th><th>{L.devices}</th><th>{L.requests}</th><th>{L.errors}</th><th>{L.timeouts}</th><th>{L.fallback}</th><th>{L.topClients}</th></tr></thead><tbody>{#if interfaces.length}{#each interfaces as row (row.key)}<tr><td><div class="cell-title">{row.name}</div><div class="cell-sub">{row.ssid || row.ap || row.key}</div></td><td>{row.network || '—'}</td><td>{row.devices}</td><td>{fmtInt(row.requests)}</td><td>{fmtInt(row.errors)}</td><td>{fmtInt(row.timeouts)}</td><td>{fmtInt(row.fallbacks)}</td><td>{(row.top_clients || []).slice(0,3).map((x) => `${x.name} (${fmtInt(x.count)})`).join(' · ') || '—'}</td></tr>{/each}{:else}<tr><td colspan="8" class="empty-row">{L.noData}</td></tr>{/if}</tbody></table></div></section>

    {:else if trafficTab === 'domains'}
      <div class="two-col parity-two-col domains-grid">
        <section class="panel table-panel"><div class="panel-head"><div><strong>{L.topDomains}</strong><span>{topDomains.length}</span></div></div><div class="table-wrap"><table><thead><tr><th>#</th><th>{L.domains}</th><th>{L.requests}</th><th></th></tr></thead><tbody>{#each topDomains.slice(0,100) as row, i}<tr><td class="mono">{i + 1}</td><td class="mono">{row.domain || row.name || '—'}</td><td>{fmtInt(row.count ?? row.requests)}</td><td><div class="bar"><i style={`width:${topDomains[0]?.count ? Math.min(100, num(row.count) / num(topDomains[0].count) * 100) : 0}%`}></i></div></td></tr>{/each}</tbody></table></div></section>
        <section class="panel"><div class="panel-head"><div><strong>{L.qtypes}</strong><span>{liveFlow.length} events</span></div></div>{#if qtypeGroups.length}{#each qtypeGroups as [name,count]}<div class="info-row"><div><strong>{name}</strong></div><div class="info-value">{fmtInt(count)}</div></div>{/each}{:else}<div class="empty-box">{L.noData}</div>{/if}</section>
      </div>
    {/if}

  {:else if tab === 'diagnostics'}
    <div class="subtabs parity-subtabs">
      <button class:active={diagnosticsTab === 'journal'} type="button" onclick={() => setDiagnosticsTab('journal')}>{L.journal}</button>
      <button class:active={diagnosticsTab === 'connections'} type="button" onclick={() => setDiagnosticsTab('connections')}>{L.connections}</button>
      <button class:active={diagnosticsTab === 'dns'} type="button" onclick={() => setDiagnosticsTab('dns')}>{L.dnsInfo}</button>
      <button class:active={diagnosticsTab === 'system'} type="button" onclick={() => setDiagnosticsTab('system')}>{L.systemTab}</button>
      <div class="subtab-spacer"></div><button class="subtab-action" type="button" onclick={() => advanced = !advanced}>{L.advanced}: {advanced ? 'ON' : 'OFF'}</button><button class="subtab-action" type="button" onclick={copyReport}>{L.copy}</button><button class="subtab-action" type="button" onclick={saveReport}>{L.saveReport}</button>
    </div>

    {#if diagnosticsTab === 'journal'}
      <div class="toolbar parity-toolbar"><span class="live-chip {diagPaused ? 'paused' : 'running'}">{diagPaused ? L.frozen : L.live}</span><button class="action" type="button" onclick={toggleDiagPause}>{diagPaused ? L.continue : L.pause}</button>{#each ['all','SERVFAIL','TIMEOUT','DOWN','RECOVERED'] as value}<button class="action" class:active={diagKind === value} type="button" onclick={() => diagKind = value}>{value === 'all' ? L.all.toUpperCase() : value}</button>{/each}<div class="search-control flex"><span>⌕</span><input bind:value={diagSearch} placeholder={L.searchDns}/></div><div class="segmented"><button class:active={diagMinutes === 5} type="button" onclick={() => selectDiagMinutes(5)}>{rfUi("5м","5m")}</button><button class:active={diagMinutes === 60} type="button" onclick={() => selectDiagMinutes(60)}>{rfUi("1ч","1h")}</button><button class:active={diagMinutes === 1440} type="button" onclick={() => selectDiagMinutes(1440)}>{rfUi("24ч","24h")}</button></div></div>
      {#if diagBursts.length}<section class="panel table-panel"><div class="panel-head"><div><strong>{L.errorSummary}</strong><span>{diagBursts.length} burst buckets</span></div></div><div class="table-wrap"><table><thead><tr><th>{locale === 'en' ? 'Time' : 'Время'}</th><th>DNS</th><th>{L.type}</th><th>{locale === 'en' ? 'Count' : 'Кол-во'}</th><th>{L.examples}</th></tr></thead><tbody>{#each diagBursts as b, i}<tr><td class="mono">{timeOnly(b.minute)}</td><td>{b.profile} · <strong>{b.upstream}</strong></td><td><span class="pill {b.kind === 'TIMEOUT' ? 'warn' : 'error'}">{b.kind}</span></td><td class="bad-text">{fmtInt(b.count)}</td><td class="cell-sub">{(b.domains || []).join(', ') || '—'}</td></tr>{/each}</tbody></table></div></section>{/if}
      <section class="panel"><div class="log-shell">{#if diagRows.length}{#each diagRows as row, i}<div class="log-row"><span class="mono muted">{timeOnly(row.time)}</span><span class="log-kind {row.kind}">{row.kind}</span><span>{row.profile || ''} · {row.upstream || ''} · {row.domain || ''} — {row.message || ''}</span></div>{/each}{:else}<div class="empty-box small">{L.noData}</div>{/if}</div></section>

    {:else if diagnosticsTab === 'connections'}
      <section class="panel table-panel"><div class="panel-head"><div><strong>{L.localProxies}</strong><span>{allUpstreams.length} endpoints</span></div></div><div class="table-wrap"><table><thead><tr><th>{L.profile}</th><th>DNS</th><th>{L.protocol}</th><th>Local</th><th>{L.target}</th><th>{L.iface}</th><th>{L.status}</th></tr></thead><tbody>{#each allUpstreams as u (u.port)}<tr><td>{u.profile}</td><td><strong>{u.name}</strong></td><td><span class="pill accent">{u.protocol}</span></td><td class="mono">127.0.0.1:{u.port}</td><td class="mono">{u.target || '—'}</td><td>{u.interface || u.linux_interface || '—'}</td><td><span class="state-chip {upstreamStatus(u).cls}">{upstreamStatus(u).label}</span></td></tr>{/each}</tbody></table></div></section>

    {:else if diagnosticsTab === 'dns'}
      <DnsBenchmark upstreams={allUpstreams} plain={plainResolvers} {overviewFresh} {plainFresh}/>
      <section class="panel table-panel f10-passive"><div class="panel-head"><div><strong>{rfUi('Сравнение DNS по наблюдаемым данным','DNS comparison by observed evidence')}</strong><span>{rfUi('До 8 резолверов. Без новых запросов; не активный benchmark.','Up to 8 resolvers. No additional queries; not an active benchmark.')}</span></div><span class="panel-meta">{f10CompareRows.length}/8</span></div>
        <div class="f10-passive-picks">{#each configuredResolvers as resolver (resolver.id)}<button type="button" class="action f10-passive-pick" aria-pressed={f10CompareIDs.includes(resolver.id)} disabled={!f10CompareIDs.includes(resolver.id)&&f10CompareRows.length>=8} onclick={()=>toggleF10Compare(resolver.id,!f10CompareIDs.includes(resolver.id))}><span class="f10-passive-mark" aria-hidden="true">{f10CompareIDs.includes(resolver.id)?'✓':''}</span><span>{resolver.protocol} · {resolver.address||resolver.uri||resolver.id}</span></button>{/each}</div>
        {#if f10CompareRows.length}<div class="table-wrap"><table><thead><tr><th>DNS</th><th>{L.configured} / Runtime</th><th>{rfUi('Снимок / наблюдение','Snapshot / observation')}</th><th>{L.quality}</th><th>{rfUi('p95 (макс. по записям)','p95 (max across entries)')}</th><th>{L.iface}</th><th>{L.stage} / {L.healthError}</th></tr></thead><tbody>{#each f10CompareRows as item (item.resolver.id)}{@const r=item.resolver}{@const v=item.runtime}{@const fresh=v.kind==='plain'?plainFresh:overviewFresh}<tr><td>{r.protocol} · {r.address||r.uri||r.id}</td><td>{r.disabled?rfUi('Выключен','Disabled'):rfUi('Настроен','Configured')} / {v.rows.length}</td><td>{fresh?rfUi('Снимок свежий','Fresh snapshot'):rfUi('Нет свежего снимка','No fresh snapshot')} · {v.last_request||'—'}</td><td>{!fresh?L.noData:v.kind==='secure'?qualityText(v.summary,locale):v.summary.quality_pct===null?L.noData:fmtPct(v.summary.quality_pct,1)}</td><td>{fresh&&v.summary.p95_latency_ms>0?fmtMs(v.summary.p95_latency_ms):'—'}</td><td>{r.interface||'—'} / {v.rows.map(u=>u.linux_interface||u.interface).filter(Boolean).join(', ')||'—'}</td><td>{v.diagnostic?.stage||'—'} · {v.diagnostic?.error||'—'}</td></tr>{/each}</tbody></table></div><small class="f10-passive-hint">{rfUi('DoT/DoH: окно 5 мин. Обычный DNS: накопленный снимок. Это разные окна наблюдения.','DoT/DoH: 5-minute window. Plain DNS: accumulated snapshot. These observation windows differ.')}</small>{/if}
      </section>
      <div class="two-col parity-two-col">
        <section class="panel"><div class="panel-head"><div><strong>{L.discovery}</strong><span>{L.status}</span></div></div><div class="info-row"><div><strong>{L.lastDiscovery}</strong></div><div class="info-value">{snapshot?.last_discovery ? fmtAgo(snapshot.last_discovery) : '—'}</div></div><div class="info-row"><div><strong>{L.discoveryError}</strong></div><div class="info-value">{snapshot?.discovery_error || L.none}</div></div><div class="info-row"><div><strong>{L.captureError}</strong></div><div class="info-value">{snapshot?.capture_error || L.none}</div></div><div class="info-row"><div><strong>{L.clientCaptureError}</strong></div><div class="info-value">{snapshot?.client_capture_error || L.none}</div></div></section>
        <section class="panel"><div class="panel-head"><div><strong>{L.counters}</strong><span>runtime totals</span></div></div><div class="info-row"><div><strong>{L.requests}</strong></div><div class="info-value">{fmtInt(snapshot?.total_requests)}</div></div><div class="info-row"><div><strong>{L.responses}</strong></div><div class="info-value">{fmtInt(snapshot?.total_responses)}</div></div><div class="info-row"><div><strong>{L.fallback}</strong></div><div class="info-value">{fmtInt(snapshot?.total_fallbacks)}</div></div><div class="info-row"><div><strong>{L.timeouts}</strong></div><div class="info-value">{fmtInt(snapshot?.total_timeouts)}</div></div></section>
      </div>
      <section class="panel table-panel"><div class="panel-head"><div><strong>{L.diagnosticsRuntime}</strong><span>{allUpstreams.length} upstreams</span></div></div><div class="table-wrap"><table><thead><tr><th>DNS</th><th>{L.health}</th><th>{L.lastUse}</th><th>{L.stage}</th><th>{L.assessment}</th><th>{L.healthError}</th>{#if advanced}<th>MARK/TABLE</th><th>Linux IF</th>{/if}</tr></thead><tbody>{#each allUpstreams as u (u.port)}<tr><td><div class="cell-title">{u.profile} · {u.name}</div><div class="cell-sub mono">:{u.port} · {u.target || '—'}</div></td><td><span class="state-chip {upstreamStatus(u).cls}">{upstreamStatus(u).label}</span></td><td>{fmtAgo(u.last_request)}</td><td>{u.diagnostic?.stage || '—'}</td><td>{u.diagnostic?.assessment || '—'}</td><td>{u.last_health_error || u.diagnostic?.error || '—'}</td>{#if advanced}<td class="mono">0x{num(u.policy_mark).toString(16)} / {u.policy_table || '—'}</td><td class="mono">{u.linux_interface || '—'}</td>{/if}</tr>{/each}</tbody></table></div></section>
      {#if advanced}
        {#each info?.proxies || [] as proxy}<section class="panel"><div class="panel-head"><div><strong>{proxyName(proxy)}</strong><span class="mono">{proxy.name} · TCP {proxy.tcp_port} / UDP {proxy.udp_port}</span></div></div><div class="detail-grid padded"><div class="detail-item"><span>{L.requests}</span><strong>{fmtInt(proxy.stat?.total_requests)}</strong></div><div class="detail-item"><span>{L.sent}</span><strong>{fmtInt(proxy.stat?.proxy_requests_sent)}</strong></div><div class="detail-item"><span>{L.cache}</span><strong>{fmtPct(num(proxy.stat?.cache_hit_ratio) * 100)}</strong></div><div class="detail-item"><span>{L.memory}</span><strong>{proxy.stat?.memory || '—'}</strong></div></div></section>{/each}
      {/if}

    {:else if diagnosticsTab === 'system'}
      <div class="two-col parity-two-col">
        <section class="panel"><div class="panel-head"><div><strong>RouterForge DNS</strong><span>{L.runtime}</span></div></div><div class="info-row"><div><strong>{L.moduleVersion}</strong></div><div class="info-value">{snapshot?.version || '—'}</div></div><div class="info-row"><div><strong>Uptime</strong></div><div class="info-value">{fmtInt(snapshot?.uptime_seconds)} s</div></div><div class="info-row"><div><strong>Go</strong></div><div class="info-value mono">{systemInfo?.go_version || '—'}</div></div><div class="info-row"><div><strong>Architecture</strong></div><div class="info-value mono">{systemInfo?.goarch || '—'}</div></div></section>
        <section class="panel"><div class="panel-head"><div><strong>{L.process}</strong><span>routerforge-dns</span></div></div><div class="info-row"><div><strong>RSS</strong></div><div class="info-value">{fmtInt(systemInfo?.rss_kb)} KiB</div></div><div class="info-row"><div><strong>VmSize</strong></div><div class="info-value">{fmtInt(systemInfo?.vmsize_kb)} KiB</div></div><div class="info-row"><div><strong>Goroutines</strong></div><div class="info-value">{fmtInt(systemInfo?.goroutines)}</div></div><div class="info-row"><div><strong>PID</strong></div><div class="info-value mono">{fmtInt(systemInfo?.pid)}</div></div></section>
      </div>
    {/if}
  {/if}

  {#if healthHelp}
    <div class="dns-help-popover" role="tooltip" style={`left:${healthHelp.left}px;top:${healthHelp.top}px;width:${healthHelp.width}px`}>
      {#if healthHelp.title}<strong>{healthHelp.title}</strong>{/if}
      <span>{healthHelp.text}</span>
    </div>
  {/if}

  {#if editorOpen}
    <div
      class="resolver-editor-backdrop"
      class:closing={editorClosing}
      role="presentation"
      onclick={(event) => { if (event.target === event.currentTarget) closeEditor(); }}
    >
      <section
        class="resolver-editor-drawer"
        class:closing={editorClosing}
        role="dialog"
        aria-modal="true"
        aria-label={editing ? L.editTitle : L.addTitle}
      >
        <header class="resolver-editor-header">
          <div>
            <span class="resolver-editor-kicker">{editing ? L.edit : L.add}</span>
            <h2>{editing ? L.editTitle : L.addTitle}</h2>
            <span class="resolver-editor-subtitle mono">{editing ? endpoint(editing) : L.nativeHint}</span>
          </div>
          <button class="resolver-editor-close" type="button" aria-label={L.cancel} onclick={closeEditor}>&times;</button>
        </header>

        <div class="resolver-editor-body">
          <div class="form-grid">
            <label>{L.protocol}<select class="protocol-select" bind:value={form.protocol} onchange={() => { if (form.protocol === 'DoT') form.port = 853; if (form.protocol === 'DNS') form.port = 53; if (form.protocol === 'DoH') form.port = 443; }}><option>DNS</option><option>DoT</option><option>DoH</option></select></label>
            {#if form.protocol !== 'DoH'}<label>{L.port}<input type="number" min="1" max="65535" bind:value={form.port}/></label>{/if}
            {#if form.protocol === 'DoH'}<label class="span-2">{L.uri}<input class="mono" placeholder="https://dns.example/dns-query" bind:value={form.uri}/></label>{:else}<label class="span-2">{L.address}<input class="mono" placeholder={form.protocol === 'DNS' ? '1.1.1.1' : '1.1.1.1 / dns.example'} bind:value={form.address}/></label>{/if}
            {#if form.protocol === 'DoT'}<label>{L.sni}<input class="mono" placeholder="cloudflare-dns.com" bind:value={form.sni}/></label><label>{L.spki}<input class="mono" bind:value={form.spki}/></label>{/if}
            {#if form.protocol === 'DoH'}<label>{L.format}<input class="mono" placeholder="dnsm / json" bind:value={form.format}/></label><label>{L.spki}<input class="mono" bind:value={form.spki}/></label>{/if}
             {#if ['DoT','DoH'].includes(form.protocol)}<div class="span-2"><button type="button" class="button" disabled={saving} onclick={previewNativeSPKI}>{locale==='en'?'Fetch verified SPKI':'Получить проверенный SPKI'}</button><small>{locale==='en'?'Public IPv4, standard port only. No native changes until Save.':'Публичный IPv4, только стандартный порт. До сохранения настройки Keenetic не меняются.'}</small></div>{/if}
            <label>{L.iface}
              <select class="protocol-select mono" bind:value={form.interface}>
                <option value="">{locale === 'en' ? 'Automatic / system route' : 'Автоматически / системный маршрут'}</option>
                {#each editorInterfaceOptions() as iface (iface.id)}
                  <option value={iface.id}>{iface.id}{iface.description ? ` — ${iface.description}` : ''}{iface.type ? ` · ${iface.type}` : ''}</option>
                {/each}
              </select>
              {#if controlInterfacesLoading}<span>{locale === 'en' ? 'Loading available Keenetic interfaces…' : 'Загрузка доступных интерфейсов Keenetic…'}</span>{:else if controlInterfacesError}<span class="slot-warning">{controlInterfacesError}</span>{/if}
            </label>
            <label class="span-2">{L.domains}<textarea class="mono" placeholder={'ru\nsu\nxn--p1ai'} bind:value={form.domains}></textarea><span class:slot-warning={editorLimitExceeded}>{L.domainsHint}{#if form.protocol === 'DoT' && dotSlotLimit} · DoT: {dotSlotsUsed}/{dotSlotLimit} → {L.afterSave}: {projectedDoTSlots}/{dotSlotLimit}{#if dotCapacityExceeded} · {L.limitExceeded}{/if}{:else if form.protocol === 'DoH' && dohSlotLimit} · DoH: {dohSlotsUsed}/{dohSlotLimit} → {L.afterSave}: {projectedDoHSlots}/{dohSlotLimit}{#if dohCapacityExceeded} · {L.limitExceeded}{/if}{:else if form.protocol === 'DNS'} · {L.dnsDomainLimit}: {formDomainCount}/{plainDnsDomainLimit}{#if plainDomainExceeded} · {L.limitExceeded}{/if}{/if}</span></label>
          </div>
        </div>

        <footer class="resolver-editor-actions">
          {#if editing && !editing.dynamic && !editing.preset}<button class="action danger resolver-editor-delete" type="button" disabled={saving} onclick={deleteEditedResolver}>{L.remove}</button>{/if}
          <button class="action" type="button" disabled={saving} onclick={closeEditor}>{L.cancel}</button>
          <button class="action primary" type="button" disabled={saving || editorLimitExceeded} onclick={saveEditor}>{saving ? '…' : L.save}</button>
        </footer>
      </section>
    </div>
  {/if}
</div>

<style>
.f10-passive-picks{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,210px),1fr));gap:6px;padding:12px;max-height:210px;overflow:auto}.f10-passive-picks .f10-passive-pick{display:flex!important;gap:8px;align-items:center;justify-content:flex-start;min-width:0;text-align:left;min-height:36px;font-size:12px}.f10-passive-pick[aria-pressed=true]{border-color:var(--rf-accent);background:var(--rf-accent-soft)}.f10-passive-pick span:last-child{min-width:0;overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.f10-passive-mark{width:16px;height:16px;flex:0 0 16px;display:grid;place-items:center;border:1px solid var(--rf-border-strong);border-radius:3px;color:var(--rf-accent)}.f10-passive-hint{display:block;color:var(--rf-muted);padding:8px 12px;font-size:12px}.f10-passive .table-wrap{max-height:300px;overflow:auto}
</style>
