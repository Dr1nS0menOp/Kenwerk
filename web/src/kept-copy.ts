// SPDX-License-Identifier: Apache-2.0
// The copies the browser keeps of a text until the server has it. The text being typed has one, under
// the key of its page. One from before, which nobody answered for yet, is set aside under a key of its
// own, so typing on never takes its place.

/** Whether two copies hold the same words. The moment they were made differs when a tab is put away. */
export function isSameText(one: string, other: string): boolean {
  if (one === other) return true;
  try {
    return wordsOf(one) === wordsOf(other);
  } catch {
    // Something else wrote here, and that is no copy of this text.
    return false;
  }
}

const replacedPrefix = (key: string) => `${key}.replaced.`;

/**
 * Gives a document of the editor and one the server answers the same form: the server keeps the fields
 * in an order of its own, and no attribute that is empty.
 */
function inOneForm(name: string, value: unknown): unknown {
  if (value === null || typeof value !== 'object' || Array.isArray(value)) return value;
  const fields = Object.entries(value).filter(([, held]) => held !== null);
  if (name === 'attrs' && fields.length === 0) return undefined;
  return Object.fromEntries(fields.sort(([one], [other]) => (one < other ? -1 : 1)));
}

function wordsOf(copy: string): string {
  const { title, document } = JSON.parse(copy) as { title: unknown; document: unknown };
  return JSON.stringify([title, document], inOneForm);
}

function keysOf(key: string): string[] {
  return Array.from({ length: localStorage.length }, (_, at) => localStorage.key(at) ?? '').filter(
    (name) => name === key || name.startsWith(`${key}.`),
  );
}

function removeWhere(key: string, isMeant: (stored: string, name: string) => boolean): void {
  keysOf(key)
    .filter((name) => isMeant(localStorage.getItem(name) ?? '', name))
    .forEach((name) => localStorage.removeItem(name));
}

/** Every copy kept of a page's text. */
export function keptCopies(key: string): string[] {
  return [...new Set(keysOf(key).map((name) => localStorage.getItem(name) ?? ''))];
}

/**
 * Keeps the text being typed. It takes the place of the copy this editor made before, `own`; any other
 * text that is there is set aside. Throws when the browser has no room.
 */
export function keepCopy(key: string, copy: string, own: string | null): void {
  const stored = localStorage.getItem(key);
  if (stored !== null && stored !== own && !isSameText(stored, copy))
    localStorage.setItem(`${key}.${Date.now()}`, stored);
  localStorage.setItem(key, copy);
}

/** Keeps a text that another one takes the place of. Throws when the browser has no room. */
export function keepReplaced(key: string, copy: string): void {
  localStorage.setItem(`${replacedPrefix(key)}${Date.now()}`, copy);
}

/**
 * Takes the copy away once the server answered for it. A copy of a newer text took its place when
 * more was typed meanwhile, and that one stays: its own save can still fail. A replaced text stays as
 * well: the text that took its place is saved over it next.
 */
export function forgetCopy(key: string, kept: string | null): void {
  if (kept === null) return;
  removeWhere(key, (stored, name) => !name.startsWith(replacedPrefix(key)) && isSameText(stored, kept));
}

/** Takes away the one copy that the person threw away or put back. */
export function dropCopy(key: string, copy: string): void {
  removeWhere(key, (stored) => stored === copy);
}
