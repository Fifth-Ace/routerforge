import test from 'node:test';import assert from 'node:assert/strict';
import {WIDGETS,getWidget,defaultLayout,parseLayout,normalizeLayout,updateSpace,profileTiles,reorder,resize,boundedPercent} from '../src/lib/workspace.js';
test('registry IDs, supported sizes and fixed internal routes',()=>{assert.equal(new Set(WIDGETS.map(w=>w.id)).size,WIDGETS.length);for(const w of WIDGETS){assert.ok(w.sizes.includes(w.size));assert.ok(!w.route||/^\/(?!\/)/.test(w.route));assert.ok(w.ru&&w.en&&w.owner);}});
test('default and three profiles roundtrip',()=>{for(const profile of ['default','network','admin']){const d=defaultLayout();d.spaces[0].tiles=profileTiles(profile);assert.deepEqual(parseLayout(JSON.stringify(d)),d);}});
test('corrupt data, duplicate IDs, unknown size, oversized import fail closed',()=>{for(const raw of ['{}','null','{','x'.repeat(65537)])assert.throws(()=>parseLayout(raw));let d=defaultLayout();d.spaces.push(d.spaces[0]);assert.throws(()=>normalizeLayout(d));d=defaultLayout();d.spaces[0].tiles[0].size='99x99';assert.throws(()=>normalizeLayout(d));d=defaultLayout();d.spaces[0].tiles.push(d.spaces[0].tiles[0]);assert.throws(()=>normalizeLayout(d));});
test('unknown future widgets removed; arbitrary hrefs and credentials discarded',()=>{let d=defaultLayout();d.spaces[0].tiles.push({id:'future',size:'1x1',url:'javascript:evil()'});d.spaces[0].tiles[0].token='secret';d.spaces[0].tiles[0].href='javascript:evil()';const n=normalizeLayout(d);assert.equal(n.spaces[0].tiles.length,d.spaces[0].tiles.length-1);assert.ok(!JSON.stringify(n).includes('secret'));assert.ok(!JSON.stringify(n).includes('javascript'));});
test('move resize and per-space isolation',()=>{let d=defaultLayout();d.spaces.push({id:'two',name:'Two',profile:'network',tiles:profileTiles('network')});d=normalizeLayout(d);let other=JSON.stringify(d.spaces[1]);d=updateSpace(d,'home',s=>({...s,tiles:resize(reorder(s.tiles,'cpu','ram'),'cpu')}));assert.equal(d.spaces[0].tiles[1].id,'cpu');assert.equal(d.spaces[0].tiles[1].size,'2x1');assert.equal(JSON.stringify(d.spaces[1]),other);});
test('missing metrics do not become zero',()=>{for(const x of [null,undefined,NaN,Infinity,'0',-1,101])assert.equal(boundedPercent(x),null);assert.equal(boundedPercent(0),0);assert.equal(boundedPercent(100),100);});
import {placeTile,fitSize,overlaps,validPosition,spatialOrder,nearestSize,safeExternal,widgetFor,recordHistory,chartSegments,MAX_ROWS} from '../src/lib/workspace.js';
const noOverlap=tiles=>{for(let i=0;i<tiles.length;i++){assert.ok(validPosition(tiles[i]));assert.ok(!tiles.slice(0,i).some(t=>overlaps(t,tiles[i])));}};
test('v1 layout migration adds coordinates deterministically without losing order or sizes',()=>{const original=defaultLayout();const legacy=structuredClone(original);legacy.spaces[0].tiles=legacy.spaces[0].tiles.map(({id,size})=>({id,size}));assert.deepEqual(normalizeLayout(legacy),original);noOverlap(original.spaces[0].tiles);});
test('moving into free space keeps every other coordinate; collision relocates only intersecting tiles',()=>{const tiles=defaultLayout().spaces[0].tiles;const moved=placeTile(tiles,'cpu',3,20);assert.deepEqual(moved.filter(t=>t.id!=='cpu'),tiles.filter(t=>t.id!=='cpu'));const other=tiles.find(t=>t.id==='ram');const collided=placeTile(tiles,'cpu',other.x,other.y);assert.equal(collided.find(t=>t.id==='cpu').x,other.x);assert.notDeepEqual(collided.find(t=>t.id==='ram'),other);assert.deepEqual(collided.filter(t=>!['cpu','ram'].includes(t.id)),tiles.filter(t=>!['cpu','ram'].includes(t.id)));noOverlap(collided);});
test('resizing uses only supported dimensions and keeps grid bounded',()=>{const tiles=defaultLayout().spaces[0].tiles;const moved=placeTile(tiles,'cpu',3,20);const big=fitSize(moved,'cpu','4x2');assert.equal(big.find(t=>t.id==='cpu').x,0);assert.equal(big.find(t=>t.id==='cpu').size,'4x2');noOverlap(big);assert.throws(()=>placeTile(tiles,'cpu',4,0));assert.throws(()=>placeTile(tiles,'cpu',0,MAX_ROWS));assert.throws(()=>fitSize(tiles,'cpu','4x4'));assert.equal(nearestSize(getWidget('cpu'),4,2),'4x2');});
test('invalid or overlapping imported positions fail closed; spatial sorting does not mutate source',()=>{const d=defaultLayout(),tiles=d.spaces[0].tiles;let bad=structuredClone(d);Object.assign(bad.spaces[0].tiles[1],{x:tiles[0].x,y:tiles[0].y});assert.throws(()=>normalizeLayout(bad));bad=structuredClone(d);bad.spaces[0].tiles[0].x=NaN;assert.throws(()=>normalizeLayout(bad));const before=JSON.stringify(tiles);spatialOrder(tiles);assert.equal(JSON.stringify(tiles),before);});
test('settings round trip and are per-space; imported executable/CSS fields discarded',()=>{let d=defaultLayout();d.spaces.push({id:'copy',name:'Copy',profile:'default',tiles:structuredClone(d.spaces[0].tiles)});d=updateSpace(d,'home',s=>({...s,tiles:s.tiles.map(t=>t.id==='cpu'?{...t,title:'CPU 1',accent:'blue',showDetail:false,css:'url(evil)',script:'evil'}:t)}));const t=d.spaces[0].tiles[0];assert.equal(t.title,'CPU 1');assert.equal(t.accent,'blue');assert.equal(t.showDetail,false);assert.equal(t.css,undefined);assert.equal(t.script,undefined);assert.equal(d.spaces[1].tiles[0].title,undefined);assert.deepEqual(parseLayout(JSON.stringify(d)),d);assert.throws(()=>updateSpace(d,'home',s=>({...s,tiles:s.tiles.map(t=>({...t,accent:'url(evil)'}))})));});
test('external shortcuts accept explicit HTTP(S) only, no userinfo/query/fragment/control chars',()=>{for(const url of ['javascript:alert(1)','data:text/html,abc','//example.net','https://u:p@example.net/','https://example.net/?token=x','https://example.net/#x','https://example.net/?','https://example.net/\\evil','https://exa mple.net','https://example.net/\n'])assert.throws(()=>safeExternal(url));assert.equal(safeExternal('https://example.net/panel'),'https://example.net/panel');const d=defaultLayout();d.spaces[0].tiles.push({id:'link-test',size:'2x1',url:'http://192.168.1.1:8080/ui',title:'LAN'});const n=normalizeLayout(d);assert.equal(widgetFor(n.spaces[0].tiles.at(-1)).type,'external');noOverlap(n.spaces[0].tiles);assert.deepEqual(parseLayout(JSON.stringify(n)),n);});
test('history only accepts distinct source samples; missing/offline observations make gaps; max 40',()=>{let history={},keys={};const sample={};let r=recordHistory(history,keys,{cpu:{percent:0}},{cpu:sample},true,1);assert.equal(r.history.cpu[0].value,0);r=recordHistory(r.history,r.keys,{cpu:{percent:60}},{cpu:sample},true,2);assert.equal(r.history.cpu.length,1);r=recordHistory(r.history,r.keys,{cpu:{percent:60}},{cpu:{}},true,3);assert.equal(chartSegments(r.history.cpu,'cpu').length,1);r=recordHistory(r.history,r.keys,{}, {},false,4);assert.equal(r.history.cpu.at(-1).value,null);r=recordHistory(r.history,r.keys,{}, {},false,5);assert.equal(r.history.cpu.length,3);for(let i=0;i<50;i++)r=recordHistory(r.history,r.keys,{cpu:{percent:i}},{cpu:{}},true,i+10);assert.equal(r.history.cpu.length,40);assert.equal(r.history.cpu.at(-1).value,49);assert.deepEqual(chartSegments([{value:1},{value:null},{value:2}],'cpu'),[]);});
test('random deterministic placement and resize preserves non-overlap',()=>{let tiles=defaultLayout().spaces[0].tiles;let seed=71;const rnd=n=>{seed=(seed*1664525+1013904223)>>>0;return seed%n;};for(let i=0;i<300;i++){const t=tiles[rnd(tiles.length)],w=widgetFor(t);const size=w.sizes[rnd(w.sizes.length)];const [x,y]=size.split('x').map(Number);tiles=placeTile(tiles,t.id,rnd(5-x),rnd(20-y),size);noOverlap(tiles);}});
test('traffic history is numeric, not a percent, and resets when the route interface changes',()=>{let r=recordHistory({}, {}, {traffic:{rx:1200,tx:400}}, {'traffic-rx':'eth0|one','traffic-tx':'eth0|one'},true,1);assert.equal(r.history['traffic-rx'][0].value,1200);r=recordHistory(r.history,r.keys,{traffic:{rx:900,tx:300}},{'traffic-rx':'eth0|two','traffic-tx':'eth0|two'},true,2);assert.equal(chartSegments(r.history['traffic-rx'],'traffic-rx',1200).length,1);r=recordHistory(r.history,r.keys,{traffic:{rx:10,tx:20}},{'traffic-rx':'wg0|three','traffic-tx':'wg0|three'},true,3);assert.deepEqual(r.history['traffic-rx'].map(x=>x.value),[10]);});

