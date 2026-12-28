<script>
  import { onMount } from 'svelte';
  import DoctorCertificates from './DoctorCertificates.svelte';
  import QuickDoctor from './QuickDoctor.svelte';
  export let locale = 'ru';
  export let allowed = false;
  export let req;
  export let devices = [];
  export let notifySupported = false;
  const path = '/api/modules/server-manager/network-doctor';
  let tr;
  $: tr = locale === 'en' ? (ru,en)=>en : (ru,en)=>ru;
  let view=null, draft=null, text='', issue='', busy=false, loading=false, mounted=false, controller;
  let selected=null, groupFilter='', editVersion=0;
  let entryKind='https',entryAddress='';
  function appendTarget(){const value=entryAddress.trim();if(!value||parseTargets(text).length>=16)return;const spec=value.includes('://')?value:entryKind+'://'+value;text=[text.trim(),spec].filter(Boolean).join('\n');entryAddress='';}
  $: candidates=(devices||[]).flatMap(d=>(d.connections||[]).filter(c=>c.protocol==='ssh'&&c.adapterId==='ssh-linux').map(c=>({...c,deviceName:d.name,deviceEnabled:d.enabled})));
  $: observers=view?[{connectionId:'local',locationLabel:view.config.localLabel},...view.config.observers]:[];
  $: index=Object.fromEntries((view?.cells||[]).map(c=>[c.targetId+'/'+c.observerId,c.history]));
  $: groups=[...new Set((view?.targets||[]).map(t=>t.group))];
  $: visible=(view?.targets||[]).filter(t=>!groupFilter||t.group===groupFilter);
  $: current=(view?.cells||[]).map(c=>c.history.at(-1)).filter(r=>r?.roundId===view?.roundId);
  $: good=current.filter(r=>r.status==='up').length;
  $: problems=current.filter(r=>r.status==='down'||r.status==='http-error').length;
  $: unavailable=current.filter(r=>r.status==='observer-error'||r.status==='unsupported').length;
  $: differences=(view?.targets||[]).filter(t=>difference(t,view,index));
  $: quickBusy=Boolean(view?.quick&&['queued','running'].includes(view.quick.state));
  $: history=selected?(index[selected.targetId+'/'+selected.observerId]||[]):[];
  $: if(!allowed){view=null;draft=null;selected=null;controller?.abort();}
  async function send(action, extra={},signal){return req(path,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({action,...extra}),signal});}
  async function refresh(){
    if(!allowed||!mounted||loading||busy)return;
    loading=true;const c=new AbortController();controller=c;
    const timeout=setTimeout(()=>c.abort(),8000);
    try{const next=await send('view',{},c.signal);if(mounted&&allowed&&!c.signal.aborted&&!busy){view=next;}}
    catch(e){if(mounted&&allowed&&!busy&&!c.signal.aborted&&e?.name!=='AbortError')issue=e?.message||String(e);}
    finally{clearTimeout(timeout);if(controller===c)controller=null;loading=false;}
  }
  onMount(()=>{mounted=true;void refresh();const timer=setInterval(refresh,3000);return()=>{mounted=false;controller?.abort();clearInterval(timer);};});
  function edit(){if(!view)return;draft=JSON.parse(JSON.stringify(view.config));draft.notify=!!draft.notify;if(!notifySupported)delete draft.notify;text=draft.targets.map(t=>t.group+' | '+t.spec).join('\n');editVersion=view.revision;}
  function hasObserver(id,config){return !!config?.observers.some(o=>o.connectionId===id);}
  function toggleObserver(c,on){
    if(!draft)return;
    const next=draft.observers.filter(o=>o.connectionId!==c.id);
    if(on){if(next.length>=3){issue=tr('Не более трёх удалённых точек.','At most three remote observers.');return;}next.push({connectionId:c.id,locationLabel:c.deviceName});}
    draft={...draft,observers:next};
  }
  function observerName(id){return candidates.find(c=>c.id===id)?.deviceName||id.slice(0,8);}
  function changeLabel(id,value){draft={...draft,observers:draft.observers.map(o=>o.connectionId===id?{...o,locationLabel:value}:o)};}
  function parseTargets(input){return input.split(/\r?\n/).map(x=>x.trim()).filter(Boolean).map(line=>{const i=line.indexOf('|');return {group:i<0?tr('Общие','General'):line.slice(0,i).trim(),spec:(i<0?line:line.slice(i+1)).trim()};});}
  async function action(name,config){
    if(busy||!allowed||!view)return;busy=true;issue='';
    // Do not race a background read against the response to a mutation.
    controller?.abort();
    try{await send(name,{revision:name==='save'?editVersion:view.revision,...(config?{config}:{})});if(!mounted)return;if(name==='save'){draft=null;selected=null;groupFilter='';}view=await send('view');}
    catch(e){if(mounted)issue=e?.message||String(e);}
    finally{busy=false;}
  }
  function save(){const targets=parseTargets(text);if(targets.length>16||draft.observers.length>3){issue=tr('Лимит: 16 целей и 3 удалённые точки.','Limit: 16 targets and 3 remote observers.');return;}void action('save',{...draft,localLabel:draft.localLabel.trim(),targets,observers:draft.observers.map(o=>({...o,locationLabel:o.locationLabel.trim()}))});}
  function latest(t,o,i=index){return (i[t.id+'/'+o.connectionId]||[]).at(-1);}
  function difference(t,v,i){
    if(!v)return '';
    const rows=[{connectionId:'local'},...v.config.observers].map(o=>latest(t,o,i)).filter(x=>x?.roundId===v.roundId);
    if(rows.some(x=>x.status==='up')&&rows.some(x=>x.status==='down'||x.status==='http-error'))return 'status';
    if(t.protocol==='dns'){const sets=rows.filter(x=>x.status==='up').map(x=>[...new Set(x.dnsAnswers||[])].sort().join(','));if(new Set(sets).size>1)return 'dns';}
    return '';
  }
  function label(r){if(!r)return tr('Нет данных','No data');if(r.status==='observer-error')return tr('Точка недоступна','Observer unavailable');if(r.status==='unsupported')return tr('Нет возможности','Unsupported');if(r.httpStatus)return 'HTTP '+r.httpStatus;if(r.status==='up')return tr('Доступно','Reachable');return tr('Не отвечает','Failed');}
  function guidance(r){const m={DNS_FAILED:tr('Проверь DNS и маршрут до резолвера.','Check DNS and the route to the resolver.'),TIMEOUT:tr('Проверь маршрут, VPN и доступность цели.','Check routing, VPN and target reachability.'),TCP_REFUSED:tr('Порт закрыт или служба не запущена.','The port is closed or the service is not running.'),TLS_CERTIFICATE:tr('Проверь сертификат и имя хоста.','Check the certificate and host name.'),TLS_FAILED:tr('Проверь TLS-службу и сетевой маршрут.','Check the TLS service and network route.'),HTTP_STATUS:tr('Проверь HTTP-службу и политику доступа.','Check the HTTP service and its access policy.'),ADDRESS_BLOCKED:tr('Адрес запрещён политикой безопасной проверки.','The address is blocked by the safe probe policy.')};return m[r?.errorCode]||((r?.status&&r.status!=='up')?tr('Проверь устройство, маршрут и службу на целевой стороне.','Check the device, route and service at the target.'): '');}
  function detail(r){if(!r)return '—';const v=r.latencyMs==null?'':r.latencyMs+' ms';return [v,r.errorCode||'',...(r.dnsAnswers||[]),guidance(r)].filter(Boolean).join(' · ')||'—';}
  function date(v){if(!v||String(v).startsWith('0001-'))return '—';const d=new Date(v);return Number.isNaN(d.valueOf())?'—':d.toLocaleString(locale==='ru'?'ru-RU':'en-GB',{dateStyle:'short',timeStyle:'short'});}
