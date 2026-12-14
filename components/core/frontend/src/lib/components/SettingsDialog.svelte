<script>
  import { onMount } from 'svelte';
  export let title = '';
  export let locale = 'ru';
  export let busy = false;
  export let close = () => {};
  export let error = '';
  export let returnFocus = null;
  let dialog;
  onMount(() => {
    const opener = returnFocus || document.activeElement;
    const html = document.documentElement;
    const overflow = html.style.overflow;
    dialog.showModal();
    html.style.overflow = 'hidden';
    return () => {
      if (dialog?.open) dialog.close();
      html.style.overflow = overflow;
      if (opener instanceof HTMLElement && opener.isConnected) opener.focus({preventScroll:true});
    };
  });
  function cancel(event) { event.preventDefault(); if (!busy) close(); }
</script>
<dialog bind:this={dialog} class="rf-settings-dialog" aria-label={title} oncancel={cancel}>
  <div class="rf-settings-header">
    <h2>{title}</h2>
    <button class="button rf-settings-close" type="button" aria-label={locale==='en'?'Close dialog':'Закрыть окно'} disabled={busy} onclick={close}>×</button>
  </div>
  <div class="rf-settings-body">
    {#if error}<div class="rf-settings-error" role="alert">{error}</div>{/if}
    <slot />
  </div>
</dialog>
<style>
  .rf-settings-dialog{position:fixed;inset:0;margin:auto;box-sizing:border-box;width:min(760px,calc(100% - 32px));max-width:100%;max-height:calc(100dvh - 32px);padding:0;border:1px solid var(--rf-border,#42464d);border-radius:14px;background:var(--rf-surface,var(--surface,#1c2023));color:var(--rf-text,var(--text,#e8ebee));box-shadow:0 18px 70px #0008;overflow:hidden}
  .rf-settings-dialog[open]{display:flex;flex-direction:column}
  .rf-settings-dialog::backdrop{background:#0009}
  .rf-settings-header{display:flex;align-items:center;justify-content:space-between;gap:12px;padding:14px 18px;border-bottom:1px solid var(--rf-border,#42464d);flex:none}
  .rf-settings-header h2{margin:0;font-size:1.05rem;overflow-wrap:anywhere}
  .rf-settings-close{flex:none;font-size:1.3rem;line-height:1;min-width:36px}
  .rf-settings-body{min-height:0;min-width:0;overflow:auto;overscroll-behavior:contain;padding:16px 18px}
  .rf-settings-error{padding:10px 12px;border:1px solid #e6a14b;border-radius:8px;color:#e6a14b;margin-bottom:12px;overflow-wrap:anywhere}
  @media(max-width:600px){.rf-settings-dialog{width:calc(100% - 16px);max-height:calc(100dvh - 16px)}.rf-settings-header,.rf-settings-body{padding:12px}}
</style>
