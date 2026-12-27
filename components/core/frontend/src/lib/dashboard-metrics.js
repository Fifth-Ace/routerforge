import { metricPercent, serverAvailability, latestMetrics } from './server-dashboard.js';
import { serverWidget, storageWidget, widgetFor } from './workspace.js';

const unknown = (detail = '') => ({ value: '—', state: 'unknown', detail });
const hasCapacity = row => Number.isFinite(row.total) && row.total > 0 &&
  Number.isFinite(row.used) && row.used >= 0 && row.used <= row.total;

export function localVolumes(storage, opt) {
  const mounts = Array.isArray(storage?.mounts) ? storage.mounts : [];
  const system = Array.isArray(storage?.system_mounts) ? storage.system_mounts : [];
  const candidates = [...mounts, ...system.filter(row => row.mount === '/' || row.mount === '/opt' ||
    /^(nfs4?|smb3?|cifs)$/i.test(row.fs_type || ''))].filter(row=>typeof row?.mount==='string');
  if (!candidates.some(row => row.mount === '/opt') && opt?.total_bytes > 0) candidates.push({ ...opt, mount: '/opt' });
  candidates.sort((a, b) => Number(b.mount === '/opt') - Number(a.mount === '/opt') ||
    a.mount.length - b.mount.length || a.mount.localeCompare(b.mount));
  const volumes = new Map(), present = new Set();
  for (const row of candidates) {
    if (typeof row.mount !== 'string' || !row.mount.startsWith('/')) continue;
    const network = /^(nfs4?|smb3?|cifs)$/i.test(row.fs_type || '');
    const source = row.device || row.source;
    const key = row.uuid ? `uuid:${row.uuid}` : network && source ? `share:${source}` : `mount:${row.mount}`;
    const sampleIdentity = row.uuid || source || key;
    if (present.has(sampleIdentity) || volumes.has(key)) continue;
    const disk = { id: key, mountId:`mount:${row.mount}`, network, name: row.label || (row.mount === '/opt' ? 'Entware /opt' : row.mount),
      total: row.total_bytes, used: row.used_bytes, free: row.available_bytes ?? row.free_bytes,
      ...(row.disk_model ? {model:row.disk_model} : {}),
      ...(row.disk_temperature_status ? {temperature:row.disk_temperature?.celsius,temperatureStatus:row.disk_temperature_status} : {}) };
    if (!hasCapacity(disk)) continue;
    present.add(sampleIdentity);
    volumes.set(key, disk);
  }
  return [...volumes.values()];
}

function remoteVolumes(rows = []) {
  return rows.filter(row => typeof row.mount === 'string').map(row => ({
    id: row.uuid ? `uuid:${row.uuid}` : `mount:${row.mount}`, mountId:`mount:${row.mount}`, name: row.label || row.mount,
    total: row.totalBytes, used: row.usedBytes, free: row.availableBytes ?? row.freeBytes
  })).filter(hasCapacity).filter((row, i, all) => all.findIndex(r => r.id === row.id) === i);
}

export function dashboardServers(devices, checks, now = Date.now()) {
  if (devices?.schemaVersion !== 1 || !Array.isArray(devices.devices)) return [];
  const available = checks?.schemaVersion === 1 && checks.generation === devices.generation && Array.isArray(checks.checks);
  const rows = available ? checks.checks : [];
  const histories = Object.fromEntries(rows.map(row => [row.connectionId, row.history]));
  const freshness = Object.fromEntries(rows.map(row => [row.connectionId, row.freshUntil]));
  return devices.devices.filter(device => Array.isArray(device.connections)).map(device => {
    const status = serverAvailability(device, histories, true, !available, {}, freshness, now);
    const sample = device.enabled && device.connections.filter(c => c.enabled)
      .map(c => latestMetrics(histories[c.id], now, freshness[c.id]))
      .filter(row => row && !row.stale).sort((a,b) => Date.parse(b.sample.at)-Date.parse(a.sample.at))[0]?.sample;
    return { id: device.id, name: device.name, status, metrics: sample?.metrics,
      volumes: remoteVolumes(sample?.metrics?.filesystems) };
  });
}

