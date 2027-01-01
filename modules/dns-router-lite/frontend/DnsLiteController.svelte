<script>
  import { rfUi } from './rf-localization.js';
  import {onMount, setContext} from 'svelte';
  import {startDnsLiteController} from './DnsLiteControllerLogic.js';
  import DnsLiteCards from './DnsLiteCards.svelte';
  import DnsLiteShellState from './DnsLiteShellState.svelte';
  import {startDnsLiteShellBridge} from './DnsLiteShellBridge.js';
  import DnsLiteDomainEditor from './DnsLiteDomainEditor.svelte';
  import DnsLiteLog from './DnsLiteLog.svelte';
  import DnsLiteStatus from './DnsLiteStatus.svelte';
  import DnsLiteControls from './DnsLiteControls.svelte';
  import DnsLiteFeedback from './DnsLiteFeedback.svelte';
  import {createLiteSettingsFields} from './DnsLiteSettingsModel.js';
  import DnsModeStatus from './DnsModeStatus.svelte';
  import DnsRuleWorkspace from './DnsRuleWorkspace.svelte';
  import DnsNavigation from './DnsNavigation.svelte';
  import DnsSettings from './DnsSettings.svelte';
  // Svelte owns domain editor presentation; the controller retains only a
  // private, in-memory draft until the user explicitly saves and applies.
  const state = $state({config:{schema_version:1,upstreams:[],rules:[]},revision:'',dirty:false,busy:false,editing:null,editingList:'__legacy__',editingDNSId:null,editorBase:null,checked:null,status:null,logs:[],frozenLogs:[],logPaused:false,health:[],page:'dns',lastLogError:''});
  const ui = $state({
    cardsView:[], defaultSelection:'', cardHealth:{},
    editorView:{opened:false,generation:0}, modeView:'basic', statusView:null,
    logView:{rows:[],upstreams:[],paused:false,updated:'',error:'',filter:'',type:'',errorsOnly:false},
    logCriteria:{filter:'',type:'',errorsOnly:false},
    dnsForm:{opened:false,title:rfUi('Добавить DNS',"Add DNS"),button:rfUi('Добавить DNS',"Add DNS"),protocol:'doh',address:'',http3Mode:'off',bootstrapIPs:'',pin:false,
      ready:false,checks:{},error:'',certificateInfo:rfUi('Проверка ещё не выполнялась.',"No test has been run yet."),certificateText:'',certificateVisible:false},

    initialized:false, p21Rows:{devices:[],groups:[],rules:[]}, p21Section:'devices',
    p21Model:{rows:{devices:[],groups:[],rules:[]},targets:[],groups:[],inventory:[],cache:'',discoveryStatus:''},
    p21Selection:null, p21SelectionSeq:0, p21Route:null, p21ProbeMAC:'',
    controlView:{serviceActive:false,gateActive:false,recovery:false,gateWanted:false,gateEnableDisabled:true,gateDisableDisabled:true,preflightDisabled:true,
      stopDisabled:true,connectDisabled:true,disconnectDisabled:true,
      preflightLabel:rfUi('Проверить готовность',"Check readiness")}
  });
  // Reactive, read-only presentation. API/CAS/Gate operations stay in the
  // controller; status fields no longer depend on imperative DOM writes.
  let presentation = $state({
    serviceBadge:rfUi('Проверяем…',"Checking…"),serviceTone:'',healthUpdated:rfUi('Нет измерений',"No measurements"),
    healthGate:'—',healthServers:'—',healthRequests:'—',healthP95:'—',
    nativeDNSHealth:rfUi('Проверяем модуль DNS…',"Checking DNS module…"),gateBadge:rfUi('Выключен',"Disabled"),gateTone:'',gatePanelState:'stock',
    listenerSummary:'—',connectionSummary:rfUi('Для LAN-режима отдельное тестовое устройство не требуется.',"LAN mode does not require a separate test device."),
    gateAdvice:rfUi('Системный DNS выключен. Сейчас запросы обрабатывает Keenetic.',"System DNS disabled. Keenetic is currently handling requests."),
    runStatus:rfUi('Состояние DNS-сервиса загружается…',"Loading DNS service status…"),routeAdvice:rfUi('Проверяем, доходят ли запросы до DNS Router…',"Checking whether queries reach DNS Router…"),
    routeTone:'',clientState:rfUi('Не подключён',"Not connected"),liveBadge:'LIVE · ожидание',liveTone:'',
    logUpdated:rfUi('Ждём запросов',"Waiting for requests"),metricRequests:0,metricCache:0,metricErrors:0,metricRunning:'—',
    logCounter:0,logVisible:'0 / 0', feedbackText:rfUi('Загружаем настройки…',"Loading settings…"),feedbackTone:''
  });
  const settingsFields = $state(createLiteSettingsFields());
  const settingsHooks = {fields:settingsFields, change:() => {}, render:() => {}};
  const discoveryHooks = {render:()=>{}, refresh:()=>Promise.resolve(), snapshot:()=>null};
  const navigationHooks = {navigate:()=>{}};
  setContext('routerforge:dns-lite-settings',settingsHooks);
  setContext('routerforge:dns-lite-discovery',discoveryHooks);
  setContext('routerforge:dns-lite-navigation',navigationHooks);
  function portal(node, id) {
    const target = document.getElementById(id);
    if (!target) throw Error('DNS_LITE_PORTAL_TARGET_MISSING: '+id);
    target.replaceChildren(node);
    // P37: tell the shipped shell that its Svelte-owned mode buttons are live.
    // Without this class, CSS hides the functional buttons and exposes the
    // disconnected legacy <select> instead.
    const modeHost = id === 'rf-dns-lite-svelte-mode' ? document.getElementById('dnsLiteApp') : null;
    if (modeHost) modeHost.classList.add('p22-ready');
    return {destroy(){
      if (modeHost) modeHost.classList.remove('p22-ready');
      if (node.parentNode===target) node.remove();
    }};
  }
  function cardAction(name,id,value) {controller.commands.card?.(name,id,value);}
  function editorAction(name,value) {return controller.commands.editor?.(name,value);}
  function modeAction(mode) {controller.commands.mode?.(mode);}
  function statusAction() {controller.commands.refresh?.();}
  function p21RowAction(kind, action, key) {controller.commands.p21Row?.(kind,action,key);}
  function p21FormAction(kind, payload) {controller.commands.p21Form?.(kind,payload);}
  function p21Navigate(which) {controller.commands.p21Navigate?.(which);}
  function controlAction(which, payload) {return controller.commands.control?.(which, payload);}
  const controller = {commands:{}};
  onMount(() => {
    const shellBridge=startDnsLiteShellBridge();
    try {
      const stop=startDnsLiteController({state,ui,presentation,settingsHooks,discoveryHooks,navigationHooks,controller,reportHeight:shellBridge.reportHeight});
      // Polling lifetime belongs to this Svelte root and ends before controller disposal.
      const tick=kind=>{if(!document.hidden)controller.poll?.[kind]?.();};
      const timers=[
        setInterval(()=>tick('health'),60000),
        setInterval(()=>tick('logs'),2000),
        setInterval(()=>tick('overviewLogs'),15000),
        setInterval(()=>tick('status'),15000)
      ];
      return () => {for(const timer of timers)clearInterval(timer);stop();shellBridge.dispose();};
    } catch(error) {shellBridge.dispose();throw error;}
  });
