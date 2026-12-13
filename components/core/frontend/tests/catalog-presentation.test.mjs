import assert from 'node:assert/strict';
import test from 'node:test';
import { readFileSync } from 'node:fs';
import { moduleDisplayName, moduleDescription, moduleSearchNames } from '../src/lib/app-center-i18n.js';

import {
  catalogCategoryKey,
  catalogCategoryLabel,
  buildCatalogCategoryOptions,
  sortCatalogItems,
  buildCatalogDisplayRows
} from '../src/lib/catalogPresentation.js';

test('normalizes legacy and overlapping catalog categories', () => {
  assert.equal(catalogCategoryKey({ category:'VPN / Routing' }), 'routing');
  assert.equal(catalogCategoryKey({ category:'Remote Access' }), 'routing');
  assert.equal(catalogCategoryKey({ category:'DPI / Bypass' }), 'adaptation');
  assert.equal(catalogCategoryKey({ category:'DNS / Filtering' }), 'dns');
  assert.equal(catalogCategoryKey({ category:'DNS / Routing' }), 'dns');
  assert.equal(catalogCategoryKey({ category:'Proxy / Routing' }), 'proxy');
  assert.equal(catalogCategoryKey({ category:'Toolkit' }), 'network');
  assert.equal(catalogCategoryKey({ category:'Backup' }), 'automation');
  assert.equal(catalogCategoryKey({ category:'Unknown Legacy Category' }), 'other');
});

test('module items do not expose RouterForge as a visible category', () => {
  assert.equal(catalogCategoryLabel({ kind:'module', id:'dns' }, 'ru'), 'DNS и фильтрация');
  assert.equal(catalogCategoryLabel({ kind:'module', id:'admin' }, 'ru'), 'Система и администрирование');
  assert.equal(catalogCategoryLabel({ kind:'module', id:'nfqws-manager' }, 'ru'), 'Сетевая совместимость');
});

test('category labels are softened and localized without mutating source category', () => {
  const routingItem = { category:'VPN / Routing' };
  const adaptationItem = { category:'DPI / Bypass' };
  assert.equal(catalogCategoryLabel(routingItem, 'ru'), 'Маршрутизация и туннелирование');
  assert.equal(catalogCategoryLabel(adaptationItem, 'ru'), 'Сетевая совместимость');
  assert.equal(catalogCategoryLabel(adaptationItem, 'en'), 'Network Compatibility');
  assert.equal(routingItem.category, 'VPN / Routing');
  assert.equal(adaptationItem.category, 'DPI / Bypass');
});

test('category options merge overlapping raw categories', () => {
  const options = buildCatalogCategoryOptions([
    { category:'DNS' },
    { category:'DNS / Filtering' },
    { category:'DNS / Routing' },
    { category:'Proxy' }
  ], 'ru');

  assert.deepEqual(options, [
    { key:'dns', name:'DNS и фильтрация', count:3 },
    { key:'proxy', name:'Прокси', count:1 }
  ]);
});

test('sorting supports update and installed priority', () => {
  const items = [
    { id:'a', name:'Alpha', installed:false, update_available:false },
    { id:'b', name:'Beta', installed:true, update_available:false },
    { id:'c', name:'Gamma', installed:true, update_available:true }
  ];
  assert.deepEqual(sortCatalogItems(items, 'updates', 'en').map((item) => item.id), ['c','b','a']);
  assert.deepEqual(sortCatalogItems(items, 'installed', 'en').map((item) => item.id), ['c','b','a']);
});

test('grouping emits stable category headers and item rows', () => {
  const rows = buildCatalogDisplayRows([
    { id:'vpn-b', name:'Beta', category:'VPN / Routing' },
    { id:'dns-a', name:'Alpha', category:'DNS / Filtering' },
    { id:'vpn-a', name:'Alpha', category:'Remote Access' }
  ], 'category', 'name', 'en');

  assert.deepEqual(rows.map((row) => row.type === 'group' ? `#${row.label}:${row.count}` : row.item.id), [
    '#DNS & Filtering:1',
    'dns-a',
    '#Routing & Tunneling:2',
    'vpn-a',
    'vpn-b'
  ]);
});


test('all published official modules have consistent RU/EN names and useful descriptions', () => {
  const release = JSON.parse(readFileSync(new URL('../../../../release/channels/dev.json', import.meta.url), 'utf8'));
  const components = release.components;
  assert.equal(components.length,12);
  for (const component of components) {
    const item={kind:'module',id:component.id,name:'Original name'};
    for(const locale of ['ru','en']) {
      assert.notEqual(moduleDisplayName(item,locale),'Original name',component.id);
      assert.ok(moduleDescription(item,locale).length>35,component.id);
    }
    assert.equal(item.name,'Original name');
  }
  assert.equal(moduleDisplayName({kind:'module',id:'admin'},'ru'),'Управление');
  assert.equal(moduleDisplayName({kind:'integration',id:'dns',name:'Upstream DNS'},'ru'),'Upstream DNS');
  assert.equal(moduleDisplayName({kind:'module',id:'new-module',name:'New module'},'ru'),'New module');
});


test('compact official labels and former search aliases are preserved in both locales', () => {
  const names = {
    'routerforge-core':['Ядро','Core'], admin:['Управление','Control'], monitoring:['Мониторинг','Monitoring'],
    dns:['DNS','DNS'], 'dns-router':['DNS Router','DNS Router','DNS-маршрутизатор'],
    'network-tools':['Инструменты','Tools','Сетевые инструменты','Network Tools'],
    'nfqws-manager':['NFQWS','NFQWS','Управление NFQWS','NFQWS Manager'],
    'antiscan-manager':['Antiscan','Antiscan','Управление Antiscan','Antiscan Manager'],
    'port-access-manager':['Доступ к портам','Port Access'],
    'crowdsec-manager':['CrowdSec','CrowdSec','Управление CrowdSec','CrowdSec Manager'],
    profiling:['Профилирование','Profiling'], 'server-manager':['Серверы','Servers']
  };
  for (const [id, [ru, en, ...aliases]] of Object.entries(names)) {
    const item = {id,kind:'module',name:`Original ${id}`};
    assert.equal(moduleDisplayName(item,'ru'),ru);
    assert.equal(moduleDisplayName(item,'en'),en);
    for (const term of [ru,en,id,item.name,...aliases]) assert.ok(moduleSearchNames(item).includes(term),term);
  }
  assert.ok(moduleSearchNames({kind:'module',id:'admin'}).includes('Management'));
  const upstream={kind:'integration',id:'nfqws-manager',name:'Upstream NFQWS Manager'};
  assert.equal(moduleDisplayName(upstream,'ru'),upstream.name);
  assert.ok(!moduleSearchNames(upstream).includes('Управление NFQWS'));
});
