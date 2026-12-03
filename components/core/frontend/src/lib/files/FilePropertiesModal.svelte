<script>
  import { bytes } from '$lib/utils.js';
  import { onDestroy } from 'svelte';
  import { t } from '$lib/i18n/index.js';

  export let entry = null;
  export let writable = true;
  export let locale = 'ru';
  export let onClose = () => {};
  export let onEdit = () => {};
  export let onApplyMode = async () => {};
  export let onHash = async (path, kind) => { throw Error('HASH_UNAVAILABLE'); };
  export let hashKinds = ['md5', 'sha256'];
  export let downloadURL = null;
  export let onDownload = null;
  export let canHash = true;
  export let canDownload = true;
  export let canEdit = true;

  let hashBusy = '';
  let hashes = { md5: '', sha256: '' };
  let perm = modeToPerm(entry?.mode || '');
  let applying = false;
  let errorText = '';
  let closing = false;
  let closeTimer = null;

  $: octal = permToOctal(perm);
  $: symbolic = permToSymbolic(perm, entry?.kind === 'directory');

  const filePropertiesCopyKeys = ['title', 'type', 'file', 'directory', 'other', 'size', 'modified', 'path', 'permissions', 'owner', 'group', 'others', 'read', 'write', 'execute', 'apply', 'presets', 'hashes', 'calculate', 'download', 'edit', 'close', 'readonly', 'warningZero', 'warningDir'];
  $: copy = Object.fromEntries(filePropertiesCopyKeys.map((key) => [key, t(locale, `manage.fileProperties.${key}`)]));

  const filePresets = [
    ['0600', 'Private'], ['0644', 'Default'], ['0664', 'Group write'],
    ['0755', 'Executable'], ['0775', 'Group exec']
  ];
  const dirPresets = [['0700', 'Private'], ['0755', 'Default'], ['0775', 'Group write']];

  function modeToPerm(mode) {
    const s = String(mode || '');
    const tail = /^[0-7]{3,4}$/.test(s) ? s.slice(-3).split('').map(v => { const n=Number(v); return `${n&4?'r':'-'}${n&2?'w':'-'}${n&1?'x':'-'}`; }).join('') : (s.length >= 9 ? s.slice(-9) : '---------');
    return {
      ur: tail[0] === 'r', uw: tail[1] === 'w', ux: ['x','s','t'].includes(tail[2]),
      gr: tail[3] === 'r', gw: tail[4] === 'w', gx: ['x','s','t'].includes(tail[5]),
      or: tail[6] === 'r', ow: tail[7] === 'w', ox: ['x','s','t'].includes(tail[8])
    };
  }

  function permToOctal(p) {
    const u = (p.ur ? 4 : 0) + (p.uw ? 2 : 0) + (p.ux ? 1 : 0);
    const g = (p.gr ? 4 : 0) + (p.gw ? 2 : 0) + (p.gx ? 1 : 0);
    const o = (p.or ? 4 : 0) + (p.ow ? 2 : 0) + (p.ox ? 1 : 0);
    return `0${u}${g}${o}`;
  }

  function permToSymbolic(p, directory) {
    return `${directory ? 'd' : '-'}${p.ur?'r':'-'}${p.uw?'w':'-'}${p.ux?'x':'-'}${p.gr?'r':'-'}${p.gw?'w':'-'}${p.gx?'x':'-'}${p.or?'r':'-'}${p.ow?'w':'-'}${p.ox?'x':'-'}`;
  }

  function setPreset(mode) {
    const d = mode.replace(/^0/, '').split('').map(Number);
    perm = {
      ur: !!(d[0]&4), uw: !!(d[0]&2), ux: !!(d[0]&1),
      gr: !!(d[1]&4), gw: !!(d[1]&2), gx: !!(d[1]&1),
      or: !!(d[2]&4), ow: !!(d[2]&2), ox: !!(d[2]&1)
    };
  }

  async function applyMode() {
    if (!writable || applying) return;
    applying = true; errorText = '';
    try { await onApplyMode(octal); }
    catch (error) { errorText = error?.payload?.error || error?.message || String(error); }
    finally { applying = false; }
  }

  async function calculate(kind) {
    if (!entry || entry.kind !== 'file' || hashBusy || !canHash) return;
    hashBusy = kind; errorText = '';
    try {
      const result = await onHash(entry.path, kind);
      hashes = { ...hashes, [kind]: result.digest || '' };
    } catch (error) {
      errorText = error?.payload?.error || error?.message || String(error);
    } finally { hashBusy = ''; }
  }

  function typeLabel() {
    if (entry?.kind === 'file') return copy.file;
    if (entry?.kind === 'directory') return copy.directory;
    return copy.other;
  }

  function animateClose(next = onClose) {
    if (closing) return;
    closing = true;
    clearTimeout(closeTimer);
    closeTimer = setTimeout(() => next(), 260);
  }

  function requestEdit() {
    animateClose(onEdit);
  }
  onDestroy(() => { if (closeTimer !== null) clearTimeout(closeTimer); });
