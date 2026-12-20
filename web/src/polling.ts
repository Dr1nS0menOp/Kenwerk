// SPDX-License-Identifier: Apache-2.0

const SPREAD_SHARE = 0.1;

// Module state, on purpose: one draw for each base wait for the life of the tab. TanStack Query
// asks `refetchInterval` again on every render and restarts its timer whenever the answer
// differs, so a wait drawn anew each time would keep a poll from ever firing in a tab where the
// person moves faster than the beat (a page every 20 seconds, a bell every 30).
const waitsOfThisTab = new Map<number, number>();

/**
 * The wait of a timer, with a small random part so a thousand tabs opened at nine o'clock do not
 * stay in step (ARC-161). Pass it as a function to `refetchInterval`. The part is drawn once for
 * a tab and a base wait, so the same wait comes back on every render and the timer keeps its
 * rhythm.
 */
export function spreadPoll(waitMs: number): () => number {
  let spread = waitsOfThisTab.get(waitMs);
  if (spread === undefined) {
    spread = waitMs + Math.random() * waitMs * SPREAD_SHARE;
    waitsOfThisTab.set(waitMs, spread);
  }
  const wait = spread;
  return () => wait;
}