import {columnsForWidth,compactTiles,compactLayout,compactReorder,compactResize,projectTiles,moveToCell,metricStats,widgetCategory} from '../src/lib/workspace.js';
function noVisualOverlap(tiles,cols){for(let i=0;i<tiles.length;i++){const t=tiles[i];assert(t.x>=0&&t.x+t.w<=cols&&t.y>=0&&t.w>0&&t.h>0);for(const o of tiles.slice(0,i))assert(!(t.x<o.x+o.w&&t.x+t.w>o.x&&t.y<o.y+o.h&&t.y+t.h>o.y),`${t.id}/${o.id}`);}}
test('smart compact migration preserves all user metadata, names, shortcuts and spaces',()=>{let d=defaultLayout();d.spaces[0].name='My workspace';d.spaces[0].tiles=placeTile(d.spaces[0].tiles,'cpu',3,35);d.spaces[0].tiles=d.spaces[0].tiles.map(t=>t.id==='cpu'?{...t,title:'My CPU',accent:'blue',showDetail:false}:t);d.spaces[0].tiles.push({id:'link-test',size:'2x1',title:'LAN',url:'http://192.168.1.1/ui'});d=normalizeLayout(d);d.spaces.push({...structuredClone(d.spaces[0]),id:'two',name:'Copy'});d.active='two';const c=compactLayout(d);const meta=s=>s.tiles.map(({x,y,...t})=>t).sort((a,b)=>a.id.localeCompare(b.id));assert.deepEqual(c.spaces.map(meta),d.spaces.map(meta));assert.deepEqual(c.spaces.map(s=>[s.id,s.name]),d.spaces.map(s=>[s.id,s.name]));assert.equal(c.active,'two');assert(c.spaces[0].tiles.find(t=>t.id==='cpu').y<35);assert.deepEqual(compactLayout(c),c);});
test('compaction eliminates vacated full rows after shrinking and removing tiles',()=>{let tiles=compactTiles([{id:'traffic',size:'4x2'},{id:'cpu',size:'1x1'},{id:'ram',size:'1x1'},{id:'thermal',size:'1x1'}]);assert.equal(tiles.find(t=>t.id==='cpu').y,2);tiles=compactResize(tiles,'traffic','1x1');assert(tiles.every(t=>t.y===0));tiles=compactTiles(tiles.filter(t=>t.id!=='traffic'));assert.deepEqual(tiles.map(t=>[t.x,t.y]),[[0,0],[1,0],[2,0]]);});
test('responsive projection uses 1/2/4/6/8 columns without changing stored data',()=>{const d=compactLayout(defaultLayout()),before=JSON.stringify(d);assert.deepEqual([300,390,900,1400,2000].map(columnsForWidth),[1,2,4,6,8]);for(const cols of [1,2,4,6,8]){const p=projectTiles(d.spaces[0].tiles,cols);noVisualOverlap(p,cols);assert.equal(p.length,15);assert.equal(p.find(t=>t.id==='traffic').w,Math.min(4,cols));}assert.equal(JSON.stringify(d),before);});
test('drop on occupied cell reorders compact layout; no-op at same cell',()=>{const a=compactLayout(defaultLayout()).spaces[0].tiles,p=projectTiles(a,4),cpu=p.find(t=>t.id==='cpu'),ram=p.find(t=>t.id==='ram');assert.deepEqual(moveToCell(a,p,'cpu',cpu.x,cpu.y),a);const b=moveToCell(a,p,'cpu',ram.x,ram.y);assert.equal(b.find(t=>t.id==='cpu').x,1);assert.equal(b.find(t=>t.id==='ram').x,0);noOverlap(b);});
test('500 deterministic compact edits preserve metadata, roundtrip and responsive geometry',()=>{let d=compactLayout(defaultLayout()),seed=911;const rnd=n=>{seed=(seed*1664525+1013904223)>>>0;return seed%n;};for(let i=0;i<500;i++){let a=d.spaces[0].tiles;const t=a[rnd(a.length)],target=a[rnd(a.length)],sizes=widgetFor(t).sizes;a=compactResize(compactReorder(a,t.id,target.id),t.id,sizes[rnd(sizes.length)]);d={...d,spaces:[{...d.spaces[0],tiles:a}]};noOverlap(a);assert.deepEqual(compactLayout(d),d);for(const cols of [1,2,4,6,8])noVisualOverlap(projectTiles(a,cols),cols);}});
test('metric statistics exclude missing samples and category covers complete registry',()=>{assert.equal(metricStats([{value:null}]),null);assert.deepEqual(metricStats([{value:0},{value:null},{value:10}]),{mean:5,peak:10,count:2});assert.equal(widgetCategory(getWidget('traffic')),'network');assert.equal(widgetCategory(getWidget('attention')),'events');assert.deepEqual(new Set(WIDGETS.map(widgetCategory)),new Set(['system','network','dns','management','events','shortcuts']));});

