// SPDX-License-Identifier: Apache-2.0
// The calls of a drawing session (spec 128, section 12). A renewal is the screen's own doing, so it
// does not keep a login alive; a save is the person's.
//
// A screen that was left still sends its last drawing, so a tab sends the calls about one board in
// turn, also those of two screens. None of them ever goes out for the next person who signs in.
import { api, ApiError } from '../../api';
import { requestPerson } from '../../request-person';
import { saveQueueOf } from '../../save-queue';
import type { BoardServer, TakenBoard } from './session';

const lockPath = (id: string) => `/whiteboards/${id}/lock`;

/** What the server says to the same request, so that a session ends the same way. */
const otherPerson = () =>
  new ApiError(409, 'person_changed', 'Someone else signed in on this browser. Nothing was sent.');

/** Makes a call only while the tab is still this person's. It goes out before this returns. */
async function asPerson<Answer>(person: string, call: () => Promise<Answer>): Promise<Answer> {
  if (requestPerson() !== person) throw otherPerson();
  try {
    return await call();
  } catch (error) {
    // The queue refuses in its own words what waited until someone else signed in.
    throw requestPerson() === person ? error : otherPerson();
  }
}

const inTurn = <Answer>(person: string, id: string, call: () => Promise<Answer>) =>
  asPerson(person, () => saveQueueOf(person, id).run(call));

/** Takes the board from whoever holds it. Only a person asks for this, never the screen itself. */
export const takeOverBoard = (person: string, id: string) =>
  inTurn(person, id, () => api.post<TakenBoard>(lockPath(id), { takeover: true }));

export function boardServer(person: string, id: string): BoardServer {
  const lock = lockPath(id);
  const working = `/whiteboards/${id}/working`;
  /** The tab is closing: nobody is left to hear that it failed, and the copy in the browser stays. */
  const unheard = (call: () => Promise<unknown>) => void asPerson(person, call).catch(() => undefined);
  return {
    take: (signal) => inTurn(person, id, () => api.post(lock, undefined, { signal })),
    // Not in turn: the lock must not run out behind a save that takes long.
    renew: (token) => asPerson(person, () => api.put(lock, { token }, { background: true })),
    save: (save, signal) => inTurn(person, id, () => api.put(working, save, { signal })),
    release: (token) => inTurn(person, id, () => api.del(lock, { token })),
    saveAsLastWords: (save) => unheard(() => api.put(working, save, { keepalive: true })),
    releaseAsLastWords: (token) => unheard(() => api.del(lock, { token }, { keepalive: true })),
  };
}
