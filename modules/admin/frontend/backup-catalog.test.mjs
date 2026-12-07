import {test} from 'node:test';
import assert from 'node:assert/strict';
import {backupPath,detectedApps,mergeBackupPaths} from './backup-catalog.mjs';
import {railInstalledIntegrations} from '../../../components/core/frontend/src/lib/integrations.js';

test('same identities and deduplication as home, arbitrary new names',()=>{
 const integrations=[{id:'one',name:'New app',installed:true,project_url:'https://example.test/a',detection:{packages:['new-package']}},{id:'two',name:'New app web',installed:true,project_url:'https://example.test/a/',web:{port:1000},detection:{packages:['new-package','missing']}},{id:'other',name:'No package app',installed:true},{id:'absent',name:'Absent',installed:false}];
 const apps=detectedApps({integrations},[{name:'new-package'}]);
 assert.deepEqual(new Set(apps.map(x=>x.id)),new Set(railInstalledIntegrations(integrations).map(x=>x.id)));
 assert.deepEqual(apps.find(x=>x.id==='two').packages,['new-package']);
 assert.deepEqual(apps.find(x=>x.id==='other').packages,[]);
});
test('catalogue paths are suggestions constrained to /opt, not automatic sources',()=>{
 const [app]=detectedApps({integrations:[{id:'x',name:'X',installed:true,detection:{paths:['/opt','/opt/etc/new','/tmp/x','/opt/../etc','/opt/var/lib/routerforge/universal-backup/x']}}]},[]);
 assert.deepEqual(app.hints,['/opt/etc/new']);
});
test('valid lexical paths only',()=>{
 for(const p of ['/opt','/opt/etc/x','/opt/space name'])assert.equal(backupPath(p),true,p);
 for(const p of ['/opt/','/opt//a','/opt/.','/opt/a/../b','/opt2','/etc/passwd','/opt/a\n','/opt/a\\b','/opt/var/lib/routerforge/universal-backup'])assert.equal(backupPath(p),false,p);
});
test('multiple packages collapse duplicate paths without covering siblings',()=>{
 assert.deepEqual(mergeBackupPaths(['/opt/etc/app/a','/opt/etc/app'],['/opt/etc/app/a','/opt/etc/app2']),['/opt/etc/app','/opt/etc/app2']);
});
test('missing catalog falls back to empty extension list',()=>assert.deepEqual(detectedApps(null,[]),[]));
