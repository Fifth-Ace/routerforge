<script>
  import { onDestroy } from 'svelte';
  export let connectionId;
  export let locale = 'ru';
  export let secure = false;
  export let disabled = false;
  export let req;
  export let change = (next,action) => {};
  export let openSignal = 0;
  let seenSignal = 0, editing = false, removeConfirm = false;
  $: if (openSignal !== seenSignal) { seenSignal=openSignal; if (openSignal && secure) void openProfile(); }
  async function openProfile(){opened=true;editing=false;await action('status');}
  let opened = false, busy = false, result = null, issue = '', etag = '', controller;
  let username = '', method = 'password', password = '', privateKey = '', passphrase = '';
  let tr;
  $: tr = locale === 'en' ? (ru,en)=>en : (ru,en)=>ru;
  $: label = ({'trust-required':tr('Сначала подтвердите доверие к SSH-ключу','Trust the SSH host key first'),empty:tr('Профиль не сохранён','No profile stored'),stored:tr('Профиль сохранён','Profile stored'),'binding-changed':tr('Привязка изменена. Удалите старый профиль.','Binding changed. Remove the old profile.'),removed:tr('Профиль удалён','Profile removed')})[result?.state] || '';
  function wipe(){username='';password='';privateKey='';passphrase='';method='password';}
  function close(){controller?.abort();opened=false;result=null;issue='';etag='';busy=false;editing=false;removeConfirm=false;wipe();}
  onDestroy(close);
  $: if(!secure && opened){controller?.abort();result=null;etag='';wipe();}
  async function toggle(){if(opened){close();return;}if(secure)await openProfile();else opened=true;}
  async function action(kind){
    if(!opened||!secure||disabled||busy)return;
    if(kind==='save'&&(!result?.enabled||!result.fingerprint||!['empty','stored'].includes(result.state)||!username.trim()||!(method==='password'?password:privateKey)))return;
    if(kind==='remove'&&!result?.revision)return;
    if(kind==='remove'&&!removeConfirm){removeConfirm=true;return;}
    removeConfirm=false;
    busy=true;issue='';const c=new AbortController();controller=c;const timer=setTimeout(()=>c.abort(),12000);
    try{
      if(kind==='status'){const cat=await req('/api/platform/foundation/catalog',{signal:c.signal});etag=cat.current.etag;}
      if(!etag)throw Error('SSH_CATALOG_CHANGED');
      const profile=kind==='save'?{username:username.trim(),method,password:method==='password'?password:'',privateKey:method==='private-key'?privateKey:'',passphrase:method==='private-key'?passphrase:''}:null;
      const body=JSON.stringify({connectionId,etag,confirm:connectionId,action:kind,revision:kind==='status'?'':result?.revision||'',fingerprint:kind==='save'?result.fingerprint:'',profile});
      wipe();
      const next=await req('/api/modules/server-manager/ssh-credential',{method:'POST',signal:c.signal,headers:{'Content-Type':'application/json'},body});
      if(!['trust-required','empty','stored','binding-changed','removed'].includes(next.state))throw Error('SSH_CREDENTIAL_CONTRACT');
      if(!c.signal.aborted){result=next;editing=next.state==='empty'||next.state==='removed';change(next,kind);}
    }catch{if(!c.signal.aborted){issue=tr('Операция не подтверждена. Обновите состояние.','Operation not confirmed. Refresh status.');result=null;etag='';}}
    finally{wipe();clearTimeout(timer);if(controller===c)busy=false;}
  }
