// SPDX-License-Identifier: Apache-2.0

/** How many colours an avatar or a space badge can have: the classes tint-0 and up. */
export const TINT_COUNT = 4;

/** The same text always gets the same colour. */
export function tintIndex(text: string): number {
  return Array.from(text).reduce((sum, c) => sum + (c.codePointAt(0) ?? 0), 0) % TINT_COUNT;
}

/**
 * The text with one lower-case letter added, so that it gets the colour tint. The browser tests
 * make people with names that differ in every run; the colour of their avatar depended on the
 * run, and a picture holds that colour. With this letter it does not, whatever the name is.
 */
export function withTint(text: string, tint: number): string {
  const letters = 'abcdefghijklmnopqrstuvwxyz';
  const letter = Array.from(letters).find((l) => tintIndex(text + l) === tint);
  if (letter === undefined) throw new Error(`no letter gives ${text} the colour ${tint}`);
  return text + letter;
}
