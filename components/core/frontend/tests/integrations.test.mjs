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
  assert.deepEqual(metricValues(metrics),{cpu:12.5,ram:25,disk:50});
  assert.deepEqual(metricValues(null),{cpu:null,ram:null,disk:null});
  assert.equal(latestMetrics([good,failed]).stale,true);
  assert.equal(latestMetrics([failed]),null);
  assert.equal(preferredInterface(metrics).interface,'eth0');
  assert.equal(preferredInterface(metrics,'tun0').interface,'tun0');
  const series=historySeries([...Array(9).fill(good),failed],'eth0');
  assert.equal(series.length,8);assert.equal(series[0].rx,4);assert.equal(series[0].tx,0);assert.equal(series[7].cpu,null);assert.equal(series[7].rx,null);
  assert.equal(historySeries([good],'missing')[0].rx,null);
});
test('server dashboard distinguishes unavailable, paused and credential errors', () => {
  const d={enabled:true,connections:[{id:'a',enabled:true},{id:'b',enabled:true}]};
  const h={a:[{status:'up'}],b:[{status:'auth-error'}]};
  assert.equal(deviceStatus(d,h,true),'mixed');
  assert.equal(deviceStatus(d,h,false),'paused');
  assert.equal(deviceStatus(d,h,true,true),'unknown');
  assert.equal(deviceStatus(d,{a:[{status:'auth-error'}]},true),'attention');
  assert.equal(deviceStatus(d,{a:[{status:'down'}],b:[{status:'down'}]},true),'offline');
  assert.equal(deviceStatus(d,{a:[{status:'up'}],b:[{status:'up'}]},true),'online');
  assert.equal(deviceStatus(d,{},true),'unknown');
});
