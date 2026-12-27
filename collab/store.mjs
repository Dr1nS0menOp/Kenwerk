// SPDX-License-Identifier: Apache-2.0
// Sends shared documents to the API, which keeps them. What people typed is tried again until it is
// kept; a text with a decision of the server in it is sent once (spec 105, D106).
import * as Y from 'yjs';
import { storeNaming } from './authors.mjs';
import { documentJSON, draftSnapshot, fitsTheStore, notedBase, storeWithSnapshot } from './document.mjs';
import { NotStoredError, storeOrTryAgain } from './retry.mjs';

/** The results of a store of a decision by the status of the API; any other status is `failed`. */
const DECISION_RESULTS = new Map([
  [403, 'forbidden'],
  [404, 'forbidden'],
  [422, 'refused'],
]);

/** Statuses of something between the service and the API. They do not say what the API did. */
const NO_ANSWER_OF_THE_API = [502, 504];

/** A store got no answer, so the API may still keep what was sent. */
export class NoAnswerError extends Error {}

/** What a store holds. Read in one step, so the text holds what the snapshot says. */
function bodyOf(document, state, authors) {
  return {
    state: Buffer.from(state).toString('base64'),
    title: document.getText('title').toString(),
    document: documentJSON(document),
    base: notedBase(document),
    authors,
  };
}

async function resultOf(res) {
  if (res.ok) return 'done';
  if (res.status !== 409) return DECISION_RESULTS.get(res.status) ?? 'failed';
  const answer = await res.json().catch(() => null);
  return answer?.error?.code === 'proposal_closed' ? 'closed' : 'changed';
}

export function createStore(callAPI, authors) {
  const givenUp = new WeakSet();
  const put = (documentName, body, options) =>
    callAPI(`/documents/${documentName}`, { ...options, method: 'PUT', body: JSON.stringify(body) });

  /**
   * Stores what people typed: `stored`, or `refused` when the API does not take the text. Any other
   * failure throws, and the store is then tried again later. A document given up is `skipped`.
   */
  async function storeTyping(payload, options) {
    const { documentName, document } = payload;
    if (givenUp.has(document)) return 'skipped';
    const state = Y.encodeStateAsUpdate(document);
    if (!fitsTheStore(state)) return 'refused';
    let outcome = 'refused';
    const store = async (named) => {
      const send = (body) => put(documentName, body, options);
      const res = await storeWithSnapshot(send, bodyOf(document, state, named), draftSnapshot(document));
      // A body the API cannot take answers 400, and it will not get smaller by trying again.
      if (res.status === 422 || res.status === 400) return false;
      if (!res.ok) throw new NotStoredError(res.status);
      outcome = 'stored';
      return true;
    };
    await storeOrTryAgain(payload, () => storeNaming(authors, documentName, store));
    return outcome;
  }

  /** Stores a text with the decision that changed it, once. Without an answer it throws NoAnswerError. */
  async function storeDecision(document, decision, options) {
    const state = Y.encodeStateAsUpdate(document);
    if (!fitsTheStore(state)) return 'refused';
    const body = { ...bodyOf(document, state, []), snapshot: draftSnapshot(document), decision };
    let res;
    try {
      res = await put(document.name, body, options);
    } catch (error) {
      throw new NoAnswerError('the store of a decision got no answer', { cause: error });
    }
    if (NO_ANSWER_OF_THE_API.includes(res.status)) throw new NoAnswerError(`the API is behind a ${res.status}`);
    return resultOf(res);
  }

  /**
   * From now on nothing of this document is stored as typing. A store that was planned, or waits for
   * its turn, would else keep a decided text without its decision.
   */
  function giveUp(document) {
    givenUp.add(document);
  }

  return { storeTyping, storeDecision, giveUp, isGivenUp: (document) => givenUp.has(document) };
}
