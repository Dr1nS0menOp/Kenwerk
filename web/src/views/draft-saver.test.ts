// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../api';
import { acceptPerson, endPerson } from '../request-person';
import { SaveQueue } from '../save-queue';
import { DraftSaver, type DraftPorts } from './draft-saver';
import type { SaveState } from './edit-strip';

const settle = () => vi.advanceTimersByTimeAsync(0);

/** An editor whose requests are answered one by one, each when the test says so. */
function editor() {
  const requests: { text: string; answer: () => void; refuse: (failure?: Error) => void }[] = [];
  const screen = { text: '', kept: null as string | null, state: 'idle' as SaveState };
  const request = () =>
    new Promise<void>((answer, reject) => {
      const refuse = (failure: Error = new Error('refused')) => reject(failure);
      requests.push({ text: screen.text, answer, refuse });
    });
  const queue = new SaveQueue('anna');
  const ports: DraftPorts = {
    keep: () => (screen.kept = screen.text),
    forget: (copy) => {
      if (screen.kept === copy) screen.kept = null;
    },
    send: request,
    tell: (state) => (screen.state = state),
  };
  const saver = new DraftSaver(queue, ports);
  const type = (words: string) => {
    screen.text += words;
    saver.change();
  };
  /** Types and lets the pause after it pass, so its save waits or is under way. */
  const typeAndPause = async (words: string) => {
    type(words);
    await vi.advanceTimersByTimeAsync(1500);
  };
  return { requests, screen, queue, ports, saver, request, type, typeAndPause };
}

