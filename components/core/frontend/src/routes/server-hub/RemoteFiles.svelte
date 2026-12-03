<script>
  import { onMount, onDestroy } from 'svelte';
  export let connectionId;
  export let locale='ru';
  export let allowed=false;
  export let generation;
  export let req;
  export let change=(state)=>{};
  export let close;
  const MAX=32*1024*1024, EDIT=256*1024, CHUNK=32768;
  let tr; $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
  let state='closed', problem='', notice='', ws, controller, connectTimer, serial=0, seq=0, disposed=false;
  let current='', inputPath='', entries=[], selected='', filter='', expanded=false, chooser;
  let pending=null, progress=0, total=0, activeOp='', editor=null, dialog=null, dialogValue='';
  $: ready=state==='connected'&&!pending;
  $: visible=entries.filter(e=>e.name.toLocaleLowerCase().includes(filter.toLocaleLowerCase()));
  $: item=entries.find(e=>e.name===selected);
  $: status=({connecting:tr('Подключение…','Connecting…'),connected:tr('Подключено','Connected'),closed:tr('Не подключено','Disconnected'),error:tr('Ошибка','Failed')})[state];
  $: if(!allowed&&(state==='connected'||state==='connecting'))stop();
  const label=(op)=>({list:tr('Каталог','Directory'),download:tr('Скачивание','Download'),read:tr('Чтение','Read'),upload:tr('Загрузка','Upload'),edit:tr('Сохранение','Save'),mkdir:tr('Новая папка','New folder'),touch:tr('Новый файл','New file'),rename:tr('Перемещение / переименование','Move / rename'),remove:tr('Удаление','Delete'),chmod:tr('Права доступа','Permissions')})[op]||op;
  function errorText(code){return ({SFTP_NOT_FOUND:tr('Объект не найден','Item not found'),SFTP_EXISTS:tr('Объект уже существует. Перезапись запрещена.','Item already exists. Overwrite is disabled.'),SFTP_PERMISSION_DENIED:tr('Нет прав доступа','Permission denied'),SFTP_FILE_TOO_LARGE:tr('Превышен лимит размера файла','File size limit exceeded'),SFTP_DIRECTORY_TOO_LARGE:tr('Каталог содержит более 2048 записей','Directory has more than 2048 entries'),SFTP_REGULAR_FILE_REQUIRED:tr('Операция доступна только для обычных файлов или разрешённых каталогов','Operation requires a regular file or supported directory'),SFTP_EDIT_CONFLICT:tr('Файл изменился на сервере. Откройте его заново.','File changed on the server. Reopen it.'),SFTP_ATOMIC_RENAME_UNSUPPORTED:tr('Сервер не поддерживает безопасную атомарную замену','Server does not support atomic replacement'),SFTP_SPECIAL_MODE_UNSUPPORTED:tr('Файл имеет специальные права доступа. Используйте терминал.','Special permission bits are present. Use the terminal.'),SFTP_OPERATION_FAILED:tr('Сервер отклонил операцию. Проверьте права и тип объекта.','Server rejected the operation. Check permissions and item type.'),SFTP_READ_FAILED:tr('Чтение файла не завершено','File read incomplete'),SFTP_WRITE_FAILED:tr('Запись файла не завершена','File write incomplete'),SFTP_FILE_CHANGED:tr('Файл изменился во время чтения','File changed while reading'),SFTP_METADATA_UNAVAILABLE:tr('Невозможно сохранить владельца или группу','Unable to preserve owner or group'),SFTP_INVALID_TEXT:tr('Файл не является текстом UTF-8','File is not UTF-8 text'),SFTP_TRANSPORT_FAILED:tr('SFTP недоступен. Проверьте SSH-профиль и поддержку SFTP.','SFTP unavailable. Check SSH profile and SFTP support.'),SFTP_PROTOCOL_INVALID:tr('Некорректный ответ SFTP worker','Invalid SFTP worker response'),SFTP_CANCELLED:tr('Операция отменена, сессия закрыта','Operation cancelled, session closed'),SSH_HOST_KEY_CHANGED:tr('Ключ SSH изменился, вход заблокирован','SSH host key changed, login blocked'),SSH_SESSION_FAILED:tr('Сервер не открыл подсистему SFTP','Server did not open the SFTP subsystem'),SSH_AUTH_OR_HANDSHAKE_FAILED:tr('Не удалось войти на SSH-сервер','SSH login failed'),CATALOG_CHANGED:tr('Каталог изменился. Обновите страницу.','Catalogue changed. Refresh the page.')})[code]||code;}
  function setState(next,code=''){state=next;problem=code;change(next);}
  function stop(next='closed',code=''){
    ++serial;clearTimeout(connectTimer);controller?.abort();controller=null;const old=ws;ws=null;
    if(old&&old.readyState<WebSocket.CLOSING)old.close(1000,'files closed');
    pending=null;activeOp='';progress=0;total=0;editor=null;dialog=null;entries=[];selected='';current='';inputPath='';setState(next,code);
  }
  function pathFor(name){return current==='/'?'/'+name:current+'/'+name;}
  function normalize(p){if(typeof p!=='string'||!p.startsWith('/')||/[\u0000-\u001f\u007f]/.test(p))return '';const parts=[];for(const x of p.split('/')){if(!x||x==='.')continue;if(x==='..')parts.pop();else parts.push(x);}return '/'+parts.join('/');}
  function nameOK(n){return !!n&&n!=='.'&&n!=='..'&&!n.includes('/')&&!/[\u0000-\u001f\u007f]/.test(n);}
  function bytes(n){return n<1024?`${n} B`:n<1048576?`${(n/1024).toFixed(1)} KiB`:`${(n/1048576).toFixed(1)} MiB`;}
  function start(op,path='',extra={},file=null){
    if(state!=='connected'||pending||!ws||ws.readyState!==WebSocket.OPEN)return;
    if(path!==''&&normalize(path)!==path){problem='SFTP_PATH_UNSUPPORTED';return;}
    problem='';notice='';progress=0;total=file?.size||0;activeOp=op;
    pending={id:++seq,op,path,file,rows:[],chunks:[],received:0,expected:null,listPath:'',sent:0,ack:0,waiting:false};
    try{ws.send(JSON.stringify({id:pending.id,op,path,...extra}));}catch{stop('error','SFTP_TRANSPORT_FAILED');}
  }
  function list(p=current){start('list',p);}
  function navigate(p){const n=normalize(p);if(!n){problem='SFTP_PATH_UNSUPPORTED';return;}list(n);}
  function parent(){navigate(current+'/..');}
  function failProtocol(){stop('error','SFTP_PROTOCOL_INVALID');}
  async function sendChunk(p){
    if(p!==pending||!p.file||p.waiting||p.sent>=p.file.size)return;
    p.waiting=true;try{const data=await p.file.slice(p.sent,p.sent+CHUNK).arrayBuffer();if(p!==pending)return;p.sent+=data.byteLength;ws.send(data);}catch{if(p===pending)stop('error','SFTP_TRANSPORT_FAILED');}
  }
  function complete(p,msg){
    pending=null;activeOp='';progress=0;total=0;
    if(p.op==='list'){
      if(!p.listPath||normalize(p.listPath)!==p.listPath){failProtocol();return;}
      current=p.listPath;inputPath=current;entries=p.rows.sort((a,b)=>(a.kind==='directory'?0:1)-(b.kind==='directory'?0:1)||a.name.localeCompare(b.name));selected='';return;
    }
    if(p.op==='read'||p.op==='download'){
      if(p.expected===null||p.received!==p.expected||msg.size!==p.expected||!/^[a-f0-9]{64}$/.test(msg.revision||'')){failProtocol();return;}
      const blob=new Blob(p.chunks,{type:'application/octet-stream'});
      if(p.op==='download'){
        const url=URL.createObjectURL(blob),a=document.createElement('a');a.href=url;a.download=p.path.split('/').pop()||'file';a.click();setTimeout(()=>URL.revokeObjectURL(url),1000);notice=tr('Скачивание завершено','Download complete');
      }else{
        void blob.arrayBuffer().then(raw=>{if(disposed||state!=='connected'||seq!==p.id)return;try{const text=new TextDecoder('utf-8',{fatal:true,ignoreBOM:true}).decode(raw);if(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/.test(text))throw Error();editor={path:p.path,text:text.replace(/\r\n/g,'\n'),revision:msg.revision,crlf:text.includes('\r\n')&&!text.replace(/\r\n/g,'').includes('\n')};}catch{problem='SFTP_INVALID_TEXT';}}).catch(()=>{problem='SFTP_INVALID_TEXT';});
      }
      return;
    }
    if((p.op==='upload'||p.op==='edit')&&p.ack!==p.file.size){failProtocol();return;}
    if(p.op==='edit')editor=null;
    list();notice=tr('Операция выполнена','Operation completed');
  }
  function message(data){
    if(typeof data==='string'){
      let msg;try{msg=JSON.parse(data);}catch{failProtocol();return;}
      if(msg.state==='connected'&&state==='connecting'&&msg.error===''){clearTimeout(connectTimer);setState('connected');start('list');return;}
      if(msg.state==='error'&&state==='connecting'){stop('error',typeof msg.error==='string'?msg.error:'SFTP_TRANSPORT_FAILED');return;}
      const p=pending;if(!p||msg.id!==p.id){failProtocol();return;}
      switch(msg.type){
        case 'error':pending=null;activeOp='';problem=typeof msg.error==='string'?msg.error:'SFTP_OPERATION_FAILED';return;
        case 'meta':if(p.op==='list'&&typeof msg.path==='string'){p.listPath=msg.path;return;}if(!['read','download'].includes(p.op)||!Number.isSafeInteger(msg.size)||msg.size<0||msg.size>(p.op==='read'?EDIT:MAX)||p.expected!==null){failProtocol();return;}p.expected=msg.size;total=msg.size;return;
        case 'entry':{const e=msg.entry;if(p.op!=='list'||!p.listPath||!e||!nameOK(e.name)||!['file','directory','link','special'].includes(e.kind)||!Number.isSafeInteger(e.size)||p.rows.length>=2048){failProtocol();return;}p.rows.push(e);return;}
        case 'ready':if(!p.file||msg.size!==p.file.size||p.waiting||p.sent!==0){failProtocol();return;}void sendChunk(p);return;
        case 'progress':if(!p.file||!p.waiting||msg.bytes!==p.sent||msg.bytes<=p.ack||msg.size!==p.file.size){failProtocol();return;}p.ack=msg.bytes;p.waiting=false;progress=msg.bytes;void sendChunk(p);return;
        case 'done':complete(p,msg);return;
        default:failProtocol();return;
      }
    }
    const p=pending;if(!(data instanceof ArrayBuffer)||!p||!['read','download'].includes(p.op)||p.expected===null||data.byteLength===0||p.received+data.byteLength>p.expected){failProtocol();return;}
    p.chunks.push(data);p.received+=data.byteLength;progress=p.received;
  }
  async function connect(){
    if(disposed||!allowed||state==='connected'||state==='connecting')return;const ticket=++serial;seq=0;setState('connecting');const c=new AbortController();controller=c;
    connectTimer=setTimeout(()=>{if(ticket===serial)stop('error','SFTP_TRANSPORT_FAILED');},22000);
    try{const cat=await req('/api/platform/foundation/catalog',{signal:c.signal});if(ticket!==serial||!allowed||disposed)return;if(cat.current.generation!==undefined&&cat.current.generation!==generation)throw Error('CATALOG_CHANGED');
      const query=new URLSearchParams({connectionId,etag:cat.current.etag,cols:'80',rows:'24'});const protocol=window.location.protocol==='https:'?'wss:':'ws:';const socket=new WebSocket(`${protocol}//${window.location.host}/api/modules/server-manager/sftp/ws?${query}`);ws=socket;socket.binaryType='arraybuffer';
      socket.onmessage=({data})=>{if(ws===socket&&ticket===serial)message(data);};socket.onerror=()=>{if(ws===socket)stop('error','SFTP_TRANSPORT_FAILED');};socket.onclose=()=>{if(ws===socket)stop(state==='connecting'||pending?'error':'closed',state==='connecting'||pending?'SFTP_TRANSPORT_FAILED':'');};
    }catch(e){if(ticket===serial)stop('error',e?.message==='CATALOG_CHANGED'?'CATALOG_CHANGED':'SFTP_TRANSPORT_FAILED');}
  }
  function upload(event){const file=event.currentTarget.files?.[0];event.currentTarget.value='';if(!file)return;if(file.size>MAX||!nameOK(file.name)){problem='SFTP_FILE_TOO_LARGE';return;}start('upload',pathFor(file.name),{size:file.size},file);}
  function action(op){if(!ready)return;dialog={op,path:item?pathFor(item.name):current};dialogValue=op==='rename'?dialog.path:op==='chmod'?String(item?.mode||'').padStart(3,'0'):'';}
  function apply(){if(!dialog||!ready)return;const d=dialog,v=dialogValue.trim();let p=d.path,extra={};
    if(d.op==='mkdir'||d.op==='touch'){if(!nameOK(v)){problem='SFTP_PATH_UNSUPPORTED';return;}p=pathFor(v);}
    if(d.op==='rename'){const dest=normalize(v.startsWith('/')?v:pathFor(v));if(!dest||dest==='/'||dest===p){problem='SFTP_PATH_UNSUPPORTED';return;}extra={dest};}
    if(d.op==='chmod'){if(!/^[0-7]{3}$/.test(v)){problem='SFTP_MODE_INVALID';return;}extra={mode:v};}
    dialog=null;start(d.op,p,extra);
  }
  function saveEdit(){if(!editor||!ready)return;const text=editor.crlf?editor.text.replace(/\n/g,'\r\n'):editor.text;const blob=new Blob([text]);if(blob.size>EDIT){problem='SFTP_FILE_TOO_LARGE';return;}start('edit',editor.path,{size:blob.size,revision:editor.revision},blob);}
  function openEntry(e){if(e.kind==='directory')navigate(pathFor(e.name));else if(e.kind==='file'&&e.size<=EDIT)start('read',pathFor(e.name));}
  const pageHide=()=>stop();
  onMount(()=>{window.addEventListener('pagehide',pageHide);void connect();});
  onDestroy(()=>{disposed=true;if(typeof window!=='undefined')window.removeEventListener('pagehide',pageHide);stop();});
