// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '../../api';
import { BoardSession, type BoardSave, type BoardServer, type TakenBoard } from './session';

const SECOND = 1000;
const MINUTE = 60 * SECOND;
const NOW = '2026-12-28T10:00:00.123456Z';
const BY_ANNA = { holder: { id: 'anna', name: 'Anna' }, taken_at: NOW, last_saved_at: null };

const taken = (over: Partial<TakenBoard> = {}): TakenBoard => ({
  token: 'first',
  version: 1,
  saved_at: null,
  diagram: 'start',
  pictures: [],
  ...over,
});
const refusal = (status: number, code: string, details = {}) =>
  new ApiError(status, code, `why ${code}`, [], details);
const offline = () => new TypeError('Failed to fetch');

/** A call that waits until the test answers it. */
interface Pending<Sent, Answer> {
  sent: Sent;
  answer: (value: Answer) => Promise<void>;
  refuse: (error: unknown) => Promise<void>;
}

/** A call of the server that the test answers by hand. */
function byHand<Sent, Answer>() {
  const calls: Pending<Sent, Answer>[] = [];
  const settle = () => vi.advanceTimersByTimeAsync(0).then(() => undefined);
  const call = (sent: Sent) =>
    new Promise<Answer>((resolve, reject) => {
      calls.push({
        sent,
        answer: (value) => (resolve(value), settle()),
        refuse: (error) => (reject(error as Error), settle()),
      });
    });
  const at = (index: number) => {
    const found = calls.at(index);
    if (!found) throw new Error(`no call ${index} of ${calls.length}`);
    return found;
  };
  return { calls, call, at };
}

function setUp(start: Partial<TakenBoard> = {}) {
  const saves = byHand<BoardSave, { saved_at: string; pictures: [] }>();
  const takes = byHand<undefined, TakenBoard>();
  const renewals = byHand<string, { pictures: [] }>();
  const releases = byHand<string, unknown>();
  const limits: AbortSignal[] = [];
  const lastSaves: BoardSave[] = [];
  const lastReleases: string[] = [];
  const server: BoardServer = {
    take: (limit) => {
      if (limit) limits.push(limit);
      return takes.call(undefined);
    },
    renew: renewals.call,
    save: (save, limit) => {
      limits.push(limit);
      return saves.call(save);
    },
    release: releases.call,
    saveAsLastWords: (save) => void lastSaves.push(save),
    releaseAsLastWords: (token) => void lastReleases.push(token),
  };
  const listener = {
    onState: vi.fn(),
    onStored: vi.fn(),
    onAllStored: vi.fn(),
    onIdle: vi.fn(() => Promise.resolve()),
    onEnded: vi.fn(),
    onReplaced: vi.fn(),
  };
  const session = new BoardSession(taken(start), server, listener);
  open.push(session);
  return { session, saves, takes, renewals, releases, limits, lastSaves, lastReleases, listener };
}

const open: BoardSession[] = [];
const pass = (ms: number) => vi.advanceTimersByTimeAsync(ms);
const stored = (at = NOW) => ({ saved_at: at, pictures: [] as [] });

beforeEach(() => vi.useFakeTimers());
afterEach(() => {
  open.splice(0).forEach((session) => session.dispose());
  vi.useRealTimers();
});

describe('what is drawn while a save is on its way', () => {
  it('stays, counts as unsaved and is stored next', async () => {
    const { session, saves, listener } = setUp();
    session.changed('one');
    await pass(2 * SECOND);
    session.changed('two');
    await saves.at(0).answer(stored());
    expect(session.hasUnsaved).toBe(true);
    expect(session.newest).toBe('two');
    expect(session.current.saving).toEqual({ kind: 'unsaved' });
    expect(listener.onAllStored).not.toHaveBeenCalled();
    expect(listener.onStored.mock.calls).toEqual([['one']]);
    await pass(2 * SECOND);
    expect(saves.at(1).sent).toEqual({ token: 'first', number: 2, diagram: 'two' });
    await saves.at(1).answer(stored());
    expect(listener.onStored.mock.calls).toEqual([['one'], ['two']]);
    expect(session.hasUnsaved).toBe(false);
    expect(session.current.saving).toEqual({ kind: 'saved' });
    expect(listener.onAllStored).toHaveBeenCalledOnce();
  });

  it('goes out one save at a time, and only the newest', async () => {
    const { session, saves } = setUp();
    session.changed('one');
    void session.saveNow();
    session.changed('two');
    void session.saveNow();
    session.changed('three');
    void session.saveNow();
    await pass(0);
    expect(saves.calls).toHaveLength(1);
    await saves.at(0).answer(stored());
    expect(saves.calls.map((c) => c.sent.diagram)).toEqual(['one', 'three']);
  });

  it('is sent also when the save before it is refused', async () => {
    const { session, saves } = setUp();
    session.changed('bad');
    void session.saveNow();
    session.changed('repaired');
    void session.saveNow();
    await saves.at(0).refuse(refusal(400, 'invalid_input'));
    expect(saves.at(1).sent.diagram).toBe('repaired');
  });
});

