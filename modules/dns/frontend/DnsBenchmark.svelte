<script>
  import {onDestroy} from 'svelte';
  import {rfUi} from './rf-localization.js';
  export let upstreams=[];
  export let plain=[];
  export let overviewFresh=false;
  export let plainFresh=false;
  let profile='System', selected=[], results=[], busy=false, progress='', error='', cert=null, certBusy=false, controller=null, disposed=false;
  const t=(ru,en)=>rfUi(ru,en);
  const ms=v=>v==null?'—':Number(v).toFixed(1)+' ms';
  $: options=[...(overviewFresh?upstreams:[]).filter(u=>u.port>=1025&&u.profile!=='Unknown'&&u.target!=='unknown'&&['DoT','DoH'].includes(u.protocol)).map(u=>({key:JSON.stringify(['native',u.port,u.profile,u.protocol,u.target,u.sni||'']),label:`${u.profile} · ${u.name} · :${u.port}`,spec:{kind:'native',port:u.port,profile:u.profile,protocol:u.protocol,target:u.target,sni:u.sni||''},native:u})),...(plainFresh?plain:[]).filter(u=>u.port===53&&u.address).map(u=>({key:'plain:'+u.address,label:`DNS · ${u.address}:53`,spec:{kind:'plain',port:53,address:u.address}}))];
  $: profiles=[...new Set(options.map(o=>o.native?.profile||'plain'))];
  $: if(profile!=='all'&&profiles.length&&!profiles.includes(profile))profile='all';
  $: visible=options.filter(o=>profile==='all'||(o.native?.profile||'plain')===profile);
  $: picked=options.filter(o=>selected.includes(o.key)).slice(0,4);
  const count=(r,type)=>r.samples.filter(s=>s.qtype===type&&s.status==='NOERROR').length;
  const failure=(r)=>r.samples.every(s=>s.rcode==='SERVFAIL')?t('Proxy вернул SERVFAIL','Proxy returned SERVFAIL'):r.valid_replies===6?t('Все запросы получили NOERROR','All queries returned NOERROR'):t('Часть запросов завершилась ошибкой','Some queries failed');
  const localTime=v=>v?new Date(v).toLocaleString(): '—';
  function toggle(key,checked){const next=selected.filter(k=>options.some(o=>o.key===k));selected=checked?[...new Set([...next,key])].slice(0,4):next.filter(k=>k!==key);results=[];cert=null;}
  async function post(url,body,header,signal){const response=await fetch(url,{method:'POST',credentials:'same-origin',cache:'no-store',redirect:'error',headers:{'Content-Type':'application/json','Accept':'application/json',...header},body:JSON.stringify(body),signal});if(!response.ok)throw Error('HTTP '+response.status);return response.json();}
  async function run(){if(busy||certBusy||!picked.length)return;busy=true;results=[];error='';cert=null;const c=new AbortController();controller=c;const rows=picked.map(x=>({...x,spec:{...x.spec}}));
    try{for(let i=0;i<rows.length;i++){if(c.signal.aborted)break;const o=rows[i];progress=`${i+1}/${rows.length} · ${o.label}`;const timer=setTimeout(()=>c.abort(),11000);try{const r=await post('/api/modules/dns/benchmark-f10',o.spec,{'X-RouterForge-Action':'dns-control'},c.signal);if(r.changes_applied!==false||!Array.isArray(r.samples)||r.samples.length!==6)throw Error('INVALID_RESPONSE');if(!disposed&&!c.signal.aborted)results=[...results,{key:o.key,label:o.label,result:r,option:o}];}catch(e){if(c.signal.aborted)throw e;if(!disposed)results=[...results,{key:o.key,label:o.label,option:o,error:String(e.message||e)}];}finally{clearTimeout(timer);}}}catch(e){if(!disposed)error=String(e.message||e);}finally{if(!disposed){busy=false;progress='';}if(controller===c)controller=null;}}
  function cancel(){controller?.abort();}
  async function certificate(o){if(busy||certBusy||!o.native)return;certBusy=true;cert=null;error='';const c=new AbortController();controller=c;const timer=setTimeout(()=>c.abort(),12000);
    try{const u=o.native;let host,address,port;if(u.protocol==='DoH'){const url=new URL(u.target);if(url.protocol!=='https:'||url.username||url.password||url.hash)throw Error('INVALID_HTTPS_TARGET');host=url.hostname.toLowerCase();address=host;port=Number(url.port||443);}else{host=String(u.sni||'').toLowerCase();address=String(u.target||'').toLowerCase();if(address.startsWith('[')){const m=/^\[([^\]]+)\](?::(\d+))?$/.exec(address);if(!m)throw Error('INVALID_DOT_TARGET');address=m[1];port=Number(m[2]||853);}else{const m=/^([^:]+):(\d+)$/.exec(address);if(m){address=m[1];port=Number(m[2]);}else port=853;}}if(!host)throw Error('SNI_REQUIRED');const r=await post('/api/platform/dns-tls-preview',{transport:u.protocol.toLowerCase(),host,address,port},{},c.signal);if(r.verified!==true||r.changes_applied!==false||r.host!==host||r.port!==port||!r.certificate)throw Error('INVALID_CERTIFICATE_RESPONSE');if(!disposed&&!c.signal.aborted)cert={label:o.label,...r};}catch(e){if(!disposed)error=String(e.message||e);}finally{clearTimeout(timer);if(!disposed)certBusy=false;if(controller===c)controller=null;}}
  onDestroy(()=>{disposed=true;controller?.abort();});
