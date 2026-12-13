<script>
  export let name = 'system';
  const paths = {
    system: 'M4 5h16v12H4z M8 21h8 M12 17v4',
    stats: 'M4 19V5 M4 19h16 M8 15v-4 M12 15V7 M16 15v-6 M20 15V4',
    dns: 'M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18 M3 12h18 M12 3c5 5 5 13 0 18 M12 3c-5 5-5 13 0 18',
    monitoring: 'M3 12h4l3-7 4 14 3-7h4',
    general: 'M4 7h16 M4 17h16 M8 4v6 M16 14v6',
    interface: 'M3 4h18v16H3z M3 9h18 M9 9v11',
    appearance: 'M12 3a9 9 0 1 0 0 18h1a2 2 0 0 0 0-4h-1a2 2 0 0 1 0-4h6a3 3 0 0 0 3-3c0-4-4-7-9-7z M7 10h.01 M10 6h.01 M15 6h.01 M18 9h.01',
    logs: 'M6 3h9l3 3v15H6z M14 3v4h4 M9 11h6 M9 15h6 M9 18h4',
    security: 'M12 3l8 3v6c0 5-4 8-8 9-4-1-8-4-8-9V6z M8 12l3 3 5-6'
  };
</script>
<span class="rf-settings-icon" aria-hidden="true"><svg viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.7" stroke-linecap="round" stroke-linejoin="round"><path d={paths[name] || paths.system}/></svg></span>