import {panelTrackCount,chartDomain,chartGeometry,nearestChartPoint} from '../src/lib/workspace.js';
test('visual projection ignores old giant panel height, shortcuts are half-height, expansion reserves measured rows',()=>{const tiles=compactTiles([{id:'modules',size:'4x4',title:'My modules',accent:'blue'},{id:'network',size:'1x1'},{id:'cpu',size:'1x1'}]);const original=JSON.stringify(tiles);for(const cols of [1,2,4,6,8]){const compact=projectTiles(tiles,cols,{modules:2}),expanded=projectTiles(tiles,cols,{modules:9});noVisualOverlap(compact,cols);noVisualOverlap(expanded,cols);assert.equal(compact.find(t=>t.id==='modules').h,2);assert.equal(expanded.find(t=>t.id==='modules').h,9);assert.equal(compact.find(t=>t.id==='network').h,1);assert.equal(compact.find(t=>t.id==='cpu').h,2);}assert.equal(JSON.stringify(tiles),original);assert.equal(panelTrackCount(100),2);assert.equal(panelTrackCount(530),9);});
test('panel expansion is validated and round-trips independently per workspace',()=>{let d=defaultLayout();d.spaces.push({...structuredClone(d.spaces[0]),id:'copy',name:'Copy'});d=updateSpace(d,'home',s=>({...s,tiles:s.tiles.map(t=>t.id==='modules'?{...t,expanded:true}:t)}));assert.equal(parseLayout(JSON.stringify(d)).spaces[0].tiles.find(t=>t.id==='modules').expanded,true);assert.equal(d.spaces[1].tiles.find(t=>t.id==='modules').expanded,undefined);assert.throws(()=>updateSpace(d,'home',s=>({...s,tiles:s.tiles.map(t=>t.id==='network'?{...t,expanded:true}:t)})));});
test('time axis reflects uneven sampling; missing observations split lines and fills',()=>{const a=[{time:0,value:0},{time:10,value:10},{time:50,value:null},{time:70,value:20},{time:100,value:30}],d=chartDomain([a],'cpu'),parts=chartGeometry(a,d);assert.equal(parts.length,2);assert.equal(parts[0].points[1].x,24);assert.equal(parts[1].points[0].x,168);assert.equal(parts[1].points[1].x,240);assert(parts.every(p=>p.area.endsWith(' Z')));assert.equal(nearestChartPoint(parts,170).value,20);assert.equal(nearestChartPoint([],0),null);});
test('traffic shares a readable scale, zero is valid, low speeds are not flattened',()=>{const a=[{time:0,value:.03},{time:1,value:.07}],b=[{time:0,value:.02},{time:1,value:0}];const d=chartDomain([a,b],'traffic');assert.equal(d.lo,0);assert(Math.abs(d.hi-.1)<1e-10);assert(chartGeometry(a,d)[0].points[0].y>chartGeometry(a,d)[0].points[1].y);assert.equal(chartGeometry(b,d)[0].points[1].value,0);assert.equal(chartDomain([[{time:1,value:0}]],'traffic').hi,1);assert.equal(chartGeometry([{time:0,value:null}],d).length,0);assert.equal(chartDomain([[{time:1,value:-5}]],'thermal').lo,-5);});

