// SPDX-License-Identifier: Apache-2.0

/** The API answered a store with a status that is neither stored nor refused. */
export class NotStoredError extends Error {
  constructor(status) {
    super(`the document could not be stored: ${status}`);
    this.status = status;
  }
}

/** Whether the same store can still succeed: no answer, a busy API, or a failure of its own. */
function canStillSucceed(error) {
  if (!(error instanceof NotStoredError)) return true;
  return error.status >= 500 || error.status === 429;
}

/**
 * Runs a store, and plans the next one when it failed. The server library plans a store only when
 * someone types, and lets a document without a planned store go when the last person leaves: after
 * one failed store everything typed since the last good one would then be lost without a word.
 */
export async function storeOrTryAgain(payload, store) {
  try {
    await store();
  } catch (error) {
    if (canStillSucceed(error)) payload.instance.storeDocumentHooks(payload.document, payload);
    throw error;
  }
}