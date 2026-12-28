// SPDX-License-Identifier: Apache-2.0
// For tests only: an API that keeps shared documents in memory, and a browser on a real socket.
import { createServer } from 'node:http';
import { setTimeout as wait } from 'node:timers/promises';
import * as decoding from 'lib0/decoding';
import * as encoding from 'lib0/encoding';
import * as sync from 'y-protocols/sync';
import * as Y from 'yjs';
import { TICKET_HEADER } from './access.mjs';
import { createService } from './service.mjs';

export const TOKEN = 'token-of-the-tests';
/** Short enough to wait for, and long enough for the first request on a busy computer. */
export const TIMES = { load: 1_000, turn: 1_000, typing: 1_000, decision: 1_000 };

const SYNC = 0;
const AUTH = 2;
const PERMISSION_DENIED = 1;

/** Long, because a busy computer is slow and only a test that fails waits for all of it. */
const PATIENCE_MS = 10_000;

export async function until(holds, what = 'what the test waits for') {
  const end = performance.now() + PATIENCE_MS;
  while (performance.now() < end) {
    if (holds()) return;
    await wait(5);
  }
  throw new Error(`${what} did not happen`);
}

/** Milliseconds this thread worked. A busy computer stretches the clock far more than this. */
export function worked() {
  const { user, system } = process.threadCpuUsage();
  return (user + system) / 1000;
}

const paragraph = (text) => ({ type: 'paragraph', content: [{ type: 'text', text }] });
export const pageOf = (...texts) => ({ type: 'doc', content: texts.map(paragraph) });

function write(document, text) {
  const line = new Y.XmlElement('paragraph');
  line.insert(0, [new Y.XmlText(text)]);
  document.getXmlFragment('default').push([line]);
}

/** The state of a shared document with one paragraph per text. */
export function stateOf(...texts) {
  const document = new Y.Doc();
  document.getMap('meta').set('seeder', 'someone');
  for (const text of texts) write(document, text);
  return Buffer.from(Y.encodeStateAsUpdate(document));
}

export function documentOf(state) {
  const document = new Y.Doc();
  Y.applyUpdate(document, state);
  return document;
}

export const wordsOf = (document) =>
  document
    .getXmlFragment('default')
    .toArray()
    .map((line) => line.toArray().join(''));

async function bodyOf(request) {
  const chunks = [];
  for await (const chunk of request) chunks.push(chunk);
  return JSON.parse(Buffer.concat(chunks).toString('utf8') || 'null');
}

/**
 * The API. `answerTo.store(body)` gives the status of a store, or null for a dropped connection; what
 * it answers 204 to is kept. A test puts another function in the place of one in `answerTo`.
 */
async function startAPI() {
  const stored = new Map();
  /** Stored drafts that only repeat a version. Only the server's own load gets them. */
  const hidden = new Map();
  const calls = { stores: [], loads: [], authorized: [] };
  const answerTo = {
    store: async () => 204,
    load: async () => undefined,
    authorize: async () => true,
  };

  async function store(name, request, response) {
    const body = await bodyOf(request);
    calls.stores.push(body);
    const answer = await answerTo.store(body);
    if (answer === null) return request.socket.destroy();
    const { status, code } = typeof answer === 'number' ? { status: answer } : answer;
    if (status === 204) stored.set(name, Buffer.from(body.state, 'base64'));
    response.writeHead(status, { 'Content-Type': 'application/json' });
    return response.end(status === 204 ? undefined : JSON.stringify({ error: { code } }));
  }

  async function load(name, url, response) {
    calls.loads.push(url.search);
    const status = await answerTo.load();
    if (status) return response.writeHead(status).end();
    const state = stored.get(name) ?? (url.searchParams.get('hidden') === 'true' ? hidden.get(name) : undefined);
    return state ? response.writeHead(200).end(state) : response.writeHead(204).end();
  }

  async function authorize(request, response) {
    const { ticket } = await bodyOf(request);
    calls.authorized.push(ticket);
    const allowed = await answerTo.authorize();
    response.end(JSON.stringify({ allowed, ticket: `${ticket}+`, user_id: ticket.replaceAll('+', ''), name: 'A' }));
  }

  const server = createServer((request, response) => {
    const url = new URL(request.url, 'http://api');
    const name = url.pathname.split('/').at(-1);
    if (name === 'authorize') return authorize(request, response);
    return request.method === 'PUT' ? store(name, request, response) : load(name, url, response);
  });
  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  return { server, url: `http://127.0.0.1:${server.address().port}`, stored, hidden, calls, answerTo };
}

