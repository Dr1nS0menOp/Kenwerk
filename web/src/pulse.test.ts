// SPDX-License-Identifier: Apache-2.0
import { QueryClient, QueryObserver, environmentManager } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { appearanceQuery, headerFooterKey } from './appearance';
import {
  askPulse,
  behindPulse,
  keepPeerPulse,
  openPulseShare,
  PULSE_MS,
  pulseChannelName,
  pulseKey,
  readPulseMessage,
  type Pulse,
  type PulseShare,
} from './pulse';

const NOW = 1_800_000_000_000;
const pulse = (over: Partial<Pulse> = {}): Pulse => ({
  unread: 2,
  appearance: 'aaaa',
  header_footer: 'v1',
  ...over,
});
const PERSON = 'person-0';
const noShare: PulseShare = { share: () => undefined, close: () => undefined };

describe('readPulseMessage', () => {
  it('refuses what is not a message of a tab of this product', () => {
    for (const bad of [
      null,
      'text',
      42,
      {},
      { at: 'now', pulse: pulse() },
      { at: NOW },
      { at: NOW, pulse: { unread: -1, appearance: 'a', header_footer: '' } },
      { at: NOW, pulse: { unread: 1.5, appearance: 'a', header_footer: '' } },
      { at: NOW, pulse: { unread: 1, appearance: 7, header_footer: '' } },
      { at: NOW, pulse: { unread: 1, appearance: 'a' } },
      { at: Number.NaN, pulse: pulse() },
    ]) {
      expect(readPulseMessage(bad), JSON.stringify(bad)).toBeNull();
    }
  });

  it('reads a message whose pulse has the three fields and keeps only those', () => {
    const read = readPulseMessage({ at: NOW, pulse: { ...pulse(), extra: 'secret' } });
    expect(read).toEqual({ at: NOW, pulse: pulse() });
  });
});

describe('behindPulse', () => {
  const held = { appearance: { revision: 'aaaa' }, headerFooter: { version: 'v1' } };

  it('names nothing while what the tab holds matches the pulse', () => {
    expect(behindPulse(pulse(), held)).toEqual([]);
  });

  it('names the appearance when its revision moved, so a banner or maintenance mode reaches the tab', () => {
    expect(behindPulse(pulse({ appearance: 'bbbb' }), held)).toEqual(['appearance']);
  });

  it('names the appearance when the held answer has no revision, as one from an older server', () => {
    expect(behindPulse(pulse(), { ...held, appearance: {} })).toEqual(['appearance']);
  });

  it('names the header and footer when their version moved', () => {
    expect(behindPulse(pulse({ header_footer: 'v2' }), held)).toEqual(['headerFooter']);
  });

  it('asks for nothing the tab does not hold', () => {
    expect(behindPulse(pulse({ appearance: 'bbbb', header_footer: 'v2' }), {})).toEqual([]);
  });

  it('leaves the header and footer alone while the pulse says nothing of them', () => {
    expect(behindPulse(pulse({ header_footer: '' }), held)).toEqual([]);
  });
});

describe('keepPeerPulse', () => {
  it('keeps the pulse of one person apart from the pulse of another', () => {
    const client = new QueryClient();
    keepPeerPulse(client, 'anna', { at: NOW - 1000, pulse: pulse({ unread: 4 }) }, NOW);
    expect(client.getQueryData(pulseKey('bram'))).toBeUndefined();
    expect(client.getQueryData<Pulse>(pulseKey('anna'))?.unread).toBe(4);
  });

  it('stores a pulse a peer tab fetched, dated when the peer fetched it', () => {
    const client = new QueryClient();
    expect(keepPeerPulse(client, PERSON, { at: NOW - 1000, pulse: pulse() }, NOW)).toBe(true);
    expect(client.getQueryData(pulseKey(PERSON))).toEqual(pulse());
    expect(client.getQueryState(pulseKey(PERSON))?.dataUpdatedAt).toBe(NOW - 1000);
  });

  it('ignores a pulse older than the one the tab holds', () => {
    const client = new QueryClient();
    keepPeerPulse(client, PERSON, { at: NOW - 1000, pulse: pulse({ unread: 5 }) }, NOW);
    expect(keepPeerPulse(client, PERSON, { at: NOW - 2000, pulse: pulse({ unread: 1 }) }, NOW)).toBe(false);
    expect(client.getQueryData<Pulse>(pulseKey(PERSON))?.unread).toBe(5);
  });

  it('dates a pulse from the future as now, so it cannot hold the tab back from asking', () => {
    const client = new QueryClient();
    keepPeerPulse(client, PERSON, { at: NOW + 10 * PULSE_MS, pulse: pulse() }, NOW);
    expect(client.getQueryState(pulseKey(PERSON))?.dataUpdatedAt).toBe(NOW);
  });
});

