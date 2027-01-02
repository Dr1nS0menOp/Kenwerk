// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { acceptPerson, endPerson } from '../request-person';
import { SaveQueue } from '../save-queue';
import { DraftSaver, type DraftPorts } from './draft-saver';
import type { SaveState } from './edit-strip';

const settle = () => vi.advanceTimersByTimeAsync(0);

/** An editor whose requests are answered one by one, each when the test says so. */
function editor() {
  const requests: { text: string; answer: () => void; refuse: () => void }[] = [];
  const screen = { text: '', kept: null as string | null, state: 'idle' as SaveState };
  const request = () =>
    new Promise<void>((answer, reject) => {
      requests.push({ text: screen.text, answer, refuse: () => reject(new Error('refused')) });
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

  it('sends nothing of a text that gave way to another one', async () => {
    const { requests, saver, type } = editor();
    type('a');
    saver.abandon();
    expect(saver.isAtRisk).toBe(false);
    await vi.advanceTimersByTimeAsync(1500);
    expect(await saver.save()).toBe(true);
    expect(requests).toHaveLength(0);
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
