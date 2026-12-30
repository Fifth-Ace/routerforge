<script>
  import {onMount} from 'svelte';
  export let req, connectionId, generation, locale;
  let state=null;
  $: tr=(ru,en)=>locale==='en'?en:ru;

  onMount(()=>{
    const lifetime=new AbortController();
    let timer;
    async function read(){
      const signal=lifetime.signal;
      try{
        const catalog=await req('/api/platform/foundation/catalog',{signal});
        if(catalog.current.generation!==undefined&&catalog.current.generation!==generation)throw Error('CATALOG_CHANGED');
        const reply=await req('/api/modules/server-manager/management-backup',{method:'POST',
          headers:{'Content-Type':'application/json'},body:JSON.stringify({connectionId,etag:catalog.current.etag,
            request:{action:'management-status'}}),signal});
        state=reply.ok&&typeof reply.result?.fullAccess==='boolean'?reply.result.fullAccess:null;
      }catch{state=null;}
      if(!signal.aborted)timer=setTimeout(read,15000);
    }
    void read();
    return ()=>{lifetime.abort();clearTimeout(timer);};
  });
</script>

<small>{tr('Полный доступ','Full access')} · {state===true?tr('Включён','Enabled'):state===false?tr('Выключен','Disabled'):tr('Статус недоступен','Status unavailable')}</small>