describe('when a drawing is saved', () => {
  it('is after two quiet seconds, and after ten at most while the person goes on', async () => {
    const { session, saves } = setUp();
    session.changed('one');
    await pass(1.9 * SECOND);
    expect(saves.calls).toHaveLength(0);
    for (let i = 0; i < 8; i++) {
      session.changed(`more ${i}`);
      await pass(SECOND);
    }
    expect(saves.calls).toHaveLength(0);
    session.changed('last');
    await pass(0.2 * SECOND);
    expect(saves.calls).toHaveLength(1);
    expect(saves.at(0).sent.diagram).toBe('last');
  });

  it('is never when nothing was drawn', async () => {
    const { session, saves } = setUp();
    expect(await session.saveNow()).toBe(true);
    await pass(MINUTE);
    expect(saves.calls).toHaveLength(0);
  });
});

describe('a save that fails', () => {
  it('stays unsaved and is tried again, slower each time, with a new number', async () => {
    const { session, saves } = setUp();
    session.changed('one');
    await pass(2 * SECOND);
    let sent = 1;
    for (const wait of [2, 4, 8, 16, 30, 30]) {
      await saves.at(-1).refuse(offline());
      expect(session.current.saving).toEqual({ kind: 'no_connection' });
      expect(session.hasUnsaved).toBe(true);
      await pass(wait * SECOND - 1);
      expect(saves.calls).toHaveLength(sent);
      await pass(1);
      expect(saves.calls).toHaveLength(++sent);
    }
    expect(saves.calls.map((c) => c.sent.number)).toEqual([1, 2, 3, 4, 5, 6, 7]);
  });

  it('and goes well later leaves what was drawn during that try to the next save', async () => {
    const { session, saves } = setUp();
    session.changed('one');
    await pass(2 * SECOND);
    await saves.at(0).refuse(offline());
    await pass(2 * SECOND);
    session.changed('two');
    await saves.at(1).answer(stored());
    expect(session.current.saving).toEqual({ kind: 'unsaved' });
    await pass(2 * SECOND);
    expect(saves.at(2).sent).toEqual({ token: 'first', number: 3, diagram: 'two' });
  });

  it('gives up waiting for an answer after a minute', async () => {
    const { session, limits } = setUp();
    session.changed('one');
    await pass(2 * SECOND);
    await pass(MINUTE - 1);
    expect(limits[0]?.aborted).toBe(false);
    await pass(1);
    expect(limits[0]?.aborted).toBe(true);
  });

  it('for what is in the drawing keeps it, says why, and waits for the next change', async () => {
    const { session, saves } = setUp();
    session.changed('bad');
    await pass(2 * SECOND);
    await saves.at(0).refuse(refusal(400, 'invalid_input'));
    expect(session.current.saving).toEqual({ kind: 'refused', reason: 'why invalid_input' });
    expect(session.newest).toBe('bad');
    expect(session.hasUnsaved).toBe(true);
    await pass(25 * SECOND);
    expect(saves.calls).toHaveLength(1);
    session.changed('good');
    await pass(2 * SECOND - 1);
    expect(saves.calls).toHaveLength(1);
    await pass(1);
    expect(saves.at(1).sent).toMatchObject({ number: 2, diagram: 'good' });
  });

  it('because an older one came later goes out again above its number', async () => {
    const { session, saves } = setUp();
    session.changed('one');
    await pass(2 * SECOND);
    await saves.at(0).refuse(refusal(409, 'save_outdated', { last_number: 7 }));
    expect(session.hasUnsaved).toBe(true);
    expect(saves.at(1).sent).toMatchObject({ number: 8, diagram: 'one' });
  });

  it('because the person is signed out waits for them, and goes on with Save', async () => {
    const { session, saves } = setUp();
    session.changed('one');
    await pass(2 * SECOND);
    await saves.at(0).refuse(refusal(401, 'unauthenticated'));
    expect(session.current.saving).toEqual({ kind: 'signed_out' });
    await pass(20 * SECOND);
    expect(saves.calls).toHaveLength(1);
    void session.saveNow();
    await pass(0);
    expect(saves.calls).toHaveLength(2);
  });
});