</script>
<section class="panel f10-workbench">
  <div class="panel-head"><div><strong>{t('DNS Benchmark','DNS benchmark')}</strong><span>example.org · A / AAAA · {t('6 запросов на сервер','6 queries per server')}</span></div><span class="panel-meta">{picked.length}/4</span></div>
  <div class="f10-body">
    <div class="f10-toolbar">
      <label class="f10-profile"><span>{t('Профиль','Profile')}</span><select bind:value={profile} disabled={busy||certBusy}><option value="all">{t('Все профили','All profiles')}</option>{#each profiles as p (p)}<option value={p}>{p==='plain'?t('Обычный DNS','Plain DNS'):p}</option>{/each}</select></label>
      <button class="action primary" type="button" disabled={busy||certBusy||!picked.length} onclick={run}>{busy?t('Сравниваем…','Comparing…'):t('Запустить сравнение','Run comparison')}</button>
      {#if busy||certBusy}<button type="button" class="action" onclick={cancel}>{t('Отмена','Cancel')}</button>{:else}<button type="button" class="action" disabled={!selected.length} onclick={()=>{selected=[];results=[];cert=null;}}>{t('Сбросить выбор','Clear selection')}</button>{/if}
    </div>
    <div class="f10-options" aria-label={t('Доступные DNS','Available DNS')}>
      {#each visible as o (o.key)}
        <button type="button" class="f10-choice" aria-pressed={selected.includes(o.key)} disabled={busy||certBusy||(!selected.includes(o.key)&&picked.length>=4)} onclick={()=>toggle(o.key,!selected.includes(o.key))}>
          <span class="f10-mark" aria-hidden="true">{selected.includes(o.key)?'✓':''}</span><span class="f10-name"><strong>{o.native?.name||o.spec.address}</strong><small>{o.native?`${o.native.profile} · :${o.spec.port}`:o.spec.address}</small></span><span class="pill">{o.native?.protocol||'UDP'}</span>
        </button>
      {:else}<p class="muted">{t('Нет свежих обнаруженных серверов','No fresh discovered resolvers')}</p>{/each}
    </div>
    {#if picked.length}<div class="f10-selected"><span>{t('Выбрано','Selected')}:</span>{#each picked as o (o.key)}<button class="action" type="button" disabled={busy||certBusy} onclick={()=>toggle(o.key,false)}>{o.label} ×</button>{/each}</div>{/if}
    <div role="status" class="f10-status">{progress||error}</div>
    {#if results.length}
      <div class="f10-results">
      {#each results as row (row.key)}
        <article class="f10-result">
          <div class="f10-result-head"><strong>{row.label}</strong>{#if row.result}<span class="state-chip {row.result.valid_replies===6?'good':row.result.valid_replies?'warn':'error'}">{row.result.valid_replies}/6 NOERROR</span>{:else}<span class="state-chip error">{t('Ошибка проверки','Probe error')}</span>{/if}</div>
          {#if row.result}{@const r=row.result}
            <div class="f10-metrics">{#each [['MIN',r.min_ms],['AVG',r.avg_ms],['MAX',r.max_ms]] as m}<div class="detail-item"><span>{m[0]}</span><strong>{ms(m[1])}</strong></div>{/each}</div>
            <div class="f10-result-head"><span class="muted">A · {count(r,'A')}/3 &nbsp; AAAA · {count(r,'AAAA')}/3</span><span class="muted">{failure(r)}</span></div>
            {#if r.route_observation?.policy_mark && !r.route_observation.ipv4_default_observed}<p class="f10-note">{t('В обнаруженных данных профиля нет default IPv4-маршрута. Это подсказка, а не доказанная причина отказа.','No IPv4 default route was observed for this profile. This is a clue, not a proven cause.')}</p>{/if}
            <details><summary>{t('Измерения и маршрут','Samples and route')}</summary>
              <div class="f10-meta"><span>{r.path==='native_loopback_proxy'?t('Локальный DNS proxy','Local DNS proxy'):t('UDP с роутера без mark','Unmarked router UDP')}</span><span>{r.endpoint}</span><span>{localTime(r.started_at)}</span></div>
              {#if r.route_observation}<div class="f10-meta"><span>MARK: {r.route_observation.policy_mark?'0x'+r.route_observation.policy_mark.toString(16):'—'}</span><span>TABLE: {r.route_observation.policy_table||'—'}</span><span>{t('Интерфейс','Interface')}: {r.route_observation.linux_interface||'—'}</span><span>{t('Default IPv4 (обнаружение)','IPv4 default (discovery)')}: {r.route_observation.ipv4_default_observed?t('Да','Yes'):t('Не обнаружен','Not observed')}</span><span>{t('Снимок','Snapshot')}: {localTime(r.route_observation.discovery_at)}</span>{#if r.route_observation.diagnostic_at}<span>{t('Предыдущая диагностика','Previous diagnostic')}: {r.route_observation.diagnostic_status} · {r.route_observation.diagnostic_stage} · {r.route_observation.diagnostic_assessment} · {localTime(r.route_observation.diagnostic_at)}</span>{/if}</div>{/if}
              <div class="f10-table"><table><thead><tr><th>QTYPE</th><th>{t('Статус','Status')}</th><th>RCODE</th><th>ANCOUNT</th><th>RTT</th></tr></thead><tbody>{#each r.samples as s}<tr><td>{s.qtype}</td><td>{s.status}</td><td>{s.rcode||'—'}</td><td>{s.answers}</td><td>{ms(s.rtt_ms)}</td></tr>{/each}</tbody></table></div>
              <small class="muted">{t('RTT только по NOERROR; при 6 образцах p95 равен максимуму. ANCOUNT не доказывает полезность ответа. SERVFAIL от proxy не устанавливает причину ошибки upstream.','RTT uses NOERROR only; with 6 samples p95 equals max. ANCOUNT does not establish useful answers. Proxy SERVFAIL does not establish the upstream cause.')}</small>
            </details>
          {:else}<p class="f10-note">{row.error}</p>{/if}
          {#if row.option.native}<button class="action f10-tls" type="button" disabled={busy||certBusy} onclick={()=>certificate(row.option)}>{t('Проверить TLS-сертификат','Check TLS certificate')}</button>{/if}
        </article>
      {/each}
      </div>
    {:else if picked.some(o=>o.native)}<details><summary>{t('Проверка TLS-сертификатов','TLS certificate checks')}</summary><div class="f10-selected">{#each picked.filter(o=>o.native) as o (o.key)}<button class="action" type="button" disabled={busy||certBusy} onclick={()=>certificate(o)}>{o.label}</button>{/each}</div></details>{/if}
    {#if cert}<article class="f10-result"><div class="f10-result-head"><strong>{cert.label}</strong><span class="state-chip good">CA / hostname</span></div><span>{cert.address} · {cert.host}</span><span>{cert.certificate.subject||'—'} · {cert.certificate.issuer||'—'}</span><span>{t('Действителен до','Expires')}: {localTime(cert.certificate.not_after)}</span><small class="muted">{t('Прямой маршрут Core, не проверка доверия штатного DNS. Настройки не изменены.','Core direct route, not native runtime trust. No settings changed.')}</small></article>{/if}
    <details class="f10-help"><summary>{t('Как выполняется проверка','How probes work')}</summary><p>{t('DoT/DoH: штатный локальный proxy. Обычный DNS: UDP с роутера без policy mark. Кэш не обходится, путь клиента не проверяется. Проверки могут попасть в текущие счётчики DNS.','DoT/DoH: native local proxy. Plain DNS: router UDP without policy mark. Cache is not bypassed and client path is not checked. Probes may enter current counters.')}</p></details>
  </div>
</section>
<style>
.f10-workbench{min-width:0}.f10-body{padding:12px;display:grid;gap:12px;min-width:0}.f10-toolbar,.f10-selected,.f10-result-head,.f10-meta{display:flex;align-items:center;gap:8px;flex-wrap:wrap}.f10-toolbar{align-items:flex-end}.f10-profile{display:grid;gap:4px;min-width:140px;color:var(--rf-muted);font-size:12px}.f10-profile select{min-height:34px;background:var(--rf-surface-2);color:var(--rf-text);border:1px solid var(--rf-border);border-radius:var(--rf-radius-control);padding:5px 9px}.f10-options{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,210px),1fr));gap:6px;max-height:230px;overflow:auto;padding:2px}.f10-choice{display:flex!important;align-items:center;justify-content:flex-start;gap:8px;min-width:0;min-height:44px;text-align:left;background:var(--rf-surface-2);color:var(--rf-text);border:1px solid var(--rf-border);border-radius:var(--rf-radius-control);padding:6px 9px;font:inherit;cursor:pointer}.f10-choice[aria-pressed=true]{border-color:var(--rf-accent);background:var(--rf-accent-soft)}.f10-choice:disabled{opacity:.55;cursor:not-allowed}.f10-choice:focus-visible{outline:2px solid var(--rf-accent);outline-offset:1px}.f10-mark{display:grid;place-items:center;flex:0 0 16px;width:16px;height:16px;border:1px solid var(--rf-border-strong);border-radius:3px;color:var(--rf-accent);font-size:12px}.f10-name{display:grid;gap:2px;min-width:0;flex:1}.f10-name strong,.f10-name small{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.f10-name strong{font-size:13px}.f10-name small,.f10-selected,.f10-meta,.f10-status,.f10-help{font-size:12px;color:var(--rf-muted)}.f10-status:empty{display:none}.f10-results{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,420px),1fr));gap:10px}.f10-result{min-width:0;display:grid;gap:8px;border:1px solid var(--rf-border);border-radius:var(--rf-radius-panel);padding:10px;overflow-wrap:anywhere}.f10-result-head{justify-content:space-between}.f10-result-head strong{font-size:14px}.f10-metrics{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:6px}.f10-metrics .detail-item{padding:7px}.f10-metrics .detail-item strong{font-size:14px;font-variant-numeric:tabular-nums}.f10-table{overflow:auto;max-height:260px;margin:6px 0}.f10-table table{min-width:360px}.f10-meta{gap:4px 12px;padding:5px 0}.f10-note{color:#e6ae3d;font-size:12px;margin:0}.f10-result details,.f10-help{border-top:1px solid var(--rf-border);padding-top:7px}.f10-result summary,.f10-help summary{cursor:pointer;font-size:12px;font-weight:600}.f10-tls{justify-self:start;max-width:100%}.f10-help p{margin:6px 0 0}.f10-result .state-chip{white-space:nowrap}@media(max-width:500px){.f10-metrics{grid-template-columns:repeat(2,minmax(0,1fr))}}
</style>
