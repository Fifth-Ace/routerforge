// Presentation only: consume the bounded, ordered history from the existing API.
export function metricPercent(used, total) {
  return Number.isFinite(used) && Number.isFinite(total) && used >= 0 && total > 0
    ? Math.max(0, Math.min(100, 100 * used / total)) : null;
}
export function metricValues(m) {
  const disk = m?.filesystems?.find(f => f.mount === '/');
  return {cpu: metricPercent(m?.cpuPercent, 100), ram: metricPercent(m?.memory?.usedBytes, m?.memory?.totalBytes), disk: metricPercent(disk?.usedBytes, disk?.totalBytes)};
}
export function latestMetrics(history = []) {
  const sample = [...history].reverse().find(s => s?.status === 'up' && s.metrics);
  return sample ? {sample, stale: history.at(-1) !== sample} : null;
}
export function preferredInterface(metrics, selected) {
  const rows = Array.isArray(metrics?.network) ? metrics.network : [];
  return rows.find(n => n.interface === selected) || rows.find(n => n.interface === 'eth0') || rows.find(n => /^(en|eth)/.test(n.interface)) || rows[0] || null;
}
export function historySeries(history = [], iface = '') {
  const value = n => Number.isFinite(n) && n >= 0 ? n : null;
  return history.slice(-8).map(s => {
    const m = s?.status === 'up' ? s.metrics : null;
    const n = m?.network?.find(n => n.interface === iface);
    return {at:s?.at, ...metricValues(m), rx:value(n?.rxBps), tx:value(n?.txBps)};
  });
}
export function deviceStatus(device, histories, polling, readFailed = false) {
  if (!device.enabled || !polling) return 'paused';
  const rows = device.connections.filter(c => c.enabled).map(c => histories[c.id]?.at(-1)?.status);
  if (readFailed) return 'unknown';
  const known = rows.filter(Boolean);
  if (!known.length) return 'unknown';
  if (known.every(s => s === 'up') && known.length === rows.length) return 'online';
  if (known.includes('up')) return 'mixed';
  if (known.some(s => ['auth-error','credentials-required','rate-limited','invalid-response','unsupported'].includes(s))) return 'attention';
  return 'offline';
}
