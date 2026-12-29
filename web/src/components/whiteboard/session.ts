// SPDX-License-Identifier: Apache-2.0
// One session of drawing on a whiteboard (spec 128, 7.2 to 7.4): it holds the lock, stores what is
// drawn, and knows what is not stored yet. It knows no React, so each race is a plain test.
//
// Every drawing has a number of its own here. A save carries the newest one, and its answer marks
// that drawing as stored and no other, so what is drawn while a save is on its way still counts as
// unsaved (D99).
import { ApiError } from '../../api';

const SECOND_MS = 1000;
const QUIET_MS = 2 * SECOND_MS;
const LONGEST_WAIT_MS = 10 * SECOND_MS;
const RENEW_MS = 30 * SECOND_MS;
const SAVE_LIMIT_MS = 60 * SECOND_MS;
const IDLE_MS = 30 * 60 * SECOND_MS;
const RETRY_MS = [2, 4, 8, 16, 30].map((seconds) => seconds * SECOND_MS);
/** The browser takes 64 KiB of requests that outlive a tab; the headers need a little of it. */
const MAX_LAST_WORDS_BYTES = 60_000;
/** How often one save is sent again at once, before it waits as after a lost connection. */
const MAX_TRIES_AT_ONCE = 5;
const SIGNED_OUT = 401;
const TOO_MANY_REQUESTS = 429;
const SERVER_ERROR = 500;

export interface WaitingPicture {
  picture: string;
  state?: string;
  shapes: string[];
}

export interface BoardHolder {
  holder: { id: string; name: string };
  taken_at: string;
  last_saved_at: string | null;
}

/** The answer to taking the lock. */
export interface TakenBoard {
  token: string;
  version: number;
  /** When the drawing was last saved: an opaque text, compared and never read. Null before the first save. */
  saved_at: string | null;
  diagram: string;
  pictures: WaitingPicture[];
}

/** The save of a board that a drawing was made on: an opaque time and the version, compared and never read. */
export interface BoardBase {
  savedAt: string | null;
  version: number;
}

/**
 * Whether nobody saved the board between the two. A restore of a board that was never saved leaves no
 * time behind, so there the version tells.
 */
export const isSameSave = (one: BoardBase, other: BoardBase) =>
  one.savedAt === other.savedAt && (one.savedAt !== null || one.version === other.version);

export interface BoardSave {
  token: string;
  number: number;
  diagram: string;
}

/** What a session asks of the server. `lastWords` go out while the tab closes, and nobody hears the answer. */
export interface BoardServer {
  take: (limit?: AbortSignal) => Promise<TakenBoard>;
  renew: (token: string) => Promise<{ pictures: WaitingPicture[] }>;
  save: (save: BoardSave, limit: AbortSignal) => Promise<{ saved_at: string; pictures: WaitingPicture[] }>;
  release: (token: string) => Promise<unknown>;
  saveAsLastWords: (save: BoardSave) => void;
  releaseAsLastWords: (token: string) => void;
}

/** Why a session ended without its person wanting it. */
export type BoardLoss =
  | { kind: 'taken_over'; by: BoardHolder }
  | { kind: 'no_right' }
  | { kind: 'other_person' }
  /** The board waited for its person, who did not come: others may draw now. */
  | { kind: 'forgotten' };

export type BoardPhase =
  | { kind: 'drawing' }
  /** Done was pressed: the last save and the release are on their way. */
  | { kind: 'finishing' }
  /** The lock ran out and someone changed the board meanwhile: the person chooses which one stays. */
  | { kind: 'choosing'; saved: TakenBoard }
  | { kind: 'ended' }
  | { kind: 'lost'; loss: BoardLoss };

export type SavingState =
  | { kind: 'saved' }
  | { kind: 'unsaved' }
  | { kind: 'saving' }
  | { kind: 'no_connection' }
  | { kind: 'signed_out' }
  | { kind: 'refused'; reason: string };

export interface BoardState {
  phase: BoardPhase;
  saving: SavingState;
  pictures: WaitingPicture[];
}

