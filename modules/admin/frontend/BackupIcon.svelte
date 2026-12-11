<script>
  export let name='archive';
  export let size=20;
</script>
<svg width={size} height={size} viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true">
  {#if name==='archive'}<rect x="3" y="4" width="18" height="5" rx="1"/><path d="M5 9v11h14V9M10 13h4"/>
  {:else if name==='restore'}<path d="M3 11a9 9 0 1 1 2.7 6.4M3 4v7h7M12 7v5l3 2"/>
  {:else if name==='usb'}<path d="M9 3h6v5H9zM8 8h8a2 2 0 0 1 2 2v10H6V10a2 2 0 0 1 2-2zM11 5v1M13 5v1M10 16h4"/>
  {:else if name==='download'}<path d="M12 3v12m-5-5 5 5 5-5M4 16v5h16v-5"/>
  {:else if name==='check'}<circle cx="12" cy="12" r="9"/><path d="m8 12 3 3 5-6"/>
  {:else if name==='more'}<circle cx="5" cy="12" r="1"/><circle cx="12" cy="12" r="1"/><circle cx="19" cy="12" r="1"/>
  {:else if name==='folder'}<path d="M3 7h7l2 2h9v10H3z"/>
  {:else if name==='apps'}<rect x="3" y="3" width="7" height="7" rx="1"/><rect x="14" y="3" width="7" height="7" rx="1"/><rect x="3" y="14" width="7" height="7" rx="1"/><rect x="14" y="14" width="7" height="7" rx="1"/>
  {:else if name==='lock'}<rect x="5" y="10" width="14" height="11" rx="2"/><path d="M8 10V7a4 4 0 0 1 8 0v3M12 14v3"/>
  {:else if name==='drive'}<rect x="3" y="5" width="18" height="14" rx="2"/><path d="M3 14h18M7 17h1M11 17h1"/>
  {:else if name==='chevron'}<path d="m9 6 6 6-6 6"/>
  {:else if name==='upload'}<path d="M12 16V4m-5 5 5-5 5 5M4 16v5h16v-5"/>
  {:else if name==='alert'}<path d="m12 3 10 18H2zM12 9v5m0 3v.1"/>
  {:else if name==='shield'}<path d="m12 3 8 3v5c0 5-3 8-8 10-5-2-8-5-8-10V6zM8 12l3 3 5-6"/>
  {:else}<path d="M12 5v14M5 12h14"/>{/if}
</svg>
