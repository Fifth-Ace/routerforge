<script>
  import { onMount } from 'svelte';
  import BackupIcon from './BackupIcon.svelte';
  import { backupProgress, progressBytes, progressETA } from './backup-progress.mjs';
  export let locale='ru';
  export let mode='job';
  export let job={};
  export let busy=false;
  export let uploading=false;
  export let uploadLoaded=0;
  export let uploadTotal=0;
  export let restoreState='';
  export let statusKnown=true;
  let uploadRate=null;
  let previous=null;
  $: tr=locale==='ru'?((ru,en)=>ru):((ru,en)=>en);
  $: info=backupProgress({locale,mode,job,busy,uploading,uploadLoaded,uploadTotal,uploadRate,restoreState,statusKnown});
  onMount(()=>{
    const timer=setInterval(()=>{
      if(!uploading){previous=null;uploadRate=null;return;}
      const sample={bytes:uploadLoaded,time:performance.now(),total:uploadTotal};
      if(previous&&sample.total===previous.total&&sample.bytes>=previous.bytes&&sample.time>previous.time){
        uploadRate=Math.round((sample.bytes-previous.bytes)*1000/(sample.time-previous.time));
      }else uploadRate=null;
      previous=sample;
    },1000);
    return ()=>clearInterval(timer);
  });
</script>

