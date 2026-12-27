// SPDX-License-Identifier: Apache-2.0
// The service for editing together (blueprint 04, ARC-118). It moves changes between
// browsers and keeps the shared document. It has no business logic: every decision
// about who may do what is an answer from the API, and it never writes a version.
import { Server } from '@hocuspocus/server';
import * as Y from 'yjs';
import { createAccess, isTheAPI, ticketFrom } from './access.mjs';
import { noteAuthor, storeNaming } from './authors.mjs';
import { MAX_MESSAGE_BYTES, documentJSON, draftSnapshot, fitsTheStore, notedBase, storeWithSnapshot } from './document.mjs';
import { bindPresence } from './presence.mjs';
import { NotStoredError, storeOrTryAgain } from './retry.mjs';

const API_URL = (process.env.KENWERK_API_URL ?? 'http://localhost:8080').replace(/\/$/, '');
const TOKEN = process.env.KENWERK_COLLAB_TOKEN ?? '';
const PORT = Number(process.env.KENWERK_COLLAB_PORT ?? 1234);
const RECHECK_MS = 60_000;
const SAVE_DEBOUNCE_MS = 2_000;
const SAVE_MAX_DEBOUNCE_MS = 10_000;
const CLOSE_REFUSED_STATE = { code: 4422, reason: 'document-refused' };

if (!TOKEN) {
  console.error('KENWERK_COLLAB_TOKEN is not set');
  process.exit(1);
}

function callAPI(path, init = {}) {
  return fetch(`${API_URL}/collab${path}`, {
    ...init,
    headers: { ...init.headers, Authorization: `Bearer ${TOKEN}`, 'Content-Type': 'application/json' },
  });
}

const { authorize, remember, forget, recheck } = createAccess((body) =>
  callAPI('/authorize', { method: 'POST', body: JSON.stringify(body) }),
);

const authors = new Map();

const server = new Server({
  port: PORT,
  quiet: true,
  // The default of 100 MiB lets one person fill the memory of the service (spec 025).
  websocketOptions: { maxPayload: MAX_MESSAGE_BYTES },
  debounce: SAVE_DEBOUNCE_MS,
  maxDebounce: SAVE_MAX_DEBOUNCE_MS,

  async onAuthenticate({ documentName, requestHeaders, connectionConfig }) {
    const answer = await authorize(documentName, ticketFrom(requestHeaders));
    if (!answer) throw new Error('not allowed');
    connectionConfig.readOnly = false;
    return { user: { id: answer.user_id, name: answer.name }, ticket: answer.ticket };
  },

  async connected({ documentName, context, connection }) {
    const entry = {
      ticket: context.ticket,
      close: (event) => {
        // A closing document says nothing to the browser, so it hears it in words first.
        connection.sendStateless(event.reason);
        connection.close(event);
      },
    };
    remember(documentName, entry);
    context.entry = entry;
  },

  async onDisconnect({ documentName, context }) {
    if (context.entry) forget(documentName, context.entry);
  },

  async onLoadDocument({ documentName, document, context }) {
    const res = await callAPI(`/documents/${documentName}`);
    if (res.status === 204) {
      // One browser fills a new shared document with the published page.
      document.getMap('meta').set('seeder', context.user.id);
      return document;
    }
    if (!res.ok) throw new Error('the document could not be loaded');
    Y.applyUpdate(document, new Uint8Array(await res.arrayBuffer()));
    return document;
  },

  async beforeHandleAwareness({ context, states }) {
    bindPresence(states, context?.user);
  },

  async onChange({ documentName, context }) {
    if (!context.user) return;
    noteAuthor(authors, documentName, context.user.id);
  },

  /** What the API tells the service, on the same port. Throwing ends the request here. */
  async onRequest({ request, response }) {
    if (request.url === '/livez') {
      response.writeHead(200).end('ok');
      throw null;
    }
    if (request.url === '/recheck' && request.method === 'POST' && isTheAPI(request.headers.authorization, TOKEN)) {
      recheck().catch((error) => console.error('recheck failed', error.message));
      response.writeHead(202).end();
      throw null;
    }
  },

  /** Every stored state passes the gate of the API, and a refused one is not kept (SEC-546). */
  async onStoreDocument(payload) {
    const { documentName, document } = payload;
    // Everyone goes back to the last good state. The browsers load it on reconnecting.
    const refuse = () => document.getConnections().forEach((c) => c.close(CLOSE_REFUSED_STATE));
    const state = Y.encodeStateAsUpdate(document);
    if (!fitsTheStore(state)) {
      refuse();
      return;
    }
    const put = (body) =>
      callAPI(`/documents/${documentName}`, { method: 'PUT', body: JSON.stringify(body) });
    const store = async (named) => {
      // Read together, so the text holds what the snapshot says.
      const body = {
        state: Buffer.from(state).toString('base64'),
        title: document.getText('title').toString(),
        document: documentJSON(document),
        base: notedBase(document),
        authors: named,
      };
      const res = await storeWithSnapshot(put, body, draftSnapshot(document));
      // A body the API cannot take answers 400, and it will not get smaller by trying again.
      if (res.status === 422 || res.status === 400) {
        refuse();
        return false;
      }
      if (!res.ok) throw new NotStoredError(res.status);
      return true;
    };
    await storeOrTryAgain(payload, () => storeNaming(authors, documentName, store));
  },
});

setInterval(() => {
  recheck().catch((error) => console.error('recheck failed', error.message));
}, RECHECK_MS);

await server.listen();
console.log(`collab listening on ${PORT}`);
