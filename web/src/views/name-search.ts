// SPDX-License-Identifier: Apache-2.0
// The search for a person's name before they are anonymised (spec 114, D12, SEC-919):
// anonymising cannot reach names people typed, so the dialog offers to look for them first.

/** Where to look: all content, or only comments. */
export type NameSearchPlace = 'content' | 'comment';

/**
 * The address of a search for a name as one phrase, or null when nothing of the name is left to
 * search for. Quotes in the name are left out: the search language would read one as the end of
 * the phrase.
 */
export function nameSearchHref(name: string, place: NameSearchPlace): string | null {
  const words = name.replaceAll('"', ' ').split(/\s+/).filter(Boolean).join(' ');
  if (words === '') return null;
  const query = new URLSearchParams({ q: `"${words}"` });
  if (place === 'comment') query.set('kind', 'comment');
  return `/search?${query.toString()}`;
}
