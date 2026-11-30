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
export function sparkSegments(values = []) {
  const rows = Array.isArray(values) ? values : [];
  const valid = rows.filter(v => typeof v === 'number' && Number.isFinite(v) && v >= 0);
  if (!valid.length) return [];
  let low = Math.min(...valid), high = Math.max(...valid);
  if (low === high) { low -= 1; high += 1; }
  const out = []; let points = [];
  const flush = () => { if (points.length) out.push(curveSegment(points, 32)); points = []; };
  rows.forEach((value, i) => {
    if (typeof value !== 'number' || !Number.isFinite(value) || value < 0) { flush(); return; }
    points.push({x: rows.length === 1 ? 100 : Number((i / (rows.length - 1) * 100).toFixed(1)), y: Number((28 - (value - low) / (high - low) * 22).toFixed(1)), value});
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
