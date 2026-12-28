// SPDX-License-Identifier: Apache-2.0
// The calls of a drawing session (spec 128, section 12). A renewal is the screen's own doing, so it
// does not keep a login alive; a save is the person's.
import { api } from '../../api';
import type { BoardServer, TakenBoard } from './session';

const lockPath = (id: string) => `/whiteboards/${id}/lock`;

/** Takes the board from whoever holds it. Only a person asks for this, never the screen itself. */
export const takeOverBoard = (id: string) => api.post<TakenBoard>(lockPath(id), { takeover: true });

export function boardServer(id: string): BoardServer {
  const lock = lockPath(id);
  const working = `/whiteboards/${id}/working`;
  /** The tab is closing: nobody is left to hear that it failed, and the copy in the browser stays. */
  const unheard = (call: Promise<unknown>) => void call.catch(() => undefined);
  return {
    take: (signal) => api.post(lock, undefined, { signal }),
    renew: (token) => api.put(lock, { token }, { background: true }),
    save: (save, signal) => api.put(working, save, { signal }),
    release: (token) => api.del(lock, { token }),
    saveAsLastWords: (save) => unheard(api.put(working, save, { keepalive: true })),
    releaseAsLastWords: (token) => unheard(api.del(lock, { token }, { keepalive: true })),
  };
}
