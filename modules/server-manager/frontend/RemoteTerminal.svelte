<script>
  import { onMount, onDestroy } from 'svelte';
  import '@xterm/xterm/css/xterm.css';
  export let connectionId;
  export let native=false;
  export let locale = 'ru';
  export let allowed = false;
  export let req;
  export let generation;
  export let change = (state) => {};
  export let close;
  let tr;
  $: tr = locale === 'en' ? (ru,en)=>en : (ru,en)=>ru;
  let host, term, fit, observer, ws, ctl, resizeTimer, connectTimer;
  let state='loading', problem='', loaded=false, expanded=false, disposed=false;
  let dimensions='80×24', pendingBytes=0, serial=0;
  const encoder = new TextEncoder();
  const allowedCodes = new Set(['SSH_CREDENTIAL_REQUIRED','SSH_TRUST_REQUIRED','SSH_PRIVATE_KEY_INVALID','SSH_HOST_KEY_CHANGED','SSH_AUTH_OR_HANDSHAKE_FAILED','SSH_SESSION_FAILED','SSH_PTY_OR_SHELL_FAILED','RESOLVE_OR_ADDRESS_BLOCKED','TCP_FAILED','CATALOG_CHANGED','TERMINAL_TIMEOUT','TERMINAL_TRANSPORT_FAILED','TERMINAL_BACKPRESSURE','TERMINAL_LOAD_FAILED','RFS_FULL_ACCESS_DISABLED','RFS_MANAGEMENT_AUTH_FAILED','RFS_MANAGEMENT_UPDATE_REQUIRED','RFS_NATIVE_UNAVAILABLE','RFS_NATIVE_TLS_FAILED','RFS_NATIVE_BUSY','RFS_NATIVE_SESSION_FAILED']);
  function token(name,fallback){return getComputedStyle(document.documentElement).getPropertyValue(name).trim()||fallback;}
  function setState(next,code=''){state=next;problem=code;change(next);if(term)term.options.disableStdin=next!=='connected';}
  $: status = ({loading:tr('Загрузка терминала…','Loading terminal…'),connecting:tr('Подключение…','Connecting…'),connected:tr('Подключено','Connected'),closed:tr('Не подключено','Disconnected'),error:tr('Ошибка подключения','Connection failed')})[state];
  $: errorText = ({RFS_FULL_ACCESS_DISABLED:tr('На сервере не включён полный доступ RFS. В меню RFS включите полный доступ.','RFS full access is disabled. Enable full access in the RFS menu.'),RFS_MANAGEMENT_AUTH_FAILED:tr('Управляющий токен отклонён.','Management token rejected.'),RFS_MANAGEMENT_UPDATE_REQUIRED:tr('Обновите RouterForge Server.','Update RouterForge Server.'),RFS_NATIVE_UNAVAILABLE:tr('API терминала недоступен. Проверьте RFS и WebSocket в HTTPS-прокси.','Terminal API unavailable. Check RFS and HTTPS proxy WebSocket support.'),RFS_NATIVE_TLS_FAILED:tr('Не удалось проверить TLS сервера.','Server TLS verification failed.'),RFS_NATIVE_BUSY:tr('Сервер занят. Закройте неиспользуемый инструмент.','Server busy. Close an unused tool.'),RFS_NATIVE_SESSION_FAILED:tr('Сервер завершил сеанс.','Server ended the session.'),SSH_CREDENTIAL_REQUIRED:tr('Не сохранены учётные данные.','Credentials are missing.'),SSH_TRUST_REQUIRED:tr('Не подтверждён ключ сервера.','Host key is not trusted.'),SSH_PRIVATE_KEY_INVALID:tr('Не удалось прочитать приватный ключ.','Private key is invalid.'),SSH_HOST_KEY_CHANGED:tr('Ключ сервера изменился. Вход заблокирован.','Host key changed. Login blocked.'),SSH_AUTH_OR_HANDSHAKE_FAILED:tr('Сервер отклонил вход или прервал SSH-обмен.','Login rejected or SSH exchange interrupted.'),SSH_SESSION_FAILED:tr('Сервер не открыл SSH-сессию.','Server did not open an SSH session.'),SSH_PTY_OR_SHELL_FAILED:tr('Сервер не разрешил PTY или оболочку.','Server refused PTY or shell.'),RESOLVE_OR_ADDRESS_BLOCKED:tr('Адрес недоступен или запрещён.','Address unavailable or blocked.'),TCP_FAILED:tr('Не удалось подключиться к порту.','TCP connection failed.'),CATALOG_CHANGED:tr('Каталог изменился. Обновите страницу.','Catalogue changed. Refresh the page.'),TERMINAL_TIMEOUT:tr('Истекло время подключения.','Connection timed out.'),TERMINAL_TRANSPORT_FAILED:tr('Сессия не открылась. Проверьте доступ, профиль и WebSocket.','Session did not open. Check access, profile and WebSocket.'),TERMINAL_BACKPRESSURE:tr('Слишком большой поток данных. Сессия закрыта.','Data flow exceeded the limit. Session closed.'),TERMINAL_LOAD_FAILED:tr('Не удалось загрузить терминал.','Terminal failed to load.')})[problem]||'';
  function stop(next='closed',code=''){
    ++serial;clearTimeout(connectTimer);clearTimeout(resizeTimer);ctl?.abort();ctl=null;
    const old=ws;ws=null;pendingBytes=0;
    if(old&&old.readyState<WebSocket.CLOSING)old.close(1000,'terminal closed');
    setState(next,code);
  }
  $: if(!allowed && (state==='connected'||state==='connecting'))stop();
  function fitTerminal(){
    if(!term||!fit||!host||host.clientWidth===0||host.clientHeight===0)return;
    try{const size=fit.proposeDimensions();if(size){const cols=Math.max(2,Math.min(300,size.cols)),rows=Math.max(2,Math.min(150,size.rows));if(Number.isFinite(cols)&&Number.isFinite(rows)&&(term.cols!==cols||term.rows!==rows))term.resize(cols,rows);}}catch{}
    dimensions=`${term.cols}×${term.rows}`;
    clearTimeout(resizeTimer);resizeTimer=setTimeout(()=>{if(state==='connected'&&ws?.readyState===WebSocket.OPEN){try{ws.send(JSON.stringify({type:'resize',cols:term.cols,rows:term.rows}));}catch{stop('error','TERMINAL_TRANSPORT_FAILED');}}},80);
  }
  function send(data){
    if(state!=='connected'||!ws||ws.readyState!==WebSocket.OPEN)return;
    if(data.length>1048576||ws.bufferedAmount+data.length>1048576){stop('error','TERMINAL_BACKPRESSURE');return;}
    try{for(let i=0;i<data.length;i+=16384)ws.send(data.subarray(i,i+16384));}catch{stop('error','TERMINAL_TRANSPORT_FAILED');}
  }
  async function connect(){
    if(disposed||!allowed||!loaded||state==='connecting'||state==='connected')return;
    const ticket=++serial;
    const c=new AbortController();ctl=c;setState('connecting');term.reset();fitTerminal();
    connectTimer=setTimeout(()=>{if(ticket===serial)stop('error','TERMINAL_TIMEOUT');},22000);
    try{
      const cat=await req('/api/platform/foundation/catalog',{signal:c.signal});
      if(ticket!==serial||disposed||!allowed)return;
      if(cat.current.generation!==undefined&&cat.current.generation!==generation)throw Error('CATALOG_CHANGED');
      const params=new URLSearchParams({connectionId,etag:cat.current.etag,cols:String(term.cols),rows:String(term.rows)});
      const scheme=window.location.protocol==='https:'?'wss:':'ws:';
      const current=new WebSocket(`${scheme}//${window.location.host}/api/modules/server-manager/${native?'management-terminal':'terminal'}/ws?${params}`);ws=current;current.binaryType='arraybuffer';
      current.onmessage=({data})=>{
        if(ws!==current||ticket!==serial)return;
        if(typeof data==='string'){
          let msg;try{msg=JSON.parse(data);}catch{stop('error','TERMINAL_TRANSPORT_FAILED');return;}
          if(msg.state==='connected'&&state==='connecting'&&msg.error===''){clearTimeout(connectTimer);setState('connected');fitTerminal();term.focus();}
          else if(msg.state==='error'){stop('error',allowedCodes.has(msg.error)?msg.error:'TERMINAL_TRANSPORT_FAILED');}
          else if(msg.state==='closed'){stop();}
          else{stop('error','TERMINAL_TRANSPORT_FAILED');}
        }else if(data instanceof ArrayBuffer&&state==='connected'){
          if(pendingBytes+data.byteLength>2097152){stop('error','TERMINAL_BACKPRESSURE');return;}
          pendingBytes+=data.byteLength;term.write(new Uint8Array(data),()=>{if(ticket===serial)pendingBytes=Math.max(0,pendingBytes-data.byteLength);});
        }else{stop('error','TERMINAL_TRANSPORT_FAILED');}
      };
      current.onerror=()=>{if(ws===current)stop('error','TERMINAL_TRANSPORT_FAILED');};
      current.onclose=()=>{if(ws===current){if(state==='connecting')stop('error','TERMINAL_TRANSPORT_FAILED');else stop();}};
    }catch(e){if(ticket===serial)stop('error',e?.message==='CATALOG_CHANGED'?'CATALOG_CHANGED':'TERMINAL_TRANSPORT_FAILED');}
  }
  async function init(){
    try{
      const [{Terminal},{FitAddon}]=await Promise.all([import('@xterm/xterm'),import('@xterm/addon-fit')]);
      if(disposed)return;
      term=new Terminal({allowProposedApi:false,disableStdin:true,cursorBlink:true,convertEol:false,fontFamily:'"Roboto Mono", Consolas, monospace',fontSize:13,scrollback:2000,theme:{background:token('--rf-bg','#0b0d10'),foreground:token('--rf-text','#f5f7fa'),cursor:token('--rf-accent','#42bc88')}});
      fit=new FitAddon();term.loadAddon(fit);term.open(host);
      // Do not accept clipboard-setting OSC 52 from a remote host.
      term.parser.registerOscHandler(52,()=>true);
      term.onData(data=>send(encoder.encode(data)));
      term.onBinary(data=>send(Uint8Array.from(data,c=>c.charCodeAt(0)&255)));
      observer=new ResizeObserver(fitTerminal);observer.observe(host);fitTerminal();
      loaded=true;setState('closed');if(allowed)void connect();
    }catch{if(!disposed)stop('error','TERMINAL_LOAD_FAILED');}
  }
  const pageHide=()=>stop();
  onMount(()=>{window.addEventListener('pagehide',pageHide);void init();});
  onDestroy(()=>{disposed=true;if(typeof window!=='undefined')window.removeEventListener('pagehide',pageHide);stop();observer?.disconnect();term?.dispose();});
