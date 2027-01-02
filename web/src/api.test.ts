// SPDX-License-Identifier: Apache-2.0
import { QueryClient, QueryObserver, type QueryObserverResult } from '@tanstack/react-query';
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { api, ApiError, isCancelled } from './api';
import './i18n';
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

describe('a request that writes', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('is out before the function returns, so a tab that closes still sends it', () => {
    const sent: (RequestInit | undefined)[] = [];
    vi.stubGlobal('fetch', (_path: string, init?: RequestInit) => {
      sent.push(init);
      return Promise.resolve(new Response('{}', { status: 200 }));
    });
    void api.put('/whiteboards/1/working', { number: 1 }, { keepalive: true });
    expect(sent[0]?.keepalive).toBe(true);
  });

  it('keeps no session alive when no person asked for it', async () => {
    const headers: Record<string, string>[] = [];
    vi.stubGlobal('fetch', (_path: string, init?: RequestInit) => {
      headers.push(init?.headers as Record<string, string>);
      return Promise.resolve(new Response('{}', { status: 200 }));
    });
    await api.put('/whiteboards/1/lock', {}, { background: true });
    await api.put('/whiteboards/1/working', {});
    expect(headers.map((h) => h['X-Background'])).toEqual(['1', undefined]);
  });
});

describe('a refusal', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('keeps the facts beside its message', async () => {
    const details = { holder: { id: 'anna', name: 'Anna' }, last_saved_at: null };
    const answer = { error: { code: 'taken_over', message: 'Someone else is editing.', details } };
    vi.stubGlobal('fetch', () => Promise.resolve(new Response(JSON.stringify(answer), { status: 409 })));
    const error: unknown = await api.put('/whiteboards/1/lock', {}).catch((e: unknown) => e);
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).details).toEqual(details);
  });
});

describe('api.text', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('gives the answer as it is, and a refusal as any other', async () => {
    vi.stubGlobal('fetch', () => Promise.resolve(new Response('<mxfile/>', { status: 200 })));
    expect(await api.text('/whiteboards/1/diagram')).toBe('<mxfile/>');
    const answer = { error: { code: 'not_found', message: 'Not found.' } };
    vi.stubGlobal('fetch', () => Promise.resolve(new Response(JSON.stringify(answer), { status: 404 })));
    await expect(api.text('/whiteboards/1/diagram')).rejects.toMatchObject({ code: 'not_found' });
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

describe('a refusal that does not come from Kenwerk', () => {
  afterEach(() => vi.unstubAllGlobals());

  const answers = (status: number, body: string, headers: Record<string, string> = {}) =>
    vi.stubGlobal('fetch', () => Promise.resolve(new Response(body, { status, headers })));

  const refused = async () => (await api.get('/people').catch((e: unknown) => e)) as ApiError;

  it('says that something between the browser and Kenwerk stopped the request', async () => {
    for (const status of [403, 406]) {
      answers(status, '<h1>Blocked</h1>');
      const error = await refused();
      expect(error.code).toBe('stopped_in_between');
      expect(error.message).toBe('Something between your browser and Kenwerk stopped this request.');
    }
  });

  it('keeps what Kenwerk itself says', async () => {
    answers(403, JSON.stringify({ error: { code: 'forbidden', message: 'No.' } }));
    expect(await refused()).toMatchObject({ code: 'forbidden', message: 'No.' });
  });

  it('leaves a refusal of another kind as it was', async () => {
    answers(413, '<h1>Too large</h1>');
    expect((await refused()).code).toBe('error');
  });

  it('holds the wait that a refusal for going too fast names', async () => {
    answers(429, JSON.stringify({ error: { code: 'rate_limited', message: 'Slow.' } }), {
      'Retry-After': '60',
    });
    expect((await refused()).retryAfter).toBe(60);
  });
});
