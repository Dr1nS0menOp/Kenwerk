// SPDX-License-Identifier: Apache-2.0
// Saves of one text, in the order they were asked for. Two requests under way at once can reach the
// server in either order, and a slow old one would then replace the newer text.
import { requestPerson } from './request-person';

export class SaveQueue {
  private last: Promise<void> = Promise.resolve();
  private unanswered = 0;

  /** Holds the requests of one person: the one the text is of. */
  constructor(private readonly person: string) {}

  /** Whether a request still waits for its turn or its answer. */
  get isBusy(): boolean {
    return this.unanswered > 0;
  }

  /**
   * Sends a request once every earlier one was answered, also when that answer was a refusal. It is
   * refused once the tab went to someone else, also when it was asked for only then: it would store
   * this text under their name.
   */
  run<Answer>(send: () => Promise<Answer>): Promise<Answer> {
    this.unanswered++;
    const answer = this.last.then(() => {
      if (requestPerson() !== this.person) throw new Error('Someone else signed in before this was sent.');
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

  /** Waits until no request is under way, also none that was asked for meanwhile. */
  async idle(): Promise<void> {
    while (this.isBusy) await this.settled();
  }
}

// Module state, on purpose: an editor that was left still sends its last text, and the next one opened
// on the same draft has to wait for it.
const queues = new Map<string, SaveQueue>();

/** The one queue of a person's draft in this tab, for every editor that is opened on it. */
export function saveQueueOf(person: string, page: string): SaveQueue {
  const draft = `${person}.${page}`;
  const queue = queues.get(draft) ?? new SaveQueue(person);
  queues.set(draft, queue);
  return queue;
}