/** A browser on a real socket, with its own copy of the document. */
function openBrowser(port, name, id) {
  const document = new Y.Doc();
  const browser = { document, synced: false, refused: false, closed: false };
  const socket = new WebSocket(`ws://127.0.0.1:${port}`, { headers: { [TICKET_HEADER]: id } });
  socket.binaryType = 'arraybuffer';
  const send = (type, fill) => {
    const encoder = encoding.createEncoder();
    encoding.writeVarString(encoder, name);
    encoding.writeVarUint(encoder, type);
    fill(encoder);
    if (socket.readyState === WebSocket.OPEN) socket.send(encoding.toUint8Array(encoder));
  };
  socket.onopen = () => {
    send(AUTH, (encoder) => {
      encoding.writeVarUint(encoder, 0);
      encoding.writeVarString(encoder, 'the header decides');
    });
    send(SYNC, (encoder) => sync.writeSyncStep1(encoder, document));
  };
  socket.onclose = () => {
    browser.closed = true;
  };
  socket.onmessage = ({ data }) => {
    const decoder = decoding.createDecoder(new Uint8Array(data));
    decoding.readVarString(decoder);
    const type = decoding.readVarUint(decoder);
    if (type === AUTH && decoding.readVarUint(decoder) === PERMISSION_DENIED) browser.refused = true;
    if (type !== SYNC) return;
    const answer = encoding.createEncoder();
    const kind = sync.readSyncMessage(decoder, answer, document, 'service');
    if (kind === sync.messageYjsSyncStep2) browser.synced = true;
    if (kind === sync.messageYjsSyncStep1) {
      send(SYNC, (encoder) => encoding.writeUint8Array(encoder, encoding.toUint8Array(answer)));
    }
  };
  document.on('update', (update, origin) => {
    if (origin !== 'service') send(SYNC, (encoder) => sync.writeUpdate(encoder, update));
  });
  browser.type = (text) => document.transact(() => write(document, text));
  browser.words = () => wordsOf(document);
  browser.leave = () => socket.close();
  return browser;
}

/** Runs every planned store while the API still answers: later it would be tried again for ever. */
async function runPlannedStores({ documents, debouncer }) {
  for (let round = 0; round < 200; round++) {
    const stores = [...documents.keys()].map((name) => `onStoreDocument-${name}`);
    stores.filter((store) => debouncer.isDebounced(store)).forEach((store) => void debouncer.executeNow(store));
    if (!stores.some((store) => debouncer.isDebounced(store) || debouncer.isCurrentlyExecuting(store))) return;
    await wait(10);
  }
}

/**
 * The service on a free port, with the API it asks. Both end with the test. A read or replace without
 * an answer within `patience` fails the test: one that is cut off by its own limit counts as cancelled.
 */
export async function startService(t, { patience = 20_000, ...options } = {}) {
  const api = await startAPI();
  const service = createService({
    apiURL: api.url,
    token: TOKEN,
    port: 0,
    times: TIMES,
    save: { debounce: 20, maxDebounce: 40 },
    ...options,
  });
  await service.listen();
  const { port } = service.server.address;
  const browsers = [];
  t.after(async () => {
    // A test that failed halfway leaves requests waiting, and stores that would be tried for ever.
    Object.assign(api.answerTo, { store: async () => 204, load: async () => undefined });
    api.server.closeAllConnections();
    browsers.forEach((browser) => browser.leave());
    await runPlannedStores(service.server.hocuspocus);
    await Promise.race([service.close(), wait(2_000)]);
    // Typing the API did not take keeps its document in memory, whose timer keeps the process alive.
    service.server.hocuspocus.documents.forEach((document) => document.destroy());
    api.server.closeAllConnections();
    api.server.close();
  });

  const post = (path, body, headers = { Authorization: `Bearer ${TOKEN}` }) =>
    fetch(`http://127.0.0.1:${port}${path}`, {
      method: 'POST',
      headers,
      body: JSON.stringify(body),
      signal: AbortSignal.timeout(patience),
    });
  async function ask(action, name, body) {
    const res = await post(`/documents/${name}/${action}`, body);
    return res.status === 200 ? res.json() : { status: res.status };
  }
  return {
    ...api,
    hocuspocus: service.server.hocuspocus,
    port,
    post,
    read: (name, hidden = false) => ask('read', name, { hidden }),
    async replace(name, { mark }, document, more = {}) {
      const asked = { hidden: false, mark, document, ended: [], decision: 'sealed', ...more };
      const answer = await ask('replace', name, asked);
      return answer.result ?? answer;
    },
    browse(name, id = 'reader') {
      const browser = openBrowser(port, name, id);
      browsers.push(browser);
      return browser;
    },
  };
}
