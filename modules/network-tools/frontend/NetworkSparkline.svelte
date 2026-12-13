<script>
  import { sparkSegments, animateChartPath } from '../../../components/core/frontend/src/lib/chart-primitives.js';
  let { values = [], bad = false, chartId = 'metric' } = $props();
  let segments = $derived(sparkSegments(values));
  let color = $derived(bad ? 'var(--red)' : 'var(--accent)');
  let fillId = $derived('rf-mini-' + chartId);
</script>
<svg class:bad class="spark" viewBox="0 0 100 32" preserveAspectRatio="none" aria-hidden="true">
  {#if segments.length}
    <defs><linearGradient id={fillId} x1="0" y1="0" x2="0" y2="1"><stop offset="0%" stop-color={color} stop-opacity=".26"/><stop offset="100%" stop-color={color} stop-opacity=".025"/></linearGradient></defs>
    {#each [6,17,28] as y}<line x1="0" x2="100" y1={y} y2={y} stroke="var(--line)" stroke-opacity=".55" stroke-dasharray="3 4" vector-effect="non-scaling-stroke"/>{/each}
    {#each segments as segment}
      {#if segment.area}<path class="area" use:animateChartPath={{segment,bottom:32,area:true}} style:fill={'url(#'+fillId+')'}/><path class="line" use:animateChartPath={{segment,bottom:32,area:false}} stroke-linecap="round" stroke-linejoin="round"/>
      {:else}<circle cx={segment.points[0].x} cy={segment.points[0].y} r="1.8" fill={color}/>{/if}
    {/each}
  {/if}
</svg>
