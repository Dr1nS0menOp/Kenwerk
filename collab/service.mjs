// SPDX-License-Identifier: Apache-2.0
// The service for editing together (blueprint 04, ARC-118). It moves changes between
// browsers and keeps the shared document. It has no business logic: every decision
// about who may do what is an answer from the API, and it never writes a version.
import { randomUUID } from 'node:crypto';
import { Server } from '@hocuspocus/server';
import * as Y from 'yjs';
import { createAccess, isPageId, isTheAPI, ticketFrom } from './access.mjs';
import { MAX_MESSAGE_BYTES } from './document.mjs';
import { createDoor } from './door.mjs';
import { TIMES, createDrafts } from './drafts.mjs';
import { bindPresence } from './presence.mjs';
import { LIMITS } from './replace.mjs';
import { createRequests } from './requests.mjs';
import { createStore } from './store.mjs';

const RECHECK_MS = 60_000;
/** Typing is stored once nobody typed for `debounce`, and after `maxDebounce` at the latest. */
const SAVE = { debounce: 2_000, maxDebounce: 10_000 };
const CLOSE_REFUSED_STATE = { code: 4422, reason: 'document-refused' };

/** The service writes it itself, over whatever a browser sends. */
const SOCKET_HEADER = 'x-kenwerk-collab-socket';
const socketOf = (requestHeaders) => requestHeaders.get(SOCKET_HEADER);

/** Builds the service, which listens once `listen` of the answer is called. */
export function createService({ apiURL, token, port, times = TIMES, save = SAVE, limits = LIMITS }) {
  function callAPI(path, init = {}) {
    return fetch(`${apiURL}/collab${path}`, {
      ...init,
      headers: { ...init.headers, Authorization: `Bearer ${token}`, 'Content-Type': 'application/json' },
    });
  }

  const { authorize, remember, forget, recheck } = createAccess((body) =>
    callAPI('/authorize', { method: 'POST', body: JSON.stringify(body) }),
  );

  const authors = new Map();
  const openSockets = new Set();
  const door = createDoor();
  const store = createStore(callAPI, authors);

  async function load({ documentName, document, context }) {
    // The server also asks for a stored draft that only repeats a version, which browsers do not get.
    const asServer = context.server;
    const res = await callAPI(
      `/documents/${documentName}${asServer?.hidden ? '?hidden=true' : ''}`,
      asServer ? { signal: AbortSignal.timeout(times.load) } : {},
    );
    if (res.status === 204) {
      // One browser fills a new shared document with the published page.
      if (!asServer) document.getMap('meta').set('seeder', context.user.id);
      return document;
    }
    if (!res.ok) throw new Error('the document could not be loaded');
    Y.applyUpdate(document, new Uint8Array(await res.arrayBuffer()));
    return document;
  }

  const server = new Server({
    port,
    quiet: true,
    // The default of 100 MiB lets one person fill the memory of the service (spec 025).
    websocketOptions: { maxPayload: MAX_MESSAGE_BYTES },
    ...save,

    /**
     * Gives every socket an id and follows it to its end. The server library says nothing of a browser
     * that leaves before it is connected, and that one would seem to be on its way.
     */
    async onUpgrade({ request, socket }) {
      const id = randomUUID();
      request.headers[SOCKET_HEADER] = id;
      openSockets.add(id);
      socket.once('close', () => {
        openSockets.delete(id);
        door.left(id);
      });
    },

    async onAuthenticate({ documentName, requestHeaders, connectionConfig }) {
      if (!isPageId(documentName)) throw new Error('not the id of a page');
      const ticket = ticketFrom(requestHeaders);
      const isOpen = (id) => openSockets.has(id);
      const answer = await door.admit(documentName, socketOf(requestHeaders), ticket, authorize, isOpen);
      if (!answer) throw new Error('not allowed');
      connectionConfig.readOnly = false;
      return { user: { id: answer.user_id, name: answer.name }, ticket: answer.ticket };
    },

    async connected({ documentName, requestHeaders, context, connection }) {
      door.arrived(documentName, socketOf(requestHeaders));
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

    async onDisconnect({ documentName, requestHeaders, context }) {
      door.arrived(documentName, socketOf(requestHeaders));
      if (context.entry) forget(documentName, context.entry);
    },

    async onLoadDocument(payload) {
      try {
        return await load(payload);
      } catch (error) {
        door.turnedAway(payload.documentName);
        throw error;
      }
    },

    /** Whoever wrote in a document that is gone wrote nothing in the next one of that page. */
    async afterUnloadDocument({ documentName }) {
      authors.delete(documentName);
    },

    async beforeHandleAwareness({ context, states }) {
      bindPresence(states, context?.user);
    },

    async onChange({ document, context }) {
      if (context.user) store.noteTyping(document, context.user.id);
    },

    /** What the API tells the service, on the same port. Throwing ends the request here. */
    async onRequest({ request, response }) {
      if (request.url === '/livez') {
        response.writeHead(200).end('ok');
        throw null;
      }
      if (request.url === '/recheck' && request.method === 'POST' && isTheAPI(request.headers.authorization, token)) {
        recheck().catch((error) => console.error('recheck failed', error.message));
        response.writeHead(202).end();
        throw null;
      }
      if (await handleRequest(request, response)) throw null;
    },

    /** Every stored state passes the gate of the API, and a refused one is not kept (SEC-546). */
    async onStoreDocument(payload) {
      if ((await store.storeTyping(payload)) !== 'refused') return;
      // Everyone goes back to the last good state. The browsers load it on reconnecting.
      payload.document.getConnections().forEach((c) => c.close(CLOSE_REFUSED_STATE));
    },
  });

  const { hocuspocus } = server;
  const handleRequest = createRequests({ token, drafts: createDrafts({ hocuspocus, door, store, times, limits }) });

  let rechecks;
  return {
    server,
    async listen() {
      rechecks = setInterval(() => {
        recheck().catch((error) => console.error('recheck failed', error.message));
      }, RECHECK_MS);
      await server.listen();
    },
    async close() {
      clearInterval(rechecks);
      await server.destroy();
    },
  };
}
