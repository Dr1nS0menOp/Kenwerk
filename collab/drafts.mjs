// SPDX-License-Identifier: Apache-2.0
// Reads and replaces the shared draft of a page for the API while nobody edits it (spec 105,
// section 4.9). The direct connection of the server library is only used to hold the document: its
// own way to change one tells nobody that the store failed.
import { createHash } from 'node:crypto';
import { setTimeout as wait } from 'node:timers/promises';
import * as Y from 'yjs';
import { documentJSON, notedBase } from './document.mjs';
import { TooMuchError, holdsText, replaceText } from './replace.mjs';
import { NoAnswerError } from './store.mjs';

/** The browsers take marks of these proposals off words that come back with one (D114). */
const MAX_ENDED = 500;

/** How long each part of a request may take. The API waits longer than all of them together. */
export const TIMES = { load: 5_000, turn: 5_000, typing: 5_000, decision: 12_000 };

/** Which state of a document was read. It changes with everything that is added or removed. */
function markOf(document) {
  return createHash('sha256').update(Y.encodeSnapshot(Y.snapshot(document))).digest('hex');
}

const isFilled = (document) => document.getXmlFragment('default').length > 0;

/** Takes the lock when it is free in time, else answers null and takes it for nobody. */
async function lockWithin(mutex, time) {
  const locked = mutex.acquire();
  const stop = new AbortController();
  const tooLate = wait(time, null, { signal: stop.signal }).catch(() => null);
  const release = await Promise.race([locked, tooLate]);
  stop.abort();
  if (!release) void locked.then((late) => late());
  return release;
}

/** Notes every proposal this decision ended, also when they are more than the note else keeps. */
function noteEnded(meta, ended) {
  const noted = meta.get('ended');
  const all = [...new Set([...(Array.isArray(noted) ? noted : []), ...ended])];
  meta.set('ended', all.slice(-Math.max(MAX_ENDED, ended.length)));
}

/** Notes where a text comes from that this document did not hold: the shared proposals of the page. */
function takeOver(document, { title, base }) {
  const meta = document.getMap('meta');
  // As the browser does that fills a new draft, or puts another version's text in a filled one.
  meta.set(isFilled(document) ? 'replaced' : 'seeded', true);
  meta.set('base', base);
  const shared = document.getText('title');
  if (!title || shared.toString() === title) return;
  shared.delete(0, shared.length);
  shared.insert(0, title);
}

/** Changes the document in one step, without planning a store. Answers whether it holds the text now. */
function write(document, asked, limits) {
  document.transact(
    () => {
      if (asked.base !== undefined) takeOver(document, asked);
      replaceText(document, asked.document, limits);
      noteEnded(document.getMap('meta'), asked.ended);
    },
    { source: 'local', skipStoreHooks: true },
  );
  return holdsText(document, asked.document);
}

export function createDrafts({ hocuspocus, door, store, times, limits }) {
  const isEdited = (name) =>
    door.someoneIsOnTheirWay(name) ||
    hocuspocus.loadingDocuments.has(name) ||
    (hocuspocus.documents.get(name)?.connections.size ?? 0) > 0;

  async function hold(name, hidden) {
    const { document } = await hocuspocus.openDirectConnection(name, { server: { hidden } });
    return document;
  }

  /** Lets go of a document. Typing the API did not keep is only in memory, so that stays there. */
  async function letGo(document) {
    document.removeDirectConnection();
    if (!store.hasUnsaved(document)) await hocuspocus.unloadDocument(document);
  }

  /**
   * Whether the next browser must load the stored text instead of this one: after a decision, or when
   * the API refused all of it. Newer typing after a refusal is still to be stored, so that stays.
   */
  const isNoLongerTheText = (document) =>
    store.isGivenUp(document) || (store.isRefused(document) && !store.hasUnsaved(document));

  /**
   * Takes such a document out of memory, whatever is still planned for it. Should somebody type in a
   * refused one after all, it stays: its store would else be sent again and again from here.
   */
  async function discard(document) {
    document.removeDirectConnection();
    while (hocuspocus.documents.get(document.name) === document && isNoLongerTheText(document)) {
      // Nobody can be connected behind the door. If somebody is, the browser keeps what was typed.
      hocuspocus.closeConnections(document.name);
      // A planned store runs now, and skips the document.
      await hocuspocus.debouncer.executeNow(`onStoreDocument-${document.name}`);
      await hocuspocus.unloadDocument(document);
      await wait(1);
    }
  }

  /** The text of a draft and the mark of its state, or only that somebody is editing. */
  async function read(name, { hidden }) {
    const open = await door.close(name);
    try {
      if (isEdited(name)) return { editing: true };
      const document = await hold(name, hidden);
      try {
        return {
          editing: false,
          state: isFilled(document) ? 'present' : 'none',
          mark: markOf(document),
          document: documentJSON(document),
          title: document.getText('title').toString(),
          base: notedBase(document),
        };
      } finally {
        await letGo(document);
      }
    } finally {
      open();
    }
  }

  async function sendDecision(document, decision) {
    const noLaterThan = Date.now() + times.decision;
    try {
      return await store.storeDecision(document, decision, { signal: AbortSignal.timeout(times.decision) });
    } catch (error) {
      if (!(error instanceof NoAnswerError)) throw error;
      // The API may keep it until the decision ends, and no browser may see the old text before that.
      await wait(Math.max(0, noLaterThan - Date.now()));
      return 'failed';
    }
  }

  /** Stores what people typed and is not stored yet. Answers whether all of it is stored now. */
  async function storeRest(document) {
    if (!store.hasUnsaved(document)) return true;
    const payload = { instance: hocuspocus, document, documentName: document.name };
    try {
      return (await store.storeTyping(payload, { signal: AbortSignal.timeout(times.typing) })) === 'stored';
    } catch (error) {
      // The store planned its own next try, and the document stays in memory for it.
      console.error('what was typed could not be stored before a decision', error.message);
      return false;
    }
  }

  /** Runs while no store of the document does. */
  async function replaceAlone(document, asked) {
    const { name } = document;
    const isStored = await storeRest(document);
    // A refused text is no longer that of the page, although the API may have read it.
    if (store.isRefused(document)) return 'changed';
    if (!isStored) return 'failed';
    // From here to the request of the store nothing waits, so nobody comes in between.
    if (isEdited(name)) return 'being_edited';
    if (store.hasUnsaved(document) || markOf(document) !== asked.mark) return 'changed';
    store.giveUp(document);
    try {
      if (!write(document, asked, limits)) return 'failed';
    } catch (error) {
      if (error instanceof TooMuchError) return 'too_much';
      throw error;
    }
    return sendDecision(document, asked.decision);
  }

  /**
   * Puts a decided text in the place of the draft and stores it with the decision. Whatever the
   * answer, the text in memory is then no longer the truth: the next browser loads what is stored.
   */
  async function replace(name, asked, caller) {
    const open = await door.close(name);
    try {
      if (caller.aborted) return 'failed';
      if (isEdited(name)) return 'being_edited';
      const document = await hold(name, asked.hidden);
      try {
        const release = await lockWithin(document.saveMutex, times.turn);
        if (!release) return 'failed';
        try {
          return await replaceAlone(document, asked);
        } finally {
          release();
        }
      } finally {
        await (isNoLongerTheText(document) ? discard(document) : letGo(document));
      }
    } finally {
      open();
    }
  }

  return { read, replace };
}
