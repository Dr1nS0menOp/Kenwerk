// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { acceptPerson, endPerson } from '../../request-person';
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

function signIn(person: string) {
  endPerson();
  acceptPerson(person);
}

beforeEach(() => signIn('anna'));
afterEach(() => vi.unstubAllGlobals());

describe('the calls of a drawing session', () => {
  it('take the lock from someone only when a person asks for it', async () => {
    const asked = recorded();
    await boardServer('anna', 'b1').take();
    await takeOverBoard('anna', 'b1');
    expect(asked.map((a) => a.body)).toEqual([{}, { takeover: true }]);
  });

  it('do not keep a login alive by renewing, and do by saving', async () => {
    const asked = recorded();
    await boardServer('anna', 'b1').renew('first');
    await boardServer('anna', 'b1').save(SAVE, new AbortController().signal);
    expect(asked.map((a) => [a.path, a.isBackground])).toEqual([
      ['/api/v1/whiteboards/b1/lock', true],
      ['/api/v1/whiteboards/b1/working', false],
    ]);
  });

  it('outlive a tab that closes', () => {
    const asked = recorded();
    boardServer('anna', 'b1').saveAsLastWords(SAVE);
    boardServer('anna', 'b1').releaseAsLastWords('first');
    expect(asked.map((a) => [a.method, a.keepalive])).toEqual([
      ['PUT', true],
      ['DELETE', true],
    ]);
  });

  it('are never made for the next person, whichever call it is', async () => {
    const asked = recorded();
    const server = boardServer('anna', 'b1');
    signIn('ben');
    const refused = { code: 'person_changed' };
    await expect(server.take()).rejects.toMatchObject(refused);
    await expect(takeOverBoard('anna', 'b1')).rejects.toMatchObject(refused);
    await expect(server.renew('first')).rejects.toMatchObject(refused);
    await expect(server.save(SAVE, new AbortController().signal)).rejects.toMatchObject(refused);
    await expect(server.release('first')).rejects.toMatchObject(refused);
    server.saveAsLastWords(SAVE);
    server.releaseAsLastWords('first');
    expect(asked).toEqual([]);
  });

  it('go out in turn, and not for who signed in while they waited', async () => {
    const answers: ((response: Response) => void)[] = [];
    vi.stubGlobal('fetch', () => new Promise<Response>((resolve) => answers.push(resolve)));
    const server = boardServer('anna', 'b2');
    const save = server.save(SAVE, new AbortController().signal);
    const release = server.release('first');
    await vi.waitFor(() => expect(answers).toHaveLength(1));
    signIn('ben');
    answers[0]?.(Response.json({}));
    await save;
    await expect(release).rejects.toMatchObject({ code: 'person_changed' });
    expect(answers).toHaveLength(1);
  });
});
