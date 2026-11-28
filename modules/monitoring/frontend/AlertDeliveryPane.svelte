<script>
  import {onMount} from 'svelte';
  export let locale='ru';
  let view=null, error='', busy=false, telegram=false, webhook=false, token='', chat='', url='', criticalOnly=true, recovery=false;
  const tr=(ru,en)=>locale==='ru'?ru:en;
  async function request(path,body){const response=await fetch('/api/platform/alert-delivery'+path,body===undefined?{cache:'no-store'}:{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(body)});if(!response.ok)throw new Error(`HTTP ${response.status}`);return response.json();}
  async function refresh(initial=false){try{const v=await request('');view=v;if(initial){telegram=v.telegram;webhook=v.webhook;criticalOnly=v.critical_only;recovery=v.recovery;}error='';}catch(e){error=tr('Настройки доставки недоступны','Delivery settings unavailable');}}
  async function save(){if(busy||!view)return;busy=true;try{view=await request('',{revision:view.revision,telegram,webhook,token:telegram?token:'',chat:telegram?chat:'',url:webhook?url:'',critical_only:criticalOnly,recovery});token='';chat='';url='';error='';}catch(e){error=tr('Сохранение отклонено. Проверьте настройки и обновите состояние.','Save rejected. Check settings and refresh.');}finally{busy=false;}}
  async function test(){busy=true;try{await request('/test',{revision:view.revision});error=tr('Тест поставлен в очередь. Обновите статус доставки.','Test queued. Refresh delivery status.');}catch(e){error=tr('Тест отклонён','Test rejected');}finally{busy=false;}}
  onMount(()=>{refresh(true);});
</script>
<details class="delivery"><summary>{locale==='ru'?'Внешние уведомления':'External notifications'}</summary>
<p>{locale==='ru'?'По умолчанию выключены. Отправляются только метаданные новых событий, без адресов DNS, исходных сообщений и журналов. При сохранении включённого канала заново введите его реквизиты.':'Off by default. Only new event metadata is sent, without DNS addresses, raw messages or logs. Re-enter credentials when saving an enabled channel.'}</p>
{#if view?.available}
<label><input type="checkbox" bind:checked={telegram}/> Telegram</label>
{#if telegram}<label>Bot token <input type="password" autocomplete="new-password" bind:value={token}/></label><label>Chat ID <input type="password" autocomplete="off" bind:value={chat}/></label>{/if}
<label><input type="checkbox" bind:checked={webhook}/> Webhook HTTPS</label>
{#if webhook}<label>URL <input type="password" autocomplete="new-password" bind:value={url}/></label>{/if}
<label><input type="checkbox" bind:checked={criticalOnly}/> {locale==='ru'?'Только критические':'Critical only'}</label>
<label><input type="checkbox" bind:checked={recovery}/> {locale==='ru'?'Восстановления':'Recoveries'}</label>
<p>{locale==='ru'?'Ограничение: публичный IPv4/HTTPS 443; до одной попытки на канал за 30 секунд, без повторов. События сверх лимита пропускаются. Уже начатая отправка может завершиться после отключения.':'Public IPv4/HTTPS 443 only; at most one attempt per channel per 30 seconds, no retries. Excess events are dropped. In-flight delivery may finish after disabling.'}</p>
<div class="buttons"><button onclick={save} disabled={busy||(telegram&&(!token||!chat))||(webhook&&!url)}>{locale==='ru'?'Сохранить':'Save'}</button><button onclick={test} disabled={busy||(!view.telegram&&!view.webhook)}>{locale==='ru'?'Тест':'Test'}</button><button onclick={()=>refresh(false)} disabled={busy}>{locale==='ru'?'Обновить статус':'Refresh status'}</button></div>
<p>{locale==='ru'?'Отправлено / ошибки / пропущено':'Sent / failed / dropped'}: {view.sent} / {view.failed} / {view.dropped} · {view.last_status}</p>
{:else}<p>{locale==='ru'?'Настройки пока недоступны':'Settings unavailable'}</p>{/if}
{#if error}<p role="status">{error}</p>{/if}
</details>
<style>.delivery{border:1px solid var(--line);border-radius:8px;padding:12px;background:var(--panel);color:var(--text)}summary{cursor:pointer;font-weight:600}label{display:flex;align-items:center;gap:8px;margin:8px 0;flex-wrap:wrap}input:not([type=checkbox]){background:var(--panel);color:var(--text);border:1px solid var(--line);padding:6px;border-radius:6px;max-width:100%}.buttons{display:flex;gap:8px;flex-wrap:wrap}button{border:1px solid var(--line);background:var(--panel);color:var(--text);padding:6px 10px;border-radius:6px;cursor:pointer}button:disabled{opacity:.5}p{font-size:12px;color:var(--muted)}</style>
