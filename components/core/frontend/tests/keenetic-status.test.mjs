import { test } from 'node:test';
import assert from 'node:assert/strict';
import { describeKeenetic as describe } from '../src/routes/settings/keenetic-status.mjs';
const automatic = { configured: true, source: 'automatic', state: 'reachable', version: '5.2.1' };
const legacy = { configured: false, source: 'legacy', state: 'reachable' };
for (const [name, status, options, tone, badge] of [
  ['automatic connected', automatic, {}, 'good', 'Подключено'],
  ['manual connected', {...automatic, source: 'manual'}, {}, 'good', 'Подключено'],
  ['legacy', legacy, {}, 'warn', 'Без токена'],
  ['rejected token', {...automatic,state:'authorization_required'}, {}, 'bad','Нет доступа'],
  ['missing required token', {...legacy,state:'authorization_required'}, {}, 'bad','Нет доступа'],
  ['stored but offline', {...automatic,state:'unavailable'}, {}, 'bad','Нет связи'],
  ['invalid response', {...automatic,state:'invalid_response'}, {}, 'bad','Нет связи'],
  ['unreadable', {configured:false, source:'unknown',state:'credential_error'}, {}, 'bad','Ошибка токена'],
  ['initial', null, {}, 'neutral','Не проверено'],
  ['failed refresh', automatic, {stale:true}, 'warn','Не проверено'],
  ['in progress', automatic, {busy:true}, 'neutral','Проверка…'],
  ['English', automatic, {locale:'en'}, 'good','Connected'],
  ['unknown source', {...automatic,source:'unknown'}, {}, 'bad','Нет связи'],
]) test(name, () => { const r = describe(status, options); assert.equal(r.tone,tone); assert.equal(r.badge,badge); });
