// SPDX-License-Identifier: Apache-2.0
// Which draft an open editor knows of, so it never writes over a newer one that another window of the
// same person saved. Each save names the revision it leaves and those it may replace.
import { randomId } from '../random-id';

/** The server takes at most 100. More than a few only add up while every answer is lost. */
const MAX_REVISIONS = 20;

/** The draft as an answer of the server holds it. */
interface Stored {
  revision?: string | null;
}

export class DraftClaim {
  // Null while the draft has a revision this editor cannot name: it is then replaced unasked.
  private known: string[] | null = null;

  /** Starts from the draft the editor opened with, or from none. */
  constructor(opened: Stored | null) {
    this.learn(opened);
  }

  /** Goes on from the draft the server has now: this editor's own, or one the person chose about. */
  learn(stored: Stored | null): void {
    // A draft from before revisions has none until somebody saves it, which is then a newer one.
    if (stored === null || stored.revision === null) this.known = [];
    else this.known = stored.revision === undefined ? null : [stored.revision];
  }

  /**
   * The end of the address of a save or a publish. Its revision counts as known from here on: an
   * answer can get lost after the server stored the text.
   */
  next(): string {
    const revision = randomId();
    const replaces = this.known;
    if (!replaces) return `?revision=${revision}`;
    // The oldest is the one the server last answered with, so that one always stays.
    this.known = [...replaces.slice(0, 1), ...replaces.slice(1).slice(2 - MAX_REVISIONS), revision];
    return `?revision=${revision}&replaces=${replaces.join(',')}`;
  }
}
