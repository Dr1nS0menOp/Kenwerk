// SPDX-License-Identifier: Apache-2.0
// What the service sends to the API when it stores, and what it makes of the answer.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import * as Y from 'yjs';
import { NoAnswerError, createStore } from './store.mjs';

const TOO_LARGE = 'x'.repeat((16 << 20) + 1);

/** A store whose API gives the statuses in order, and a document with a title in it. */
function setUp(title, statuses = [204]) {
  const sent = [];
  const planned = [];
  const authors = new Map([['page', new Set(['writer'])]]);
  const store = createStore(async (path, init) => {
    sent.push({ path, ...init, body: JSON.parse(init.body) });
    const status = statuses.shift();
    if (!status) throw new Error('the connection dropped');
    return new Response(status === 204 ? null : '{}', { status });
  }, authors);
  const document = new Y.Doc();
  document.name = 'page';
  document.getText('title').insert(0, title);
  const payload = { document, documentName: 'page', instance: { storeDocumentHooks: () => planned.push('store') } };
  return { store, document, payload, sent, planned, authors };
}

test('a text that is too large is refused without a request', async () => {
  const { store, document, payload, sent } = setUp(TOO_LARGE);
  assert.equal(await store.storeTyping(payload), 'refused');
  assert.equal(await store.storeDecision(document, 'sealed'), 'refused');
  assert.deepEqual(sent, []);
});

test('typing is stored with its writers', async () => {
  const { store, payload, sent, authors } = setUp('A title');
  assert.equal(await store.storeTyping(payload), 'stored');
  assert.equal(sent[0].path, '/documents/page');
  assert.equal(sent[0].method, 'PUT');
  assert.equal(sent[0].body.title, 'A title');
  assert.deepEqual(sent[0].body.authors, ['writer']);
  assert.equal(authors.has('page'), false);
});

test('a refused text keeps its writers and plans nothing', async () => {
  const { store, payload, planned, authors } = setUp('A title', [422]);
  assert.equal(await store.storeTyping(payload), 'refused');
  assert.deepEqual([...authors.get('page')], ['writer']);
  assert.deepEqual(planned, []);
});

test('typing that is not stored is planned again', async () => {
  const { store, payload, planned, authors } = setUp('A title', [503]);
  await assert.rejects(store.storeTyping(payload));
  assert.deepEqual(planned, ['store']);
  assert.deepEqual([...authors.get('page')], ['writer']);
});

test('nothing of a document that was given up is stored as typing', async () => {
  const { store, document, payload, sent } = setUp('A title');
  store.giveUp(document);
  assert.equal(await store.storeTyping(payload), 'skipped');
  assert.deepEqual(sent, []);
});

test('a decision is sent once, never without it, and plans nothing', async () => {
  for (const [status, result] of [
    [400, 'failed'],
    [401, 'failed'],
    [429, 'failed'],
    [503, 'failed'],
  ]) {
    const { store, document, sent, planned } = setUp('A title', [status]);
    assert.equal(await store.storeDecision(document, 'sealed'), result);
    assert.equal(sent.length, 1);
    assert.equal(sent[0].body.decision, 'sealed');
    assert.deepEqual(planned, []);
  }
});

test('a decision whose fate nobody knows throws', async () => {
  for (const status of [undefined, 502, 504]) {
    const { store, document, planned } = setUp('A title', [status]);
    await assert.rejects(store.storeDecision(document, 'sealed'), NoAnswerError);
    assert.deepEqual(planned, []);
  }
});
