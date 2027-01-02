// SPDX-License-Identifier: Apache-2.0
// Which draft an open editor knows of, so it never writes over a newer one that the same person saved
// somewhere else. Each save names the revision it leaves and those it may replace.
import { ApiError } from '../api';
import { randomId } from '../random-id';

/** How many revisions an address names. The server takes 50, and more than a few only add up offline. */
const MAX_REVISIONS = 20;

/** The draft as an answer of the server holds it. */
interface Stored {
  revision?: string | null;
}

export class DraftClaim {
  // Null while the draft has a revision this editor cannot name: it is then replaced unasked.
  private known: string[] | null = null;
  // Every revision this editor sent, also those an address has no room for.
  private readonly sent = new Set<string>();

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

  /** Whether this editor sent that draft, and only never heard that it was stored. */
  isOwn(stored: Stored): boolean {
    return typeof stored.revision === 'string' && this.sent.has(stored.revision);
  }

  /**
   * The end of the address of a save or a publish. Its revision counts as known from here on: an
   * answer can get lost after the server stored the text.
   */
  next(): string {
    const revision = randomId();
    this.sent.add(revision);
    const replaces = this.known;
    if (!replaces) return `?revision=${revision}`;
    // The oldest is the one the server last answered with, so that one always stays.
    this.known = [...replaces.slice(0, 1), ...replaces.slice(1).slice(2 - MAX_REVISIONS), revision];
    return `?revision=${revision}&replaces=${replaces.join(',')}`;
  }
}

/**
 * The end of the address of a request that is about this one draft: another one that is there stays, and
 * that is no conflict. A draft without a revision cannot be told from another, so nothing is said of it.
 */
export function onlyThisDraft(revision: string | null | undefined): string {
  return revision ? `?keep_draft=true&replaces=${revision}` : '';
}

/** Whether this person saved a draft somewhere else that the editor does not know of. */
export const isDraftChanged = (e: unknown) => e instanceof ApiError && e.code === 'draft_changed';

/** What an editor asks about a draft that stands in the way of its request. */
interface DraftInTheWay<Draft extends Stored> {
  read: () => Promise<Draft | null>;
  /** Whether that draft holds the text of this editor. */
  isSame: (stored: Draft) => boolean;
}

/**
 * Sends a request with the claim of its editor. When the draft in its way is no other text, the editor
 * learns it and the request goes once more, without a question to the person.
 */
export async function sendKnowing<Draft extends Stored, Answer>(
  claim: DraftClaim,
  inTheWay: DraftInTheWay<Draft>,
  send: (claimed: string) => Promise<Answer>,
): Promise<Answer> {
  try {
    return await send(claim.next());
  } catch (refusal) {
    if (!isDraftChanged(refusal)) throw refusal;
    const stored = await inTheWay.read();
    if (stored && !claim.isOwn(stored) && !inTheWay.isSame(stored)) throw refusal;
    claim.learn(stored);
    return send(claim.next());
  }
}