</script>

<div class:closing class="backdrop" onclick={() => animateClose()}></div>
<section class:closing class="properties-drawer" role="dialog" aria-modal="true" aria-label={copy.title}>
  <header>
    <div>
      <strong>{copy.title}</strong>
      <div class="object">
        <span class="icon">{entry?.kind === 'directory' ? '📁' : '📄'}</span>
        <div><b>{entry?.name || ''}</b><small>{entry?.path || ''}</small></div>
      </div>
    </div>
    <button class="close" onclick={() => animateClose()}>×</button>
  </header>

  <div class="body">
    <section class="card facts">
      <div><span>{copy.type}</span><b>{typeLabel()}</b></div>
      <div><span>{copy.size}</span><b>{entry?.kind === 'file' ? bytes(entry?.size || 0) : '—'}</b></div>
      <div><span>{copy.modified}</span><b>{entry?.modified_at ? new Date(entry.modified_at).toLocaleString() : '—'}</b></div>
      <div class="path-row"><span>{copy.path}</span><code>{entry?.path || ''}</code></div>
    </section>

    <section class="card">
      <div class="card-title"><span>🛡</span><b>{copy.permissions} (chmod {octal})</b></div>
      {#if !writable}<div class="readonly-banner">{copy.readonly}</div>{/if}

      <div class="perm-grid">
        <span></span><span>{copy.read}</span><span>{copy.write}</span><span>{copy.execute}</span>
        <b>{copy.owner}</b><input type="checkbox" bind:checked={perm.ur} disabled={!writable}/><input type="checkbox" bind:checked={perm.uw} disabled={!writable}/><input type="checkbox" bind:checked={perm.ux} disabled={!writable}/>
        <b>{copy.group}</b><input type="checkbox" bind:checked={perm.gr} disabled={!writable}/><input type="checkbox" bind:checked={perm.gw} disabled={!writable}/><input type="checkbox" bind:checked={perm.gx} disabled={!writable}/>
        <b>{copy.others}</b><input type="checkbox" bind:checked={perm.or} disabled={!writable}/><input type="checkbox" bind:checked={perm.ow} disabled={!writable}/><input type="checkbox" bind:checked={perm.ox} disabled={!writable}/>
      </div>

      <div class="mode-preview"><code>{octal}</code><code>{symbolic}</code></div>
      <div class="preset-title">{copy.presets}</div>
      <div class="presets">
        {#each (entry?.kind === 'directory' ? dirPresets : filePresets) as [mode, label]}
          <button onclick={() => setPreset(mode)} disabled={!writable} class:active={octal === mode}><b>{mode}</b><span>{label}</span></button>
        {/each}
      </div>

      {#if octal === '0000'}<div class="warn">{copy.warningZero}</div>{/if}
      {#if entry?.kind === 'directory' && !(perm.ux || perm.gx || perm.ox)}<div class="warn">{copy.warningDir}</div>{/if}
      <div class="apply-row"><button class="primary" onclick={applyMode} disabled={!writable || applying}>{applying ? '…' : `${copy.apply} (${octal})`}</button></div>
    </section>

    {#if entry?.kind === 'file'}
      <section class="card">
        <div class="card-title"><span>#</span><b>{copy.hashes}</b></div>
        {#each hashKinds as kind (kind)}
          <div class="hash-row"><span>{kind.toUpperCase()}:</span>{#if hashes[kind]}<code>{hashes[kind]}</code>{:else}<button onclick={() => calculate(kind)} disabled={!!hashBusy || !canHash}>{hashBusy === kind ? '…' : copy.calculate}</button>{/if}</div>
        {/each}
      </section>
    {/if}

    {#if errorText}<div class="error">{errorText}</div>{/if}
  </div>

  <footer>
    <div>
      {#if entry?.kind === 'file'}{#if downloadURL && canDownload}<a class="button" href={downloadURL}>⇩ {copy.download}</a>{:else if onDownload}<button disabled={!canDownload} onclick={onDownload}>⇩ {copy.download}</button>{/if}<button disabled={!canEdit} onclick={requestEdit}>▤ {copy.edit}</button>{/if}
    </div>
    <button onclick={() => animateClose()}>{copy.close}</button>
  </footer>
</section>

<style>
  .backdrop{
    position:fixed;inset:0;z-index:1000;
    background:rgba(0,0,0,.56);
    backdrop-filter:blur(1.5px);
    animation:properties-backdrop-in .30s ease both
  }
  .backdrop.closing{animation:properties-backdrop-out .24s ease both}

  .properties-drawer{
    position:fixed;z-index:1001;top:0;right:0;
    width:min(28rem,calc(100vw - .75rem));height:100vh;
    display:grid;grid-template-rows:auto 1fr auto;
    background:var(--rf-bg,#0d1117);
    color:var(--rf-text,#e6edf3);
    border-left:1px solid var(--rf-border-strong,#30363d);
    border-radius:var(--rf-radius-card,.8rem) 0 0 var(--rf-radius-card,.8rem);
    box-shadow:-24px 0 80px rgba(0,0,0,.46);
    overflow:hidden;
    font-family:Inter,system-ui,sans-serif;
    animation:properties-in .32s cubic-bezier(.22,.72,.2,1) both;
    will-change:transform,opacity
  }
  .properties-drawer.closing{
    pointer-events:none;
    animation:properties-out .24s cubic-bezier(.4,0,.8,.2) both
  }

  @keyframes properties-backdrop-in{from{opacity:0}to{opacity:1}}
  @keyframes properties-backdrop-out{from{opacity:1}to{opacity:0}}
  @keyframes properties-in{from{transform:translateX(46px);opacity:0}to{transform:translateX(0);opacity:1}}
  @keyframes properties-out{from{transform:translateX(0);opacity:1}to{transform:translateX(40px);opacity:0}}

  header{
    display:flex;justify-content:space-between;
    padding:1rem 1rem .85rem;
    border-bottom:1px solid var(--rf-border,#252c34);
    background:var(--rf-surface,#0b0f14)
  }
  header>div>strong{font-size:.94rem}
  .close{font-size:1.25rem;width:2rem;height:2rem;padding:0}

  .object{
    display:flex;gap:.7rem;align-items:center;
    margin-top:.75rem;padding:.7rem;
    border:1px solid var(--rf-border,#28313a);
    background:var(--rf-surface-2,#151b22);
    border-radius:var(--rf-radius-control,.5rem)
  }
  .icon{font-size:1.8rem}
  .object div{min-width:0;display:flex;flex-direction:column;gap:.15rem}
  .object b{font-size:.83rem}
  .object small{
    font:600 .62rem/1.4 "Roboto Mono",monospace;
    color:var(--rf-muted,#7d91a5);
    overflow:hidden;text-overflow:ellipsis
  }

  .body{
    overflow:auto;padding:.75rem;
    display:flex;flex-direction:column;gap:.65rem;
    scrollbar-color:var(--rf-border-strong,#30363d) transparent
  }

  .card{
    border:1px solid var(--rf-border,#29313a);
    border-radius:var(--rf-radius-control,.55rem);
    background:var(--rf-surface,#0f141a);
    padding:.75rem
  }

  .facts{display:grid;grid-template-columns:1fr 1fr;gap:.65rem 1.2rem}
  .facts div{display:flex;justify-content:space-between;gap:1rem}
  .facts span,.preset-title{color:var(--rf-muted,#8292a3);font-size:.67rem}
  .facts b{font-size:.72rem}
  .path-row{grid-column:1/-1}
  .path-row code{
    font-size:.62rem;color:var(--rf-accent,#7bd88f);
    overflow:hidden;text-overflow:ellipsis;white-space:nowrap
  }

  .card-title{display:flex;align-items:center;gap:.4rem;margin-bottom:.75rem;font-size:.72rem}

  .readonly-banner,.warn,.error{
    padding:.5rem .65rem;border-radius:var(--rf-radius-control,.4rem);font-size:.65rem
  }
  .readonly-banner{
    background:var(--rf-accent-soft,#231d38);
    color:var(--rf-text,#e6edf3);
    border:1px solid var(--rf-accent-border,#584b7d)
  }
  .warn{margin-top:.55rem;background:#2b2112;color:#ffd866;border:1px solid #6d5829}
  .error{background:#31181c;color:#ff9da4;border:1px solid #6d363e}

  .perm-grid{
    display:grid;
    grid-template-columns:minmax(5.5rem,1.15fr) repeat(3,minmax(3.6rem,1fr));
    gap:.45rem .5rem;align-items:center
  }
  .perm-grid>span{text-align:center;color:var(--rf-muted,#8292a3);font-size:.59rem}
  .perm-grid>b{font-size:.67rem}
  .perm-grid input{
    justify-self:center;width:1rem;height:1rem;
    accent-color:var(--rf-accent,#5de4c7)
  }

  .mode-preview{display:flex;gap:.45rem;margin-top:.75rem}
  .mode-preview code{
    padding:.3rem .45rem;
    border:1px solid var(--rf-border-strong,#33414e);
    border-radius:var(--rf-radius-control,.35rem);
    color:var(--rf-accent,#8bc8ff);
    background:var(--rf-surface-2,#0a0e13);
    font-size:.67rem
  }

  .preset-title{margin-top:.75rem;margin-bottom:.35rem}
  .presets{display:flex;flex-wrap:wrap;gap:.35rem}
  .presets button{display:flex;gap:.35rem;align-items:center}
  .presets button.active{
    border-color:var(--rf-accent-border,#5de4c7);
    background:var(--rf-accent-soft,#12362f);
    color:var(--rf-text,#e6edf3)
  }
  .presets button span{font-size:.58rem;color:var(--rf-muted,#8495a5)}

  .apply-row{display:flex;justify-content:flex-end;margin-top:.75rem}
  .primary{
    border-color:var(--rf-accent-border,#3f7f6f);
    background:var(--rf-accent-soft,#16483c);
    color:var(--rf-text,#bff9e7);
    font-weight:750
  }
  .primary:hover:not(:disabled){
    border-color:var(--rf-accent,#5de4c7);
    background:var(--rf-accent-soft,#16483c)
  }

  .hash-row{
    display:grid;grid-template-columns:5rem minmax(0,1fr);
    gap:.5rem;align-items:center;margin:.38rem 0
  }
  .hash-row>span{
    font:700 .64rem "Roboto Mono",monospace;
    color:var(--rf-muted,#9eb0c1)
  }
  .hash-row code{
    font-size:.61rem;color:var(--rf-accent,#8bc8ff);overflow-wrap:anywhere
  }
  .hash-row button{justify-self:start}

  footer{
    display:flex;justify-content:space-between;align-items:center;
    padding:.7rem .8rem;
    border-top:1px solid var(--rf-border,#252c34);
    background:var(--rf-surface,#0b0f14)
  }
  footer>div{display:flex;gap:.4rem}

  .button,button{
    font:inherit;font-size:.67rem;
    color:var(--rf-text,#dbe5ee);
    border:1px solid var(--rf-border-strong,#33404c);
    background:var(--rf-surface-2,#161d25);
    border-radius:var(--rf-radius-control,.4rem);
    padding:.42rem .6rem;text-decoration:none;cursor:pointer
  }
  .button:hover,button:hover:not(:disabled){
    background:var(--rf-hover,#202a34);
    border-color:var(--rf-accent-border,#52687a)
  }
  button:focus-visible,.button:focus-visible{
    outline:2px solid var(--rf-accent,#5de4c7);
    outline-offset:2px
  }
  button:disabled{opacity:.4;cursor:not-allowed}

  @media(max-width:640px){
    .properties-drawer{width:100vw;border-radius:0}
    .facts{grid-template-columns:1fr}
    .path-row{grid-column:auto}
    .perm-grid{grid-template-columns:5rem repeat(3,1fr)}
    .perm-grid>span{font-size:.55rem}
  }

  @media(prefers-reduced-motion:reduce){
    .properties-drawer,.properties-drawer.closing,.backdrop,.backdrop.closing{animation-duration:.01ms}
  }
</style>