test('metric details reserve measured tracks without changing stored dimensions',()=>{const tiles=compactTiles([{id:'dns',size:'2x1',expanded:true},{id:'cpu',size:'1x1'},{id:'network',size:'1x1'}]);for(const cols of [1,2,4,6,8]){const projected=projectTiles(tiles,cols,{dns:4});noVisualOverlap(projected,cols);assert.equal(projected.find(t=>t.id==='dns').h,4);assert.equal(projected.find(t=>t.id==='dns').size,'2x1');}assert.equal(projectTiles(tiles,4,{}).find(t=>t.id==='dns').h,4);});

import {visualLayout,seedAnchors,moveFree} from '../src/lib/workspace.js';
test('free layout preserves gaps and restores anchors after accordion expansion',()=>{let t=seedAnchors(compactLayout(defaultLayout()).spaces[0].tiles,6);t=moveFree(t,6,'cpu',5,20);let before=visualLayout(t,6,{},false);assert.equal(before.find(x=>x.id==='cpu').x,5);assert.equal(before.find(x=>x.id==='cpu').y,20);const expanded=t.map(x=>x.id==='cpu'?{...x,expanded:true,expandedWidth:2}:x);const e=visualLayout(expanded,6,{cpu:8},false);noVisualOverlap(e,6);assert.equal(e.find(x=>x.id==='cpu').w,2);assert.deepEqual(visualLayout(expanded.map(x=>({...x,expanded:false})),6,{},false).map(({id,x,y,w,h})=>({id,x,y,w,h})),before.map(({id,x,y,w,h})=>({id,x,y,w,h})));});
test('free anchors survive roundtrip, locked tile cannot be manually moved, separate width preserved',()=>{const d=defaultLayout();d.spaces[0].autoAlign=false;d.spaces[0].density='compact';d.spaces[0].tiles=seedAnchors(d.spaces[0].tiles,6);d.spaces[0].tiles[0].locked=true;d.spaces[0].tiles[0].expandedWidth=2;const n=normalizeLayout(d);assert.deepEqual(parseLayout(JSON.stringify(n)),n);assert.deepEqual(moveFree(n.spaces[0].tiles,6,'cpu',3,12),n.spaces[0].tiles);assert.deepEqual(compactLayout(n),n);});
test('invalid free coordinates, widths and density rejected',()=>{for(const mutate of [d=>d.spaces[0].tiles[0].anchors={6:{x:6,y:0}},d=>d.spaces[0].tiles[0].expandedWidth=3,d=>d.spaces[0].density='bad',d=>d.spaces[0].autoAlign='false']){const d=defaultLayout();mutate(d);assert.throws(()=>normalizeLayout(d));}});
test('free layout expansion cannot overlap across all breakpoints',()=>{for(const cols of [1,2,4,6,8]){const t=seedAnchors(defaultLayout().spaces[0].tiles,cols).map(x=>['cpu','ram','dns','traffic','attention','modules'].includes(x.id)?{...x,expanded:true,expandedWidth:4}:x);noVisualOverlap(visualLayout(t,cols,{cpu:6,ram:5,dns:10,traffic:7,attention:5,modules:12},false),cols);}});

