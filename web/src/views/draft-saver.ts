// SPDX-License-Identifier: Apache-2.0
// Saves the text of one open editor: after a pause in typing, on leaving, and before what takes the
// place of the draft, such as a publish. Until the server has the newest words, the browser keeps them.
import type { SaveQueue } from '../save-queue';
import { stateAfterSave, type SaveState } from './edit-strip';

const AUTOSAVE_MS = 1500;

/** What the editor does for its saves. */
export interface DraftPorts {
  /** Keeps the text of this moment in the browser, and answers that copy. */
  keep: () => string | null;
  /** Takes a copy away once the server answered for its text. */
  forget: (copy: string | null) => void;
  /** Sends the text of this moment as the draft. Null when the text has no draft of its own. */
  send: (() => Promise<unknown>) | null;
  /** Hears where the draft stands, and why a save failed. */
  tell: (state: SaveState, failure?: unknown) => void;
}

export class DraftSaver {
  // Whether words were typed that no request under way or waiting takes along.
  private isChanged = false;
  // The requests under way or waiting that take the text along. Others in the queue do not.
  private withText = 0;
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor(
    private readonly requests: SaveQueue,
    private readonly ports: DraftPorts,
  ) {}

  /** Whether the server may lack words of this text. */
  get isAtRisk(): boolean {
    return this.isChanged || this.withText > 0;
  }

  /** Notes a change, which is saved after a pause in typing. */
  change(): void {
    this.isChanged = true;
    clearTimeout(this.timer);
    this.timer = setTimeout(() => void this.save(), AUTOSAVE_MS);
  }

  /** Leaves what changed unsaved, for a text that gives way to another one. */
  abandon(): void {
    clearTimeout(this.timer);
    this.isChanged = false;
  }

  /** Saves what changed. False says that this save failed; one that waits can still bring the text. */
  async save(): Promise<boolean> {
    clearTimeout(this.timer);
    const { send } = this.ports;
    if (!this.isChanged || !send) return true;
    this.ports.tell('saving');
    try {
      await this.sendWithText(send);
    } catch (failure) {
      // A request that waits takes the text along, and its answer tells how that went.
      if (this.withText > 0) return false;
      this.ports.keep();
      this.ports.tell('failed', failure);
      return false;
    }
    this.ports.tell(stateAfterSave(this.isChanged, this.withText > 0));
    return true;
  }

  /** Saves until nothing is under way, and answers whether the server has the text. */
  async saveNow(): Promise<boolean> {
    // One under way can still fail, and then the text counts as changed again.
    await this.requests.idle();
    if (await this.save()) return true;
    return this.withText > 0 ? this.saveNow() : false;
  }

  /**
   * Sends a request that holds the text or takes its place, once every earlier one was answered. What
   * was typed while it waited goes along. After a refusal the text counts as changed again, and
   * `onRefused` runs before the request gives up its turn: a save asked for there comes before anything
   * that waits for the queue, such as an editor that is opened again.
   */
  async sendWithText<Answer>(send: () => Promise<Answer>, onRefused?: () => void): Promise<Answer> {
    clearTimeout(this.timer);
    this.isChanged = false;
    // The editor can close before the turn comes, and then nothing else holds the text.
    if (this.requests.isBusy) this.ports.keep();
    this.withText++;
    let hadTurn = false;
    try {
      return await this.requests.run(async () => {
        hadTurn = true;
        clearTimeout(this.timer);
        this.isChanged = false;
        const copy = this.ports.keep();
        try {
          const answer = await send();
          this.ports.forget(copy);
          return answer;
        } catch (failure) {
          this.isChanged = true;
          onRefused?.();
          throw failure;
        }
      });
    } catch (failure) {
      // The queue sends nothing for the next person, so the text is still not saved.
      if (!hadTurn) this.isChanged = true;
      throw failure;
    } finally {
      this.withText--;
    }
  }
}