export interface BoardListener {
  onState: (state: BoardState) => void;
  /** The server stored exactly this drawing. A newer one may already be there. */
  onStored: (drawing: string) => void;
  /** Everything the frame showed is stored, so its Exit need not ask. */
  onAllStored: () => void;
  /** Nobody drew for a while and the session is about to end: the editor may still hold words. */
  onIdle: () => Promise<unknown>;
  /** The session ended because all is stored: by Done, or after a while without a change. */
  onEnded: () => void;
  /** The frame has to show another drawing than the one it holds. */
  onReplaced: (drawing: string) => void;
}

/** Who holds the board, as a refusal tells it. */
export function holderIn(error: ApiError): BoardHolder {
  const { holder, taken_at, last_saved_at } = error.details as unknown as BoardHolder;
  return { holder, taken_at, last_saved_at };
}

/** What a refusal of any call means for the session, or null when only this call failed. */
function lossOf(error: unknown): BoardLoss | null {
  if (!(error instanceof ApiError)) return null;
  if (error.code === 'taken_over' || error.code === 'whiteboard_in_use')
    return { kind: 'taken_over', by: holderIn(error) };
  if (error.code === 'person_changed') return { kind: 'other_person' };
  return error.status === 403 || error.status === 404 ? { kind: 'no_right' } : null;
}

const isLapsed = (error: unknown) => error instanceof ApiError && error.code === 'lock_expired';

/** Whether the same request may go well later: the server failed, or was too busy for it. */
const isWorthRetrying = (error: ApiError) =>
  error.status >= SERVER_ERROR || error.status === TOO_MANY_REQUESTS;

/** Makes a call that ends without an answer after a while, so that nothing waits for it for ever. */
async function withinLimit<T>(call: (limit: AbortSignal) => Promise<T>): Promise<T> {
  const limit = new AbortController();
  const timer = setTimeout(() => limit.abort(), SAVE_LIMIT_MS);
  try {
    return await call(limit.signal);
  } finally {
    clearTimeout(timer);
  }
}

/** What a save came to: it is over for now, or has to go out again at once. */
type Outcome = 'settled' | 'again';

export class BoardSession {
  private token: string;
  private version: number;
  /** The time of the last save the server told us of, or null while no save of the board is known. */
  private savedAt: string | null;
  /** The save the drawing was made on, while the person has not chosen between it and a newer one. */
  private chosenFrom: BoardBase | null = null;
  private drawing: string;
  private drawn = 0;
  private stored = 0;
  private number = 0;
  private sending: Promise<boolean> | null = null;
  private retaking: Promise<boolean> | null = null;
  private isDue = false;
  private unsentSince: number | null = null;
  private failures = 0;
  private saveTimer: ReturnType<typeof setTimeout> | undefined;
  private renewTimer: ReturnType<typeof setInterval> | undefined;
  private idleTimer: ReturnType<typeof setTimeout> | undefined;
  private state: BoardState;

  constructor(
    taken: TakenBoard,
    private readonly server: BoardServer,
    private readonly listener: BoardListener,
  ) {
    this.token = taken.token;
    this.version = taken.version;
    this.savedAt = taken.saved_at;
    this.drawing = taken.diagram;
    this.state = { phase: { kind: 'drawing' }, saving: { kind: 'saved' }, pictures: taken.pictures };
    this.renewTimer = setInterval(() => void this.renew(), RENEW_MS);
    this.waitForIdle();
  }

  /** What the screen shows now. */
  get current(): BoardState {
    return this.state;
  }

  /** The newest drawing, stored or not: what a frame that starts again has to show. */
  get newest(): string {
    return this.drawing;
  }

  /** The save on which the newest drawing goes on. A newer one counts only once the person chose. */
  get base(): BoardBase {
    return this.chosenFrom ?? this.known;
  }

  private get known(): BoardBase {
    return { savedAt: this.savedAt, version: this.version };
  }

  get hasUnsaved(): boolean {
    return this.drawn > this.stored;
  }

