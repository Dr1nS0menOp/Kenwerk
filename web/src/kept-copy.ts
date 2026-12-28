// SPDX-License-Identifier: Apache-2.0
// The copy the browser keeps of a text until the server has it.

/**
 * Takes the copy away once the server answered for it. A copy of a newer text took its place when
 * more was typed meanwhile, and that one stays: its own save can still fail.
 */
export function forgetCopy(key: string, kept: string | null) {
  if (localStorage.getItem(key) === kept) localStorage.removeItem(key);
}