describe('Done', () => {
  it('lets go only after the last save is answered', async () => {
    const { session, saves, releases, listener } = setUp();
    session.changed('one');
    const done = session.finish();
    await pass(0);
    expect(session.current.phase).toEqual({ kind: 'finishing' });
    expect(releases.calls).toHaveLength(0);
    await saves.at(0).answer(stored());
    expect(releases.at(0).sent).toBe('first');
    // The screen that opens next must not find the board held by its own person.
    expect(listener.onEnded).not.toHaveBeenCalled();
    await releases.at(0).answer({});
    expect(await done).toBe(true);
    expect(listener.onEnded).toHaveBeenCalledOnce();
    expect(session.current.phase).toEqual({ kind: 'ended' });
  });

  it('stores also what comes in while it saves', async () => {
    const { session, saves, releases } = setUp();
    session.changed('one');
    void session.finish();
    await pass(0);
    session.changed('two');
    await saves.at(0).answer(stored());
    expect(releases.calls).toHaveLength(0);
    expect(saves.at(1).sent.diagram).toBe('two');
    await saves.at(1).answer(stored());
    expect(releases.calls).toHaveLength(1);
  });

  it('leaves the person drawing when the save fails', async () => {
    const { session, saves, releases } = setUp();
    session.changed('one');
    const done = session.finish();
    await pass(0);
    await saves.at(0).refuse(offline());
    expect(await done).toBe(false);
    expect(session.current.phase).toEqual({ kind: 'drawing' });
    expect(session.hasUnsaved).toBe(true);
    expect(releases.calls).toHaveLength(0);
  });

  it('succeeds also when nobody hears the release', async () => {
    const { session, releases } = setUp();
    const done = session.finish();
    await pass(0);
    await releases.at(0).refuse(offline());
    expect(await done).toBe(true);
  });
});

describe('a screen that goes away', () => {
  it('stores what is left, lets go, and leaves no copy', async () => {
    const { session, saves, releases } = setUp();
    session.changed('one');
    const left = session.leave();
    await pass(0);
    await saves.at(0).answer(stored());
    await releases.at(0).answer({});
    expect(await left).toBeNull();
  });

  it('gives the drawing back when it cannot be stored, and holds the board no longer', async () => {
    const { session, saves, releases, renewals } = setUp();
    session.changed('one');
    const left = session.leave();
    await pass(0);
    await saves.at(0).refuse(offline());
    expect(releases.at(0).sent).toBe('first');
    await releases.at(0).refuse(offline());
    expect(await left).toBe('one');
    await pass(10 * MINUTE);
    expect([saves.calls.length, renewals.calls.length]).toEqual([1, 0]);
  });

  it('gives the drawing back when the board was taken over', async () => {
    const { session, saves, releases } = setUp();
    session.changed('one');
    await pass(2 * SECOND);
    await saves.at(0).refuse(refusal(409, 'taken_over', BY_ANNA));
    expect(await session.leave()).toBe('one');
    expect(releases.calls).toHaveLength(0);
  });
});

