// SPDX-License-Identifier: Apache-2.0
// Saves of one text, in the order they were asked for. Two requests under way at once can reach the
// server in either order, and a slow old one would then replace the newer text.
import { requestPerson } from './request-person';

export class SaveQueue {
  private last: Promise<void> = Promise.resolve();
  private unanswered = 0;

  /** Whether a request still waits for its turn or its answer. */
  get isBusy(): boolean {
    return this.unanswered > 0;
  }

  /**
   * Sends a request once every earlier one was answered, also when that answer was a refusal. It is
   * refused when the tab went to someone else meanwhile: it would store this text under their name.
   */
  run<Answer>(send: () => Promise<Answer>): Promise<Answer> {
    this.unanswered++;
    const person = requestPerson();
    const answer = this.last.then(() => {
      if (requestPerson() !== person) throw new Error('Someone else signed in before this was sent.');
      return send();
    });
    const done = () => {
      this.unanswered--;
    };
    this.last = answer.then(done, done);
    return answer;
  }

  /** Waits until every request so far was answered. */
  settled(): Promise<void> {
    return this.last;
  }
}
