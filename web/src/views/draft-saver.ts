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
  /** Sends the text of this moment as the draft. */
  send: () => Promise<unknown>;
  /** Hears where the draft stands, and why a save failed. */
  tell: (state: SaveState, failure?: unknown) => void;
}

export class DraftSaver {
  // Whether words were typed that no request under way or waiting takes along.
  private isChanged = false;
  private timer: ReturnType<typeof setTimeout> | undefined;

  constructor(
    private readonly requests: SaveQueue,
    private readonly ports: DraftPorts,
  ) {}

  /** Whether the server may lack words of this text. */
  get isAtRisk(): boolean {
    return this.isChanged || this.requests.isBusy;
  }

  /** Notes a change, which is saved after a pause in typing. */
  change(): void {
    this.isChanged = true;
    clearTimeout(this.timer);
    this.timer = setTimeout(() => void this.save(), AUTOSAVE_MS);
  }

  /** Saves what changed. False says that this save failed; one that waits can still bring the text. */
  async save(): Promise<boolean> {
    clearTimeout(this.timer);
    if (!this.isChanged) return true;
    this.ports.tell('saving');
    try {
      await this.sendWithText(this.ports.send);
    } catch (failure) {
      // A request that waits takes the text along, and its answer tells how that went.
      if (this.requests.isBusy) return false;
      this.ports.keep();
      this.ports.tell('failed', failure);
      return false;
    }
    this.ports.tell(stateAfterSave(this.isChanged, this.requests.isBusy));
    return true;
  }

  /** Saves until nothing is under way, and answers whether the server has the text. */
  async saveNow(): Promise<boolean> {
    // One under way can still fail, and then the text counts as changed again.
    while (this.requests.isBusy) await this.requests.settled();
    if (await this.save()) return true;
    return this.requests.isBusy ? this.saveNow() : false;
  }

  /**
   * Sends a request that holds the text or takes its place, once every earlier one was answered. What
   * was typed while it waited goes along. After a refusal the text counts as changed again.
   */
  async sendWithText<Answer>(send: () => Promise<Answer>): Promise<Answer> {
    clearTimeout(this.timer);
    this.isChanged = false;
    // The editor can close before the turn comes, and then nothing else holds the text.
    if (this.requests.isBusy) this.ports.keep();
    let copy: string | null = null;
    try {
      const answer = await this.requests.run(() => {
        clearTimeout(this.timer);
        this.isChanged = false;
        copy = this.ports.keep();
        return send();
      });
      this.ports.forget(copy);
      return answer;
    } catch (failure) {
      this.isChanged = true;
      throw failure;
    }
  }
}