test('free move into occupied cell gives moving tile priority and displaces only conflicts',()=>{const ts=seedAnchors(defaultLayout().spaces[0].tiles,4);const a=visualLayout(ts,4,{},false);const ram=a.find(t=>t.id==='ram');const next=moveFree(ts,4,'cpu',ram.x,ram.y);const b=visualLayout(next,4,{},false);assert.equal(b.find(t=>t.id==='cpu').x,ram.x);assert.equal(b.find(t=>t.id==='cpu').y,ram.y);noVisualOverlap(b,4);const locked=ts.map(t=>t.id==='ram'?{...t,locked:true}:t);assert.deepEqual(moveFree(locked,4,'cpu',ram.x,ram.y),locked);});

import {resizeChoice,resizeWidth} from '../src/lib/workspace.js';
test('expanded widths are independent of collapsed height, both directions including 4 to 1',()=>{for(const id of ['cpu','ram','thermal','traffic','dns','modules','attention'])for(const size of widgetFor({id}).sizes){const t={id,size,w:4,expanded:true};assert.equal(resizeChoice(t,-3,0,4),1);assert.equal(resizeChoice({...t,w:1},3,0,4),4);assert.equal(resizeChoice(t,-2,8,4),2);assert.equal(resizeChoice({...t,w:2},-1,0,2),1);}assert.equal(resizeWidth(4,2),2);});
test('collapsed cards shrink width before height, including panels and legacy 4x4',()=>{assert.equal(resizeChoice({id:'traffic',size:'4x2',w:4},-3,0,4),'1x1');assert.equal(resizeChoice({id:'modules',size:'4x4',w:4},-3,0,4),'1x1');assert.equal(resizeChoice({id:'modules',size:'1x1',w:1},3,0,4),'4x2');assert.equal(resizeChoice({id:'cpu',size:'1x1',w:1},1,2,4),'2x2');});