</script>
<section class="rf-remote-terminal" class:expanded aria-label={native?tr('Нативный терминал RFS','Native RFS terminal'):tr('Удалённый SSH-терминал','Remote SSH terminal')}>
  <header><div class="terminal-head"><strong>{native?'RFS API':'SSH'} · {tr('Терминал','Terminal')}</strong><span role="status" class:online={state==='connected'} class:failed={state==='error'}>● {status}</span><small>{dimensions} · UTF-8</small></div><div class="terminal-actions">
    {#if state==='connected'||state==='connecting'}<button type="button" class="button" onclick={()=>stop()}>{tr('Отключиться','Disconnect')}</button>{:else}<button type="button" class="button primary" disabled={!loaded||!allowed} onclick={connect}>{tr('Подключиться','Connect')}</button>{/if}
    <button type="button" class="button" disabled={!loaded} onclick={()=>term?.clear()}>{tr('Очистить','Clear')}</button><button type="button" class="button" onclick={()=>expanded=!expanded}>{expanded?tr('Свернуть','Restore'):tr('Развернуть','Expand')}</button><button type="button" class="button" onclick={close}>{tr('Закрыть терминал','Close terminal')}</button>
  </div></header>
  {#if problem}<p class="terminal-error" role="alert">{errorText}</p>{/if}
  <div class="terminal-canvas" bind:this={host}></div>
  <footer><small>{native?tr('Сеанс до 30 минут. Закрытие терминала завершает сеанс RFS.','Session up to 30 minutes. Closing the terminal ends the RFS session.'):tr('Сеанс до 30 минут. Закрытие терминала завершает SSH-сессию.','Session up to 30 minutes. Closing the terminal ends the SSH session.')}</small></footer>
</section>
<style>
  .rf-remote-terminal{display:grid;grid-template-rows:auto minmax(0,1fr) auto;gap:8px;width:100%;min-width:0;padding:10px;box-sizing:border-box;border:1px solid var(--rf-d2-border);border-radius:8px;background:var(--rf-bg,#0b0d10)}
  .rf-remote-terminal header,.terminal-head,.terminal-actions{display:flex;flex-wrap:wrap;gap:8px;align-items:center}.rf-remote-terminal header{justify-content:space-between}.terminal-head span{font-size:.83rem;color:#9099a5}.terminal-head span.online{color:#42bc88}.terminal-head span.failed,.terminal-error{color:#e56b67}.terminal-error{margin:0;font-size:.85rem}
  .terminal-canvas{height:clamp(22rem,55vh,42rem);min-width:0;overflow:hidden}.expanded{position:fixed;inset:12px;width:auto;z-index:900;grid-template-rows:auto minmax(0,1fr) auto;box-shadow:0 0 0 100vmax #0009}.expanded .terminal-canvas{height:100%;min-height:0}.rf-remote-terminal:has(.terminal-error){grid-template-rows:auto auto minmax(0,1fr) auto}.terminal-actions button:disabled{opacity:.5;cursor:not-allowed}
  @media(max-width:600px){.expanded{inset:4px}.terminal-canvas{height:50vh}.expanded .terminal-canvas{height:100%}}
</style>