  /** The person changed the drawing. */
  changed(drawing: string): void {
    if (this.isOver()) return;
    this.drawing = drawing;
    this.drawn++;
    this.unsentSince ??= Date.now();
    this.waitForIdle();
    // A reason belongs to the drawing it was given for; a lost connection is still lost.
    if (this.state.saving.kind === 'saved' || this.state.saving.kind === 'refused')
      this.show({ saving: { kind: 'unsaved' } });
    if (this.failures === 0) this.saveWhenQuiet(this.unsentSince);
  }

  /** Stores what is there now: Save was pressed, or the connection is back. Answers whether all is stored. */
  saveNow(): Promise<boolean> {
    if (this.isOver() || this.phaseKind() === 'choosing') return Promise.resolve(!this.hasUnsaved);
    clearTimeout(this.saveTimer);
    if (this.sending) {
      this.isDue = true;
      return this.sending.then(() => this.sending ?? !this.hasUnsaved);
    }
    if (!this.hasUnsaved) return Promise.resolve(true);
    this.sending = this.send().finally(() => {
      this.sending = null;
      this.sendWhatWaits();
    });
    return this.sending;
  }

  /**
   * Stores what is there, then lets go of the board. When it cannot be stored the session goes on, and
   * the answer is false.
   */
  async finish(): Promise<boolean> {
    if (this.isOver()) return !this.hasUnsaved;
    if (this.state.phase.kind === 'choosing') return false;
    this.show({ phase: { kind: 'finishing' } });
    // A drawing can still come in while the last save is on its way.
    while (this.hasUnsaved && !this.isOver()) {
      const before = this.stored;
      await this.saveNow();
      if (this.stored === before) break;
    }
    if (this.isOver()) return !this.hasUnsaved;
    if (this.hasUnsaved || this.phaseKind() === 'choosing') {
      if (this.phaseKind() === 'finishing') this.show({ phase: { kind: 'drawing' } });
      return false;
    }
    this.end({ kind: 'ended' });
    // All is stored. A lock that is not let go runs out by itself, and its version is made then.
    await this.server.release(this.token).catch(() => undefined);
    this.listener.onEnded();
    return true;
  }

  /**
   * The tab closes: sends what can still go out, and answers the drawing that is not known to be
   * stored, for the copy in this browser.
   */
  close(): string | null {
    if (this.isOver() || this.phaseKind() === 'choosing') return this.hasUnsaved ? this.drawing : null;
    if (!this.hasUnsaved) {
      this.server.releaseAsLastWords(this.token);
      return null;
    }
    const save = { token: this.token, number: ++this.number, diagram: this.drawing };
    if (new TextEncoder().encode(JSON.stringify(save)).length <= MAX_LAST_WORDS_BYTES)
      this.server.saveAsLastWords(save);
    return this.drawing;
  }

  /**
   * The screen goes away: stores what is there and lets go of the board. Answers the drawing that
   * could not be stored, for the copy in this browser.
   */
  async leave(): Promise<string | null> {
    if (await this.finish()) return null;
    if (!this.isOver()) {
      this.end({ kind: 'ended' });
      await this.server.release(this.token).catch(() => undefined);
    }
    return this.drawing;
  }

  /**
   * Keeps the drawing of this screen. What was saved meanwhile is in a version, unless a picture in it
   * is still being checked, so the screen offers that save as a file first.
   */
  keepMine(): void {
    if (this.state.phase.kind !== 'choosing') return;
    this.chosenFrom = null;
    this.drawn++;
    this.show({ phase: { kind: 'drawing' }, saving: { kind: 'unsaved' } });
    void this.saveNow();
  }

  /** Goes on from what was saved meanwhile. */
  showSaved(): void {
    if (this.state.phase.kind !== 'choosing') return;
    this.replaceWith(this.state.phase.saved);
  }

  /** Stops every timer. The drawing stays readable. */
  dispose(): void {
    clearTimeout(this.saveTimer);
    clearTimeout(this.idleTimer);
    clearInterval(this.renewTimer);
  }

  private phaseKind(): BoardPhase['kind'] {
    return this.state.phase.kind;
  }

