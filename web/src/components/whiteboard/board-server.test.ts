// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { boardServer, takeOverBoard } from './board-server';

const SAVE = { token: 'first', number: 1, diagram: '<mxfile/>' };

/** Records each request, and answers it. */
function recorded() {
  const asked: { method?: string; path: string; body: unknown; isBackground: boolean; keepalive: boolean }[] =
    [];
  vi.stubGlobal('fetch', (path: string, init: RequestInit) => {
    asked.push({
      method: init.method,
      path,
      body: JSON.parse(String(init.body)),
      isBackground: Object.keys(init.headers ?? {}).some((name) => /background/i.test(name)),
      keepalive: init.keepalive === true,
    });
    return Promise.resolve(Response.json({}));
  });
  return asked;
}

afterEach(() => vi.unstubAllGlobals());

describe('the calls of a drawing session', () => {
  it('take the lock from someone only when a person asks for it', async () => {
    const asked = recorded();
    await boardServer('b1').take();
    await takeOverBoard('b1');
    expect(asked.map((a) => a.body)).toEqual([{}, { takeover: true }]);
  });

  it('do not keep a login alive by renewing, and do by saving', async () => {
    const asked = recorded();
    await boardServer('b1').renew('first');
    await boardServer('b1').save(SAVE, new AbortController().signal);
    expect(asked.map((a) => [a.path, a.isBackground])).toEqual([
      ['/api/v1/whiteboards/b1/lock', true],
      ['/api/v1/whiteboards/b1/working', false],
    ]);
  });

  it('outlive a tab that closes', () => {
    const asked = recorded();
    boardServer('b1').saveAsLastWords(SAVE);
    boardServer('b1').releaseAsLastWords('first');
    expect(asked.map((a) => [a.method, a.keepalive])).toEqual([
      ['PUT', true],
      ['DELETE', true],
    ]);
  });
});
