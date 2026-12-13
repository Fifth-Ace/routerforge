import assert from 'node:assert/strict';
import test from 'node:test';

import { catalogItemServiceNeedsAttention, railInstalledIntegrations } from '../src/lib/integrations.js';

test('does not warn when only optional service definitions are declared', () => {
  const item = {
    installed: true,
    builtin: false,
    service: '',
    service_running: false,
    detection: {
      services: [
        '/opt/etc/init.d/S99geo-split',
        '/opt/etc/init.d/S80nginx-webui'
      ]
    }
  };

  assert.equal(catalogItemServiceNeedsAttention(item), false);
});

test('warns when an actually detected service has no running runtime signal', () => {
  const item = {
    installed: true,
    builtin: false,
    service: '/opt/etc/init.d/S99geo-split',
    service_running: false
  };

  assert.equal(catalogItemServiceNeedsAttention(item), true);
});

test('does not warn when the detected service runtime is healthy', () => {
  const item = {
    installed: true,
    builtin: false,
    service: '/opt/etc/init.d/S99geo-split',
    service_running: true
  };

  assert.equal(catalogItemServiceNeedsAttention(item), false);
});

test('rail presentation collapses the same upstream project into one installed integration', () => {
  const rows = railInstalledIntegrations([
    {
      id: 'nfqws-web',
      name: 'nfqws Web UI',
      project_url: 'https://github.com/nfqws/nfqws-keenetic-web',
      installed: true,
      update_available: false,
      service_running: true
    },
    {
      id: 'nfqws-keenetic-web',
      name: 'nfqws Web UI',
      project_url: 'https://github.com/nfqws/nfqws-keenetic-web/',
      installed: true,
      update_available: true,
      service_running: false
    }
  ]);

  assert.equal(rows.length, 1);
  assert.equal(rows[0].update_available, true);
  assert.equal(rows[0].service_running, true);
});

test('rail presentation does not collapse distinct projects that happen to share a name', () => {
  const rows = railInstalledIntegrations([
    {
      id: 'one',
      name: 'Same Name',
      project_url: 'https://github.com/example/one',
      installed: true
    },
    {
      id: 'two',
      name: 'Same Name',
      project_url: 'https://github.com/example/two',
      installed: true
    }
  ]);

  assert.equal(rows.length, 2);
});

test('rail presentation excludes non-installed integrations', () => {
  const rows = railInstalledIntegrations([
    { id: 'installed', name: 'Installed', installed: true },
    { id: 'preview', name: 'Preview', installed: false }
  ]);

  assert.deepEqual(rows.map((item) => item.id), ['installed']);
});

import { integrationProviders, integrationHubAvailable } from '../src/lib/integrations.js';
test('standalone Server Module opens integrations only when installed', () => {
  const server = {id:'server-manager', installed:true};
  assert.equal(integrationHubAvailable([server], []), true);
  assert.deepEqual(integrationProviders([server], []), [server]);
  assert.equal(integrationHubAvailable([{...server, installed:false}], []), false);
});

import { metricValues, latestMetrics, preferredInterface, historySeries, deviceStatus } from '../src/lib/server-dashboard.js';
test('server dashboard preserves missing values and bounded measured history', () => {
  const metrics = {cpuPercent:12.5,memory:{usedBytes:2,totalBytes:8},filesystems:[{mount:'/',usedBytes:5,totalBytes:10}],network:[{interface:'tun0',rxBps:100,txBps:200},{interface:'eth0',rxBps:4,txBps:0}]};
  const good = {status:'up',at:'2026-11-30T00:00:00Z',metrics};
  const failed = {status:'down',at:'2026-11-30T00:01:00Z'};
  assert.deepEqual(metricValues(metrics),{cpu:12.5,ram:25,disk:50,swap:null});
  assert.deepEqual(metricValues(null),{cpu:null,ram:null,disk:null,swap:null});
  assert.equal(latestMetrics([good,failed]).stale,true);
  assert.equal(latestMetrics([failed]),null);
  assert.equal(preferredInterface(metrics).interface,'eth0');
  assert.equal(preferredInterface(metrics,'tun0').interface,'tun0');
  const series=historySeries([...Array(61).fill(good),failed],'eth0');
  assert.equal(series.length,60);assert.equal(series[0].rx,4);assert.equal(series[0].tx,0);assert.equal(series[59].cpu,null);assert.equal(series[59].rx,null);
  assert.equal(historySeries([good],'missing')[0].rx,null);
});
test('server dashboard distinguishes unavailable, paused and credential errors', () => {
  const d={enabled:true,connections:[{id:'a',enabled:true},{id:'b',enabled:true}]};
  const at=new Date().toISOString();
  const observed=status=>({status,at});
  const h={a:[observed('up')],b:[observed('auth-error')]};
  assert.equal(deviceStatus(d,h,true),'mixed');
  assert.equal(deviceStatus(d,h,false),'paused');
  assert.equal(deviceStatus(d,h,true,true),'unknown');
  assert.equal(deviceStatus(d,{a:[observed('auth-error')]},true),'attention');
  assert.equal(deviceStatus(d,{a:[observed('down')],b:[observed('down')]},true),'offline');
  assert.equal(deviceStatus(d,{a:[observed('up')],b:[observed('up')]},true),'online');
  assert.equal(deviceStatus(d,{},true),'unknown');
  assert.equal(deviceStatus(d,{a:[{status:'up'}],b:[{status:'up'}]},true),'unknown');
  assert.equal(deviceStatus(d,{a:[{status:'up',at:'2000-01-01T00:00:00Z'}]},true),'unknown');
});