</script>

<section class="doctor" data-distributed-doctor>
  <div class="head">
    <div><small class="eyebrow">NETWORK DOCTOR</small><h2>{tr('Распределённая диагностика','Distributed diagnostics')}</h2><p>{tr('Сравнение доступности из роутера и твоих серверов.','Compare reachability from the router and your servers.')}</p></div>
    <div class="actions">{#if allowed&&view}<button class="nt-button" disabled={busy} onclick={edit}>{tr('Цели и точки','Targets & observers')}</button><button class="nt-button primary" disabled={busy||!!draft||view.running||view.queued||quickBusy||!view.targets.length} onclick={()=>action('run')}>{tr('Запустить','Run checks')}</button>{#if view.running||view.queued}<button class="nt-button" disabled={busy} onclick={()=>action('stop')}>{tr('Остановить','Stop')}</button>{/if}{/if}</div>
  </div>
  {#if !allowed}<p class="panel muted">{tr('Нужен доверенный локальный доступ или защищённая сессия администратора.','A trusted LAN connection or secure administrator session is required.')}</p>
  {:else if !view}<div class="panel muted">{issue||tr('Загрузка…','Loading…')}</div>
  {:else}
    {#if Object.prototype.hasOwnProperty.call(view,'quick')}<QuickDoctor {view} {candidates} {busy} {tr} onRun={config=>action('quick',config)} onStop={()=>action('quick-stop')}/>{/if}
    {#if issue||view.configError}<p class="notice" role="alert">{issue||view.configError}</p>{/if}
    {#if draft}
      <div class="panel editor">
        <div class="sectionhead"><h3>{tr('Каталог проверок','Target catalogue')}</h3><span class="muted">{parseTargets(text).length}/16</span></div>
        <div class="formgrid"><label>{tr('Тип','Type')}<select class="rfu-control" bind:value={entryKind}>{#each ['https','http','dns','tcp','tls','icmp'] as kind}<option value={kind}>{kind.toUpperCase()}</option>{/each}</select></label><label>{tr('Адрес','Address')}<input class="rfu-control" bind:value={entryAddress} placeholder="example.org"/></label></div>
        <button class="nt-button" type="button" disabled={!entryAddress.trim()||parseTargets(text).length>=16} onclick={appendTarget}>{tr('Добавить цель','Add target')}</button>
        <label>{tr('Сохранённые цели (одна на строку)','Saved targets (one per line)')}
          <textarea class="rfu-control" rows="7" bind:value={text} placeholder={'Web | https://example.org/health\nDNS | dns://example.org\nTCP | tcp://example.org:443\nTLS | tls://example.org:443\nICMP | icmp://example.org'}></textarea>
        </label>
        <small>{tr('Только свои или разрешённые цели. Поддерживаются DNS, TCP, TLS, HTTP, HTTPS и ICMP. URL без логина, query и fragment. HTTP использует HEAD.','Only your own or authorized targets. DNS, TCP, TLS, HTTP, HTTPS and ICMP. URLs without credentials, query or fragment. HTTP uses HEAD.')}</small>
        <div class="formgrid"><label>{tr('Название локальной точки','Local observer label')}<input class="rfu-control" maxlength="100" bind:value={draft.localLabel}/></label><label>{tr('Интервал (сек.)','Interval (seconds)')}<input class="rfu-control" type="number" min="300" max="86400" step="60" bind:value={draft.intervalSec}/></label></div>
        <label class="check"><input type="checkbox" bind:checked={draft.automatic}/>{tr('Автоматический опрос','Automatic checks')}</label>
        {#if notifySupported}<label class="check"><input type="checkbox" bind:checked={draft.notify}/>{tr('Уведомлять о расхождениях доступности и восстановлении','Notify on reachability differences and recovery')}</label><small>{tr('Доставка использует общие настройки уведомлений. Различия DNS и ошибки SSH не отправляются как аварии.','Delivery uses existing notification settings. DNS differences and SSH errors do not trigger outages.')}</small>{/if}
        <h3>{tr('Удалённые точки','Remote observers')} <small>{draft.observers.length}/3</small></h3>
        <p class="muted">{tr('Используем существующие доверенные SSH-подключения Server Manager. На сервере требуется Python 3; агент и новые порты не нужны.','Existing trusted Server Manager SSH connections are used. Python 3 is required on the server; no agent or new ports.')}</p>
        <div class="observer-list">{#each candidates as c (c.id)}
          <label class="observer"><input type="checkbox" checked={hasObserver(c.id,draft)} disabled={!hasObserver(c.id,draft)&&(!c.enabled||!c.deviceEnabled||c.sshTrust!=='trusted'||c.sshProfile!=='stored'||draft.observers.length>=3)} onchange={e=>toggleObserver(c,e.currentTarget.checked)}/><span><b>{c.deviceName}</b><small>{c.id.slice(0,8)} · {c.sshTrust==='trusted'&&c.sshProfile==='stored'?tr('SSH готов','SSH ready'):tr('Нужен доверенный SSH и профиль','Trusted SSH and profile required')}</small></span></label>
        {:else}<p class="muted">{tr('Сначала добавь SSH-подключение в Server Manager. Локальные проверки уже доступны.','Add an SSH connection in Server Manager. Local checks are already available.')}</p>{/each}</div>
        {#each draft.observers as o (o.connectionId)}<div class="label-row"><label>{observerName(o.connectionId)} · {tr('Метка точки','Location label')}<input class="rfu-control" maxlength="100" value={o.locationLabel} oninput={e=>changeLabel(o.connectionId,e.currentTarget.value)}/></label><button class="nt-button" onclick={()=>toggleObserver({id:o.connectionId},false)}>{tr('Убрать','Remove')}</button></div>{/each}
        <small>{tr('При изменении состава целей/точек текущая история сбрасывается. Опрос не включается сам.','Changing targets/observers resets the current history. Polling is not enabled automatically.')}</small>
        <div class="actions"><button class="nt-button primary" disabled={busy} onclick={save}>{tr('Сохранить','Save')}</button><button class="nt-button" disabled={busy} onclick={()=>draft=null}>{tr('Отмена','Cancel')}</button></div>
      </div>
    {/if}
    <div class="stats">
      <div class="panel stat"><small>{tr('Цели / точки','Targets / observers')}</small><strong>{view.targets.length} / {observers.length}</strong><span>{tr('Последний цикл','Last round')}</span></div>
      <div class="panel stat"><small>{tr('Доступно','Reachable')}</small><strong class="good">{good}</strong><span>{view.total?view.progress+' / '+view.total:'—'}</span></div>
      <div class="panel stat"><small>{tr('Ошибки целей','Target failures')}</small><strong class="bad">{problems}</strong><span>{tr('Ошибки точек','Observer issues')}: {unavailable}</span></div>
      <div class="panel stat"><small>{tr('Расхождения','Differences')}</small><strong class:warn={differences.length>0}>{differences.length}</strong><span>{tr('По результатам текущего цикла','Current round only')}</span></div>
    </div>
    {#if view.running||view.queued}<div class="panel progress" role="status"><div><b>{view.queued?tr('В очереди','Queued'):tr('Проверки выполняются','Checks running')}</b><span>{view.progress}/{view.total}</span></div><progress max={Math.max(1,view.total)} value={view.progress}></progress></div>{/if}
    {#if view.config.automatic}<p class="muted">{view.pollingEnabled?tr('Автоопрос · следующий цикл: ','Automatic · next round: ')+date(view.nextAt):tr('Автоопрос приостановлен общим переключателем мониторинга. Ручной запуск доступен.','Automatic checks paused by the main monitoring switch. Manual checks remain available.')}</p>{/if}
    {#if differences.length}<div class="notice" role="status"><b>{tr('Обнаружены расхождения между точками','Observer differences detected')}</b><p>{tr('Результаты из одной точки не доказывают доступность в другой. Отличающиеся DNS-ответы или сетевой отказ сами по себе не доказывают блокировку.','A successful check in one location does not prove availability elsewhere. DNS differences or network failures do not prove blocking.')}</p></div>{/if}
    <div class="panel matrix">
      <div class="sectionhead"><div><h3>{tr('Цели × точки наблюдения','Targets × observers')}</h3><small>{view.roundId?tr('Цикл: ','Round: ')+date(view.roundId):tr('Проверки ещё не выполнялись','No checks yet')}</small></div>{#if groups.length>1}<select class="rfu-control" bind:value={groupFilter}><option value="">{tr('Все группы','All groups')}</option>{#each groups as g}<option value={g}>{g}</option>{/each}</select>{/if}</div>
      {#if !view.targets.length}<div class="empty"><p>{tr('Добавь цели для сравнения.','Add targets to compare.')}</p><button class="nt-button primary" onclick={edit}>{tr('Добавить цели','Add targets')}</button></div>
      {:else}<div class="table-scroll"><table><thead><tr><th>{tr('Цель','Target')}</th>{#each observers as o}<th>{o.locationLabel}</th>{/each}</tr></thead><tbody>
      {#each visible as t (t.id)}<tr><th scope="row"><span class="protocol">{t.protocol.toUpperCase()}</span><strong>{t.spec}</strong><small>{t.group}{difference(t,view,index)==='status'?' · '+tr('Расхождение','Different status'):difference(t,view,index)==='dns'?' · '+tr('Разные DNS','Different DNS'):''}</small></th>
        {#each observers as o (o.connectionId)}{@const r=latest(t,o,index)}<td><button class="cell" class:old={!!r&&r.roundId!==view.roundId} class:chosen={selected?.targetId===t.id&&selected?.observerId===o.connectionId} onclick={()=>selected={targetId:t.id,observerId:o.connectionId,spec:t.spec,location:o.locationLabel}}><span class="cell-label"><i class:ok={r?.status==='up'} class:fail={r?.status==='down'||r?.status==='http-error'} class:attention={r?.status==='observer-error'||r?.status==='unsupported'}></i>{label(r)}</span><small>{r?.latencyMs!=null?r.latencyMs+' ms':r?.errorCode||'—'}{r&&r.roundId!==view.roundId?' · '+tr('Предыдущий','Previous'):''}</small></button></td>{/each}</tr>{/each}
      </tbody></table></div>{/if}
    </div>
    {#if selected}<div class="panel history"><div class="sectionhead"><div><h3>{selected.location}</h3><small>{selected.spec}</small></div><button class="nt-button" onclick={()=>selected=null}>{tr('Закрыть','Close')}</button></div><p class="muted">{tr('До 20 последних наблюдений с момента запуска службы.','Up to 20 recent observations since service start.')}</p>{#each [...history].reverse() as r}<div class="history-row"><span>{date(r.startedAt)}</span><b class:good={r.status==='up'} class:bad={r.status==='down'||r.status==='http-error'}>{label(r)}</b><small>{detail(r)}</small></div>{:else}<p class="muted">{tr('История пока пуста.','No history yet.')}</p>{/each}</div>{/if}
    <p class="foot muted">{tr('Данные остаются на роутере. Измеряется время проверки на соответствующем узле, без SSH-задержки. История ограничена и хранится в памяти.','Data stays on the router. Probe duration is measured on its observer, excluding SSH overhead. History is bounded and in memory.')}</p>
  {/if}
</section>
{#if allowed&&view}<DoctorCertificates {locale} {req} targets={view.targets||[]}/>{/if}
<style>
 .doctor{display:grid;gap:14px;min-width:0;--d-line:var(--rf-border,#343940);--d-muted:var(--rf-muted,#98a3b2);--d-panel:var(--rf-surface,var(--panel,transparent));--d-good:#42bc88;--d-bad:#f18181;--d-warn:#e6a14b}
 .head,.sectionhead,.actions,.label-row{display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;min-width:0}.head h2{margin:4px 0;font-size:1.55rem}.head p,h3,p{margin:0}.head p,small,.muted{color:var(--d-muted);font-size:.8rem;line-height:1.5}.eyebrow{letter-spacing:.13em;font-weight:650;font-size:.67rem}.actions{justify-content:flex-start}.panel{min-width:0;border:1px solid var(--d-line);border-radius:11px;padding:14px;background:var(--d-panel)}.stats{display:grid;grid-template-columns:repeat(4,minmax(0,1fr));gap:10px}.stat{display:grid;gap:5px}.stat strong{font-size:1.7rem;line-height:1.15;font-variant-numeric:tabular-nums}.stat span,.foot{font-size:.73rem;color:var(--d-muted)}.good{color:var(--d-good)}.bad{color:var(--d-bad)}.warn,.notice{color:var(--d-warn)}.notice{border:1px solid var(--d-line);padding:11px 13px;border-radius:10px;overflow-wrap:anywhere;font-size:.83rem}.notice p{margin-top:5px;color:var(--d-muted)}.progress>div{display:flex;justify-content:space-between;font-size:.83rem;margin-bottom:8px}.progress progress{width:100%;height:8px;accent-color:var(--rf-accent,#5bb4df)}
 .editor{display:grid;gap:12px}.editor label:not(.check):not(.observer){display:grid;gap:5px;font-size:.85rem;min-width:0}.editor textarea{width:100%;resize:vertical;font:inherit;line-height:1.5}.formgrid{display:grid;grid-template-columns:1fr 1fr;gap:12px}.check{display:flex;align-items:center;gap:8px}.observer-list{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,230px),1fr));gap:8px}.observer{display:flex;align-items:center;gap:8px;border:1px solid var(--d-line);border-radius:8px;padding:9px;min-width:0}.observer span{display:grid;min-width:0;overflow-wrap:anywhere}.observer small{font-size:.72rem}.label-row label{flex:1}.matrix{display:grid;gap:12px}.sectionhead h3{font-size:1.02rem}.sectionhead select{max-width:230px}.table-scroll{overflow:auto;min-width:0}table{width:100%;border-collapse:collapse;min-width:360px;text-align:left}th,td{border-bottom:1px solid var(--d-line);padding:8px;vertical-align:middle}thead th{font-size:.8rem;color:var(--d-muted);text-align:left}tbody th{width:30%;font-weight:500;min-width:185px;max-width:340px;overflow-wrap:anywhere}tbody th strong{display:block;font-size:.8rem;margin:4px 0}tbody th small{display:block}.protocol{font-size:.65rem;letter-spacing:.06em;color:var(--d-muted)}td{min-width:135px}.cell{display:grid;gap:4px;text-align:left;width:100%;border:1px solid transparent;border-radius:7px;background:transparent;color:inherit;padding:8px;cursor:pointer;overflow-wrap:anywhere;font:inherit;font-size:.8rem}.cell:hover,.cell.chosen{border-color:var(--d-line);background:var(--rf-hover,rgba(127,127,127,.06))}.cell.old{opacity:.65}.cell-label{display:flex;align-items:center;gap:6px;line-height:1.35}.cell i{width:7px;height:7px;border-radius:100%;background:#8993a1;flex:none}.cell i.ok{background:var(--d-good)}.cell i.fail{background:var(--d-bad)}.cell i.attention{background:var(--d-warn)}.cell small{font-size:.7rem;overflow-wrap:anywhere}.history{display:grid;gap:8px}.history-row{display:grid;grid-template-columns:minmax(115px,.7fr) minmax(100px,.7fr) minmax(0,1.5fr);gap:10px;border-top:1px solid var(--d-line);padding:9px 0 0;font-size:.8rem;overflow-wrap:anywhere}.history-row small{color:inherit}.empty{display:grid;gap:10px;justify-items:start;padding:14px 0}
 @media(max-width:800px){.stats{grid-template-columns:repeat(2,minmax(0,1fr))}.head{align-items:flex-start}}@media(max-width:480px){.formgrid,.history-row{grid-template-columns:1fr}.panel{padding:10px}.stat strong{font-size:1.4rem}}
 .rfu-control{font:inherit;color:var(--rf-text);background:var(--rf-surface-2);border:1px solid var(--rf-border);border-radius:6px;padding:8px;min-width:0}.doctor th,.doctor td{white-space:normal}.doctor .head h2{font-size:1.25rem}
</style>