export function selectVolumes(tile, volumes) {
  if (tile.allVolumes || !tile.volumes?.length && tile.allVolumes!==false) return namedVolumes(tile, volumes);
  return namedVolumes(tile, (tile.volumes || []).map(id => volumes.find(row => row.id===id || row.mountId===id) ||
    { id, name:id, unavailable:true }).filter((row,i,all)=>all.findIndex(item=>item.id===row.id)===i));
}

function namedVolumes(tile, rows) {
  return rows.map(row=>{
    const alias=tile.volumeAliases?.[row.id] || (row.mountId && tile.volumeAliases?.[row.mountId]);
    return alias ? {...row,name:alias} : row;
  });
}

export function tileMetric(tile, metrics, volumes, servers, catalog, en, formatBytes) {
  const widget = widgetFor(tile), id = widget?.id;
  const tr = (ru, english) => en ? english : ru;
  const unavailable = tr('Недоступно','Unavailable');
  const status = {
    online: tr('В сети','Online'), mixed: tr('Частично доступен','Mixed availability'),
    offline: unavailable, attention: tr('Требует внимания','Needs attention'),
    paused: tr('Приостановлен','Paused'), unknown: unavailable
  };
  const capacity = (used,total,label) => {
    if (used===0 && total===0) return { value: '0 B', detail: label, state:'normal' };
    const percent = metricPercent(used,total);
    return percent===null ? unknown(label) : { value: percent.toFixed(0)+'%', detail: `${formatBytes(used)} / ${formatBytes(total)}`, percent, state:'normal' };
  };
  const server = serverWidget(widget) ? servers.find(row => row.id===tile.source) : null;
  if (storageWidget(widget)) {
    // Keep an old /opt-only layout intact after updating.
    const rows = id==='storage' && !tile.kind && tile.allVolumes===undefined && !tile.volumes
      ? namedVolumes(tile, volumes.filter(row => row.mountId==='mount:/opt'))
      : selectVolumes(tile, id==='server-storage' ? server?.volumes || [] :
        id==='nas-manager' ? volumes.filter(row=>row.network) : volumes);
    return { ...unknown(server?.name || unavailable), volumes: rows };
  }
  if (serverWidget(widget)) {
    const label = server?.name || tile.source || tr('Выберите сервер','Choose a server');
    const m = server?.metrics;
    const cpu = Number.isFinite(m?.cpuPercent) && m.cpuPercent>=0 && m.cpuPercent<=100
      ? { value: m.cpuPercent.toFixed(0)+'%', percent:m.cpuPercent, state:'normal' } : unknown();
    const ram = capacity(m?.memory?.usedBytes,m?.memory?.totalBytes,'RAM');
    const swap = capacity(m?.swap?.usedBytes,m?.swap?.totalBytes,'SWAP');
    if (id==='server') return { value:status[server?.status] || unavailable, detail:label,
      rows:m ? [`CPU · ${cpu.value}`, `RAM · ${ram.value}`, `SWAP · ${swap.value}`] : [],
      state:server?.status==='online' ? 'normal' : 'unknown' };
    const metric = { 'server-cpu':cpu, 'server-ram':ram, 'server-swap':swap }[id];
    return { ...metric, detail:[label, metric.detail].filter(Boolean).join(' · ') };
  }
  if (id==='backup-center' && metrics[id]) return metrics[id];
  if (['integration','backup-center'].includes(id)) {
    const key = id==='backup-center' ? 'admin' : tile.source;
    const item = catalog.find(row => row.id===key && row.installed);
    if (!item) return unknown(unavailable);
    const known = typeof item.service_running==='boolean';
    return { value:known ? (item.service_running ? tr('Работает','Running') : tr('Остановлена','Stopped'))
      : tr('Установлено','Installed'), detail:item.name || item.id,
      state:known && !item.service_running ? 'warning' : 'normal' };
  }
  return metrics[id] || unknown(unavailable);
}
