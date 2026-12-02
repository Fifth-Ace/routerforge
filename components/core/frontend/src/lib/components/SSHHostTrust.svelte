<script>
  import { onDestroy } from 'svelte';
  export let connectionId;
  export let locale = 'ru';
  export let secure = false;
  export let localHTTP = false;
  export let disabled = false;
  export let req;

  let opened = false, busy = false, result = null, issue = '', fingerprint = '', etag = '', controller;
  let tr;
  $: tr = locale === 'en' ? (ru,en)=>en : (ru,en)=>ru;
  $: status = result?.state;
  $: label = ({untrusted:tr('Нет доверия','Not trusted'),trusted:tr('Ключ сохранён, ещё не проверен','Key stored, not checked'),match:tr('Ключ совпадает','Key matches'),changed:tr('ВНИМАНИЕ: ключ изменился','WARNING: key changed'),'binding-changed':tr('Адрес подключения изменился','Connection binding changed')})[status] || '';
  $: cli = '/opt/bin/routerforge-server-manager --ssh-host-trust '+connectionId+' --ssh-host-action ';
  onDestroy(()=>controller?.abort());

  function close(){ controller?.abort(); opened=false; result=null; issue=''; fingerprint=''; etag=''; }
  async function toggle(){
    if(opened){close();return;}
    opened=true;
    if(secure)await action('status');
  }
  async function action(kind){
    if(!opened||!secure||disabled||busy)return;
    if(kind==='trust'&&(result?.state!=='untrusted'||!result.observedFingerprint||fingerprint.trim()!==result.observedFingerprint))return;
    if(kind==='forget'&&!result?.storedFingerprint)return;
    const confirmed=kind==='trust'?fingerprint.trim():kind==='forget'?result.storedFingerprint:'';
    if(kind==='trust'&&!confirm(tr('Сохранить независимо проверенный ключ для ','Trust independently verified key for ')+result.host+':'+result.port+'?\n'+confirmed))return;
    if(kind==='forget'&&!confirm(tr('Отозвать доверие к сохранённому ключу? Новое подключение потребует отдельной сверки.','Forget the stored host key? A new connection will require independent verification.')+'\n'+confirmed))return;
    busy=true;issue='';
    const c=new AbortController();controller=c;
    const timer=setTimeout(()=>c.abort(),12000);
    try{
      if(kind==='status'){
        const catalog=await req('/api/platform/foundation/catalog',{signal:c.signal});
        etag=catalog.current.etag;
      }
      if(!etag)throw Error('SSH_CATALOG_CHANGED');
      const next=await req('/api/modules/server-manager/ssh-host-trust',{method:'POST',signal:c.signal,headers:{'Content-Type':'application/json'},body:JSON.stringify({connectionId,etag,action:kind,confirm:connectionId,fingerprint:confirmed})});
      if(!['untrusted','trusted','match','changed','binding-changed'].includes(next.state))throw Error('SSH_TRUST_CONTRACT');
      if(!c.signal.aborted){result=next;fingerprint='';}
    }catch(e){if(!c.signal.aborted){issue=e.message;result=null;etag='';fingerprint='';}}
    finally{clearTimeout(timer);if(controller===c)busy=false;}
  }
</script>

<div class="ssh-trust">
  <button type="button" class="button" aria-expanded={opened} disabled={disabled||busy} onclick={toggle}>{tr('Доверие SSH','SSH host trust')}</button>
  {#if opened}
    <div class="ssh-body">
      {#if secure && localHTTP}<small>{tr('Локальный HTTP: данные передаются без транспортного шифрования.','Local HTTP: data is transmitted without transport encryption.')}</small>{/if}
      <small>{tr('Ключ сервера проверяется до аутентификации. Сверяйте fingerprint через независимый доверенный канал.','The host key is checked before authentication. Verify its fingerprint through an independent trusted channel.')}</small>
      {#if !secure}
        <p>{tr('Управление доверием доступно по внутреннему IP или через HTTPS с авторизацией root. Иначе используйте локальную команду на роутере.','Trust management is available on the private IP or over HTTPS with root authentication. Otherwise use the local router command.')}</p>
        <code>{cli+'probe'}</code>
        <small>{tr('После независимой сверки используйте trust с точным fingerprint; status показывает сохранённый ключ, forget отзывает доверие.','After independent verification use trust with the exact fingerprint; status shows the stored key, forget revokes trust.')}</small>
        <code>{cli+"trust --ssh-host-fingerprint 'SHA256:...'"}</code>
        <code>{cli+'status'}</code>
        <code>{cli+"forget --ssh-host-fingerprint 'SHA256:...'"}</code>
      {:else}
        {#if issue}<p role="alert" class="ssh-warning">{issue}</p>{/if}
        {#if busy}<small role="status">{tr('Проверка…','Checking…')}</small>{/if}
        {#if result}
          <strong>{result.host}:{result.port}</strong>
          <span class:ssh-warning={status==='changed'||status==='binding-changed'} role="status">{label}</span>
          {#if result.storedFingerprint}<small>{tr('Сохранённый ключ','Stored key')} · {result.storedAlgorithm}</small><code>{result.storedFingerprint}</code>{/if}
          {#if result.observedFingerprint}<small>{tr('Полученный ключ','Observed key')} · {result.observedAlgorithm}</small><code>{result.observedFingerprint}</code>{/if}
          {#if status==='changed'||status==='binding-changed'}<p class="ssh-warning">{tr('Подключение заблокировано. Не заменяйте ключ без независимой проверки причины изменения.','Connection blocked. Do not replace the key until the cause has been independently verified.')}</p>{/if}
          {#if status==='untrusted'&&result.observedFingerprint}
            <label>{tr('Независимо проверенный fingerprint','Independently verified fingerprint')}<input class="rfu-control" maxlength="50" autocomplete="off" spellcheck="false" bind:value={fingerprint} disabled={busy||disabled}/></label>
            <button type="button" class="button primary" disabled={busy||disabled||fingerprint.trim()!==result.observedFingerprint} onclick={()=>action('trust')}>{tr('Подтвердить доверие','Trust verified key')}</button>
          {/if}
          <div class="ssh-actions">
            <button type="button" class="button" disabled={busy||disabled||!result.enabled} onclick={()=>action('probe')}>{tr('Проверить ключ сервера','Check server key')}</button>
            {#if result.storedFingerprint}<button type="button" class="button" disabled={busy||disabled} onclick={()=>action('forget')}>{tr('Отозвать доверие','Forget trusted key')}</button>{/if}
          </div>
        {:else if !busy}<button type="button" class="button" disabled={disabled} onclick={()=>action('status')}>{tr('Получить состояние','Read trust state')}</button>{/if}
      {/if}
    </div>
  {/if}
</div>
<style>
  .ssh-trust,.ssh-body{display:grid;gap:8px;min-width:0;justify-items:start}
  .ssh-body{border:1px solid var(--rf-d2-border);border-radius:8px;padding:10px;width:100%;box-sizing:border-box}
  .ssh-body p{margin:0;font-size:.83rem}
  .ssh-body code{overflow-wrap:anywhere;word-break:break-word;max-width:100%;font-size:.78rem;user-select:all}
  .ssh-body label{display:grid;gap:4px;width:100%;font-size:.82rem;min-width:0}
  .ssh-body input{width:100%;min-width:0;box-sizing:border-box}
  .ssh-actions{display:flex;flex-wrap:wrap;gap:8px}
  .ssh-warning{color:#e6a14b;font-weight:600}
</style>
