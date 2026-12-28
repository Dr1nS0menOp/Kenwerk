// SPDX-License-Identifier: Apache-2.0
// Which requests about a shared draft the service takes, and what it says to the others.
import assert from 'node:assert/strict';
import { createServer, request as httpRequest } from 'node:http';
import { test } from 'node:test';
import { setTimeout as wait } from 'node:timers/promises';
import { createRequests } from './requests.mjs';

const TOKEN = 'token-of-the-tests';
const PAGE = '5b0c4a52-6a0f-4c5e-9d0b-3c8a2f1e7d64';
const API = { Authorization: `Bearer ${TOKEN}` };
const REPLACE = {
  hidden: false,
  mark: 'mark',
  document: { type: 'doc', content: [] },
  ended: ['id'],
  decision: 'sealed',
};

/** A server with only the two requests; anything else gets 418. Answers what the drafts were asked. */
async function start(t, drafts = {}, maxBodyBytes = undefined) {
  const asked = [];
  const note =
    (action, answer) =>
    async (...args) => {
      asked.push([action, ...args]);
      return answer(...args);
    };
  const handle = createRequests({
    token: TOKEN,
    maxBodyBytes,
    drafts: {
      read: note('read', drafts.read ?? (() => ({ editing: true }))),
      replace: note('replace', drafts.replace ?? (() => 'done')),
    },
  });
  const server = createServer(async (request, response) => {
    if (!(await handle(request, response))) response.writeHead(418).end();
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  t.after(() => {
    server.closeAllConnections();
    server.close();
  });
  const url = `http://127.0.0.1:${server.address().port}`;
  const send = (path, body, init = {}) =>
    fetch(url + path, {
      method: 'POST',
      headers: API,
      body: typeof body === 'string' ? body : JSON.stringify(body),
      ...init,
    });
  return { url, send, asked };
}

test('both requests answer their kind', async (t) => {
  const { send, asked } = await start(t);
  const read = await send(`/documents/${PAGE}/read`, { hidden: true });
  assert.deepEqual(await read.json(), { kind: 'shared_draft', editing: true });
  const replaced = await send(`/documents/${PAGE}/replace`, REPLACE);
  assert.deepEqual(await replaced.json(), { kind: 'replaced', result: 'done' });
  assert.deepEqual(asked[0], ['read', PAGE, { hidden: true }]);
  assert.deepEqual(asked[1].slice(0, 3), ['replace', PAGE, REPLACE]);
});

test('a request without the token of the API is refused before its body is read', async (t) => {
  const { url, asked } = await start(t);
  for (const headers of [{}, { Authorization: 'Bearer other' }]) {
    // Only the headers are sent. A service that waits for the body never answers this.
    const request = httpRequest(`${url}/documents/${PAGE}/replace`, {
      method: 'POST',
      headers: { ...headers, 'Content-Length': 1000 },
    });
    request.on('error', () => {});
    request.flushHeaders();
    const answer = new Promise((resolve) => request.on('response', (res) => resolve(res.statusCode)));
    const status = await Promise.race([answer, wait(5_000, 'no answer', { ref: false })]);
    request.destroy();
    assert.equal(status, 401);
  }
  assert.deepEqual(asked, []);
});

test('a body that is too large is refused with an answer', async (t) => {
  const { send, asked } = await start(t, {}, 200);
  const res = await send(`/documents/${PAGE}/replace`, { ...REPLACE, mark: 'x'.repeat(300) });
  assert.equal(res.status, 413);
  assert.deepEqual(asked, []);
});

test('a body that lacks what a request needs is refused', async (t) => {
  const { send, asked } = await start(t);
  const bodies = [
    'not json',
    'null',
    {},
    { ...REPLACE, hidden: 'yes' },
    { ...REPLACE, mark: undefined },
    { ...REPLACE, decision: undefined },
    { ...REPLACE, document: { type: 'doc' } },
    { ...REPLACE, ended: undefined },
    { ...REPLACE, ended: [1] },
    { ...REPLACE, base: 3 },
    { ...REPLACE, title: 'A title' },
    { ...REPLACE, base: 'three', title: 'A title' },
  ];
  for (const body of bodies) {
    const res = await send(`/documents/${PAGE}/replace`, body);
    assert.equal(res.status, 400, JSON.stringify(body));
  }
  assert.equal((await send(`/documents/${PAGE}/read`, {})).status, 400);
  assert.deepEqual(asked, []);
});

test('any other request is left alone', async (t) => {
  const { send, asked } = await start(t);
  assert.equal((await send(`/documents/${PAGE}/write`, REPLACE)).status, 418);
  assert.equal((await send('/documents/not-a-page/read', { hidden: false })).status, 418);
  assert.equal((await send(`/documents/${PAGE}/read`, undefined, { method: 'GET' })).status, 418);
  assert.deepEqual(asked, []);
});

test('a draft that cannot be loaded answers 503', async (t) => {
  t.mock.method(console, 'error', () => {});
  const failing = () => {
    throw new Error('no database');
  };
  const { send } = await start(t, { read: failing });
  assert.equal((await send(`/documents/${PAGE}/read`, { hidden: false })).status, 503);
});

test('a replace hears that its caller is gone', async (t) => {
  let caller;
  const gone = new Promise((resolve) => {
    caller = resolve;
  });
  const waiting = async (_page, _body, signal) => {
    signal.addEventListener('abort', () => caller(signal.aborted));
    leaving.abort();
    return gone;
  };
  const leaving = new AbortController();
  const { send } = await start(t, { replace: waiting });
  await assert.rejects(send(`/documents/${PAGE}/replace`, REPLACE, { signal: leaving.signal }));
  assert.equal(await gone, true);
});
