<script>
  import { chooseEvidence } from '$lib/server-dashboard.js';
  export let connection;
  export let result = null;
  export let automatic = null;
  export let locale = 'ru';
  export let disabled = false;
  export let checking = false;
  export let run;
  export let deviceEnabled = true;
  export let sessionState = 'closed';
  export let now=Date.now(), freshUntil=null, polling=true, readFailed=false;
  let tr;
  $: tr = locale === 'en' ? (ru,en)=>en : (ru,en)=>ru;
  $: ssh = connection.protocol==='ssh';
  $: enabled = deviceEnabled && connection.enabled;
  $: evidence=chooseEvidence(result,automatic,now,freshUntil,polling,readFailed);
  $: recent=evidence?.row;
  $: reach=evidence?.fresh?(ssh?recent?.tcp:recent?.status):null;
  $: reachState = !enabled?'disabled':reach==='ok'||reach==='up'?'good':reach==='failed'||reach==='down'?'bad':reach?'warn':'neutral';
  $: reachText = !enabled?tr('Отключено','Disabled'):reach==='ok'||reach==='up'?tr('Доступен','Reachable'):reach==='failed'||reach==='down'?tr('Недоступен','Unreachable'):reach&&reach!=='unknown'?tr('Требует внимания','Needs attention'):tr('Не проверено','Not checked');
  $: trust = result?.trust || connection.sshTrust;
  $: credentials = result?.credentials || connection.sshProfile;
  $: authentication = evidence?.manual&&evidence.fresh?result?.authentication:undefined;
  $: trustText = ({trusted:tr('Подтверждено','Trusted'),match:tr('Ключ совпадает','Key matches'),untrusted:tr('Не подтверждено','Not trusted'),changed:tr('Ключ изменился','Key changed'),'binding-changed':tr('Привязка изменена','Binding changed'),error:tr('Хранилище недоступно','Store unavailable')})[trust]||tr('Не проверено','Not checked');
  $: credText = ({stored:tr('Сохранены','Stored'),missing:tr('Не настроены','Not configured'),'binding-changed':tr('Привязка изменена','Binding changed'),error:tr('Хранилище недоступно','Store unavailable')})[credentials]||tr('Не проверено','Not checked');
  $: authText = ({ok:tr('Вход успешен','Login successful'),failed:tr('Вход не удался','Login failed'),'not-required':tr('Сервер не запросил данные','Server did not request credentials')})[authentication]||tr('Не проверена','Not checked');
  function errorText(code){return ({RESOLVE_OR_ADDRESS_BLOCKED:tr('Не удалось разрешить адрес или адрес запрещён','Resolution failed or address blocked'),TCP_FAILED:tr('Не удалось подключиться к порту','TCP connection failed'),SSH_TRUST_REQUIRED:tr('Подтвердите ключ сервера','Trust the server key'),SSH_HOST_KEY_CHANGED:tr('Ключ сервера изменился; вход заблокирован','Host key changed; login blocked'),SSH_CREDENTIAL_REQUIRED:tr('Настройте учётные данные','Configure credentials'),SSH_PRIVATE_KEY_INVALID:tr('Не удалось прочитать приватный ключ или passphrase','Private key or passphrase invalid'),SSH_AUTH_OR_HANDSHAKE_FAILED:tr('Сервер отклонил вход или прервал SSH-обмен','Login rejected or SSH exchange interrupted'),SSH_HANDSHAKE_FAILED:tr('Ошибка SSH-обмена','SSH handshake failed'),SSH_WORKER_TIMEOUT_OR_FAILED:tr('Таймаут или ошибка SSH worker','SSH worker timeout or failure'),SSH_TIMEOUT:tr('Таймаут SSH','SSH timeout'),RFS_CREDENTIAL_REQUIRED:tr('Требуется RFS-токен','RFS token required'),HTTP_OR_TLS_FAILED:tr('Ошибка HTTP или TLS','HTTP or TLS failed'),RFS_TCP_UNAVAILABLE:tr('HTTPS-порт не отвечает. Включите внешний HTTPS API в RFS.','HTTPS port unavailable. Enable external HTTPS API in RFS.'),RFS_CONNECTION_TIMEOUT:tr('Таймаут подключения. Проверьте сеть и входящий порт.','Connection timed out. Check network and inbound port.'),RFS_TLS_UNTRUSTED:tr('Недоверенный TLS-сертификат','Untrusted TLS certificate'),RFS_TLS_NAME_MISMATCH:tr('Адрес не совпадает с сертификатом','Address does not match certificate'),RFS_TLS_CERTIFICATE_INVALID:tr('Сертификат недействителен или просрочен','Certificate invalid or expired'),RFS_TLS_NOT_HTTPS:tr('Порт не поддерживает HTTPS','Port does not speak HTTPS'),RFS_AUTH_FAILED:tr('Сервер отклонил токен','Server rejected the token'),MANUAL_CHECK_BUSY:tr('Другая проверка уже выполняется','Another check is running'),CONNECTION_DISABLED_OR_UNSUPPORTED:tr('Подключение отключено или не поддерживается','Connection disabled or unsupported')})[code]||code;}
