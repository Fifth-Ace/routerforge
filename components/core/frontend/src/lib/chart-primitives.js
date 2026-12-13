// Shared RouterForge chart geometry. No data fetching, timers, storage or UI globals.
// A cubic with horizontal endpoint tangents never invents a peak between samples.
export function curveSegment(points, bottom) {
  const first = points[0], last = points.at(-1);
  if (!first) return { points, line: '', area: null };
  let line = `M${first.x},${first.y}`;
  for (let i = 1; i < points.length; i++) {
    const a = points[i - 1], b = points[i], mid = (a.x + b.x) / 2;
    line += ` C${mid},${a.y} ${mid},${b.y} ${b.x},${b.y}`;
  }
  return { points, line, area: points.length > 1 ? `${line} L${last.x},${bottom} L${first.x},${bottom} Z` : null };
}

// Standalone mini charts record real observations in order, not a regular time series.
// Do not turn missing measurements into zeros or connect across a missing observation.
export function sparkSegments(values = [], sampleTimes = []) {
  const rows = Array.isArray(values) ? values : [];
  const valid = rows.filter(v => typeof v === 'number' && Number.isFinite(v) && v >= 0);
  if (!valid.length) return [];
  let low = Math.min(...valid), high = Math.max(...valid);
  if (low === high) { low -= 1; high += 1; }
  const out = []; let points = [];
  const flush = () => { if (points.length) out.push(curveSegment(points, 32)); points = []; };
  rows.forEach((value, i) => {
    if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) { flush(); return; }
    points.push({x: rows.length === 1 ? 100 : Number((i / (rows.length - 1) * 100).toFixed(1)), y: Number((28 - (value - low) / (high - low) * 22).toFixed(1)), value, time: sampleTimes[i] ?? i});
  });
  flush();
  return out;
}

export function dnsHistoryRows(points = []) {
  const count = v => typeof v === 'number' && Number.isFinite(v) && v >= 0 ? v : null;
  return (Array.isArray(points) ? points : []).filter(p => Number.isFinite(Date.parse(p?.time)))
    .map(p => ({at: p.time, requests: count(p.requests), fallbacks: count(p.fallbacks), errors: count(p.errors), timeouts: count(p.timeouts)}))
    .sort((a, b) => Date.parse(a.at) - Date.parse(b.at));
}

// Four integer tick steps; do not force DNS events onto the requests scale.
export function countCeiling(rows, keys) {
  let peak = 0;
  for (const row of rows) for (const key of keys) {
    const v = row[key];
    if (typeof v === 'number' && Number.isFinite(v) && v >= 0) peak = Math.max(peak, v);
  }
  const step = peak > 4 ? 10 ** Math.floor(Math.log10(peak / 4)) : 1;
  return Math.max(4, Math.ceil(peak / (4 * step)) * 4 * step);
}

// Interpolate display coordinates, never the source samples or their timestamps.
// Segment boundaries stay intact; a new/unrelated segment is painted immediately.
export function chartTransitionPoints(previous, next) {
  const key = p => p.at ?? p.time;
  const old = new Map(previous.filter(p => key(p) != null).map(p => [key(p), p]));
  const last = previous.at(-1);
  if (!last || !next.some(p => old.has(key(p)))) return null;
  const lastIndex = next.findIndex(p => key(p) === key(last));
  return next.map((p, i) => {
    const from = old.get(key(p)) || (lastIndex >= 0 && i > lastIndex ? last : p);
    return {...p, x:from.x, y:from.y};
  });
}

// Svelte action: update one SVG path using short, cancellable frame animation.
// No timer/polling while idle, no animation on mount, and no new chart dependencies.
export function animateChartPath(node, initial) {
  let frame = 0, current = initial.segment.points, currentBottom = initial.bottom;
  let target = initial.area ? initial.segment.area : initial.segment.line;
  const paint = (points, bottom, area) => {
    const curve = curveSegment(points, bottom);
    node.setAttribute('d', (area ? curve.area : curve.line) || '');
  };
  paint(current, currentBottom, initial.area);
  return {
    update(next) {
      const final = next.area ? next.segment.area : next.segment.line;
      if (final === target) {
        if (!frame) { current = next.segment.points; currentBottom = next.bottom; }
        return;
      }
      target = final;
      if (frame) cancelAnimationFrame(frame);
      frame = 0;
      const to = next.segment.points;
      const from = chartTransitionPoints(current, to);
      const fromBottom = currentBottom;
      if (!from || !from.length || matchMedia('(prefers-reduced-motion: reduce)').matches || document.hidden) {
        current = to; currentBottom = next.bottom;
        node.setAttribute('d', final || '');
        return;
      }
      let start;
      const tick = now => {
        start ??= now;
        const t = Math.min(1, (now - start) / 260);
        const eased = 1 - (1 - t) ** 3;
        current = to.map((p,i) => ({...p, x:from[i].x+(p.x-from[i].x)*eased, y:from[i].y+(p.y-from[i].y)*eased}));
        currentBottom = fromBottom+(next.bottom-fromBottom)*eased;
        if (t < 1) {
          paint(current,currentBottom,next.area);
          frame = requestAnimationFrame(tick);
        } else {
          current = to; currentBottom = next.bottom; frame = 0;
          node.setAttribute('d', final || '');
        }
      };
      // Paint the starting frame before yielding to the browser.
      paint(from,fromBottom,next.area);
      current = from;
      frame = requestAnimationFrame(tick);
    },
    destroy() { if (frame) cancelAnimationFrame(frame); }
  };
}