describe('askPulse', () => {
  const answers = vi.fn<(path: string, init?: RequestInit) => Promise<Response>>();
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(NOW);
    answers.mockReset();
    answers.mockImplementation(() =>
      Promise.resolve(
        new Response(JSON.stringify(pulse({ unread: 9 })), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      ),
    );
    vi.stubGlobal('fetch', answers);
  });
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('asks the server as a background request that is not kept alive by it', async () => {
    const client = new QueryClient();
    const got = await askPulse(client, noShare, new AbortController().signal);
    expect(got.unread).toBe(9);
    expect(answers).toHaveBeenCalledTimes(1);
    const [path, init] = answers.mock.calls[0] ?? [];
    expect(path).toContain('/me/pulse');
    expect(new Headers(init?.headers).get('X-Background')).not.toBeNull();
    expect(init?.method).toBe('GET');
  });

  it('tells the other tabs what it was told', async () => {
    const shared: Pulse[] = [];
    await askPulse(
      new QueryClient(),
      { share: (p) => shared.push(p), close: () => undefined },
      new AbortController().signal,
    );
    expect(shared).toEqual([pulse({ unread: 9 })]);
  });

  it('asks again on every beat, whatever a peer fetched a moment ago', async () => {
    const client = new QueryClient();
    keepPeerPulse(client, PERSON, { at: NOW - 1000, pulse: pulse({ unread: 4 }) }, NOW);
    expect((await askPulse(client, noShare, new AbortController().signal)).unread).toBe(9);
    expect(answers).toHaveBeenCalledTimes(1);
  });

  describe('compared with what the tab holds', () => {
    const holdAppearance = (client: QueryClient, revision: string) =>
      client.setQueryData(appearanceQuery.queryKey, { revision });

    it('asks for the appearance again when its name moved', async () => {
      const client = new QueryClient();
      holdAppearance(client, 'old');
      const invalidate = vi.spyOn(client, 'invalidateQueries');
      await askPulse(client, noShare, new AbortController().signal);
      expect(invalidate).toHaveBeenCalledWith({ queryKey: appearanceQuery.queryKey });
    });

    it('asks nothing again when the names agree', async () => {
      const client = new QueryClient();
      holdAppearance(client, 'aaaa');
      const invalidate = vi.spyOn(client, 'invalidateQueries');
      await askPulse(client, noShare, new AbortController().signal);
      expect(invalidate).not.toHaveBeenCalled();
    });

    it('asks again on the next beat when the answer is the same as the last and the document is still old', async () => {
      // A refetch that failed, or a node whose copy was still old, leaves the held name behind
      // while every later pulse repeats the new one: each answer is compared, not only a new one.
      const client = new QueryClient();
      holdAppearance(client, 'old');
      client.setQueryData(pulseKey(PERSON), pulse({ unread: 9 }));
      const invalidate = vi.spyOn(client, 'invalidateQueries');
      await askPulse(client, noShare, new AbortController().signal);
      await askPulse(client, noShare, new AbortController().signal);
      expect(invalidate).toHaveBeenCalledTimes(2);
    });

    it('asks for the header and footer again when its version moved', async () => {
      const client = new QueryClient();
      client.setQueryData(headerFooterKey, { version: 'v0' });
      const invalidate = vi.spyOn(client, 'invalidateQueries');
      await askPulse(client, noShare, new AbortController().signal);
      expect(invalidate).toHaveBeenCalledWith({ queryKey: headerFooterKey });
    });

    it('also compares a pulse a peer fetched', () => {
      const client = new QueryClient();
      holdAppearance(client, 'old');
      const invalidate = vi.spyOn(client, 'invalidateQueries');
      keepPeerPulse(client, PERSON, { at: NOW - 1000, pulse: pulse() }, NOW);
      expect(invalidate).toHaveBeenCalledWith({ queryKey: appearanceQuery.queryKey });
    });
  });
  it('refuses an answer that is not a pulse, and shares nothing', async () => {
    answers.mockImplementation(() =>
      Promise.resolve(
        new Response(JSON.stringify({ unread: 'many' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        }),
      ),
    );
    const shared: Pulse[] = [];
    await expect(
      askPulse(
        new QueryClient(),
        { share: (p) => shared.push(p), close: () => undefined },
        new AbortController().signal,
      ),
    ).rejects.toThrow();
    expect(shared).toEqual([]);
  });

  it('works without a tab to share with', async () => {
    expect((await askPulse(new QueryClient(), null, new AbortController().signal)).unread).toBe(9);
  });
});

