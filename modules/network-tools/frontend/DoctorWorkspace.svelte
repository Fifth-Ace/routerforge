<script>
  import { onMount } from 'svelte';
  import DistributedDoctor from './DistributedDoctor.svelte';
  import LocalDoctor from './LocalDoctor.svelte';
  export let locale='ru';
  $: tr=locale==='en'?(ru,en)=>en:(ru,en)=>ru;
  let mode='loading',devices=[],issue='',controller,mounted=false,notifySupported=false;
  const base='/api/modules/server-manager';
  async function req(path,opts={}){
    const r=await fetch(path,{credentials:'same-origin',cache:'no-store',...opts});
    let body={};try{body=await r.json();}catch{}
    if(!r.ok){const e=new Error(body.error||`HTTP_${r.status}`);e.status=r.status;throw e;}
    return body;
  }
  async function load(){
    controller?.abort();const c=new AbortController();controller=c;
    mode='loading';devices=[];issue='';notifySupported=false;const timer=setTimeout(()=>c.abort(),10000);
    try{
      const h=await req(base+'/health',{signal:c.signal});
      if(!mounted||controller!==c||c.signal.aborted)return;
      if(h.id!=='server-manager'||h.distributed_doctor!==true){mode='local';return;}
      notifySupported=h.doctor_notifications===true;
      // A protected view is authoritative for the LAN / root-session boundary.
      // Do not turn a rejected remote request into an unprotected local request.
      await req(base+'/network-doctor',{method:'POST',headers:{'Content-Type':'application/json'},body:'{"action":"view"}',signal:c.signal});
      try{const d=await req(base+'/devices',{signal:c.signal});if(!Array.isArray(d.devices))throw Error('CATALOG_CONTRACT');if(mounted&&controller===c)devices=d.devices;}
      catch(e){if(e.status===401||e.status===403)throw e;issue=tr('Каталог SSH временно недоступен. Сохранённые цели доступны.','SSH catalogue temporarily unavailable. Saved checks remain available.');}
      if(mounted&&controller===c&&!c.signal.aborted)mode='distributed';
    }catch(e){if(!mounted||controller!==c)return;
      if(e.status===401||e.status===403){mode='denied';issue=tr('Нужен доверенный локальный доступ или защищённая сессия администратора.','A trusted LAN connection or secure administrator session is required.');}
      else{mode='local';issue=tr('Server Manager недоступен. Доступны ручные проверки с роутера.','Server Manager unavailable. Manual router checks remain available.');}
    }finally{clearTimeout(timer);if(mounted&&controller===c&&mode==='loading'){mode='local';issue=tr('Не удалось получить каталог наблюдателей.','Observer catalogue unavailable.');}}
  }
  onMount(()=>{mounted=true;void load();return()=>{mounted=false;controller?.abort();};});
</script>
<div class="doctor-workspace">
  {#if mode==='loading'}<div class="nt-panel state">{tr('Загрузка точек наблюдения…','Loading observers…')}</div>
  {:else if mode==='denied'}<div class="nt-panel state" role="alert">{issue}<button class="nt-button compact" onclick={load}>{tr('Повторить','Retry')}</button></div>
  {:else if mode==='distributed'}
    {#if issue}<div class="nt-panel state" role="status">{issue}<button class="nt-button compact" onclick={load}>{tr('Обновить точки','Refresh observers')}</button></div>{/if}
    <DistributedDoctor {locale} allowed={true} {req} {devices} {notifySupported}/>
  {:else}
    <div class="nt-panel state"><span>{issue||tr('Локальный режим · удалённые точки требуют Server Manager.','Local mode · remote observers require Server Manager.')}</span><button class="nt-button compact" onclick={load}>{tr('Проверить Server Manager','Check Server Manager')}</button></div>
    <LocalDoctor {locale} {req}/>
  {/if}
</div>
<style>.doctor-workspace{display:grid;gap:12px;min-width:0}.state{display:flex;align-items:center;justify-content:space-between;gap:10px;flex-wrap:wrap;padding:12px;color:var(--rf-muted);font-size:12px}</style>