  private isOver(): boolean {
    return this.phaseKind() === 'ended' || this.phaseKind() === 'lost';
  }

  private show(next: Partial<BoardState>): void {
    this.state = { ...this.state, ...next };
    this.listener.onState(this.state);
  }

  private end(phase: BoardPhase): void {
    this.dispose();
    this.show({ phase });
  }

  private saveWhenQuiet(unsentSince: number): void {
    const longest = unsentSince + LONGEST_WAIT_MS - Date.now();
    this.saveAfter(Math.max(0, Math.min(QUIET_MS, longest)));
  }

  private saveAfter(wait: number): void {
    clearTimeout(this.saveTimer);
    this.saveTimer = setTimeout(() => void this.saveNow(), wait);
  }

  private waitForIdle(): void {
    clearTimeout(this.idleTimer);
    this.idleTimer = setTimeout(() => void this.finishIdle(), IDLE_MS);
  }

  /**
   * Ends the session nobody draws in. What cannot be stored now is tried again later, but a board that
   * waits for its person since before is let go, so that a forgotten tab holds up nobody.
   */
  private async finishIdle(): Promise<void> {
    const isForgotten = this.needsPerson();
    await this.listener.onIdle();
    if (this.isOver() || (await this.finish()) || this.isOver()) return;
    if (!isForgotten || !this.needsPerson()) {
      this.waitForIdle();
      return;
    }
    this.end({ kind: 'lost', loss: { kind: 'forgotten' } });
    await this.server.release(this.token).catch(() => undefined);
  }

  private needsPerson(): boolean {
    return this.phaseKind() === 'choosing' || this.state.saving.kind === 'refused';
  }

  /** Sends what a save found waiting when it ended, unless that save failed. */
  private sendWhatWaits(): void {
    if (!this.isDue || this.failures > 0) return;
    this.isDue = false;
    void this.saveNow();
  }

  /** Sends the newest drawing, and again at once while the refusal was about the lock or the number. */
  private async send(): Promise<boolean> {
    for (let tries = 1; tries <= MAX_TRIES_AT_ONCE; tries++) {
      if (this.retaking && !(await this.retaking)) return !this.hasUnsaved;
      // While the person chooses nothing goes out: the new lock would put this drawing over theirs.
      if (this.isOver() || this.phaseKind() === 'choosing' || !this.hasUnsaved) return !this.hasUnsaved;
      if ((await this.sendOnce()) !== 'again') return !this.hasUnsaved;
    }
    this.tryAgainLater();
    return false;
  }

  private async sendOnce(): Promise<Outcome> {
    const revision = this.drawn;
    const token = this.token;
    // Never the same number for two drawings, also when nobody knows what became of the first.
    const number = ++this.number;
    const drawing = this.drawing;
    this.unsentSince = null;
    this.show({ saving: { kind: 'saving' } });
    try {
      const save = { token, number, diagram: drawing };
      const answer = await withinLimit((limit) => this.server.save(save, limit));
      // An answer to the lock before this one tells nothing of the board as it is now.
      if (token === this.token) this.savedAt = answer.saved_at;
      this.listener.onStored(drawing);
      this.markStored(revision, answer.pictures);
      return 'settled';
    } catch (error) {
      if (this.isOver()) return 'settled';
      this.unsentSince ??= Date.now();
      // The lock was taken again while this save was on its way: the refusal is about the old one.
      if (token !== this.token) return 'again';
      return this.saveFailed(error, revision);
    }
  }

  private markStored(revision: number, pictures: WaitingPicture[]): void {
    this.stored = Math.max(this.stored, revision);
    const wasFailing = this.failures > 0;
    this.failures = 0;
    // What was drawn while the connection was away waited for this save, and has no moment of its own.
    if (wasFailing && this.unsentSince !== null) this.saveWhenQuiet(this.unsentSince);
    this.show({ saving: { kind: this.hasUnsaved ? 'unsaved' : 'saved' }, pictures });
    if (!this.hasUnsaved) this.listener.onAllStored();
  }