import {chartReady,corePreview} from '../src/lib/workspace.js';
test('chart readiness requires distinct finite sample timestamps, not invented zeros',()=>{assert(!chartReady([]));assert(!chartReady([[{time:1,value:0}]]));assert(!chartReady([[{time:1,value:0},{time:1,value:2},{time:2,value:null}]]));assert(chartReady([[{time:1,value:0},{time:2,value:2}]]));assert(chartReady([[],[{time:4,value:0},{time:5,value:1}]]));});
test('core preview caps overview rows and counts valid remaining cores',()=>{assert.deepEqual(corePreview(['CPU 0 · 0%','CPU 1 · 7.5%','CPU 2 · 100%','CPU 3 · 55%','CPU 4 · 101%','bad']),{rows:[{label:'CPU 0',percent:0},{label:'CPU 1',percent:7.5}],more:2});assert.deepEqual(corePreview(null),{rows:[],more:0});});

import {workspaceHistoryCache,restoreWorkspaceHistory,sameWorkspaceBoot} from '../src/lib/workspace.js';
test('workspace cache restores genuine samples after reload, without serializing source objects',()=>{
 const now=2000000,boot=1000000;
 let r=recordHistory({}, {}, {cpu:{percent:13},traffic:{rx:1,tx:2}}, {cpu:{},'traffic-rx':'eth0|first','traffic-tx':'eth0|first'},true,now-30000);
 r=recordHistory(r.history,r.keys,{cpu:{percent:25},traffic:{rx:3,tx:4}},{cpu:{},'traffic-rx':'eth0|second','traffic-tx':'eth0|second'},true,now-15000);
 const raw=JSON.stringify(workspaceHistoryCache(r.history,r.keys,boot,now));const restored=restoreWorkspaceHistory(raw,boot+2000,now);
 assert.deepEqual(restored.history.cpu,r.history.cpu);assert.equal(restored.keys.cpu,undefined);assert.equal(restored.keys.trafficInterface,'eth0');assert(chartReady([restored.history.cpu]));
 const fresh=recordHistory(restored.history,restored.keys,{cpu:{percent:41},traffic:{rx:3,tx:4}},{cpu:{},'traffic-rx':'eth0|second','traffic-tx':'eth0|second'},true,now);
 assert.deepEqual(fresh.history.cpu.map(x=>x.value),[13,25,41]);assert.equal(fresh.history['traffic-rx'].length,2);
});
test('workspace cache rejects stale, invalid, oversized and different-boot entries',()=>{
 const now=2000000,boot=1000000;const history={cpu:[{time:now-1200001,value:20},{time:now-2000,value:15},{time:now-1000,value:101},{time:now+1,value:10}],ram:[{time:now-2000,value:30}],token:[{time:now,value:1}]};
 const raw=JSON.stringify(workspaceHistoryCache(history,{cpu:{secret:'do-not-store'}},boot,now));assert(!raw.includes('secret'));assert(!raw.includes('token'));
 assert.deepEqual(restoreWorkspaceHistory(raw,boot,now).history.cpu,[{time:now-2000,value:15}]);
 for(const bad of ['{','x'.repeat(32769),'null'])assert.deepEqual(restoreWorkspaceHistory(bad,boot,now).history,{});
 assert.deepEqual(restoreWorkspaceHistory(raw,boot+90000,now).history,{});assert.deepEqual(restoreWorkspaceHistory(raw,boot,now+1200001).history,{});assert(!sameWorkspaceBoot(null,boot));
});
test('workspace history remains bounded and does not connect outages or different routes',()=>{
 const now=2000000,boot=1000000;const history={cpu:Array.from({length:60},(_,i)=>({time:now-100000+i*1000,value:i}))};const saved=workspaceHistoryCache(history,{},boot,now);assert.equal(saved.history.cpu.length,40);
 let r=recordHistory({cpu:[{time:now-60000,value:10}]},{},{cpu:{percent:20}},{cpu:{}},true,now);assert.deepEqual(r.history.cpu.map(p=>p.value),[10,null,20]);
 r=recordHistory({}, {}, {traffic:{rx:1,tx:2}}, {'traffic-rx':'eth0|first','traffic-tx':'eth0|first'},true,now);
 r=recordHistory(r.history,r.keys,{}, {},false,now+1000);
 const restored=restoreWorkspaceHistory(JSON.stringify(workspaceHistoryCache(r.history,r.keys,boot,now+1000)),boot,now+2000);
 r=recordHistory(restored.history,restored.keys,{traffic:{rx:4,tx:5}},{'traffic-rx':'wg0|next','traffic-tx':'wg0|next'},true,now+2000);
 assert.deepEqual(r.history['traffic-rx'].map(p=>p.value),[4]);assert.deepEqual(r.history['traffic-tx'].map(p=>p.value),[5]);
});
import { localVolumes, selectVolumes, dashboardServers, tileMetric } from '../src/lib/dashboard-metrics.js';
import { newTile } from '../src/lib/workspace.js';

