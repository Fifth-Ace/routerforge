<script>
  import { rfUi } from './rf-localization.js';
  // A view of the single DNS Lite controller snapshot. No independent polling,
  // global bridge, or capture-phase handlers for the surrounding toolbar.
  let {view = {}} = $props();
  import {visibleLiteLogs,qtypeName,liteLogEndpoint} from './DnsLiteLogModel.js';
  const qtype=qtypeName;
  let rows = $derived(Array.isArray(view.rows) ? view.rows : []);
  let upstreams = $derived(Array.isArray(view.upstreams) ? view.upstreams : []);
  let filter = $derived(String(view.filter || '').trim().toLowerCase());
  let type = $derived(String(view.type || ''));
  let errorsOnly = $derived(Boolean(view.errorsOnly));
  let visible = $derived(visibleLiteLogs(rows,{filter,type,errorsOnly},upstreams));
  const endpoint=(trace,field)=>liteLogEndpoint(trace,field,upstreams);
  const route = t => t.cache ? `${endpoint({...t, cache:false},'assigned')} → ${rfUi('Локальный кэш','Local cache')}` : t.used && t.used !== t.assigned ? `${endpoint(t,'assigned')} → ${endpoint(t,'used')}` : endpoint(t,'assigned');
  const response = t => t.rcode === 5 ? 'REFUSED' : t.rcode === 4 ? 'NOTIMP' : t.rcode === 3 ? 'NXDOMAIN' : t.success ? (t.rcode === 0 ? 'OK' : 'RCODE '+t.rcode) : t.rcode === -1 ? 'TIMEOUT / FAIL' : rfUi('Ошибка (RCODE ',"Error (RCODE")+t.rcode+')';
  const device = t => t.ingress==='keenetic-dns-proxy'
    ? rfUi('DNS-прокси Keenetic · клиент скрыт','Keenetic DNS proxy · client unavailable')
    : t.device_name ? `${t.device_name} · ${t.client || ''}`
    : t.device_mac ? `${t.device_mac} · ${t.client || ''}`
    : rfUi(`Неизвестное устройство · ${t.client || '—'}`,`Unknown device · ${t.client || '—'}`);
  function when(value) {const dt=new Date(value);return Number.isFinite(dt.getTime()) ? dt.toLocaleTimeString('ru-RU',{hour12:false}) : '—';}
</script>
{#if view.error}<p class="muted" role="status">{rfUi("Журнал:","Log:")} {view.error}</p>{/if}
{#if !visible.length}
  <p class="muted">{rfUi("Нет подходящих запросов. Попробуй изменить фильтр.","No matching queries. Try changing the filter.")}</p>
{:else}
  {#each visible as t, index (index)}
    <div class:error={!t.success} class="log-row">
      <span>{when(t.time)}</span>
      <span title={[t.device_mac,t.identity_source,t.identity_reason,t.policy_layer,t.route_reason].filter(Boolean).join(' · ')}>{device(t)}</span>
      <span class="col-domain">{t.name || '—'}</span>
      <span>{qtype(t.type)}</span>
      <span class="col-route" title={t.used ? rfUi('Фактический DNS','Actual DNS')+' · '+endpoint(t,'used') : ''}>{route(t)}{t.failure_fallback ? ' · '+rfUi('Резервный DNS','Fallback DNS') : ''}</span>
      <span class="col-result">{response(t)}</span>
      <span>{String(t.latency_ms ?? 0)} {rfUi("мс","ms")}</span>
    </div>
  {/each}
{/if}
