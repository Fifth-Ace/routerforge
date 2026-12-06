<script>
  import {rfUi} from './rf-localization.js';
  let {report}=$props();
  const text=(ru,en)=>rfUi(ru,en);
  const val=v=>v===null||v===undefined?'—':String(v);
</script>
{#if report?.trace_f10}
  {@const t=report.trace_f10}
  <details>
    <summary>{text('Последние наблюдения DNS','Recent DNS observations')} · {t.records}/128</summary>
    <p>{text('Записи журнала, не количество клиентских запросов. Один запрос может породить несколько попыток. Только RAM; окно ограничено последними 128 записями.','Trace records, not client request counts. One request may produce multiple attempts. RAM only; limited to the last 128 records.')}</p>
    <div>{val(t.oldest)} — {val(t.newest)}</div>
    <div class="f10-grid"><span>{text('Неуспешные попытки/записи','Failed attempts/records')}: <b>{t.failed}</b></span><span>{text('Кэш','Cache')}: <b>{t.cache}</b></span><span>{text('Последовательный fallback после ошибки','Serial fallback after failure')}: <b>{t.failure_fallback}</b></span></div>
    {#if t.latest_matching_trace}
      {@const x=t.latest_matching_trace}
      <div class="f10-observation"><strong>{text('Последняя совпавшая запись (не результат симуляции)','Latest matching record (not simulation result)')}</strong><span>{x.time} · {x.name} · TYPE {x.type}</span><span>{x.client||'—'} / {x.device_mac||'—'} · {x.policy_layer||'—'} · {x.rule||'—'}</span><span>{x.assigned||'—'} → {x.used||'—'} · RCODE {x.rcode} · {x.latency_ms} ms</span></div>
    {/if}
    {#each [{title:text('Клиенты (MAC или IP)','Clients (MAC or IP)'),rows:t.clients},{title:text('Домены','Domains'),rows:t.domains},{title:text('Использованные пути / upstream','Used paths / upstreams'),rows:t.upstreams}] as group}
      <details><summary>{group.title} · {text('до 12','up to 12')}</summary>
        <div class="f10-scroll"><table><thead><tr><th>{group.title}</th><th>{text('Записи','Records')}</th><th>{text('Ошибки','Failed')}</th><th>{text('Кэш','Cache')}</th><th>Fallback</th></tr></thead><tbody>{#each group.rows||[] as x}<tr><td>{x.key}</td><td>{x.records}</td><td>{x.failed}</td><td>{x.cache}</td><td>{x.failure_fallback}</td></tr>{/each}</tbody></table></div>
      </details>
    {/each}
  </details>
{/if}
{#if report?.response_f10}
  {@const r=report.response_f10}
  <details>
    <summary>DNSSEC / DNS64 · {text('наблюдения активного обработчика','active handler observations')}</summary>
    <p>{text('Счётчики с запуска текущего runtime. Ответ сформирован обработчиком, доставка клиенту не доказана. AD — наблюдаемый бит, не проверка цепочки. Синтез AAAA не доказывает доступность NAT64.','Counters since the current runtime started. Handler reply is not proof of delivery. AD is an observed bit, not chain validation. AAAA synthesis does not prove NAT64 reachability.')}</p>
    <div class="f10-grid"><span>{text('Обработано','Handled')}: <b>{r.handled}</b></span><span>{text('Ответов / без ответа','Replies / no reply')}: <b>{r.replies} / {r.no_reply}</b></span><span>DO ({text('запрос клиента','client query')}): <b>{r.client_do}</b></span><span>AD ({text('ответ','reply')}): <b>{r.reply_ad}</b></span><span>{text('Ответы AAAA / с AAAA','AAAA replies / with AAAA')}: <b>{r.aaaa_replies} / {r.aaaa_with_answer}</b></span><span>{text('Синтез DNS64','DNS64 synthesis')}: <b>{r.dns64_synthesized}</b></span></div>
  </details>
{/if}
<style>
.f10-grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,140px),1fr));gap:6px;padding:8px 0}.f10-grid span{display:grid;gap:3px;border:1px solid var(--rfds-border);border-radius:var(--rfds-radius-control);padding:8px;color:var(--rfds-muted);font-size:12px}.f10-grid b{font-size:15px;color:var(--rfds-text)}.f10-observation{display:grid;gap:4px;padding:9px;border:1px solid var(--rfds-border);border-radius:var(--rfds-radius-control);overflow-wrap:anywhere}.f10-scroll{max-height:260px;overflow:auto;margin-top:6px}.f10-scroll table{min-width:420px;width:100%;text-align:left;border-collapse:collapse;font-size:12px}.f10-scroll th,.f10-scroll td{padding:6px 8px;border-bottom:1px solid var(--rfds-border)}.f10-scroll th{position:sticky;top:0;background:var(--rfds-surface-2);font-size:11px;color:var(--rfds-muted)}details{border-top:1px solid var(--rfds-border);padding:7px 0}summary{cursor:pointer;font-size:13px;font-weight:600}p{margin:6px 0;color:var(--rfds-muted);font-size:12px;line-height:1.45}
</style>