describe('a session nobody draws in', () => {
  it('ends after half an hour', async () => {
    const { session, releases } = setUp();
    await pass(30 * MINUTE - 1);
    expect(releases.calls).toHaveLength(0);
    await pass(1);
    expect(releases.calls).toHaveLength(1);
    expect(session.current.phase).toEqual({ kind: 'ended' });
  });

  it('stores first the words the editor still holds', async () => {
    const { session, saves, releases, listener } = setUp();
    listener.onIdle.mockImplementation(() => Promise.resolve(session.changed('last words')));
    await pass(30 * MINUTE);
    expect(saves.at(0).sent.diagram).toBe('last words');
    expect(releases.calls).toHaveLength(0);
    await saves.at(0).answer(stored());
    expect(releases.calls).toHaveLength(1);
  });

  it('stays while the server cannot be reached', async () => {
    const { session, saves, releases } = setUp();
    session.changed('mine');
    for (let minute = 0; minute < 40; minute++) {
      await pass(MINUTE);
      for (const save of saves.calls) await save.refuse(offline());
    }
    expect(releases.calls).toHaveLength(0);
    expect(session.current.phase).toEqual({ kind: 'drawing' });
    expect(session.newest).toBe('mine');
  });

  it('lets go of the board when what it drew was refused, and keeps the drawing', async () => {
    const { session, saves, releases } = setUp();
    session.changed('bad');
    await pass(2 * SECOND);
    await saves.at(0).refuse(refusal(400, 'invalid_input'));
    await pass(30 * MINUTE);
    await saves.at(1).refuse(refusal(400, 'invalid_input'));
    expect(releases.calls).toHaveLength(1);
    expect(session.current.phase).toEqual({ kind: 'lost', loss: { kind: 'forgotten' } });
    expect(session.hasUnsaved).toBe(true);
    expect(session.newest).toBe('bad');
  });

  it('renews its lock every half minute', async () => {
    const { renewals } = setUp();
    await pass(30 * SECOND);
    expect(renewals.calls.map((c) => c.sent)).toEqual(['first']);
    await renewals.at(0).answer({ pictures: [] });
    await pass(30 * SECOND);
    expect(renewals.calls).toHaveLength(2);
  });
});

describe('a session that is lost', () => {
  it('to someone who took over keeps the drawing and asks for nothing more', async () => {
    const { session, saves, takes, renewals } = setUp();
    session.changed('mine');
    await pass(2 * SECOND);
    await saves.at(0).refuse(refusal(409, 'taken_over', BY_ANNA));
    expect(session.current.phase).toEqual({ kind: 'lost', loss: { kind: 'taken_over', by: BY_ANNA } });
    expect(session.newest).toBe('mine');
    expect(session.hasUnsaved).toBe(true);
    await pass(10 * MINUTE);
    expect([saves.calls.length, takes.calls.length, renewals.calls.length]).toEqual([1, 0, 0]);
  });

  it('is told by a renewal too', async () => {
    const { session, renewals } = setUp();
    await pass(30 * SECOND);
    await renewals.at(0).refuse(refusal(409, 'taken_over', BY_ANNA));
    expect(session.current.phase).toMatchObject({ kind: 'lost', loss: { kind: 'taken_over' } });
  });

  it('because someone else signed in never takes the board for them', async () => {
    const { session, saves, takes } = setUp();
    session.changed('mine');
    await pass(2 * SECOND);
    await saves.at(0).refuse(refusal(409, 'person_changed'));
    expect(session.current.phase).toEqual({ kind: 'lost', loss: { kind: 'other_person' } });
    await pass(10 * MINUTE);
    expect(takes.calls).toHaveLength(0);
  });

  it('with the right to edit says so', async () => {
    for (const status of [403, 404]) {
      const { session, saves } = setUp();
      session.changed('mine');
      await pass(2 * SECOND);
      await saves.at(0).refuse(refusal(status, 'x'));
      expect(session.current.phase).toEqual({ kind: 'lost', loss: { kind: 'no_right' } });
    }
  });
});