test('independent widgets round trip across existing layout and keep disconnected choices', () => {
  const layout=defaultLayout();
  const first={...newTile('storage'),title:'One disk',allVolumes:false,volumes:['uuid:usb']};
  const second={...newTile('storage'),title:'Two disks',allVolumes:false,volumes:['uuid:usb','share://nas/data']};
  assert.notEqual(first.id,second.id);
  layout.spaces[0].tiles.push(first,second);
  const parsed=parseLayout(JSON.stringify(normalizeLayout(layout)));
  assert.deepEqual(parsed.spaces[0].tiles.find(tile=>tile.id===second.id).volumes,second.volumes);
  const volumes=localVolumes({
    mounts:[
      {device:'/dev/sda1',uuid:'usb',mount:'/tmp/mnt/drive',total_bytes:100,used_bytes:20},
      {device:'/dev/sda1',uuid:'usb',mount:'/opt',total_bytes:100,used_bytes:20,
       disk_model:'WDC WD5000LPLX-08ZNTT0',disk_temperature:{celsius:46},disk_temperature_status:'fresh'}
    ]
  });
  assert.deepEqual(volumes.map(row=>row.id),['uuid:usb']);
  assert.equal(volumes[0].temperature,46);
  assert.equal(volumes[0].model,'WDC WD5000LPLX-08ZNTT0');
  assert.equal(selectVolumes(first,volumes).length,1);
  assert.deepEqual(selectVolumes(second,volumes).map(row=>!!row.unavailable),[false,true]);
});

