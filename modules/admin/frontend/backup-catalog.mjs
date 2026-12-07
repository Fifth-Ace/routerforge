import { railInstalledIntegrations } from '../../../components/core/frontend/src/lib/integrations.js';

// The home page's existing catalogue is the source of application identities.
// A catalogue record is a hint, never permission to capture a path.
export function backupPath(value) {
  return typeof value === 'string' && value.length <= 512 &&
    (value === '/opt' || value.startsWith('/opt/')) &&
    !/[\\\x00\r\n]/.test(value) &&
    value.split('/').slice(1).every(part => part && part !== '.' && part !== '..') &&
    !(value === '/opt/var/lib/routerforge/universal-backup' || value.startsWith('/opt/var/lib/routerforge/universal-backup/'));
}
export function detectedApps(catalog, packages) {
  const installed = new Set((packages || []).map(p => p.name));
  const seen = new Set();
  return railInstalledIntegrations((Array.isArray(catalog?.integrations) ? catalog.integrations : [])
    .filter(x => x && x.installed === true && typeof x.id === 'string' && typeof x.name === 'string'))
    .filter(x => !seen.has(x.id) && seen.add(x.id))
    .map(x => ({ id:x.id, name:x.name, version:typeof x.version==='string'?x.version:'',
      packages:[...new Set((Array.isArray(x.detection?.packages)?x.detection.packages:[]).filter(p=>installed.has(p)))],
      hints:[...new Set((Array.isArray(x.detection?.paths)?x.detection.paths:[]).filter(backupPath))].filter(p=>p!=='/opt'),
      running:x.service_running===true }))
    .sort((a,b)=>a.name.localeCompare(b.name));
}
export function mergeBackupPaths(...lists) {
  const result=[...new Set(lists.flat().filter(backupPath))].sort();
  return result.filter((p,i)=>!result.slice(0,i).some(parent=>p.startsWith(parent+'/')));
}
