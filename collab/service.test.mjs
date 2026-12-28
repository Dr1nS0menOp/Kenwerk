// SPDX-License-Identifier: Apache-2.0
// What the service answers on its own port, and what it does with the browsers it lets in.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { startService, stateOf, until, wordsOf } from './fakes.mjs';

const PAGE = '5b0c4a52-6a0f-4c5e-9d0b-3c8a2f1e7d64';

test('the service says that it runs', async (t) => {
  const { port } = await startService(t);
  const res = await fetch(`http://127.0.0.1:${port}/livez`);
  assert.equal(await res.text(), 'ok');
});

test('a browser whose right ended is closed at a recheck of the API alone', async (t) => {
  const service = await startService(t);
  service.stored.set(PAGE, stateOf('text'));
  const browser = service.browse(PAGE);
  await until(() => service.hocuspocus.documents.get(PAGE)?.connections.size === 1 && browser.synced);
  service.answerTo.authorize = async () => false;
  await service.post('/recheck', undefined, { Authorization: 'Bearer other' });
  assert.equal(service.calls.authorized.length, 1);
  assert.equal((await service.post('/recheck')).status, 202);
  await until(() => !service.hocuspocus.documents.has(PAGE));
});

test('a refused text sends its writer back to the last good one', async (t) => {
  const service = await startService(t);
  service.stored.set(PAGE, stateOf('good'));
  service.answerTo.store = async () => 422;
  const writer = service.browse(PAGE, 'writer');
  await until(() => writer.synced);
  writer.type('refused');
  await until(() => !service.hocuspocus.documents.has(PAGE));
  assert.equal(service.calls.stores.length, 1);
  const next = service.browse(PAGE);
  await until(() => next.synced);
  assert.deepEqual(wordsOf(next.document), ['good']);
});

test('the service accepts one spelling of a page id', async (t) => {
  t.mock.method(console, 'error', () => {});
  const service = await startService(t);
  for (const name of [PAGE.toUpperCase(), `${PAGE} `, 'page', `{${PAGE}}`]) {
    const browser = service.browse(name);
    await until(() => browser.refused, name);
  }
  assert.deepEqual(service.calls.authorized, []);
  assert.equal(service.hocuspocus.documents.size, 0);
});

test('whoever wrote a refused text is not named with the next one', async (t) => {
  const service = await startService(t);
  service.stored.set(PAGE, stateOf('good'));
  service.answerTo.store = async () => 422;
  const refused = service.browse(PAGE, 'refused');
  await until(() => refused.synced);
  refused.type('refused');
  await until(() => service.calls.stores.length > 0 && !service.hocuspocus.documents.has(PAGE));
  service.answerTo.store = async () => 204;
  const next = service.browse(PAGE, 'next');
  await until(() => next.synced);
  next.type('good too');
  await until(() => service.calls.stores.length === 2);
  assert.deepEqual(service.calls.stores[1].authors, ['next']);
});

test('a browser without a right is refused', async (t) => {
  const service = await startService(t);
  service.answerTo.authorize = async () => false;
  const browser = service.browse(PAGE);
  await until(() => browser.refused);
  assert.equal(service.hocuspocus.documents.has(PAGE), false);
});