</script>
<div class="rf-check-summary" aria-live="polite">
  <div class="rf-check-top"><span class={'rf-state '+reachState}><span aria-hidden="true">●</span> {ssh?tr('TCP','TCP'):tr('Доступность','Availability')}: {reachText}</span>{#if recent}<small>{#if Number.isFinite(recent.latencyMs)}{recent.latencyMs} ms · {/if}{new Date(recent.at).toLocaleTimeString(locale==='ru'?'ru-RU':'en-GB')} · {recent?.source==='terminal'?tr('SSH-сеанс','SSH session'):recent?.source==='sftp'?'SFTP':evidence?.manual?tr('Вручную','Manual'):tr('Мониторинг','Polling')}{#if !evidence?.fresh} · {tr('Устарело','Stale')}{/if}</small>{/if}</div>
  {#if ssh}<div class="rf-check-grid">
    <span class={'rf-state '+(result?.resolution==='ok'?'good':result?.resolution==='failed'?'bad':'neutral')}><span aria-hidden="true">●</span> DNS: {result?.resolution==='ok'?tr('Готово','Resolved'):result?.resolution==='failed'?tr('Ошибка','Failed'):tr('Не проверено','Not checked')}</span>
    <span class={'rf-state '+(['match','trusted'].includes(trust)?'good':trust?'warn':'neutral')}><span aria-hidden="true">●</span> {tr('Доверие','Trust')}: {trustText}</span>
    <span class={'rf-state '+(credentials==='stored'?'good':credentials?'warn':'neutral')}><span aria-hidden="true">●</span> {tr('Учётные данные','Credentials')}: {credText}</span>
    <span class={'rf-state '+(authentication==='ok'?'good':authentication==='failed'?'bad':'neutral')}><span aria-hidden="true">●</span> {tr('Авторизация','Authentication')}: {authText}</span>
    <span class={'rf-state '+(sessionState==='connected'?'good':sessionState==='error'?'bad':['connecting','loading'].includes(sessionState)?'warn':'neutral')}><span aria-hidden="true">●</span> {sessionState==='connected'?tr('Сессия: подключено','Session: connected'):['connecting','loading'].includes(sessionState)?tr('Сессия: подключение…','Session: connecting…'):sessionState==='error'?tr('Сессия: ошибка','Session: failed'):tr('Сессия: не подключено','Session: not connected')}</span>
  </div>{/if}
  {#if connection.adapterId==='rfs-api'&&evidence?.fresh&&recent?.status==='up'}<small class="good">{tr('RFS API ответил','RFS API responded')}</small>{/if}
  {#if recent?.error}<small class="warn" role="status">{errorText(recent.error)}</small>{/if}
  {#if recent?.httpStatus}<small>HTTP {recent.httpStatus}</small>{/if}
  <button class="button" type="button" disabled={disabled||checking||!enabled} onclick={run}>{checking?tr('Проверка…','Checking…'):tr('Проверить подключение','Check connection')}</button>
</div>
<style>
.rf-check-summary{display:grid;gap:8px;min-width:0;width:100%;padding:3px 0}.rf-check-top{display:flex;flex-wrap:wrap;justify-content:space-between;align-items:center;gap:6px 12px}.rf-check-top>.rf-state{font-size:.9rem;font-weight:650}.rf-check-grid{display:flex;flex-wrap:wrap;gap:5px 7px;align-items:center}.rf-check-grid>.rf-state{border:1px solid var(--rf-border,#343940);border-radius:6px;padding:4px 7px;background:var(--rf-bg,transparent)}.rf-state{font-size:.78rem;overflow-wrap:anywhere}.good{color:#42bc88}.bad{color:#e56b67}.warn{color:#e6a14b}.neutral,.disabled{color:#9099a5}.rf-check-summary button{justify-self:start}.rf-check-summary button:disabled{opacity:.55;cursor:not-allowed}
</style>