</script>

<DnsLiteControls onAction={controlAction} chosen={state.editing||''} page={state.page} logView={ui.logView} logCounter={presentation.logCounter} logVisible={presentation.logVisible} form={ui.dnsForm} cards={ui.cardsView} defaultValue={ui.defaultSelection} busy={state.busy} controls={ui.controlView} dirty={state.dirty}/>
<DnsLiteShellState page={state.page} editing={state.editing} config={state.config} mode={ui.modeView} active={Boolean(state.status?.device_policies_active)}/>
<DnsLiteFeedback text={presentation.feedbackText} tone={presentation.feedbackTone}/>
<DnsLiteStatus view={presentation}/>
<div use:portal={'rf-dns-lite-svelte-mode'} style="display:contents">
  <DnsModeStatus mode={ui.modeView} status={ui.statusView} busy={state.busy} onMode={modeAction} onRefresh={statusAction}/>
</div>
<div use:portal={'dnsCards'} style="display:contents">
  <DnsLiteCards cards={ui.cardsView} selected={state.editing||''} health={ui.cardHealth} onAction={cardAction}/>
</div>
<div use:portal={'rf-dns-lite-svelte-editor'} style="display:contents">
  <DnsLiteDomainEditor snapshot={ui.editorView} onAction={editorAction}/>
</div>
<div use:portal={'rf-dns-lite-svelte-log'} style="display:contents">
  <DnsLiteLog view={ui.logView}/>
</div>
{#if ui.initialized}
  <DnsNavigation mode={ui.modeView} page={state.page} section={ui.p21Section} busy={state.busy} onNavigate={p21Navigate}/>
  <DnsRuleWorkspace model={ui.p21Model} section={ui.p21Section} busy={state.busy} selection={ui.p21Selection} route={ui.p21Route} probeMac={ui.p21ProbeMAC} onAction={p21FormAction} onRowAction={p21RowAction}/>
  <DnsSettings/>
{/if}
