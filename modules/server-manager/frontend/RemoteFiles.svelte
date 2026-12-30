<script>
  import { onMount, onDestroy } from 'svelte';
  import FileEditorDrawer from '$lib/files/FileEditorDrawer.svelte';
  import FilePropertiesModal from '$lib/files/FilePropertiesModal.svelte';
  import { joinPath, normalize, nameOK, sortRows, selection, makeTransfer, uploadJobs } from '$lib/files/remote-file-model.js';
  export let connectionId;
  export let native=false;
  export let locale='ru';
  export let allowed=false;
  export let generation;
  export let req;
  export let change=(state)=>{};
  export let close;
  const MAX=32*1024*1024, EDIT=256*1024, CHUNK=32768;
  let tr; $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
  let state='closed', problem='', notice='', ws, controller, connectTimer, serial=0, seq=0, disposed=false;
  let pending=null, progress=0, total=0, activeOp='', editor=null, properties=null, dialog=null, dialogValue='';
  let expanded=false, chooser, view='explorer', active=0, showHidden=true, mounted=false;
  let panes=[newPane(),newPane()], tree={}, treeOpen={}, bookmarks=[], clipboard=null, drag=null, over='', queue=[], working=false, operationEpoch=0, menu=false, menuX=0, menuY=0;
  $: ready=state==='connected'&&!pending&&!working;
  $: panel=panes[active];
  $: picked=panel?.rows.filter(e=>panel.selected.includes(e.name))||[];
  $: item=picked.length===1?picked[0]:null;
  $: status=({connecting:tr('Подключение…','Connecting…'),connected:tr('Подключено','Connected'),closed:tr('Не подключено','Disconnected'),error:tr('Ошибка','Failed')})[state];
  $: if(!allowed&&(state==='connected'||state==='connecting'))stop();
  function errorText(code){return ({RFS_NATIVE_SFTP_REQUIRED:tr('На VPS не установлен пакет openssh-sftp-server. Установите его для работы файлового менеджера через API.','Install openssh-sftp-server on the VPS to use the native file manager.'),RFS_FULL_ACCESS_DISABLED:tr('Включите полный доступ в меню RFS на сервере.','Enable full access in the RFS menu on the server.'),RFS_MANAGEMENT_AUTH_FAILED:tr('Управляющий токен отклонён.','Management token rejected.'),RFS_MANAGEMENT_UPDATE_REQUIRED:tr('Обновите RFS на сервере.','Update RFS on the server.'),RFS_NATIVE_UNAVAILABLE:tr('API файлов недоступен. Проверьте RFS и WebSocket в HTTPS-прокси.','File API unavailable. Check RFS and HTTPS proxy WebSocket support.'),RFS_NATIVE_TLS_FAILED:tr('Не удалось проверить TLS сервера.','Server TLS verification failed.'),SFTP_QUEUE_LIMIT:tr('Не более 64 объектов за операцию','Up to 64 items per operation'),SFTP_DIRECTORY_TRANSFER_UNSUPPORTED:tr('Копирование и загрузка каталогов пока не поддерживаются','Directory copy and upload are not supported'),SFTP_PATH_UNSUPPORTED:tr('Недопустимый путь или совпадающее назначение','Invalid path or matching destination'),SFTP_NOT_FOUND:tr('Объект не найден','Item not found'),SFTP_EXISTS:tr('Объект уже существует. Перезапись запрещена.','Item already exists. Overwrite is disabled.'),SFTP_PERMISSION_DENIED:tr('Нет прав доступа','Permission denied'),SFTP_FILE_TOO_LARGE:tr('Превышен лимит размера файла','File size limit exceeded'),SFTP_DIRECTORY_TOO_LARGE:tr('Каталог содержит более 2048 записей','Directory has more than 2048 entries'),SFTP_REGULAR_FILE_REQUIRED:tr('Операция доступна только для обычных файлов или разрешённых каталогов','Operation requires a regular file or supported directory'),SFTP_BACKUP_FAILED:tr('Резервная копия не подтверждена. Исходный файл не заменён.','Backup not verified. Original file not replaced.'),SFTP_EDIT_OUTCOME_UNKNOWN:tr('Итог сохранения неизвестен. Проверьте файл и скрытую резервную копию.','Save outcome unknown. Inspect the file and hidden backup.'),SFTP_EDIT_CONFLICT:tr('Файл изменился на сервере. Откройте его заново.','File changed on the server. Reopen it.'),SFTP_ATOMIC_RENAME_UNSUPPORTED:tr('Сервер не поддерживает безопасную атомарную замену','Server does not support atomic replacement'),SFTP_SPECIAL_MODE_UNSUPPORTED:tr('Файл имеет специальные права доступа. Используйте терминал.','Special permission bits are present. Use the terminal.'),SFTP_OPERATION_FAILED:tr('Сервер отклонил операцию. Проверьте права и тип объекта.','Server rejected the operation. Check permissions and item type.'),SFTP_READ_FAILED:tr('Чтение файла не завершено','File read incomplete'),SFTP_WRITE_FAILED:tr('Запись файла не завершена','File write incomplete'),SFTP_FILE_CHANGED:tr('Файл изменился во время чтения','File changed while reading'),SFTP_METADATA_UNAVAILABLE:tr('Невозможно сохранить владельца или группу','Unable to preserve owner or group'),SFTP_INVALID_TEXT:tr('Файл не является текстом UTF-8','File is not UTF-8 text'),SFTP_TRANSPORT_FAILED:tr('SFTP недоступен. Проверьте SSH-профиль и поддержку SFTP.','SFTP unavailable. Check SSH profile and SFTP support.'),SFTP_PROTOCOL_INVALID:tr('Некорректный ответ SFTP worker','Invalid SFTP worker response'),SFTP_CANCELLED:tr('Операция отменена, сессия закрыта','Operation cancelled, session closed'),SSH_HOST_KEY_CHANGED:tr('Ключ SSH изменился, вход заблокирован','SSH host key changed, login blocked'),SSH_SESSION_FAILED:tr('Сервер не открыл подсистему SFTP','Server did not open the SFTP subsystem'),SSH_AUTH_OR_HANDSHAKE_FAILED:tr('Не удалось войти на SSH-сервер','SSH login failed'),CATALOG_CHANGED:tr('Каталог изменился. Обновите страницу.','Catalogue changed. Refresh the page.')})[code]||code;}
  const label=(op)=>({list:tr('Каталог','Directory'),download:tr('Скачивание','Download'),read:tr('Чтение','Read'),upload:tr('Загрузка','Upload'),edit:tr('Сохранение','Save'),mkdir:tr('Новая папка','New folder'),touch:tr('Новый файл','New file'),rename:tr('Перемещение','Move'),copy:tr('Копирование','Copy'),hash:'SHA256',remove:tr('Удаление','Delete'),chmod:tr('Права доступа','Permissions')})[op]||op;
  function bytes(n){return n<1024?`${n} B`:n<1048576?`${(n/1024).toFixed(1)} KiB`:`${(n/1048576).toFixed(1)} MiB`;}
  function describe(e){return errorText(e?.message||'SFTP_OPERATION_FAILED');}
  function newPane(){return {path:'',input:'',rows:[],selected:[],anchor:'',filter:'',sort:'name',dir:1,history:[],index:-1,stale:false};}
  function patchPane(i,patch){panes=panes.map((p,j)=>j===i?{...p,...patch}:p);}
  function rowsOf(p,hidden=showHidden){return sortRows(p.rows.filter(e=>(hidden||!e.name.startsWith('.'))&&e.name.toLocaleLowerCase().includes(p.filter.toLocaleLowerCase())),p.sort,p.dir);}
  function storageKey(){return 'rf.sftp.ui.v1.'+connectionId;}
  function restorePrefs(){try{const v=JSON.parse(localStorage.getItem(storageKey())||'{}');view=v.view==='commander'?'commander':'explorer';showHidden=v.hidden!==false;bookmarks=Array.isArray(v.bookmarks)?v.bookmarks.filter(p=>normalize(p)===p).slice(0,20):[];return Array.isArray(v.paths)?v.paths.map(p=>normalize(p)||''):[];}catch{return [];}}
  function savePrefs(){if(!mounted)return;try{localStorage.setItem(storageKey(),JSON.stringify({view,hidden:showHidden,paths:panes.map(p=>p.path),bookmarks}));}catch{/* storage optional */}}
  function setState(next,code=''){state=next;problem=code;change(next);}
  function stop(next='closed',code=''){
    ++serial;++operationEpoch;clearTimeout(connectTimer);controller?.abort();controller=null;const old=ws;ws=null;
    if(old&&old.readyState<WebSocket.CLOSING)old.close(1000,'files closed');
    const p=pending;pending=null;if(p)p.reject(Error(code||'SFTP_CANCELLED'));
    queue=queue.map(q=>q.status==='running'?{...q,status:'unknown'}:q.status==='queued'?{...q,status:'cancelled'}:q);
    activeOp='';progress=0;total=0;working=false;editor=null;properties=null;dialog=null;menu=false;clipboard=null;drag=null;over='';panes=[newPane(),newPane()];tree={};treeOpen={};setState(next,code);
  }
  function failProtocol(){stop('error','SFTP_PROTOCOL_INVALID');}
  function request(op,path='',extra={},file=null){
    if(state!=='connected'||pending||!ws||ws.readyState!==WebSocket.OPEN)return Promise.reject(Error('SFTP_TRANSPORT_FAILED'));
    if(path!==''&&normalize(path)!==path)return Promise.reject(Error('SFTP_PATH_UNSUPPORTED'));
    progress=0;total=file?.size||0;activeOp=op;
    return new Promise((resolve,reject)=>{
      pending={id:++seq,op,path,file,rows:[],chunks:[],received:0,expected:null,listPath:'',sent:0,ack:0,waiting:false,resolve,reject};
      try{ws.send(JSON.stringify({id:pending.id,op,path,...extra}));}catch{stop('error','SFTP_TRANSPORT_FAILED');}
    });
  }
  async function sendChunk(p){
    if(p!==pending||!p.file||p.waiting||p.sent>=p.file.size)return;
    p.waiting=true;try{const data=await p.file.slice(p.sent,p.sent+CHUNK).arrayBuffer();if(p!==pending)return;p.sent+=data.byteLength;ws.send(data);}catch{if(p===pending)stop('error','SFTP_TRANSPORT_FAILED');}
  }
  function complete(p,msg){
    const size=msg.size??0;let result={};
    if(p.op==='list'){
      if(!p.listPath||normalize(p.listPath)!==p.listPath){failProtocol();return;}
      result={path:p.listPath,rows:p.rows};
    }else if(p.op==='read'||p.op==='download'){
      if(p.expected===null||p.received!==p.expected||size!==p.expected||!/^[a-f0-9]{64}$/.test(msg.revision||'')){failProtocol();return;}
      result={blob:new Blob(p.chunks,{type:'application/octet-stream'}),revision:msg.revision,size};
    }else if(p.op==='hash'){
      if(!/^[a-f0-9]{64}$/.test(msg.revision||'')||!Number.isSafeInteger(size)||size<0||size>MAX){failProtocol();return;}
      result={digest:msg.revision};
    }else if((p.op==='upload'||p.op==='edit')&&p.ack!==p.file.size){failProtocol();return;}
    else if(p.op==='copy'&&p.expected!==null&&p.ack!==p.expected){failProtocol();return;}
    if(p.op==='edit'){const prefix=p.path.slice(0,p.path.lastIndexOf('/')+1)+'.routerforge-backup-';if(typeof msg.path!=='string'||!msg.path.startsWith(prefix)||!/^[a-f0-9]{32}$/.test(msg.path.slice(prefix.length))||!/^[a-f0-9]{64}$/.test(msg.revision||'')){pending=null;activeOp='';progress=0;total=0;p.reject(Error('SFTP_EDIT_OUTCOME_UNKNOWN'));return;}result={backup:msg.path,revision:msg.revision};}
    pending=null;activeOp='';progress=0;total=0;p.resolve(result);
  }
  function message(data){
    if(typeof data==='string'){
      let msg;try{msg=JSON.parse(data);}catch{failProtocol();return;}
      if(msg.state==='connected'&&state==='connecting'&&msg.error===''){clearTimeout(connectTimer);setState('connected');void initialize();return;}
      if(msg.state==='error'&&state==='connecting'){stop('error',typeof msg.error==='string'?msg.error:'SFTP_TRANSPORT_FAILED');return;}
      const p=pending;if(!p||msg.id!==p.id){failProtocol();return;}
      const size=msg.size??0;
      switch(msg.type){
        case 'error':pending=null;activeOp='';progress=0;total=0;p.reject(Error(typeof msg.error==='string'?msg.error:'SFTP_OPERATION_FAILED'));return;
        case 'meta':if(p.op==='list'&&typeof msg.path==='string'){p.listPath=msg.path;return;}if(!['read','download'].includes(p.op)||!Number.isSafeInteger(size)||size<0||size>(p.op==='read'?EDIT:MAX)||p.expected!==null){failProtocol();return;}p.expected=size;total=size;return;
        case 'entry':{const e=msg.entry;if(p.op!=='list'||!p.listPath||!e||!nameOK(e.name)||!['file','directory','link','special'].includes(e.kind)||!Number.isSafeInteger(e.size)||p.rows.length>=2048||p.rows.some(x=>x.name===e.name)){failProtocol();return;}p.rows.push(e);return;}
        case 'ready':if(!p.file||size!==p.file.size||p.waiting||p.sent!==0){failProtocol();return;}void sendChunk(p);return;
        case 'progress':
          if(p.op==='copy'){
            if(!Number.isSafeInteger(size)||size<=0||size>MAX||!Number.isSafeInteger(msg.bytes)||msg.bytes<=p.ack||msg.bytes>size||(p.expected!==null&&p.expected!==size)){failProtocol();return;}
            p.expected=size;p.ack=msg.bytes;progress=msg.bytes;total=size;return;
          }
          if(!p.file||!p.waiting||msg.bytes!==p.sent||msg.bytes<=p.ack||size!==p.file.size){failProtocol();return;}p.ack=msg.bytes;p.waiting=false;progress=msg.bytes;void sendChunk(p);return;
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
      const query=new URLSearchParams({connectionId,etag:cat.current.etag,cols:'80',rows:'24'});const protocol=window.location.protocol==='https:'?'wss:':'ws:';const socket=new WebSocket(`${protocol}//${window.location.host}/api/modules/server-manager/${native?'management-files':'sftp'}/ws?${query}`);ws=socket;socket.binaryType='arraybuffer';
      socket.onmessage=({data})=>{if(ws===socket&&ticket===serial)message(data);};socket.onerror=()=>{if(ws===socket)stop('error','SFTP_TRANSPORT_FAILED');};socket.onclose=()=>{if(ws===socket)stop(state==='connecting'||pending?'error':'closed',state==='connecting'||pending?'SFTP_TRANSPORT_FAILED':'');};
    }catch(e){if(ticket===serial)stop('error',e?.message==='CATALOG_CHANGED'?'CATALOG_CHANGED':'SFTP_TRANSPORT_FAILED');}
  }
  async function perform(fn){
    if(state!=='connected'||pending||working)return;const epoch=++operationEpoch;working=true;problem='';notice='';menu=false;
    try{await fn(epoch);}catch(e){if(epoch===operationEpoch)problem=e?.message||'SFTP_OPERATION_FAILED';}finally{if(epoch===operationEpoch)working=false;}
  }
  async function load(i,path='',history=true,index=null){
    const epoch=operationEpoch;const data=await request('list',path);if(epoch!==operationEpoch)return;
    let p=panes[i];let h=p.history,at=p.index;
    if(index!==null)at=index;else if(history&&h[at]!==data.path){h=[...h.slice(0,at+1),data.path].slice(-60);at=h.length-1;}
    if(!h.length){h=[data.path];at=0;}
    patchPane(i,{path:data.path,input:data.path,rows:data.rows,selected:[],anchor:'',history:h,index:at,stale:false});
    cacheTree(data.path,data.rows);
    treeOpen={...treeOpen,...Object.fromEntries(breadcrumb(data.path).map(c=>[c.path,true]))};savePrefs();
  }
  async function initialize(){
    const paths=restorePrefs();
    await perform(async()=>{
      try{await load(0,paths[0]||'');}catch(e){if(!paths[0]||state!=='connected')throw e;await load(0,'');}
      if(view==='commander'){try{await load(1,paths[1]||panes[0].path);}catch(e){if(state!=='connected')throw e;await load(1,panes[0].path);}}
    });
  }
  function navigate(i,path){const n=normalize(path);if(!n){problem='SFTP_PATH_UNSUPPORTED';return;}active=i;void perform(()=>load(i,n));}
  function history(i,delta){const p=panes[i],n=p.index+delta;if(n>=0&&n<p.history.length){active=i;void perform(()=>load(i,p.history[n],false,n));}}
  function setView(v){if(!ready||v===view)return;view=v;active=0;savePrefs();if(v==='commander')void perform(()=>load(1,panes[1].path||panes[0].path));}
  function sort(i,key){const p=panes[i];patchPane(i,{sort:key,dir:p.sort===key?-p.dir:1});}
  function pick(i,e,event){active=i;menu=false;const p=panes[i];patchPane(i,selection(p,rowsOf(p),e.name,event.ctrlKey||event.metaKey,event.shiftKey));}
  function openEntry(i,e,readonly=false){if(!ready||!e||panes[i].stale)return;active=i;const p=joinPath(panes[i].path,e.name);if(e.kind==='directory')navigate(i,p);else if(e.kind==='file'&&e.size<=EDIT)void perform(async()=>{
      const result=await request('read',p);const raw=await result.blob.arrayBuffer();if(state!=='connected')return;
      let text;try{text=new TextDecoder('utf-8',{fatal:true,ignoreBOM:true}).decode(raw);if(/[\u0000-\u0008\u000b\u000c\u000e-\u001f\u007f]/.test(text))throw Error();}catch{throw Error('SFTP_INVALID_TEXT');}
      const crlf=text.includes('\r\n'),mixed=crlf&&text.replace(/\r\n/g,'').includes('\n');text=text.replace(/\r\n/g,'\n');
      editor={file:{...e,path:p},path:p,text,original:text,revision:result.revision,crlf,readonly:readonly||mixed};
    });}
  function saveEdit(){if(!editor||editor.readonly||editor.text===editor.original)return;const ed=editor;const blob=new Blob([ed.crlf?ed.text.replace(/\n/g,'\r\n'):ed.text]);if(blob.size>EDIT){problem='SFTP_FILE_TOO_LARGE';return;}void perform(async()=>{try{const result=await request('edit',ed.path,{size:blob.size,revision:ed.revision},blob);editor=null;notice=tr('Файл сохранён · копия: ','File saved · backup: ')+result.backup;await refreshAll();}catch(e){throw e;}});}
  async function refreshAll(){for(const i of [0,1])if(panes[i].path)patchPane(i,{stale:true,selected:[]});for(const i of [0,1]){if(i===1&&view!=='commander')continue;if(!panes[i].path)continue;try{await load(i,panes[i].path,false);}catch(e){patchPane(i,{stale:true,selected:[]});throw e;}}}
  function refresh(){void perform(refreshAll);}
  function breadcrumb(path){const result=[{label:'/',path:'/'}];let p='';for(const part of path.split('/').filter(Boolean)){p+='/'+part;result.push({label:part,path:p});}return result;}
  function cacheTree(path,rows){const next={...tree};delete next[path];next[path]=rows.filter(e=>e.kind==='directory').map(e=>joinPath(path,e.name)).filter(Boolean);tree=Object.fromEntries(Object.entries(next).slice(-32));}
  function treeRows(cache,opened){const output=[],known=new Set(['/']);for(const p of Object.keys(cache)){for(const c of breadcrumb(p))known.add(c.path);for(const q of cache[p])known.add(q);}const children=new Map();for(const q of known){if(q==='/')continue;const p=normalize(q+'/..');if(!children.has(p))children.set(p,[]);children.get(p).push(q);}const walk=(p,depth)=>{if(output.length>=2048)return;output.push({path:p,depth});if(depth>=32||!opened[p])return;for(const q of (children.get(p)||[]).sort((a,b)=>a.localeCompare(b)))walk(q,depth+1);};walk('/',0);return output;}
  function toggleTree(p){if(!ready)return;if(treeOpen[p]){treeOpen={...treeOpen,[p]:false};return;}void perform(async()=>{const r=await request('list',p);cacheTree(r.path,r.rows);treeOpen={...treeOpen,[p]:true};});}
  function markBookmark(){if(!panel.path)return;bookmarks=bookmarks.includes(panel.path)?bookmarks.filter(p=>p!==panel.path):[...bookmarks,panel.path].slice(-20);savePrefs();}
  function selectedRefs(i=active){const p=panes[i];if(p.stale)return [];return p.rows.filter(e=>p.selected.includes(e.name)).map(e=>({...e,path:joinPath(p.path,e.name)}));}
  function startJobs(jobs){
    if(!ready||!jobs.length)return;if(jobs.length>64){problem='SFTP_QUEUE_LIMIT';return;}if(jobs.some(j=>!j.path||normalize(j.path)!==j.path)){problem='SFTP_PATH_UNSUPPORTED';return;}
    queue=jobs.map((j,i)=>({id:i,name:j.path,op:j.op,status:'queued'}));
    void perform(async epoch=>{
      let err=null;
      for(let i=0;i<jobs.length;i++){
        if(epoch!==operationEpoch)return;
        const j=jobs[i];queue=queue.map((q,k)=>k===i?{...q,status:'running'}:q);
        try{const r=await request(j.op,j.path,j.extra||{},j.file||null);if(epoch!==operationEpoch)return;
          if(j.op==='download'){const u=URL.createObjectURL(r.blob);const a=document.createElement('a');a.href=u;a.download=j.path.split('/').pop()||'file';a.click();setTimeout(()=>URL.revokeObjectURL(u),3000);}
          queue=queue.map((q,k)=>k===i?{...q,status:'done'}:q);
        }catch(e){if(epoch!==operationEpoch)return;err=e;queue=queue.map((q,k)=>k===i?{...q,status:'failed'}:k>i?{...q,status:'skipped'}:q);break;}
      }
      if(epoch!==operationEpoch)return;
      if(jobs.some(j=>j.op!=='download')){try{await refreshAll();}catch(e){if(!err)err=e;}}
      if(err)throw err;notice=jobs.every(j=>j.op==='download')?tr('Данные получены, скачивание передано браузеру','Data received, downloads handed to browser'):tr('Очередь завершена','Queue completed');
    });
  }
  function uploadFiles(files,dest){if(panes.some(p=>p.path===dest&&p.stale))return;try{startJobs(uploadJobs(files,dest));}catch(e){problem=e.message;}}
  function upload(event){const files=Array.from(event.currentTarget.files||[]);event.currentTarget.value='';uploadFiles(files,panel.path);}
  function transfer(refs,dest,move){try{const jobs=makeTransfer(refs,dest,move);if(!jobs.length)return;if(!confirm((move?tr('Переместить','Move'):tr('Копировать','Copy'))+` ${jobs.length} → ${dest}\n`+jobs.slice(0,8).map(j=>j.path).join('\n')))return;startJobs(jobs);}catch(e){problem=e.message;}}
  function other(move){if(view!=='commander'||!panes[1-active].path||panes[1-active].stale)return;transfer(selectedRefs(),panes[1-active].path,move);}
  function clip(move){const refs=selectedRefs();if(!refs.length)return;clipboard={refs,move};notice=tr('Выбрано для вставки','Selected for paste')+`: ${refs.length}`;}
  function paste(){if(!clipboard||!ready||panel.stale)return;const c=clipboard;clipboard=null;transfer(c.refs,panel.path,c.move);}
  function drop(event,dest){event.preventDefault();event.stopPropagation();over='';if(!ready||!dest||panes.some(p=>p.path===dest&&p.stale))return;const dt=event.dataTransfer;if(!dt)return;
    if(Array.from(dt.types).includes('Files')){for(const entry of Array.from(dt.items||[])){if(entry.webkitGetAsEntry?.()?.isDirectory){problem='SFTP_DIRECTORY_TRANSFER_UNSUPPORTED';return;}}uploadFiles(Array.from(dt.files),dest);return;}
    const token=dt.getData('application/x-routerforge-sftp');const d=drag;drag=null;if(!d||token!==d.token)return;transfer(d.refs,dest,event.shiftKey);}
  function dragStart(event,i,e){if(!ready||!event.dataTransfer){event.preventDefault();return;}active=i;if(!panes[i].selected.includes(e.name))patchPane(i,{selected:[e.name],anchor:e.name});const refs=selectedRefs(i);if(!refs.length){event.preventDefault();return;}const token=String(++dragSerial);drag={token,refs};event.dataTransfer.effectAllowed='copyMove';event.dataTransfer.setData('application/x-routerforge-sftp',token);}
  let dragSerial=0;
  function dragOver(event,key){if(!ready||!event.dataTransfer)return;const types=Array.from(event.dataTransfer.types);if(!types.includes('Files')&&!(drag&&types.includes('application/x-routerforge-sftp')))return;event.preventDefault();event.stopPropagation();event.dataTransfer.dropEffect=event.shiftKey&&drag?'move':'copy';over=key;}
  function dragEnd(){drag=null;over='';}
  function action(op){if(!ready||!panel.path||panel.stale)return;const refs=selectedRefs();if(op==='remove'){if(!refs.length)return;if(confirm(tr('Удалить выбранные объекты? Только пустые каталоги.','Delete selected items? Empty directories only.')+'\n'+refs.map(e=>e.path).join('\n')))startJobs(refs.map(e=>({op:'remove',path:e.path})));return;}
    if(op==='download'){if(!refs.length||refs.some(e=>e.kind!=='file'||e.size>MAX)){problem='SFTP_REGULAR_FILE_REQUIRED';return;}startJobs(refs.map(e=>({op:'download',path:e.path})));return;}
    if(op==='properties'){if(item)properties={...item,path:joinPath(panel.path,item.name),modified_at:item.modified};return;}
    if(op==='rename'&&!item)return;dialog={op,path:op==='rename'?joinPath(panel.path,item.name):panel.path};dialogValue=op==='rename'?dialog.path:'';}
  function apply(){if(!dialog||!ready)return;const d=dialog,v=dialogValue.trim();let p=d.path,extra={};
    if(d.op==='mkdir'||d.op==='touch'){if(!nameOK(v)){problem='SFTP_PATH_UNSUPPORTED';return;}p=joinPath(d.path,v);}
    if(d.op==='rename'){const dest=normalize(v.startsWith('/')?v:joinPath(panel.path,v));if(!dest||dest==='/'||dest===p||dest.startsWith(p+'/')){problem='SFTP_PATH_UNSUPPORTED';return;}extra={dest};}
    dialog=null;startJobs([{op:d.op,path:p,extra}]);}
  async function propertyHash(path,kind){if(kind!=='sha256'||!properties||properties.path!==path||!ready)throw Error('SFTP_OPERATION_FAILED');const e=properties;let result;await perform(async()=>{result=await request('hash',e.path);});if(!result)throw Error(problem||'SFTP_OPERATION_FAILED');return result;}
  async function propertyMode(mode){if(!properties||!ready)throw Error('SFTP_OPERATION_FAILED');const e=properties;let success=false;await perform(async()=>{await request('chmod',e.path,{mode:mode.slice(-3)});success=true;properties={...e,mode:mode.slice(-3)};await refreshAll();});if(!success)throw Error(problem||'SFTP_OPERATION_FAILED');}
  function propertyEdit(){const e=properties;properties=null;if(e){const i=panes.findIndex(p=>joinPath(p.path,e.name)===e.path);if(i>=0)openEntry(i,e);}}
  function propertyDownload(){const e=properties;properties=null;if(e)startJobs([{op:'download',path:e.path}]);}
  function context(event,i,e){event.preventDefault();if(!ready)return;active=i;if(!panes[i].selected.includes(e.name))patchPane(i,{selected:[e.name],anchor:e.name});menuX=Math.max(4,Math.min(event.clientX,window.innerWidth-220));menuY=Math.max(4,Math.min(event.clientY,window.innerHeight-340));menu=true;}
  function keydown(event){if(event.key==='Escape'&&menu){menu=false;return;}if(!ready||editor||properties||dialog||/^(INPUT|TEXTAREA|SELECT)$/.test(event.target?.tagName)||event.target?.isContentEditable)return;const key=event.key,ctrl=event.ctrlKey||event.metaKey;let fn=null;
    if(ctrl&&key.toLowerCase()==='a')fn=()=>patchPane(active,{selected:rowsOf(panel).map(e=>e.name)});
    else if(ctrl&&key.toLowerCase()==='c')fn=()=>clip(false);else if(ctrl&&key.toLowerCase()==='x')fn=()=>clip(true);else if(ctrl&&key.toLowerCase()==='v')fn=paste;
    else if(key==='F3'&&item)fn=()=>openEntry(active,item,true);else if(key==='F4'&&item)fn=()=>openEntry(active,item);
    else if(key==='F5'&&view==='commander')fn=()=>other(false);else if(key==='F6'&&view==='commander')fn=()=>other(true);
    else if(key==='Enter'&&item&&!event.altKey)fn=()=>openEntry(active,item);else if(key==='F7')fn=()=>action('mkdir');else if(key==='F8'||key==='Delete')fn=()=>action('remove');else if(key==='Enter'&&event.altKey)fn=()=>action('properties');
    if(fn){event.preventDefault();event.stopPropagation();fn();}}
  const pageHide=()=>stop();
  onMount(()=>{mounted=true;window.addEventListener('pagehide',pageHide);void connect();});
  onDestroy(()=>{disposed=true;mounted=false;if(typeof window!=='undefined')window.removeEventListener('pagehide',pageHide);stop();});
</script>
<section class="rf-remote-files" class:expanded aria-label={native?tr('Файлы RFS API','RFS API files'):tr('Удалённые файлы SFTP','Remote SFTP files')} onkeydown={keydown}>
  <header><div class="files-head"><strong>{native?'RFS API':'SFTP'} · {tr('Файлы','Files')}</strong><span role="status" class:online={state==='connected'} class:failed={state==='error'}>● {status}</span></div><div class="files-actions">
    {#if state==='connected'||state==='connecting'}<button type="button" class="button" onclick={()=>{if(!editor||editor.text===editor.original||confirm(tr('Отбросить изменения?','Discard changes?')))stop();}}>{tr('Отключиться','Disconnect')}</button>{:else}<button type="button" class="button primary" disabled={!allowed} onclick={connect}>{tr('Подключиться','Connect')}</button>{/if}
    <button type="button" class="button" onclick={()=>expanded=!expanded}>{expanded?tr('Свернуть','Restore'):tr('Развернуть','Expand')}</button><button type="button" class="button" onclick={()=>{if(!editor||editor.text===editor.original||confirm(tr('Отбросить изменения?','Discard changes?')))close();}}>{tr('Закрыть файлы','Close files')}</button>
  </div></header>
  {#if problem}<p class="files-error" role="alert">{errorText(problem)}</p>{/if}
  {#if notice}<small role="status" class="files-ok">{notice}</small>{/if}
  {#if state==='connected'}
    <div class="files-toolbar"><div class="mode-switch"><button class:chosen={view==='commander'} disabled={!ready} onclick={()=>setView('commander')}>◫ Commander</button><button class:chosen={view==='explorer'} disabled={!ready} onclick={()=>setView('explorer')}>☷ {tr('Проводник','Explorer')}</button></div><span class="spacer"></span><button class="button" disabled={!ready} onclick={refresh}>↻ {tr('Обновить','Refresh')}</button>{#if view==='commander'}<button class="button" disabled={!ready} onclick={()=>{panes=[panes[1],panes[0]];active=1-active;savePrefs();}}>⇄ {tr('Поменять панели','Swap panels')}</button>{/if}<label class="check"><input type="checkbox" bind:checked={showHidden} onchange={()=>{panes=panes.map(p=>({...p,selected:[],anchor:''}));savePrefs();}}/>{tr('Скрытые','Hidden')}</label></div>
    <div class="files-toolbar"><button class="button" disabled={!ready||!panel.path} onclick={()=>action('mkdir')}>＋ {tr('Новая папка','New folder')}</button><button class="button" disabled={!ready||!panel.path} onclick={()=>action('touch')}>＋ {tr('Новый файл','New file')}</button><button class="button primary" disabled={!ready||!panel.path} onclick={()=>chooser?.click()}>{tr('Загрузить файл','Upload file')}</button><input type="file" multiple class="hidden" bind:this={chooser} onchange={upload}/><button class="button" disabled={!ready||!panel.path} onclick={markBookmark}>{bookmarks.includes(panel.path)?'★':'☆'} {tr('Закладка','Bookmark')}</button>{#if bookmarks.length}<select class="rfu-control" aria-label={tr('Закладки','Bookmarks')} onchange={e=>{if(e.currentTarget.value)navigate(active,e.currentTarget.value);e.currentTarget.value='';}}><option value="">{tr('Закладки','Bookmarks')}</option>{#each bookmarks as p}<option value={p}>{p}</option>{/each}</select>{/if}</div>
    {#if pending}<div class="files-progress" role="status"><span>{label(activeOp)}{#if total>0} · {bytes(progress)} / {bytes(total)}{/if}</span>{#if total>0}<progress max={total} value={progress}></progress>{:else}<progress></progress>{/if}<button type="button" class="button" onclick={()=>stop('closed','SFTP_CANCELLED')}>{tr('Отменить операцию','Cancel operation')}</button></div>{/if}
    <div class="workspace" class:commander={view==='commander'}>
      {#if view==='explorer'}<aside class="file-tree"><strong>{tr('Каталоги','Folders')}</strong>{#each treeRows(tree,treeOpen) as n (n.path)}<div class="tree-row" style:padding-left={Math.min(n.depth,12)*12+'px'}><button class="tree-toggle" disabled={!ready} onclick={()=>toggleTree(n.path)} aria-label={tr('Раскрыть','Expand')+' '+n.path}>{treeOpen[n.path]?'▾':'▸'}</button><button class:chosen={panel.path===n.path} class:drop-target={over==='tree:'+n.path} disabled={!ready} onclick={()=>navigate(active,n.path)} ondragover={e=>dragOver(e,'tree:'+n.path)} ondrop={e=>drop(e,n.path)} title={n.path}>📁 {n.path==='/'?'/':n.path.split('/').pop()}</button></div>{/each}</aside>{/if}
      {#each (view==='commander'?[0,1]:[0]) as i (i)}
        {@const p=panes[i]}
        <div class="file-pane" class:active={active===i} class:drop-target={over==='pane:'+i} ondragover={e=>dragOver(e,'pane:'+i)} ondrop={e=>drop(e,p.path)} onfocusin={()=>active=i}>
          <div class="pane-nav"><button disabled={!ready||p.index<=0} onclick={()=>history(i,-1)} title={tr('Назад','Back')}>‹</button><button disabled={!ready||p.index>=p.history.length-1} onclick={()=>history(i,1)} title={tr('Вперёд','Forward')}>›</button><button disabled={!ready||p.path==='/'} onclick={()=>navigate(i,p.path+'/..')} title={tr('Вверх','Up')}>↑</button><form onsubmit={e=>{e.preventDefault();navigate(i,p.input);}}><input class="rfu-control mono" value={p.input} oninput={e=>patchPane(i,{input:e.currentTarget.value})} aria-label={tr('Путь','Path')+' '+(i+1)} disabled={!ready}/><button type="submit" disabled={!ready}>{tr('Перейти','Go')}</button></form></div>
          <div class="crumbs">{#each breadcrumb(p.path) as crumb}<button disabled={!ready} onclick={()=>navigate(i,crumb.path)} title={crumb.path}>{crumb.label}</button>{/each}</div>
          <input class="rfu-control filter" value={p.filter} oninput={e=>patchPane(i,{filter:e.currentTarget.value,selected:[],anchor:''})} placeholder={tr('Фильтр файлов','Filter files')} aria-label={tr('Фильтр файлов','Filter files')+' '+(i+1)}/>
          {#if p.stale}<p class="files-error">{tr('Список устарел — обновите','Listing is stale — refresh')}</p>{/if}
          <div class="files-table"><div class="files-row files-columns">{#each [['name',tr('Имя','Name')],['size',tr('Размер','Size')],['modified',tr('Изменён','Modified')],['mode',tr('Права','Mode')]] as [key,title]}<button onclick={()=>sort(i,key)}>{title}{p.sort===key?(p.dir===1?' ↑':' ↓'):''}</button>{/each}</div>
            {#if p.path&&p.path!=='/'}<button type="button" class="files-row parent" disabled={!ready} onclick={()=>navigate(i,p.path+'/..')}><span>📁 ..</span><span>—</span><span>—</span><span>—</span></button>{/if}
            {#each rowsOf(p,showHidden) as e (e.name)}<button type="button" class="files-row" class:selected={p.selected.includes(e.name)} class:drop-target={over===i+':'+e.name} draggable={ready&&!p.stale} disabled={!ready||p.stale} onclick={event=>pick(i,e,event)} ondblclick={()=>openEntry(i,e)} oncontextmenu={event=>context(event,i,e)} ondragstart={event=>dragStart(event,i,e)} ondragend={dragEnd} ondragover={event=>{if(e.kind==='directory')dragOver(event,i+':'+e.name);}} ondrop={event=>{if(e.kind==='directory')drop(event,joinPath(p.path,e.name));}}><span class="entry-name">{e.kind==='directory'?'📁':e.kind==='file'?'📄':'↗'} {e.name}</span><span>{e.kind==='file'?bytes(e.size):'—'}</span><span>{e.modified?new Date(e.modified).toLocaleString(locale==='ru'?'ru-RU':'en-GB'):'—'}</span><span class="mono">{String(e.mode).padStart(3,'0')}</span></button>{:else}<p class="files-empty">{pending?tr('Загрузка…','Loading…'):tr('Нет записей','No entries')}</p>{/each}
          </div>
          <div class="pane-status"><span>{p.rows.length} {tr('объектов','items')} · {p.selected.length} {tr('выбрано','selected')}</span><span>{p.path||'—'}</span></div>
          <div class="drop-zone" class:drop-target={over==='drop:'+i} ondragover={e=>dragOver(e,'drop:'+i)} ondrop={e=>drop(e,p.path)}>⇩ {tr('Перетащите файлы сюда','Drop files here')} · {p.path||'—'}</div>
        </div>
      {/each}
    </div>
    <div class="files-toolbar" class:context-open={menu}><small>{menu?tr('Действия с выбранным','Selected item actions'):item?.name||tr('Выберите объект','Select an item')}</small><button class="button" disabled={!ready||!item||item.kind!=='directory'} onclick={()=>openEntry(active,item)}>{tr('Открыть','Open')}</button><button class="button" disabled={!ready||!picked.length} onclick={()=>action('download')}>{tr('Скачать','Download')}</button><button class="button" disabled={!ready||item?.kind!=='file'||item.size>EDIT} onclick={()=>openEntry(active,item,true)}>F3 {tr('Просмотр','View')}</button><button class="button" disabled={!ready||item?.kind!=='file'||item.size>EDIT} onclick={()=>openEntry(active,item)}>{tr('Редактировать текст','Edit text')}</button><button class="button" disabled={!ready||!item} onclick={()=>action('rename')}>{tr('Переименовать','Rename')}</button><button class="button" disabled={!ready||!item} onclick={()=>action('properties')}>{tr('Свойства','Properties')}</button><button class="button" disabled={!ready||!picked.length} onclick={()=>clip(false)}>{tr('Копировать','Copy')}</button><button class="button" disabled={!ready||!picked.length} onclick={()=>clip(true)}>{tr('Вырезать','Cut')}</button><button class="button" disabled={!ready||!clipboard} onclick={paste}>{tr('Вставить','Paste')}</button><button class="button danger" disabled={!ready||!picked.length} onclick={()=>action('remove')}>{tr('Удалить','Delete')}</button>{#if menu}<button class="button" onclick={()=>menu=false}>×</button>{/if}</div>
    {#if menu}<div class="context-backdrop" role="presentation" onclick={()=>menu=false} oncontextmenu={e=>{e.preventDefault();menu=false;}}></div><div class="context-menu" style:left={menuX+'px'} style:top={menuY+'px'} aria-label={tr('Контекстное меню','Context menu')}>
      <button disabled={!item} onclick={()=>{menu=false;openEntry(active,item);}}>{tr('Открыть','Open')}</button><button disabled={!item||item.kind!=='file'||item.size>EDIT} onclick={()=>{menu=false;openEntry(active,item);}}>{tr('Редактировать','Edit')}</button><button onclick={()=>{menu=false;action('download');}}>{tr('Скачать','Download')}</button><button onclick={()=>{menu=false;clip(false);}}>{tr('Копировать','Copy')}</button><button onclick={()=>{menu=false;clip(true);}}>{tr('Вырезать','Cut')}</button><button disabled={!clipboard} onclick={()=>{menu=false;paste();}}>{tr('Вставить','Paste')}</button><button disabled={!item} onclick={()=>{menu=false;action('rename');}}>{tr('Переименовать','Rename')}</button><button disabled={!item} onclick={()=>{menu=false;action('properties');}}>{tr('Свойства','Properties')}</button><button class="danger" onclick={()=>{menu=false;action('remove');}}>{tr('Удалить','Delete')}</button>
    </div>{/if}
    {#if view==='commander'}<div class="commander-keys"><button disabled={!ready||item?.kind!=='file'||item.size>EDIT} onclick={()=>openEntry(active,item,true)}><kbd>F3</kbd> {tr('Просмотр','View')}</button><button disabled={!ready||item?.kind!=='file'||item.size>EDIT} onclick={()=>openEntry(active,item)}><kbd>F4</kbd> {tr('Правка','Edit')}</button><button disabled={!ready||!picked.length} onclick={()=>other(false)}><kbd>F5</kbd> {tr('Копировать','Copy')}</button><button disabled={!ready||!picked.length} onclick={()=>other(true)}><kbd>F6</kbd> {tr('Перенести','Move')}</button><button disabled={!ready} onclick={()=>action('mkdir')}><kbd>F7</kbd> {tr('Папка','Folder')}</button><button class="danger" disabled={!ready||!picked.length} onclick={()=>action('remove')}><kbd>F8</kbd> {tr('Удалить','Delete')}</button></div>{/if}

    {#if dialog}<div class="files-dialog"><strong>{label(dialog.op)}</strong><label>{dialog.op==='rename'?tr('Новый путь или имя','New path or name'):tr('Имя','Name')}<input class="rfu-control" bind:value={dialogValue}/></label><div class="files-actions"><button class="button primary" disabled={!ready} onclick={apply}>{tr('Подтвердить','Confirm')}</button><button class="button" onclick={()=>dialog=null}>{tr('Отмена','Cancel')}</button></div></div>{/if}
    {#if editor}<FileEditorDrawer file={editor.file} bind:content={editor.text} dirty={editor.text!==editor.original} readOnly={editor.readonly||working} busy={working} {locale} contentLabel={tr('Содержимое файла','File contents')} lineEnding={editor.crlf?'CRLF':'LF'} note={tr('Перед заменой сохраняется скрытая копия прежних байтов (0600) рядом с файлом; копии удаляются вручную. ACL, xattrs и hard links не сохраняются. Смешанные окончания строк — только просмотр.','A hidden backup of previous bytes (0600) is kept alongside the file; remove backups manually. ACLs, xattrs and hard links are not preserved. Mixed line endings are read-only.')} onSave={saveEdit} onClose={()=>editor=null}/>{/if}
    {#if properties}<FilePropertiesModal entry={properties} writable={ready&&['file','directory'].includes(properties.kind)} {locale} hashKinds={['sha256']} onHash={propertyHash} canHash={ready&&properties.size<=MAX} downloadURL={null} onDownload={propertyDownload} canDownload={ready&&properties.size<=MAX} canEdit={ready&&properties.size<=EDIT} onClose={()=>properties=null} onEdit={propertyEdit} onApplyMode={propertyMode}/>{/if}
  {/if}
    {#if queue.length}<div class="queue"><div class="files-toolbar"><strong>{tr('Очередь','Queue')}</strong><span>{queue.filter(q=>q.status==='done').length}/{queue.length}</span><span class="spacer"></span>{#if !working}<button class="button" onclick={()=>queue=[]}>{tr('Очистить','Clear')}</button>{/if}</div>{#each queue as q (q.id)}<div class="queue-row"><span title={q.name}>{label(q.op)} · {q.name}</span><small class:online={q.status==='done'} class:failed={q.status==='failed'}>{({queued:tr('В очереди','Queued'),running:tr('Выполняется','Running'),done:tr('Готово','Done'),failed:tr('Ошибка','Failed'),skipped:tr('Пропущено','Skipped'),cancelled:tr('Отменено','Cancelled'),unknown:tr('Исход неизвестен — обновите список','Outcome unknown — refresh listing')})[q.status]}</small></div>{/each}</div>{/if}
  <footer><small>{tr('32 МиБ/файл · UTF-8 256 КиБ · одна операция · очередь до 64 файлов · копирование обычных файлов; без рекурсивных операций. Копии сохраняют обычные права, но не владельца, время, ACL/xattrs. Сессия до 30 минут.','32 MiB/file · UTF-8 256 KiB · one operation · queue up to 64 files · regular-file copy; no recursive operations. Copies preserve ordinary mode, not owner, time or ACLs/xattrs. Session up to 30 minutes.')}</small></footer>
</section>
<style>
  .rf-remote-files{width:100%;min-width:0;box-sizing:border-box;border:1px solid var(--rf-d2-border);border-radius:8px;padding:10px;display:grid;gap:8px;background:var(--rf-bg,#0b0d10)}header,.files-head,.files-actions,.files-toolbar,.files-progress,.pane-nav,.crumbs,.mode-switch,.commander-keys,.pane-status{display:flex;align-items:center;gap:6px;flex-wrap:wrap}header{justify-content:space-between}.files-head span{font-size:.82rem;color:#9099a5}.online,.files-ok{color:var(--rf-success,#42bc88)!important}.failed,.files-error,.danger{color:#e56b67!important}.files-error{margin:0}.spacer{flex:1}.hidden{display:none}.check{display:flex;align-items:center;gap:4px;font-size:.75rem}.files-progress progress{flex:1;min-width:100px}.workspace{display:grid;grid-template-columns:minmax(120px,22%) minmax(0,1fr);gap:8px;min-width:0}.workspace.commander{grid-template-columns:repeat(2,minmax(0,1fr))}.file-tree,.file-pane{min-width:0;border:1px solid var(--rf-d2-border);border-radius:6px;overflow:hidden}.file-tree{padding:6px;max-height:58vh;overflow:auto}.file-tree strong{display:block;font-size:.75rem;margin-bottom:6px}.tree-row{display:flex;gap:2px;white-space:nowrap}.tree-row button{overflow:hidden;text-overflow:ellipsis;text-align:left}.tree-toggle{flex:0 0 24px}.file-pane{display:flex;flex-direction:column;gap:4px;padding:5px}.file-pane.active{border-color:var(--rf-accent,#42bc88)}.pane-nav form{flex:1;display:flex;gap:4px;min-width:100px}.pane-nav form input{flex:1;min-width:0}.pane-nav button,.crumbs button,.tree-row button,.mode-switch button,.commander-keys button,.files-columns button{border:1px solid var(--rf-d2-border);background:var(--rf-surface,#171b21);color:inherit;border-radius:4px;padding:5px 7px;font:inherit;font-size:.73rem;cursor:pointer}.crumbs{gap:2px;min-height:24px}.crumbs button{border:0;background:transparent;padding:3px}.chosen{background:var(--rf-accent-soft,#214232)!important;box-shadow:inset 0 -2px var(--rf-accent,#42bc88)}.filter{width:100%;box-sizing:border-box}.files-table{height:42vh;min-height:220px;overflow:auto;border:1px solid var(--rf-d2-border);border-radius:4px}.files-row{width:100%;display:grid;grid-template-columns:minmax(125px,1fr) 75px minmax(120px,145px) 48px;gap:5px;align-items:center;text-align:left;background:transparent;color:inherit;padding:6px;border:0;border-bottom:1px solid var(--rf-d2-border);font:inherit;font-size:.73rem;min-width:380px;box-sizing:border-box}.files-row.selected{background:var(--rf-accent-soft,#214232);box-shadow:inset 3px 0 var(--rf-accent,#42bc88)}button.files-row:hover{background:var(--rf-hover,#1e262b)}.files-columns{font-weight:600;position:sticky;top:0;background:var(--rf-surface,#171b21);z-index:1}.files-columns button{border:0;padding:2px;text-align:left;background:transparent}.entry-name{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.parent{opacity:.8}.files-empty{padding:10px;color:#9099a5}.pane-status{font-size:.68rem;color:var(--rf-muted,#9099a5);justify-content:space-between;overflow-wrap:anywhere}.drop-zone{padding:10px;border:1px dashed var(--rf-d2-border);border-radius:5px;text-align:center;font-size:.74rem;overflow-wrap:anywhere}.drop-target{outline:2px solid var(--rf-accent,#42bc88);outline-offset:-2px;background:var(--rf-accent-soft,#214232)!important}.files-dialog,.queue{display:grid;gap:6px;border:1px solid var(--rf-d2-border);padding:10px;border-radius:6px}.files-dialog label{display:grid;gap:4px}.queue{max-height:210px;overflow:auto}.queue-row{display:flex;justify-content:space-between;gap:8px;font-size:.75rem}.queue-row span{overflow:hidden;text-overflow:ellipsis;white-space:nowrap}.commander-keys button{flex:1;min-width:80px}.context-backdrop{position:fixed;inset:0;z-index:930}.context-menu{position:fixed;z-index:931;display:grid;min-width:205px;max-width:95vw;background:var(--rf-surface,#171b21);border:1px solid var(--rf-d2-border);border-radius:6px;padding:4px;box-shadow:0 12px 30px #0008}.context-menu button{text-align:left;color:inherit;background:transparent;border:0;padding:7px 10px;cursor:pointer}.context-menu button:hover{background:var(--rf-hover,#1e262b)}.context-open{border:1px solid var(--rf-accent,#42bc88);padding:6px;border-radius:5px}.mono{font-family:"Roboto Mono",Consolas,monospace}.rf-remote-files button:disabled{opacity:.5;cursor:not-allowed}.expanded{position:fixed;inset:12px;width:auto;z-index:900;overflow:auto;align-content:start;box-shadow:0 0 0 100vmax #0009}.expanded .files-table{height:54vh}.expanded .file-tree{max-height:70vh}@media(max-width:850px){.workspace.commander{grid-template-columns:1fr}.workspace{grid-template-columns:1fr}.file-tree{max-height:140px}.expanded{inset:4px}.files-table{height:34vh}}
</style>