import { chartWindow, chartStats, chartCeiling, chartGeometry } from '../src/lib/server-dashboard.js';
test('resource graphs preserve gaps, zero values and actual time coordinates',()=>{
 const rows=[{at:'2026-11-30T00:00:00Z',cpu:5,rx:0,tx:30},{at:'2026-11-30T00:01:00Z',cpu:null,rx:null,tx:null},{at:'2026-11-30T00:02:00Z',cpu:20,rx:100,tx:20},{at:'2026-11-30T00:04:00Z',cpu:10,rx:30,tx:60}];
 assert.equal(chartWindow(rows,2).length,2);
 assert.deepEqual(chartStats(rows,'cpu'),{avg:35/3,peak:20,count:3});
 assert.deepEqual(chartStats(rows,'rx'),{avg:130/3,peak:100,count:3});
 assert.equal(chartCeiling(rows,['rx','tx']),100);
 assert.equal(chartCeiling(rows,['cpu'],true),20);
 const segments=chartGeometry(rows,'cpu',20);
 assert.equal(segments.length,2);assert.equal(segments[0].area,null);assert.equal(segments[1].points[0].x,223);assert.equal(segments[1].points[1].x,392);assert.ok(segments[1].line.includes(' C'));assert.ok(segments[1].area.endsWith(' Z'));
 assert.equal(chartGeometry(rows,'swap',100).length,0);
});

import { curveSegment, sparkSegments, dnsHistoryRows, countCeiling } from '../src/lib/chart-primitives.js';
test('shared chart primitives use real points and monotone segment control values', () => {
  const a={x:0,y:8},b={x:30,y:2},c={x:50,y:10};
  const p=curveSegment([a,b,c],12);
  assert.equal(p.line,'M0,8 C15,8 15,2 30,2 C40,2 40,10 50,10');
  assert.equal(p.area,p.line+' L50,12 L0,12 Z');
  assert.equal(curveSegment([a],12).area,null);
  const spark=sparkSegments([0,5,null,2,9]);
  assert.equal(spark.length,2);assert.equal(spark[0].points[0].value,0);
  assert.equal(spark[0].points.at(-1).x,25);assert.equal(spark[1].points[0].x,75);
  assert.deepEqual(sparkSegments([null,undefined,'0',NaN]),[]);
  const one=sparkSegments([7]);assert.equal(one.length,1);assert.equal(one[0].points.length,1);assert.equal(one[0].area,null);
});
test('DNS chart uses actual bucket times and separate count domains', () => {
  const rows=dnsHistoryRows([{time:'2026-11-30T00:03:00Z',requests:500,errors:3,timeouts:0},
    {time:'2026-11-30T00:00:00Z',requests:0,fallbacks:1,errors:null,timeouts:2},
    {time:'bad',requests:5000}, {time:'2026-11-30T00:01:00Z',requests:null,errors:0}]);
  assert.equal(rows.length,3);assert.equal(rows[0].requests,0);assert.equal(rows[0].errors,null);
  assert.equal(rows[1].requests,null);assert.equal(rows[1].errors,0);assert.equal(rows[2].fallbacks,null);
  assert.equal(rows[2].timeouts,0);assert.equal(countCeiling(rows,['requests']),800);
  assert.equal(countCeiling(rows,['fallbacks','errors','timeouts']),4);
  assert.equal(chartGeometry(rows,'requests',800).length,2);
});


test('chart transition uses timestamp matches and starts appended points from last observation', async()=>{
 const { chartTransitionPoints }=await import('../src/lib/chart-primitives.js');
 const prev=[{time:1,x:0,y:20},{time:2,x:100,y:30}];
 const next=[{time:2,x:0,y:31},{time:3,x:100,y:10}];
 assert.deepEqual(chartTransitionPoints(prev,next),[{time:2,x:100,y:30},{time:3,x:100,y:30}]);
 assert.equal(chartTransitionPoints(prev,[{time:4,x:0,y:0}]),null);
 assert.equal(next[1].y,10);
 assert.deepEqual(sparkSegments([0,5],['a','b'])[0].points.map(p=>p.time),['a','b']);
});
