// SPDX-License-Identifier: Apache-2.0
import { QueryClient, QueryObserver, type QueryObserverResult } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api, isCancelled } from './api';
import { acceptPerson, endPerson } from './request-person';

/** A fetch that never answers on its own; it ends with an AbortError when its signal does. */
function fetchThatWaits(seen: { signal: AbortSignal | null | undefined; path: string }[]) {
  return vi.fn((path: string, init?: RequestInit) => {
    seen.push({ signal: init?.signal, path });
    return new Promise<Response>((_resolve, reject) => {
      init?.signal?.addEventListener('abort', () => reject(new DOMException('Aborted', 'AbortError')));
    });
  });
}

describe('api.get with a signal', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('passes the signal to fetch, so an answer nobody wants any more ends on the wire', async () => {
    const seen: { signal: AbortSignal | null | undefined; path: string }[] = [];
    vi.stubGlobal('fetch', fetchThatWaits(seen));
    const stop = new AbortController();
    const asked = api.get('/search/quick?q=ab', stop.signal);
    stop.abort();
    await expect(asked).rejects.toSatisfy(isCancelled);
    expect(seen[0]?.signal).toBe(stop.signal);
  });

  it('sends no signal when none is given', async () => {
    const seen: { signal: AbortSignal | null | undefined; path: string }[] = [];
    vi.stubGlobal('fetch', (path: string, init?: RequestInit) => {
      seen.push({ signal: init?.signal, path });
      return Promise.resolve(new Response('{}', { status: 200 }));
    });
    await api.get('/me');
    expect(seen[0]?.signal).toBeUndefined();
  });

  it('keeps the signal of a poll too, and marks it as background', async () => {
    const headers: Record<string, string>[] = [];
    vi.stubGlobal('fetch', (_path: string, init?: RequestInit) => {
      headers.push(init?.headers as Record<string, string>);
      return Promise.resolve(new Response('{}', { status: 200 }));
    });
    await api.poll('/me/pulse', new AbortController().signal);
    expect(headers[0]?.['X-Background']).toBe('1');
  });
});

describe('whom a request is for', () => {
  beforeEach(() => {
    endPerson();
    acceptPerson('anna');
  });
  afterEach(() => vi.unstubAllGlobals());

  it('is said by every request, also a poll and a file', async () => {
    const said: (string | undefined)[] = [];
    vi.stubGlobal('fetch', (_path: string, init?: RequestInit) => {
      said.push((init?.headers as Record<string, string>)['X-Person']);
      return Promise.resolve(new Response('{}', { status: 200 }));
    });
    await api.get('/pages/1');
    await api.poll('/me/pulse');
    await api.put('/pages/1/draft', {});
    await api.upload('/pages/1/attachments', new Blob(['x']));
    expect(said).toEqual(['anna', 'anna', 'anna', 'anna']);
  });

  it('is said by an upload that is followed while it runs', async () => {
    const headers: Record<string, string> = {};
    class FakeRequest {
      upload = {};
      status = 200;
      statusText = 'OK';
      responseText = '{}';
      onload = () => undefined;
      open() {}
      setRequestHeader(name: string, value: string) {
        headers[name] = value;
      }
      send() {
        this.onload();
      }
    }
    vi.stubGlobal('XMLHttpRequest', FakeRequest);
    await api.upload('/pages/1/attachments', new Blob(['x']), { onProgress: () => undefined });
    expect(headers['X-Person']).toBe('anna');
  });
});

describe('a query that moves on to the next key', () => {
  beforeEach(() => vi.useFakeTimers());
  afterEach(() => {
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it('aborts the request of the key it left, and never shows that as a failure', async () => {
    const seen: { signal: AbortSignal | null | undefined; path: string }[] = [];
    const wait = fetchThatWaits(seen);
    vi.stubGlobal('fetch', wait);
    const options = (text: string) => ({
      queryKey: ['quick', text],
      queryFn: ({ signal }: { signal: AbortSignal }) => api.get(`/search/quick?q=${text}`, signal),
      retry: false,
    });
    const results: QueryObserverResult[] = [];
    const observer = new QueryObserver(new QueryClient(), options('ab'));
    const stop = observer.subscribe((result) => results.push(result));
    await vi.advanceTimersByTimeAsync(0);
    observer.setOptions(options('abc'));
    await vi.advanceTimersByTimeAsync(0);
    expect(seen.map((s) => s.path)).toEqual(['/api/v1/search/quick?q=ab', '/api/v1/search/quick?q=abc']);
    expect(seen[0]?.signal?.aborted).toBe(true);
    expect(seen[1]?.signal?.aborted).toBe(false);
    stop();
    expect(results.some((r) => r.isError)).toBe(false);
  });
});
