// SPDX-License-Identifier: Apache-2.0
// Saves of one text, in the order they were asked for. Two requests under way at once can reach the
// server in either order, and a slow old one would then replace the newer text.

export class SaveQueue {
  private last: Promise<void> = Promise.resolve();
  private unanswered = 0;

  /** Whether a request still waits for its turn or its answer. */
  get isBusy(): boolean {
    return this.unanswered > 0;
  }

  /** Sends a request once every earlier one was answered, also when that answer was a refusal. */
  run<Answer>(send: () => Promise<Answer>): Promise<Answer> {
    this.unanswered++;
    const answer = this.last.then(send);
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
