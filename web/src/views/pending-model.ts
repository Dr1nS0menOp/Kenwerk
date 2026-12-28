// SPDX-License-Identifier: Apache-2.0
// What the approval page makes of a request to decide on proposals, and of a run that was refused
// (spec 105, D122).

/** The route of a request to decide on the proposals of a page. */
export const DECIDES_PROPOSALS = 'POST /api/v1/pages/{id}/proposals/decisions';

/** What a request to decide would do, as its body calls it, with the number of proposals. */
export type DecisionCount = ['accept' | 'reject' | 'withdraw', number];

/**
 * How many proposals a request accepts and rejects, and withdraws when it does. Null for a body that
 * does not say so in lists: the page then shows it as it was sent.
 */
export function decisionCounts(body: unknown): DecisionCount[] | null {
  if (!body || typeof body !== 'object') return null;
  const lists = body as Record<string, unknown>;
  const counts: DecisionCount[] = [];
  for (const name of ['accept', 'reject', 'withdraw'] as const) {
    const list = lists[name] ?? [];
    if (!Array.isArray(list)) return null;
    const count = new Set(list).size;
    if (count > 0 || name !== 'withdraw') counts.push([name, count]);
  }
  return counts;
}

/** Why Kenwerk refused an approved request, in its own words; null when the answer does not say. */
export function refusalOf(result: unknown): string | null {
  const error = (result as { error?: { message?: unknown } } | null)?.error;
  return typeof error?.message === 'string' && error.message !== '' ? error.message : null;
}
