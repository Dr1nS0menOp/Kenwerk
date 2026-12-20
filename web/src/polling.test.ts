// SPDX-License-Identifier: Apache-2.0
import { QueryClient, QueryObserver, environmentManager } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';

const WAIT_MS = 30_000;
const RENDER_EVERY_MS = 20_000;
const FIVE_MINUTES_MS = 5 * 60 * 1000;

/** The module as a tab that has just loaded it, so its one draw is fresh. */
async function loadedAgain() {
  vi.resetModules();
  return (await import('./polling')).spreadPoll;
}

describe('spreadPoll', () => {
  afterEach(() => vi.restoreAllMocks());

  it('gives the same wait every time it is asked, so a render does not move the timer', async () => {
    const spreadPoll = await loadedAgain();
    const wait = spreadPoll(WAIT_MS);
    const first = wait();
    for (let i = 0; i < 20; i++) expect(wait()).toBe(first);
  });

  it('gives the same wait to a poll built again by a later render', async () => {
    const spreadPoll = await loadedAgain();
    expect(spreadPoll(WAIT_MS)()).toBe(spreadPoll(WAIT_MS)());
  });

  it('keeps the wait between the base and a tenth above it', async () => {
    vi.spyOn(Math, 'random').mockReturnValue(0);
    expect((await loadedAgain())(WAIT_MS)()).toBe(WAIT_MS);
    vi.spyOn(Math, 'random').mockReturnValue(0.999999);
    expect((await loadedAgain())(WAIT_MS)()).toBeLessThan(WAIT_MS * 1.1);
  });

  it('draws again for the next tab, so tabs opened together do not stay in step', async () => {
    vi.spyOn(Math, 'random').mockReturnValueOnce(0.1).mockReturnValueOnce(0.9);
    const firstTab = (await loadedAgain())(WAIT_MS)();
    const secondTab = (await loadedAgain())(WAIT_MS)();
    expect(firstTab).not.toBe(secondTab);
  });

  it('keeps a different wait for each base, drawn once each', async () => {
    const spreadPoll = await loadedAgain();
    expect(spreadPoll(WAIT_MS)()).toBeGreaterThanOrEqual(WAIT_MS);
    expect(spreadPoll(20_000)()).toBeLessThan(20_000 * 1.1);
  });
});

describe('a poll while the screen renders again and again', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    // Vitest runs in Node, where TanStack Query takes itself for a server and sets no timers.
    environmentManager.setIsServer(() => false);
  });
  afterEach(() => {
    environmentManager.setIsServer(() => typeof window === 'undefined');
    vi.useRealTimers();
  });

  /** The options a component builds on each render: a new object every time, as in React. */
  function renderOptions(fetches: { count: number }, wait: () => number) {
    return {
      queryKey: ['poll-rhythm'],
      queryFn: () => Promise.resolve(++fetches.count),
      refetchInterval: wait,
      refetchIntervalInBackground: false,
      staleTime: 0,
    };
  }

  /** Fetches made in five minutes by a person whose screen renders every twenty seconds. */
  async function beatsWhileRendering(waitOnRender: () => () => number): Promise<number> {
    const fetches = { count: 0 };
    const observer = new QueryObserver(new QueryClient(), renderOptions(fetches, waitOnRender()));
    const stop = observer.subscribe(() => undefined);
    await vi.advanceTimersByTimeAsync(0);
    const first = fetches.count;
    for (let t = 0; t < FIVE_MINUTES_MS; t += RENDER_EVERY_MS) {
      observer.setOptions(renderOptions(fetches, waitOnRender()));
      await vi.advanceTimersByTimeAsync(RENDER_EVERY_MS);
    }
    stop();
    return fetches.count - first;
  }

  it('still beats when one wait is kept and the screen renders faster than the beat', async () => {
    const wait = (await loadedAgain())(WAIT_MS);
    // Five minutes at 30 to 33 seconds a beat: nine beats at least.
    expect(await beatsWhileRendering(() => wait)).toBeGreaterThanOrEqual(8);
  });

  it('still beats when each render builds its wait anew, as a hook body would', async () => {
    const spreadPoll = await loadedAgain();
    expect(await beatsWhileRendering(() => spreadPoll(WAIT_MS))).toBeGreaterThanOrEqual(8);
  });
});
