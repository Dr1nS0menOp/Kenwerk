// SPDX-License-Identifier: Apache-2.0
// A store that failed must not cost the text: nobody may type again before everyone has left.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { setTimeout as wait } from 'node:timers/promises';
import { Hocuspocus } from '@hocuspocus/server';
import { NotStoredError, storeOrTryAgain } from './retry.mjs';

const DEBOUNCE_MS = 10;
const ROUNDS = 20;

/** A service whose stores get the answers given, the last one until the test ends, and one line typed in it. */
async function typedOnce(t, answers) {
  t.mock.method(console, 'error', () => {});
  const calls = [];
  let ended = false;
  const service = new Hocuspocus({
    quiet: true,
    debounce: DEBOUNCE_MS,
    onStoreDocument: (payload) =>
      storeOrTryAgain(payload, async () => {
        const answer = answers[Math.min(calls.length, answers.length - 1)];
        calls.push(answer);
        if (answer && !ended) throw answer;
      }),
  });
  const connection = await service.openDirectConnection('page', {});
  const { document } = connection;
  document.transact(() => document.getText('title').insert(0, 'typed'));
  // A store that is still planned, or an open document, would keep the process of the tests alive.
  t.after(() => {
    ended = true;
    document.destroy();
  });
  return { service, document, calls };
}

async function until(holds) {
  for (let round = 0; round < ROUNDS * 10 && !holds(); round++) await wait(DEBOUNCE_MS);
}

test('a store that failed is tried again although nobody types', async (t) => {
  const { service, document, calls } = await typedOnce(t, [new Error('no answer'), new NotStoredError(503), null]);
  await until(() => calls.length === 3);
  await wait(DEBOUNCE_MS * ROUNDS);
  assert.equal(calls.length, 3);
  assert.equal(service.debouncer.isDebounced('onStoreDocument-page'), false);
  assert.equal(document.getText('title').toString(), 'typed');
});

test('a text that is not stored yet stays when the last person leaves', async (t) => {
  const { service, document, calls } = await typedOnce(t, [new NotStoredError(503)]);
  await until(() => calls.length > 0);
  document.removeDirectConnection();
  await service.unloadDocument(document);
  assert.equal(service.documents.get('page'), document);
});

test('a store of a page that is gone is not tried again', async (t) => {
  const { service, calls } = await typedOnce(t, [new NotStoredError(404)]);
  await until(() => calls.length > 0);
  await wait(DEBOUNCE_MS * ROUNDS);
  assert.equal(calls.length, 1);
  assert.equal(service.debouncer.isDebounced('onStoreDocument-page'), false);
});