</script>
<section class="rf-remote-files" class:expanded aria-label={tr('Удалённые файлы SFTP','Remote SFTP files')}>
  <header><div class="files-head"><strong>SFTP · {tr('Файлы','Files')}</strong><span role="status" class:online={state==='connected'} class:failed={state==='error'}>● {status}</span></div><div class="files-actions">
    {#if state==='connected'||state==='connecting'}<button type="button" class="button" onclick={()=>stop()}>{tr('Отключиться','Disconnect')}</button>{:else}<button type="button" class="button primary" disabled={!allowed} onclick={connect}>{tr('Подключиться','Connect')}</button>{/if}
    <button type="button" class="button" onclick={()=>expanded=!expanded}>{expanded?tr('Свернуть','Restore'):tr('Развернуть','Expand')}</button><button type="button" class="button" onclick={close}>{tr('Закрыть файлы','Close files')}</button>
  </div></header>
  {#if problem}<p class="files-error" role="alert">{errorText(problem)}</p>{/if}
  {#if notice}<small role="status" class="files-ok">{notice}</small>{/if}
  {#if state==='connected'}
    <div class="files-toolbar"><button type="button" class="button" disabled={!ready||!current||current==='/'} onclick={parent}>↑ {tr('Вверх','Up')}</button><form onsubmit={e=>{e.preventDefault();navigate(inputPath);}}><input class="rfu-control mono" bind:value={inputPath} aria-label={tr('Путь','Path')} disabled={!ready}/><button type="submit" class="button" disabled={!ready}>{tr('Перейти','Go')}</button></form><button type="button" class="button" disabled={!ready} onclick={()=>list()}>{tr('Обновить','Refresh')}</button></div>
    <div class="files-toolbar"><input class="rfu-control filter" bind:value={filter} placeholder={tr('Фильтр файлов','Filter files')} aria-label={tr('Фильтр файлов','Filter files')}/><button type="button" class="button" disabled={!ready||!current} onclick={()=>action('mkdir')}>{tr('Новая папка','New folder')}</button><button type="button" class="button" disabled={!ready||!current} onclick={()=>action('touch')}>{tr('Новый файл','New file')}</button><button type="button" class="button primary" disabled={!ready||!current} onclick={()=>chooser?.click()}>{tr('Загрузить файл','Upload file')}</button><input type="file" class="hidden" bind:this={chooser} onchange={upload}/></div>
    {#if pending}<div class="files-progress" role="status"><span>{label(activeOp)}{#if total>0} · {bytes(progress)} / {bytes(total)}{/if}</span>{#if total>0}<progress max={total} value={progress}></progress>{:else}<progress></progress>{/if}<button type="button" class="button" onclick={()=>stop('closed','SFTP_CANCELLED')}>{tr('Отменить операцию','Cancel operation')}</button></div>{/if}
    <div class="files-table"><div class="files-row files-columns"><span>{tr('Имя','Name')}</span><span>{tr('Размер','Size')}</span><span>{tr('Изменён','Modified')}</span><span>{tr('Права','Mode')}</span></div>
      {#each visible as e (e.name)}<button type="button" class="files-row" class:selected={selected===e.name} disabled={!ready} onclick={()=>selected=e.name} ondblclick={()=>openEntry(e)}><span class="entry-name">{e.kind==='directory'?'📁':e.kind==='file'?'📄':'↗'} {e.name}</span><span>{e.kind==='file'?bytes(e.size):'—'}</span><span>{e.modified?new Date(e.modified).toLocaleString(locale==='ru'?'ru-RU':'en-GB'):'—'}</span><span class="mono">{String(e.mode).padStart(3,'0')}</span></button>{:else}<p class="files-empty">{pending?tr('Загрузка…','Loading…'):tr('Нет записей','No entries')}</p>{/each}
    </div>
    <div class="files-toolbar"><small>{item?.name||tr('Выберите объект','Select an item')}</small><button type="button" class="button" disabled={!ready||!item||item.kind!=='directory'} onclick={()=>openEntry(item)}>{tr('Открыть','Open')}</button><button type="button" class="button" disabled={!ready||item?.kind!=='file'||item.size>MAX} onclick={()=>start('download',pathFor(item.name))}>{tr('Скачать','Download')}</button><button type="button" class="button" disabled={!ready||item?.kind!=='file'||item.size>EDIT} onclick={()=>start('read',pathFor(item.name))}>{tr('Редактировать текст','Edit text')}</button><button type="button" class="button" disabled={!ready||!item} onclick={()=>action('rename')}>{tr('Переименовать / переместить','Rename / move')}</button><button type="button" class="button" disabled={!ready||!item||!['file','directory'].includes(item.kind)} onclick={()=>action('chmod')}>CHMOD</button><button type="button" class="button danger" disabled={!ready||!item} onclick={()=>action('remove')}>{tr('Удалить','Delete')}</button></div>
    {#if dialog}<div class="files-dialog"><strong>{label(dialog.op)}</strong>{#if dialog.op==='remove'}<p>{tr('Удалить объект? Каталоги должны быть пустыми.','Delete item? Directories must be empty.')}</p><code>{dialog.path}</code>{:else}<label>{dialog.op==='rename'?tr('Новый путь или имя','New path or name'):dialog.op==='chmod'?tr('Права (000–777)','Mode (000–777)'):tr('Имя','Name')}<input class="rfu-control" bind:value={dialogValue}/></label>{/if}<div class="files-actions"><button type="button" class="button primary" disabled={!ready} onclick={apply}>{tr('Подтвердить','Confirm')}</button><button type="button" class="button" onclick={()=>dialog=null}>{tr('Отмена','Cancel')}</button></div></div>{/if}
    {#if editor}<div class="files-dialog"><strong>{tr('Текстовый редактор','Text editor')}</strong><code>{editor.path}</code><textarea class="rfu-control mono" bind:value={editor.text} spellcheck="false" disabled={!ready} rows="16" aria-label={tr('Содержимое файла','File contents')}></textarea><small>{tr('Атомарная замена с проверкой изменения содержимого. ACL, xattrs и hard links не сохраняются.','Atomic replacement with content conflict check. ACLs, xattrs and hard links are not preserved.')}</small><div class="files-actions"><button type="button" class="button primary" disabled={!ready} onclick={saveEdit}>{tr('Сохранить файл','Save file')}</button><button type="button" class="button" onclick={()=>editor=null}>{tr('Закрыть редактор','Close editor')}</button></div></div>{/if}
  {/if}
  <footer><small>{tr('Файл до 32 МиБ · редактор UTF-8 до 256 КиБ · без рекурсивного удаления · сессия до 30 минут.','File up to 32 MiB · UTF-8 editor up to 256 KiB · no recursive deletion · session up to 30 minutes.')}</small></footer>
</section>
<style>
  .rf-remote-files{width:100%;min-width:0;box-sizing:border-box;border:1px solid var(--rf-d2-border);border-radius:8px;padding:10px;display:grid;gap:8px;background:var(--rf-bg,#0b0d10)}
  header,.files-head,.files-actions,.files-toolbar,.files-progress{display:flex;align-items:center;gap:8px;flex-wrap:wrap}header{justify-content:space-between}.files-head span{font-size:.82rem;color:#9099a5}.online,.files-ok{color:#42bc88!important}.failed,.files-error{color:#e56b67!important}.files-error{margin:0}.files-toolbar form{flex:1;display:flex;gap:6px;min-width:190px}.files-toolbar form input{flex:1;min-width:0}.filter{width:min(230px,100%)}.hidden{display:none}.files-progress progress{flex:1;min-width:100px}.files-table{max-height:44vh;overflow:auto;border:1px solid var(--rf-d2-border);border-radius:6px}.files-row{width:100%;display:grid;grid-template-columns:minmax(135px,1fr) 100px minmax(150px,170px) 60px;gap:10px;align-items:center;text-align:left;background:transparent;color:inherit;padding:8px 10px;border:0;border-bottom:1px solid var(--rf-d2-border);font:inherit;font-size:.81rem;min-width:480px;box-sizing:border-box}.files-row.selected{background:var(--rf-accent-soft,#214232)}button.files-row:hover{background:var(--rf-hover,#1e262b)}.files-columns{font-weight:600;position:sticky;top:0;background:var(--rf-surface,#171b21)}.entry-name{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.files-empty{padding:10px;color:#9099a5}.files-dialog{display:grid;gap:8px;border:1px solid var(--rf-d2-border);padding:10px;border-radius:6px}.files-dialog label{display:grid;gap:4px}.files-dialog code{overflow-wrap:anywhere}.files-dialog textarea{width:100%;box-sizing:border-box;resize:vertical;min-height:180px}.mono{font-family:"Roboto Mono",Consolas,monospace}.rf-remote-files button:disabled{opacity:.5;cursor:not-allowed}.expanded{position:fixed;inset:12px;width:auto;z-index:900;overflow:auto;align-content:start;box-shadow:0 0 0 100vmax #0009}.expanded .files-table{max-height:55vh}.danger{color:#e56b67}
  @media(max-width:600px){.expanded{inset:4px}}
</style>
