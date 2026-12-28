// SPDX-License-Identifier: Apache-2.0
// The copy the browser keeps of a text until the server has it.

/** The words of a copy, without the moment it was made: a tab that is put away makes the same one again. */
function wordsOf(copy: string): string {
  const { title, document } = JSON.parse(copy) as { title: unknown; document: unknown };
  return JSON.stringify([title, document]);
}

/**
 * Takes the copy away once the server answered for it. A copy of a newer text took its place when
 * more was typed meanwhile, and that one stays: its own save can still fail.
 */
export function forgetCopy(key: string, kept: string | null) {
  const stored = localStorage.getItem(key);
  if (stored === null || kept === null) return;
  if (stored === kept || wordsOf(stored) === wordsOf(kept)) localStorage.removeItem(key);
}