describe('saving the draft of an open editor', () => {
  const signIn = (person: string) => {
    endPerson();
    acceptPerson(person);
  };
  beforeEach(() => {
    vi.useFakeTimers();
    signIn('anna');
  });
  afterEach(() => void vi.useRealTimers());

  it('keeps the newest words in the browser while a publish waits behind a save that fails', async () => {
    const { requests, screen, saver, request, type, typeAndPause } = editor();
    await typeAndPause('a');
    type('b');
    const published = saver.sendWithText(request);
    expect(screen.kept).toBe('ab');
    requests[0]?.refuse();
    await settle();
    expect(requests[1]?.text).toBe('ab');
    expect(screen.kept).toBe('ab');
    requests[1]?.answer();
    await published;
    expect(screen.kept).toBeNull();
  });

  it('keeps what was typed while a publish waited, once the publish takes it along', async () => {
    const { requests, screen, saver, request, type, typeAndPause } = editor();
    await typeAndPause('a');
    void saver.sendWithText(request);
    type('b');
    requests[0]?.answer();
    await settle();
    expect(requests[1]?.text).toBe('ab');
    expect(screen.kept).toBe('ab');
  });

  it('leaves the copy of newer words alone when a slow save succeeds, until those are saved', async () => {
    const { requests, screen, saver, typeAndPause } = editor();
    await typeAndPause('a');
    await typeAndPause('b');
    requests[0]?.answer();
    await settle();
    expect(screen.kept).toBe('ab');
    requests[1]?.refuse();
    await settle();
    expect(screen).toEqual({ text: 'ab', kept: 'ab', state: 'failed' });
    expect(saver.isAtRisk).toBe(true);
  });

  it('sends nothing for the next person after a refused publish, and keeps the text', async () => {
    const { requests, screen, saver, request, type } = editor();
    type('a');
    const refused = expect(saver.sendWithText(request)).rejects.toThrow('refused');
    await settle();
    signIn('bob');
    requests[0]?.refuse();
    await refused;
    expect(await saver.save()).toBe(false);
    expect(requests).toHaveLength(1);
    expect(screen.kept).toBe('a');
  });

  it('still counts the text as not saved when the queue refuses to send it for the next person', async () => {
    const { requests, screen, saver, type } = editor();
    type('a');
    signIn('bob');
    expect(await saver.save()).toBe(false);
    expect(requests).toHaveLength(0);
    expect(saver.isAtRisk).toBe(true);
    expect(screen.kept).toBe('a');
  });

  it('keeps later words for their writer when a slow save succeeds after the next person signed in', async () => {
    const { requests, screen, typeAndPause } = editor();
    await typeAndPause('a');
    await typeAndPause('b');
    signIn('bob');
    requests[0]?.answer();
    await settle();
    expect(requests).toHaveLength(1);
    expect(screen.kept).toBe('ab');
  });

  it('answers no only after the newest text was refused too', async () => {
    const { requests, saver, typeAndPause } = editor();
    await typeAndPause('a');
    const answered = vi.fn();
    void saver.saveNow().then(answered);
    await typeAndPause('b');
    requests[0]?.refuse();
    await settle();
    expect(answered).not.toHaveBeenCalled();
    requests[1]?.refuse();
    await settle();
    // It tries once more before it says that the text is not saved.
    requests[2]?.refuse();
    await settle();
    expect(answered).toHaveBeenCalledWith(false);
  });

  it('answers yes when its own save fails and the one behind it brings the text', async () => {
    const { requests, saver, type, typeAndPause } = editor();
    type('a');
    const answered = vi.fn();
    void saver.saveNow().then(answered);
    await settle();
    await typeAndPause('b');
    requests[0]?.refuse();
    await settle();
    expect(answered).not.toHaveBeenCalled();
    requests[1]?.answer();
    await settle();
    expect(answered).toHaveBeenCalledWith(true);
    expect(requests.map((r) => r.text)).toEqual(['a', 'ab']);
  });

  it('still counts the text as changed after a save and the discard behind it failed', async () => {
    const { requests, screen, saver, request, typeAndPause } = editor();
    await typeAndPause('a');
    const refused = expect(saver.sendWithText(request)).rejects.toThrow('refused');
    requests[0]?.refuse();
    await settle();
    requests[1]?.refuse();
    await refused;
    expect(saver.isAtRisk).toBe(true);
    void saver.save();
    await settle();
    requests[2]?.answer();
    await settle();
    expect(screen).toEqual({ text: 'a', kept: null, state: 'saved' });
  });

  it('gives a draft its turn only after what follows the answer to a publish', async () => {
    const { requests, ports, saver, request, typeAndPause } = editor();
    let base = 1;
    const basesSent: number[] = [];
    ports.send = () => {
      basesSent.push(base);
      return request();
    };
    void saver.sendWithText(async () => {
      await request();
      base = 2;
    });
    await settle();
    await typeAndPause('a');
    requests[0]?.answer();
    await settle();
    expect(basesSent).toEqual([2]);
  });

  it('lets nobody pass between a refused publish and the save that follows it', async () => {
    const { requests, screen, queue, saver, request, type } = editor();
    type('a');
    const refused = expect(saver.sendWithText(request, () => void saver.save())).rejects.toThrow('refused');
    await settle();
    const opened = vi.fn();
    void queue.idle().then(opened);
    requests[0]?.refuse();
    await refused;
    await settle();
    expect(requests).toHaveLength(2);
    expect(opened).not.toHaveBeenCalled();
    requests[1]?.answer();
    await settle();
    expect(opened).toHaveBeenCalled();
    expect(screen).toEqual({ text: 'a', kept: null, state: 'saved' });
    expect(saver.isAtRisk).toBe(false);
  });

  it('sends nothing for a text that has no draft of its own', async () => {
    const { requests, screen, ports, saver, type } = editor();
    ports.send = null;
    type('a');
    expect(await saver.saveNow()).toBe(true);
    expect(requests).toHaveLength(0);
    expect(screen.state).toBe('idle');
  });

  it('says that saving failed while a request waits that does not hold the text', async () => {
    const { requests, screen, queue, request, typeAndPause } = editor();
    await typeAndPause('a');
    void queue.run(request);
    requests[0]?.refuse();
    await settle();
    expect(screen).toEqual({ text: 'a', kept: 'a', state: 'failed' });
  });

  it('says that saving failed only once nothing waits that takes the text along', async () => {
    const { requests, screen, typeAndPause } = editor();
    await typeAndPause('a');
    await typeAndPause('b');
    requests[0]?.refuse();
    await settle();
    expect(screen.state).toBe('saving');
    requests[1]?.refuse();
    await settle();
    expect(screen).toEqual({ text: 'ab', kept: 'ab', state: 'failed' });
  });
});