test('missing server leaves matching devices live and installed integration status visible',()=>{
  const now=Date.now(),at=new Date(now).toISOString();
  const devices={schemaVersion:1,generation:2,devices:[
    {id:'a',name:'A',enabled:true,connections:[{id:'one',enabled:true}]},
    {id:'b',name:'B',enabled:true,connections:[{id:'two',enabled:true}]}
  ]};
  const rows=dashboardServers(devices,{schemaVersion:1,generation:2,checks:[
    {connectionId:'one',history:[{status:'down',at}]},
    {connectionId:'two',history:[{status:'up',at,metrics:{cpuPercent:54,swap:{usedBytes:3,totalBytes:8}}}]}
  ]},now);
  const metric=(type,source)=>tileMetric({id:'i',kind:type,source},{},[],rows,
    [{id:'nfqws-manager',name:'NFQWS',installed:true,service_running:false}],true,String);
  assert.equal(metric('server-cpu','a').value,'—');
  assert.equal(metric('server-cpu','b').value,'54%');
  assert.equal(metric('integration','nfqws-manager').value,'Stopped');
});

import { splitAliases, restoreAliases } from '../src/lib/workspace.js';
test('storage aliases survive r1732 hotfix rollback, upgrade, unplug and remount',()=>{
 const old=defaultLayout(), tile=old.spaces[0].tiles.find(t=>t.id==='storage');
 Object.assign(tile,{title:'USB',allVolumes:false,volumes:['uuid:a','mount:/opt']});
 const saved=normalizeLayout(old);
 tile.volumeAliases={'uuid:a':'  Фото  ','mount:/opt':'Apps'};
 const current=parseLayout(JSON.stringify(old)), legacy=splitAliases(current);
 assert.deepEqual(legacy.layout,saved);
 const upgraded=restoreAliases(legacy.layout,JSON.parse(JSON.stringify(legacy.aliases)));
 assert.deepEqual(upgraded,current);
 const disk=upgraded.spaces[0].tiles.find(t=>t.id==='storage');
 assert.deepEqual(selectVolumes(disk,[]).map(r=>[r.name,r.unavailable]),[['Фото',true],['Apps',true]]);
 const rows=[{id:'uuid:a',mountId:'mount:/new',name:'/new'},{id:'mount:/opt',name:'Entware'}];
 assert.deepEqual(selectVolumes({...disk,allVolumes:true},rows).map(r=>r.name),['Фото','Apps']);
 assert.equal(selectVolumes(disk,rows)[0].mountId,'mount:/new');
 assert.equal(rows[0].name,'/new');
 disk.volumeAliases={'uuid:a':'   '};
 assert.deepEqual(normalizeLayout(upgraded),saved);
 assert.equal(selectVolumes(saved.spaces[0].tiles.find(t=>t.id==='storage'),rows)[0].name,'/new');
});