describe('openPulseShare', () => {
  it('names the channel after the person, so a pulse never crosses to another person', () => {
    expect(pulseChannelName('one')).not.toBe(pulseChannelName('two'));
  });

  it('hands a pulse to a peer tab of the same person and not to one of another person', async () => {
    const mine = new QueryClient();
    const peer = new QueryClient();
    const stranger = new QueryClient();
    const here = openPulseShare(mine, 'person-1');
    const there = openPulseShare(peer, 'person-1');
    const other = openPulseShare(stranger, 'person-2');
    try {
      here.share(pulse({ unread: 7 }));
      await vi.waitFor(() => expect(peer.getQueryData<Pulse>(pulseKey('person-1'))?.unread).toBe(7));
      expect(stranger.getQueryData(pulseKey('person-1'))).toBeUndefined();
      // A tab does not hear itself.
      expect(mine.getQueryData(pulseKey('person-1'))).toBeUndefined();
    } finally {
      here.close();
      there.close();
      other.close();
    }
  });

  it('drops a message of the wrong shape', async () => {
    const peer = new QueryClient();
    const there = openPulseShare(peer, 'person-3');
    const raw = new BroadcastChannel(pulseChannelName('person-3'));
    try {
      raw.postMessage({ at: NOW, pulse: { unread: 'lots' } });
      raw.postMessage('hello');
      raw.postMessage({ at: Date.now(), pulse: pulse({ unread: 3 }) });
      await vi.waitFor(() => expect(peer.getQueryData<Pulse>(pulseKey('person-3'))?.unread).toBe(3));
    } finally {
      raw.close();
      there.close();
    }
  });

  it('posts nothing, and does not throw, once the channel is closed', () => {
    const post = vi.spyOn(BroadcastChannel.prototype, 'postMessage');
    try {
      const share = openPulseShare(new QueryClient(), 'person-5');
      share.close();
      expect(() => share.share(pulse())).not.toThrow();
      expect(post).not.toHaveBeenCalled();
    } finally {
      post.mockRestore();
    }
  });

  it('does nothing, and fails nowhere, in a browser without BroadcastChannel', () => {
    vi.stubGlobal('BroadcastChannel', undefined);
    try {
      const share = openPulseShare(new QueryClient(), 'person-4');
      expect(() => share.share(pulse())).not.toThrow();
      expect(() => share.close()).not.toThrow();
    } finally {
      vi.unstubAllGlobals();
    }
  });
});

describe('the keys the pulse watches', () => {
  it('are the ones the screens ask with', () => {
    expect(headerFooterKey).toEqual(['header-footer']);
    expect(pulseKey('anna')).toEqual(['pulse', 'anna']);
  });
});

describe('the beat of the keeper', () => {
  beforeEach(() => {
    vi.useFakeTimers();
    vi.setSystemTime(NOW);
    // Vitest runs in Node, where TanStack Query takes itself for a server and sets no timers.
    environmentManager.setIsServer(() => false);
  });
  afterEach(() => {
    environmentManager.setIsServer(() => typeof window === 'undefined');
    vi.useRealTimers();
    vi.unstubAllGlobals();
    vi.restoreAllMocks();
  });

  it('brings maintenance mode to a visible tab within 30 seconds, at the longest spread, while the screen renders', async () => {
    vi.spyOn(Math, 'random').mockReturnValue(0.999999);
    vi.resetModules();
    const { spreadPoll } = await import('./polling');
    let revision = 'before';
    vi.stubGlobal(
      'fetch',
      vi.fn(() =>
        Promise.resolve(
          new Response(JSON.stringify(pulse({ appearance: revision })), {
            status: 200,
            headers: { 'Content-Type': 'application/json' },
          }),
        ),
      ),
    );
    const client = new QueryClient();
    client.setQueryData(appearanceQuery.queryKey, { revision: 'before' });
    const options = () => ({
      queryKey: pulseKey(PERSON),
      queryFn: ({ signal }: { signal: AbortSignal }) => askPulse(client, noShare, signal),
      refetchInterval: spreadPoll(PULSE_MS),
      refetchIntervalInBackground: false,
    });
    const observer = new QueryObserver(client, options());
    const stop = observer.subscribe(() => undefined);
    await vi.advanceTimersByTimeAsync(0);
    expect(client.getQueryState(appearanceQuery.queryKey)?.isInvalidated).toBe(false);

    revision = 'after';
    // The person moves around, so the options are built again every ten seconds.
    for (let second = 0; second < 30; second += 10) {
      observer.setOptions(options());
      await vi.advanceTimersByTimeAsync(10_000);
    }
    stop();
    expect(client.getQueryState(appearanceQuery.queryKey)?.isInvalidated).toBe(true);
  });
});
