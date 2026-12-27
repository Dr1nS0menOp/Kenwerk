// SPDX-License-Identifier: Apache-2.0
// The service for editing together (blueprint 04, ARC-118). It moves changes between
// browsers and keeps the shared document. It has no business logic: every decision
// about who may do what is an answer from the API, and it never writes a version.
import { Server } from '@hocuspocus/server';
import * as Y from 'yjs';
import { createAccess, isTheAPI, ticketFrom } from './access.mjs';
import { noteAuthor } from './authors.mjs';
import { MAX_MESSAGE_BYTES } from './document.mjs';
import { createDoor } from './door.mjs';
import { TIMES, createDrafts } from './drafts.mjs';
import { bindPresence } from './presence.mjs';
import { createRequests } from './requests.mjs';
import { createStore } from './store.mjs';

const RECHECK_MS = 60_000;
/** Typing is stored once nobody typed for `debounce`, and after `maxDebounce` at the latest. */
const SAVE = { debounce: 2_000, maxDebounce: 10_000 };
const CLOSE_REFUSED_STATE = { code: 4422, reason: 'document-refused' };

/** Builds the service, which listens once `listen` of the answer is called. */
export function createService({ apiURL, token, port, times = TIMES, save = SAVE }) {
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
  const door = createDoor();
  const store = createStore(callAPI, authors);

  const server = new Server({
    port,
    quiet: true,
    // The default of 100 MiB lets one person fill the memory of the service (spec 025).
    websocketOptions: { maxPayload: MAX_MESSAGE_BYTES },
    ...save,

    async onAuthenticate({ documentName, socketId, requestHeaders, connectionConfig }) {
      const answer = await door.admit(documentName, socketId, ticketFrom(requestHeaders), authorize);
      if (!answer) throw new Error('not allowed');
      connectionConfig.readOnly = false;
      return { user: { id: answer.user_id, name: answer.name }, ticket: answer.ticket };
    },

    async connected({ documentName, socketId, context, connection }) {
      door.arrived(documentName, socketId);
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

    async onDisconnect({ documentName, socketId, context }) {
      door.arrived(documentName, socketId);
      if (context.entry) forget(documentName, context.entry);
    },

    async onLoadDocument({ documentName, document, context }) {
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
  const handleRequest = createRequests({ token, drafts: createDrafts({ hocuspocus, door, store, authors, times }) });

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