<section class="op-card" aria-label={info.title} data-testid="backup-operation-progress">
  <div class="op-head">
    <div class="op-icon" class:warn={info.tone==='warning'}>
      <BackupIcon name={info.terminal?(info.tone==='success'?'check':'alert'):mode==='restore'?'restore':'archive'} size={25}/>
    </div>
    <div class="op-heading"><strong>{info.title}</strong><small>{info.hint}</small></div>
    <div class="op-badge" class:warn={info.tone==='warning'} class:quiet={info.tone==='waiting'}>
      {#if info.tone==='success'}{tr('Завершено','Complete')}
      {:else if info.tone==='warning'}{tr('Требует внимания','Needs attention')}
      {:else if info.tone==='ready'}{tr('Готово к запуску','Ready')}
      {:else if info.tone==='waiting'}{tr('Ожидание','Waiting')}
      {:else}<span class="op-dot"></span>{tr('В процессе','In progress')}{/if}
    </div>
  </div>
  {#if info.showBar}
    <div class="op-track-area">
      <div class="op-track-label"><span>{info.percent===null?tr('Текущий этап','Current stage'):tr('Прогресс текущего этапа','Current stage progress')}</span><strong>{info.tone==='waiting'?tr('Ожидание…','Waiting…'):info.percent===null?tr('Выполняется…','Working…'):`${info.percent}%`}</strong></div>
      {#if info.percent===null}
        <div class="op-track unknown"><progress aria-label={tr('Этап выполняется','Stage in progress')}></progress><span aria-hidden="true"></span></div>
      {:else}
        <div class="op-track"><progress max={info.total} value={info.bytes} aria-label={tr('Прогресс текущего этапа','Current stage progress')}></progress></div>
      {/if}
    </div>
  {/if}
  {#if info.showMetrics}
    <div class="op-metrics">
      <div><small>{tr('Обработано','Processed')}</small><strong>{progressBytes(info.bytes)}{#if info.total!==null}<span> / {progressBytes(info.total)}</span>{/if}</strong></div>
      <div><small>{tr('Скорость','Speed')}</small><strong>{info.rate===null?'—':`${progressBytes(info.rate)}/s`}</strong></div>
      <div><small>{tr('Осталось на этапе','Stage ETA')}</small><strong>{progressETA(info.eta,locale)}</strong></div>
      {#if info.entries!==null}<div><small>{tr('Объектов','Entries')}</small><strong>{info.entries.toLocaleString(locale==='ru'?'ru-RU':'en-GB')}</strong></div>{/if}
    </div>
    {#if info.total===null}<small class="op-note">{tr('Общий объём этого этапа пока неизвестен. Показываем фактически обработанные данные.','The total size of this stage is unknown. Showing actual processed data.')}</small>{/if}
  {/if}
  <ol class="op-steps" aria-label={tr('Этапы операции','Operation stages')}>
    {#each info.steps as step,i}
      <li class:done={step.status==='done'} class:active={step.status==='active'} class:ready={step.status==='ready'} class:waiting={step.status==='waiting'} class:warn={step.status==='warning'} aria-current={['active','ready','waiting'].includes(step.status)?'step':undefined}>
        <span class="op-marker" aria-hidden="true">{#if step.status==='done'}<BackupIcon name="check" size={19}/>{:else if step.status==='warning'}<BackupIcon name="alert" size={18}/>{:else if step.status==='active'}<span class="op-spinner"></span>{:else}{i+1}{/if}</span>
        <span class="op-step-title">{step.label}</span>
        <small>{step.status==='done'?tr('Готово','Done'):step.status==='active'?tr('Выполняется','In progress'):step.status==='ready'?tr('Подтвердите','Confirm'):step.status==='waiting'?tr('Ожидание','Waiting'):step.status==='warning'?tr('Проверьте','Review'):tr('Ожидает','Pending')}</small>
      </li>
    {/each}
  </ol>
</section>

<style>
  .op-card{display:grid;gap:14px;min-width:0;padding:16px;border:1px solid var(--rf-border,#30353a);border-radius:10px;background:var(--rf-surface,var(--panel,#181b1e));color:var(--rf-text,var(--text,#eee));box-sizing:border-box}
  .op-card small{display:block;color:var(--rf-muted,#a0a9b0);font-size:12px;line-height:1.45;overflow-wrap:anywhere}
  .op-head{display:grid;grid-template-columns:42px minmax(0,1fr) auto;gap:12px;align-items:center;min-width:0}
  .op-icon{display:grid;place-items:center;width:42px;height:42px;border-radius:9px;color:var(--rf-accent,#69d84f);background:var(--rf-accent-soft,#1a2d1b);border:1px solid var(--rf-accent-border,#397b30)}
  .op-heading{display:grid;gap:4px;min-width:0}.op-heading strong{font-size:16px;line-height:1.3}
  .op-badge{display:flex;align-items:center;gap:6px;align-self:start;border-radius:6px;padding:5px 8px;font-size:12px;line-height:1.3;color:var(--rf-accent,#69d84f);background:var(--rf-accent-soft,#1a2d1b);border:1px solid var(--rf-accent-border,#397b30)}
  .op-badge.quiet{color:var(--rf-muted,#a0a9b0);background:transparent;border-color:var(--rf-border,#30353a)}
  .op-badge.warn,.op-icon.warn{color:#d6a64c;background:transparent;border-color:#a47c34}
  .op-dot{width:7px;height:7px;border-radius:50%;background:currentColor;flex:none}
  .op-track-area{display:grid;gap:7px}.op-track-label{display:flex;align-items:center;justify-content:space-between;gap:8px;font-size:12px;color:var(--rf-muted,#a0a9b0)}
  .op-track-label strong{color:var(--rf-accent,#69d84f);font-size:14px;font-variant-numeric:tabular-nums}
  .op-track{position:relative;height:10px;min-width:0;overflow:hidden;border-radius:8px;background:var(--rf-surface-2,#30353a);border:1px solid var(--rf-border,#39414b);box-sizing:border-box}
  .op-track progress{display:block;width:100%;height:100%;margin:0;border:0;border-radius:8px;appearance:none;-webkit-appearance:none;background:transparent;accent-color:var(--rf-accent,#69d84f)}
  .op-track progress::-webkit-progress-bar{background:transparent}
  .op-track progress::-webkit-progress-value{background:var(--rf-accent,#69d84f);border-radius:8px;transition:width .25s ease}
  .op-track progress::-moz-progress-bar{background:var(--rf-accent,#69d84f);border-radius:8px}
  .op-track.unknown progress{opacity:0}
  .op-track.unknown>span{position:absolute;inset:0 auto 0 0;width:30%;border-radius:8px;background:var(--rf-accent,#69d84f);pointer-events:none;animation:op-travel 1.8s ease-in-out infinite alternate}
  @keyframes op-travel{from{transform:translateX(-20%)}to{transform:translateX(250%)}}
  .op-metrics{display:grid;grid-template-columns:repeat(auto-fit,minmax(min(100%,140px),1fr));gap:8px}
  .op-metrics>div{min-width:0;display:grid;align-content:start;gap:5px;padding:10px 11px;border:1px solid var(--rf-border,#30353a);background:var(--rf-surface-2,#1b1e22);border-radius:7px}
  .op-metrics strong{font-size:15px;line-height:1.35;font-variant-numeric:tabular-nums;overflow-wrap:anywhere}.op-metrics strong span{font-size:12px;font-weight:400;color:var(--rf-muted,#a0a9b0)}
  .op-note{margin-top:-7px}
  .op-steps{display:grid;gap:0;list-style:none;padding:0;margin:0;border-top:1px solid var(--rf-border,#30353a)}
  .op-steps li{display:grid;grid-template-columns:28px minmax(0,1fr) auto;gap:10px;align-items:center;padding:10px 0;border-bottom:1px solid var(--rf-border,#30353a);color:var(--rf-muted,#a0a9b0)}.op-steps li:last-child{border-bottom:0;padding-bottom:0}
  .op-marker{width:26px;height:26px;box-sizing:border-box;display:grid;place-items:center;border:1px solid var(--rf-border,#30353a);border-radius:50%;font-size:12px;font-variant-numeric:tabular-nums}
  .op-steps .done .op-marker,.op-steps .active .op-marker,.op-steps .ready .op-marker{color:var(--rf-accent,#69d84f);border-color:var(--rf-accent-border,#397b30);background:var(--rf-accent-soft,#1a2d1b)}
  .op-steps .done .op-step-title,.op-steps .active .op-step-title,.op-steps .ready .op-step-title,.op-steps .warn .op-step-title{color:var(--rf-text,var(--text,#eee))}
  .op-steps .active .op-step-title,.op-steps .ready .op-step-title{font-weight:600}.op-steps .active small,.op-steps .ready small{color:var(--rf-accent,#69d84f)}
  .op-steps .warn .op-marker,.op-steps .warn small{color:#d6a64c;border-color:#a47c34}
  .op-spinner{display:block;width:13px;height:13px;border:2px solid currentColor;border-right-color:transparent;border-radius:50%;animation:op-spin .9s linear infinite}
  @keyframes op-spin{to{transform:rotate(360deg)}}
  @media(max-width:520px){.op-card{padding:12px;gap:12px}.op-head{grid-template-columns:36px minmax(0,1fr);gap:8px}.op-icon{width:36px;height:36px}.op-badge{grid-column:2;justify-self:start}.op-metrics{grid-template-columns:repeat(2,minmax(0,1fr))}.op-steps li{grid-template-columns:26px minmax(0,1fr);gap:4px 8px}.op-steps li small{grid-column:2}.op-marker{grid-row:span 2;align-self:center}}
  @media(prefers-reduced-motion:reduce){.op-track.unknown>span,.op-spinner{animation:none}.op-track progress::-webkit-progress-value{transition:none}}
</style>