  private async saveFailed(error: unknown, revision: number): Promise<Outcome> {
    const loss = lossOf(error);
    if (loss) {
      this.end({ kind: 'lost', loss });
      return 'settled';
    }
    if (isLapsed(error)) return (await this.retake()) ? 'again' : 'settled';
    if (!(error instanceof ApiError) || isWorthRetrying(error)) {
      this.tryAgainLater();
      return 'settled';
    }
    if (error.code === 'save_outdated') {
      this.number = Math.max(this.number, Number(error.details.last_number) || 0);
      return 'again';
    }
    this.failures = 0;
    this.isDue = false;
    // The next change waits its quiet seconds again, or each one would be sent and refused at once.
    this.unsentSince = null;
    if (error.status === SIGNED_OUT) {
      this.show({ saving: { kind: 'signed_out' } });
      return 'settled';
    }
    this.show({ saving: { kind: 'refused', reason: error.message } });
    // What was drawn meanwhile may be the repair.
    return this.drawn > revision ? 'again' : 'settled';
  }

  private tryAgainLater(): void {
    this.isDue = false;
    this.show({ saving: { kind: 'no_connection' } });
    this.saveAfter(RETRY_MS[Math.min(this.failures, RETRY_MS.length - 1)] ?? 0);
    this.failures++;
  }

  private async renew(): Promise<void> {
    if (this.isOver() || this.retaking) return;
    const token = this.token;
    try {
      const { pictures } = await this.server.renew(token);
      if (!this.isOver() && token === this.token) this.show({ pictures });
    } catch (error) {
      if (this.isOver() || token !== this.token) return;
      const loss = lossOf(error);
      if (loss) this.end({ kind: 'lost', loss });
      else if (isLapsed(error) && (await this.retake()) && this.hasUnsaved) this.saveAfter(0);
      // Without an answer the lease may still run: the next renewal or save tells.
    }
  }

  /**
   * Takes the lock again after it ran out, once at a time, and never from someone who has it. Answers
   * whether the drawing of this screen can go on being saved.
   */
  private retake(): Promise<boolean> {
    this.retaking ??= this.takeAgain().finally(() => {
      this.retaking = null;
    });
    return this.retaking;
  }

  private async takeAgain(): Promise<boolean> {
    let taken: TakenBoard;
    try {
      taken = await withinLimit((limit) => this.server.take(limit));
    } catch (error) {
      const loss = lossOf(error);
      if (loss) this.end({ kind: 'lost', loss });
      else if (error instanceof ApiError && error.status === SIGNED_OUT)
        this.show({ saving: { kind: 'signed_out' } });
      else if (this.hasUnsaved) this.tryAgainLater();
      // With nothing to store the next renewal asks again.
      else this.show({ saving: { kind: 'no_connection' } });
      return false;
    }
    if (this.isOver()) {
      // The person left while the answer was on its way: nobody draws, so nobody holds the board.
      await this.server.release(taken.token).catch(() => undefined);
      return false;
    }
    const before = this.base;
    const isUnchanged = isSameSave(before, { savedAt: taken.saved_at, version: taken.version });
    this.token = taken.token;
    this.version = taken.version;
    this.savedAt = taken.saved_at;
    this.number = 0;
    this.failures = 0;
    if (isUnchanged)
      this.show({ saving: { kind: this.hasUnsaved ? 'unsaved' : 'saved' }, pictures: taken.pictures });
    else if (this.hasUnsaved) {
      this.chosenFrom = before;
      // The person may only now be back, and has a while of their own to choose.
      this.waitForIdle();
      this.show({
        phase: { kind: 'choosing', saved: taken },
        saving: { kind: 'unsaved' },
        pictures: taken.pictures,
      });
    } else this.replaceWith(taken);
    return isUnchanged;
  }

  private replaceWith(taken: TakenBoard): void {
    this.chosenFrom = null;
    this.drawing = taken.diagram;
    this.stored = this.drawn;
    this.unsentSince = null;
    this.show({ phase: { kind: 'drawing' }, saving: { kind: 'saved' }, pictures: taken.pictures });
    this.listener.onReplaced(taken.diagram);
  }
}
