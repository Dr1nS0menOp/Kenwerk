// SPDX-License-Identifier: Apache-2.0
import { beforeEach, describe, expect, it } from 'vitest';
import { acceptPerson, endPerson } from './request-person';
import { SaveQueue, saveQueueOf } from './save-queue';

/** A request that is answered when the test says so. */
function heldRequest(name: string, sent: string[]) {
  let answer = () => {};
  let refuse = () => {};
  const answered = new Promise<string>((resolve, reject) => {
    answer = () => resolve(name);
    refuse = () => reject(new Error(`${name} was refused`));
  });
  const send = () => {
    sent.push(name);
    return answered;
  };
  return { send, answer: () => answer(), refuse: () => refuse() };
}

const everyTurnTaken = () => new Promise((resolve) => setTimeout(resolve));

describe('SaveQueue', () => {
  beforeEach(() => {
    endPerson();
    acceptPerson('anna');
  });

  it('refuses what one person asked for once the tab went to the next', async () => {
    const sent: string[] = [];
    const queue = new SaveQueue('anna');
    const slow = heldRequest('slow', sent);
    const next = heldRequest('next', sent);
    void queue.run(slow.send);
    const refusal = expect(queue.run(next.send)).rejects.toThrow('Someone else signed in');
    await everyTurnTaken();
    endPerson();
    acceptPerson('bob');
    slow.answer();
    await refusal;
    expect(sent).toEqual(['slow']);
  });

  it('refuses what is asked for after the tab went to the next person', async () => {
    const sent: string[] = [];
    const queue = new SaveQueue('anna');
    const late = heldRequest('late', sent);
    late.answer();
    endPerson();
    acceptPerson('bob');
    await expect(queue.run(late.send)).rejects.toThrow('Someone else signed in');
    expect(sent).toEqual([]);
  });

  it('sends a request at once when nothing is under way', async () => {
    const sent: string[] = [];
    const only = heldRequest('only', sent);
    void new SaveQueue('anna').run(only.send);
    await everyTurnTaken();
    expect(sent).toEqual(['only']);
  });

  it('holds the next request until the one before it is answered', async () => {
    const sent: string[] = [];
    const queue = new SaveQueue('anna');
    const slow = heldRequest('slow', sent);
    const next = heldRequest('next', sent);
    void queue.run(slow.send);
    void queue.run(next.send);
    await everyTurnTaken();
    expect(sent).toEqual(['slow']);
    slow.answer();
    await everyTurnTaken();
    expect(sent).toEqual(['slow', 'next']);
  });

  it('goes on after a refusal, and tells it only to the one who asked', async () => {
    const sent: string[] = [];
    const queue = new SaveQueue('anna');
    const refused = heldRequest('refused', sent);
    const next = heldRequest('next', sent);
    const refusal = expect(queue.run(refused.send)).rejects.toThrow('refused was refused');
    const answer = queue.run(next.send);
    refused.refuse();
    next.answer();
    await refusal;
    expect(await answer).toBe('next');
  });

  it('is busy until the last answer, also for a request that still waits for its turn', async () => {
    const sent: string[] = [];
    const queue = new SaveQueue('anna');
    const slow = heldRequest('slow', sent);
    const next = heldRequest('next', sent);
    expect(queue.isBusy).toBe(false);
    void queue.run(slow.send);
    void queue.run(next.send);
    slow.answer();
    await everyTurnTaken();
    expect(queue.isBusy).toBe(true);
    next.answer();
    await queue.settled();
    expect(queue.isBusy).toBe(false);
  });

  it('is one for every editor of a draft, so an older text never lands after a newer one', async () => {
    const sent: string[] = [];
    const left = heldRequest('of the editor that was left', sent);
    const opened = heldRequest('of the one opened after it', sent);
    void saveQueueOf('anna', 'page').run(left.send);
    void saveQueueOf('anna', 'page').run(opened.send);
    void saveQueueOf('anna', 'other page').run(heldRequest('of another page', sent).send);
    await everyTurnTaken();
    expect(sent).toEqual(['of the editor that was left', 'of another page']);
    left.answer();
    await everyTurnTaken();
    expect(sent).toHaveLength(3);
  });

  it('is idle only after a request asked for during the wait', async () => {
    const queue = new SaveQueue('anna');
    const first = heldRequest('first', []);
    const second = heldRequest('second', []);
    void queue.run(first.send);
    let isIdle = false;
    void queue.idle().then(() => (isIdle = true));
    void queue.run(second.send);
    first.answer();
    await everyTurnTaken();
    expect(isIdle).toBe(false);
    second.answer();
    await everyTurnTaken();
    expect(isIdle).toBe(true);
  });
});