describe('a save that did not reach the server', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    endPerson();
    acceptPerson('anna');
  });
  afterEach(() => void vi.useRealTimers());

  const unreachable = () => new TypeError('Failed to fetch');
  const answered = (status: number) => new ApiError(status, 'error', 'no');
  const pass = (ms: number) => vi.advanceTimersByTimeAsync(ms);
  /** An editor whose first save of one word was just refused with the given failure. */
  const failedWith = async (failure: Error) => {
    const made = editor();
    await made.typeAndPause('a');
    made.requests[0]?.refuse(failure);
    await settle();
    return made;
  };

  it.each([
    ['there is no network', unreachable()],
    ['the server fails', answered(503)],
    ['there are too many requests', answered(429)],
    ['the request took too long', answered(408)],
  ])('is sent again without another keystroke when %s', async (_, failure) => {
    const { requests, screen } = await failedWith(failure);
    await pass(2000);
    expect(requests).toHaveLength(2);
    requests[1]?.answer();
    await settle();
    expect(screen).toEqual({ text: 'a', kept: null, state: 'saved' });
  });

  it.each([400, 401, 403, 404, 409, 413, 422])(
    'is not sent again after a refusal with %i',
    async (status) => {
      const { requests, saver } = await failedWith(answered(status));
      await pass(600_000);
      saver.retryNow();
      await settle();
      expect(requests).toHaveLength(1);
    },
  );

  it('waits longer after each failure, never more than a minute', async () => {
    const { requests } = await failedWith(unreachable());
    const waits = [2000, 4000, 8000, 16_000, 32_000, 60_000, 60_000];
    for (const [i, wait] of waits.entries()) {
      await pass(wait - 1);
      expect(requests).toHaveLength(i + 1);
      await pass(1);
      expect(requests).toHaveLength(i + 2);
      requests[i + 1]?.refuse(unreachable());
      await settle();
    }
  });

  it('starts with a short wait again after a save that went through', async () => {
    const { requests, typeAndPause } = await failedWith(unreachable());
    await pass(2000);
    requests[1]?.answer();
    await settle();
    await typeAndPause('b');
    requests[2]?.refuse(unreachable());
    await settle();
    await pass(2000);
    expect(requests).toHaveLength(4);
  });

  it('is sent at once when the network is back, and only once', async () => {
    const { requests, saver } = await failedWith(unreachable());
    saver.retryNow();
    saver.retryNow();
    await settle();
    await pass(600_000);
    expect(requests).toHaveLength(2);
  });

  it('is not sent beside a save under way', async () => {
    const { requests, saver, typeAndPause } = await failedWith(unreachable());
    await typeAndPause('b');
    saver.retryNow();
    await pass(2000);
    expect(requests).toHaveLength(2);
  });

  it('takes the newest text along, not the one that failed', async () => {
    const { requests, type } = await failedWith(unreachable());
    type('b');
    await pass(2000);
    expect(requests.map((r) => r.text)).toEqual(['a', 'ab']);
  });

  it('is sent again after a publish that did not reach the server either', async () => {
    const { requests, saver, request } = await failedWith(unreachable());
    const refused = expect(saver.sendWithText(request)).rejects.toThrow('Failed to fetch');
    await settle();
    requests[1]?.refuse(unreachable());
    await refused;
    await pass(60_000);
    expect(requests).toHaveLength(3);
  });

  it('is not sent again once the editor was left, so no old text goes over a newer one', async () => {
    const { requests, saver } = editor();
    const leave = saver.open();
    saver.change();
    await pass(1500);
    leave();
    requests[0]?.refuse(unreachable());
    await settle();
    await pass(600_000);
    saver.retryNow();
    await settle();
    expect(requests).toHaveLength(1);
  });
});