describe('a lock that ran out', () => {
  const lapse = async (start: Partial<TakenBoard> = {}) => {
    const all = setUp(start);
    all.session.changed('mine');
    await pass(2 * SECOND);
    await all.saves.at(0).refuse(refusal(409, 'lock_expired'));
    return all;
  };

  it('is taken again, and the drawing saved, when nobody changed the board', async () => {
    const { session, saves, takes } = await lapse({ saved_at: NOW });
    // The sweep made a version of the session that ended, which is no change of the drawing.
    await takes.at(0).answer(taken({ token: 'second', saved_at: NOW, version: 2 }));
    expect(session.current.phase).toEqual({ kind: 'drawing' });
    expect(saves.at(1).sent).toEqual({ token: 'second', number: 1, diagram: 'mine' });
  });

  it('asks before the drawing goes over what someone saved meanwhile', async () => {
    const { session, saves, takes } = await lapse({ saved_at: NOW });
    const theirs = taken({ token: 'second', saved_at: 'later', diagram: 'theirs' });
    await takes.at(0).answer(theirs);
    expect(session.current.phase).toEqual({ kind: 'choosing', saved: theirs });
    await pass(20 * SECOND);
    expect(await session.saveNow()).toBe(false);
    expect(await session.finish()).toBe(false);
    expect(saves.calls).toHaveLength(1);
    session.keepMine();
    await pass(0);
    expect(saves.at(1).sent).toEqual({ token: 'second', number: 1, diagram: 'mine' });
  });

  /** A renewal hears that the lock ran out while a save is on its way, and someone changed the board. */
  const chooseDuringSave = async () => {
    const all = setUp({ saved_at: NOW });
    await pass(28 * SECOND);
    all.session.changed('mine');
    await pass(2 * SECOND);
    expect(all.saves.calls).toHaveLength(1);
    await all.renewals.at(0).refuse(refusal(409, 'lock_expired'));
    await all.takes.at(0).answer(taken({ token: 'second', saved_at: 'later', diagram: 'theirs' }));
    expect(all.session.current).toMatchObject({ phase: { kind: 'choosing' }, saving: { kind: 'unsaved' } });
    return all;
  };

  it('keeps the save on its way from going over theirs while the person chooses', async () => {
    for (const error of [refusal(409, 'taken_over', BY_ANNA), refusal(409, 'lock_expired'), offline()]) {
      const { session, saves, listener } = await chooseDuringSave();
      await saves.at(0).refuse(error);
      await pass(40 * SECOND);
      expect(saves.calls).toHaveLength(1);
      expect(session.current.phase).toMatchObject({ kind: 'choosing' });
      session.showSaved();
      await pass(40 * SECOND);
      expect(saves.calls).toHaveLength(1);
      expect(listener.onReplaced).toHaveBeenCalledWith('theirs');
    }
  });

  it('sends the drawing once the person keeps it, also when the earlier save still waits', async () => {
    const { session, saves } = await chooseDuringSave();
    session.keepMine();
    await saves.at(0).refuse(offline());
    expect(saves.at(1).sent).toEqual({ token: 'second', number: 1, diagram: 'mine' });
    await saves.at(1).answer(stored('mine'));
    await pass(20 * SECOND);
    expect(saves.calls).toHaveLength(2);
    expect(session.base.savedAt).toBe('mine');
  });

  it('does not count the answer to the lock before it as the last save', async () => {
    const { session, saves } = await chooseDuringSave();
    await saves.at(0).answer(stored('before theirs'));
    session.showSaved();
    expect(session.base.savedAt).toBe('later');
  });

  it('leaves the drawing on the save it was made on until the person chooses', async () => {
    const { session, releases } = await chooseDuringSave();
    expect(session.base).toEqual({ savedAt: NOW, version: 1 });
    expect(session.close()).toBe('mine');
    session.keepMine();
    expect(session.base.savedAt).toBe('later');
    expect(releases.calls).toHaveLength(0);
  });

  it('is let go when nobody chooses for half an hour', async () => {
    const { session, releases } = await chooseDuringSave();
    await pass(30 * MINUTE - 1);
    expect(session.current.phase).toMatchObject({ kind: 'choosing' });
    await pass(1);
    expect(session.current.phase).toEqual({ kind: 'lost', loss: { kind: 'forgotten' } });
    expect(releases.at(0).sent).toBe('second');
    expect(session.newest).toBe('mine');
    expect(session.base.savedAt).toBe(NOW);
  });

  it('holds up no save when taking it again gets no answer', async () => {
    const { limits, saves, takes, session } = await lapse({ saved_at: NOW });
    await pass(MINUTE);
    expect(limits.at(-1)?.aborted).toBe(true);
    await takes.at(0).refuse(new DOMException('aborted', 'AbortError'));
    expect(session.current.saving).toEqual({ kind: 'no_connection' });
    await pass(2 * SECOND);
    expect(saves.calls).toHaveLength(2);
  });

  it('asks also when a board that was never saved got another version', async () => {
    const { session, takes } = await lapse();
    await takes.at(0).answer(taken({ token: 'second', version: 2, diagram: 'restored' }));
    expect(session.current.phase).toMatchObject({ kind: 'choosing' });
  });

  it('goes on from what was saved when the person chooses that', async () => {
    const { session, saves, takes, listener } = await lapse({ saved_at: NOW });
    await takes.at(0).answer(taken({ token: 'second', saved_at: 'later', diagram: 'theirs' }));
    session.showSaved();
    expect(listener.onReplaced).toHaveBeenCalledWith('theirs');
    expect(session.hasUnsaved).toBe(false);
    expect(session.newest).toBe('theirs');
    session.changed('next');
    await pass(2 * SECOND);
    expect(saves.at(1).sent).toEqual({ token: 'second', number: 1, diagram: 'next' });
  });

  it('shows what was saved without asking when nothing here is unsaved', async () => {
    const { session, renewals, takes, listener } = setUp({ saved_at: NOW });
    await pass(30 * SECOND);
    await renewals.at(0).refuse(refusal(409, 'lock_expired'));
    await takes.at(0).answer(taken({ token: 'second', saved_at: 'later', diagram: 'theirs' }));
    expect(listener.onReplaced).toHaveBeenCalledWith('theirs');
    expect(session.current.phase).toEqual({ kind: 'drawing' });
  });

  it('that cannot be taken again now does not stop later drawings from being saved', async () => {
    const { session, saves, renewals, takes } = setUp({ saved_at: NOW });
    await pass(30 * SECOND);
    await renewals.at(0).refuse(refusal(409, 'lock_expired'));
    await takes.at(0).refuse(offline());
    expect(session.current.saving).toEqual({ kind: 'no_connection' });
    session.changed('mine');
    await pass(2 * SECOND);
    await saves.at(0).refuse(refusal(409, 'lock_expired'));
    await takes.at(1).answer(taken({ token: 'second', saved_at: NOW }));
    expect(saves.at(1).sent).toEqual({ token: 'second', number: 1, diagram: 'mine' });
  });

  it('says saved again once it is taken back with nothing to store', async () => {
    const { session, renewals, takes } = setUp({ saved_at: NOW });
    await pass(30 * SECOND);
    await renewals.at(0).refuse(refusal(409, 'lock_expired'));
    await takes.at(0).refuse(offline());
    await pass(30 * SECOND);
    await renewals.at(1).refuse(refusal(409, 'lock_expired'));
    await takes.at(1).answer(taken({ token: 'second', saved_at: NOW }));
    expect(session.current.saving).toEqual({ kind: 'saved' });
  });

  it('is not taken from someone who has it now', async () => {
    const { session, takes } = await lapse();
    await takes.at(0).refuse(refusal(409, 'whiteboard_in_use', BY_ANNA));
    expect(session.current.phase).toEqual({ kind: 'lost', loss: { kind: 'taken_over', by: BY_ANNA } });
    expect(session.newest).toBe('mine');
  });

  it('is taken again once, also when a save and a renewal both hear of it', async () => {
    const { session, saves, renewals, takes } = setUp({ saved_at: NOW });
    await pass(29 * SECOND);
    session.changed('mine');
    void session.saveNow();
    await pass(SECOND);
    await renewals.at(0).refuse(refusal(409, 'lock_expired'));
    await takes.at(0).answer(taken({ token: 'second', saved_at: NOW }));
    // The answer to the old lock comes last, and names this person as the holder of the new one.
    await saves.at(0).refuse(refusal(409, 'taken_over', BY_ANNA));
    expect(session.current.phase).toEqual({ kind: 'drawing' });
    expect(takes.calls).toHaveLength(1);
    expect(saves.at(1).sent).toEqual({ token: 'second', number: 1, diagram: 'mine' });
  });

  it('lets Done go on after it is taken again', async () => {
    const { session, saves, takes, releases } = setUp({ saved_at: NOW });
    session.changed('mine');
    const done = session.finish();
    await pass(0);
    await saves.at(0).refuse(refusal(409, 'lock_expired'));
    await takes.at(0).answer(taken({ token: 'second', saved_at: NOW }));
    await saves.at(1).answer(stored());
    await releases.at(0).answer({});
    expect(await done).toBe(true);
    expect(releases.at(0).sent).toBe('second');
  });
});

describe('a tab that closes', () => {
  it('lets go of the board when all is stored', () => {
    const { session, lastReleases, lastSaves } = setUp();
    expect(session.close()).toBeNull();
    expect([lastReleases, lastSaves]).toEqual([['first'], []]);
  });

  it('sends what is not stored, keeps the lock, and gives the drawing for a copy', async () => {
    const { session, lastReleases, lastSaves } = setUp();
    session.changed('one');
    await pass(2 * SECOND);
    expect(session.close()).toBe('one');
    // The browser may stop the save that was on its way, so this one has a number of its own.
    expect(lastSaves).toEqual([{ token: 'first', number: 2, diagram: 'one' }]);
    expect(lastReleases).toEqual([]);
  });

  it('gives the copy also when the drawing is too large to send', () => {
    const { session, lastSaves } = setUp();
    const large = '"'.repeat(31_000);
    session.changed(large);
    expect(session.close()).toBe(large);
    expect(lastSaves).toEqual([]);
  });
});