</script>
<div class="ssh-credential">
  <button type="button" class="button" aria-expanded={opened} disabled={disabled||busy} onclick={toggle}>{tr('Учётные данные SSH','SSH credentials')}</button>
  {#if opened}
    <div class="ssh-credential-body">
      {#if !secure}
        <p>{tr('Ввод учётных данных SSH доступен по внутреннему IP или через HTTPS с авторизацией root.','SSH credential entry is available on the private IP or over HTTPS with root authentication.')}</p>
      {:else}
        <small>{tr('Секреты сохраняются на роутере. Проверка входа выполняется по запросу.','Secrets are stored in the router vault. Login is checked on demand.')}</small>
        {#if issue}<p role="alert">{issue}</p>{/if}
        {#if busy}<small role="status">{tr('Выполняется…','Working…')}</small>{/if}
        {#if result}
          <strong role="status">{label}</strong>
          {#if result.method}<small>{result.method==='password'?tr('Пароль','Password'):tr('Приватный ключ','Private key')}</small>{/if}
          {#if result.enabled && result.fingerprint && ['empty','stored'].includes(result.state) && (editing || result.state==='empty')}
            <label>{tr('Имя пользователя','Username')}<input class="rfu-control" bind:value={username} maxlength="128" autocomplete="off" disabled={busy||disabled}/></label>
            <label for={'rf-ssh-method-'+connectionId}><span id={'rf-ssh-method-label-'+connectionId}>{tr('Метод входа','Authentication method')}</span><select id={'rf-ssh-method-'+connectionId} aria-labelledby={'rf-ssh-method-label-'+connectionId} class="rfu-control" bind:value={method} onchange={()=>{password='';privateKey='';passphrase='';}} disabled={busy||disabled}><option value="password">{tr('Пароль','Password')}</option><option value="private-key">{tr('Приватный ключ','Private key')}</option></select></label>
            {#if method==='password'}
              <label>{tr('Пароль SSH','SSH password')}<input type="password" class="rfu-control" bind:value={password} maxlength="1024" autocomplete="new-password" disabled={busy||disabled}/></label>
            {:else}
              <label>{tr('Приватный ключ SSH (PEM / OpenSSH)','SSH private key (PEM / OpenSSH)')}<textarea class="rfu-control" rows="4" maxlength="24576" spellcheck="false" autocomplete="off" bind:value={privateKey} disabled={busy||disabled}></textarea></label>
              <label>{tr('Passphrase (необязательно)','Passphrase (optional)')}<input type="password" class="rfu-control" bind:value={passphrase} maxlength="1024" autocomplete="new-password" disabled={busy||disabled}/></label>
            {/if}
            <button type="button" class="button primary" disabled={busy||disabled||!username.trim()||!(method==='password'?password:privateKey)} onclick={()=>action('save')}>{tr('Сохранить профиль','Save profile')}</button>
          {/if}
          <div class="ssh-profile-actions">
            {#if result.state==='stored'&&!editing}<button type="button" class="button" disabled={busy||disabled} onclick={()=>{editing=true;method=result.method||'password';}}>{tr('Изменить профиль','Edit profile')}</button>{/if}
            {#if result.state==='stored'&&editing}<button type="button" class="button" disabled={busy||disabled} onclick={()=>{editing=false;wipe();}}>{tr('Отмена','Cancel')}</button>{/if}
            {#if result.revision}<button type="button" class="button" disabled={busy||disabled} onclick={()=>action('remove')}>{removeConfirm?tr('Подтвердить удаление','Confirm removal'):tr('Удалить профиль','Remove profile')}</button>{#if removeConfirm}<button type="button" class="button" onclick={()=>removeConfirm=false}>{tr('Отмена','Cancel')}</button>{/if}{/if}
          </div>
        {/if}
        <button type="button" class="button" disabled={busy||disabled} onclick={()=>action('status')}>{tr('Обновить состояние профиля','Refresh profile status')}</button>
      {/if}
    </div>
  {/if}
</div>
<style>
  .ssh-credential,.ssh-credential-body{display:grid;gap:8px;min-width:0;justify-items:start;width:100%;box-sizing:border-box}
  .ssh-credential-body{border:1px solid var(--rf-d2-border);border-radius:8px;padding:10px}
  .ssh-credential-body label{display:grid;gap:4px;width:100%;min-width:0;font-size:.82rem}
  .ssh-credential-body input,.ssh-credential-body select,.ssh-credential-body textarea{width:100%;min-width:0;box-sizing:border-box}
  .ssh-credential-body p{margin:0;font-size:.83rem}
  .ssh-profile-actions{display:flex;flex-wrap:wrap;gap:8px}.ssh-credential-body button:disabled{opacity:.5;cursor:not-allowed;background:transparent;color:inherit}
</style>
