// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dropCopy, forgetCopy, isSameText, keepCopy, keepReplaced, keptCopies } from './kept-copy';

describe('whether two copies hold the same words', () => {
  const typed =
    '{"title":"Plan","document":{"type":"doc","content":[{"type":"text","text":"one"},{"type":"text","text":"two"}]}}';

  it('does not depend on the order the database keeps the fields in', () => {
    const answered =
      '{"revision":"r1","title":"Plan","document":{"type":"doc","content":[{"text":"one","type":"text"},{"text":"two","type":"text"}]}}';
    expect(isSameText(answered, typed)).toBe(true);
  });
  it('does not depend on the empty attributes that only the editor writes', () => {
    const shown = (attrs: string) =>
      `{"title":"Plan","document":{"type":"doc","content":[{"type":"paragraph"${attrs}}]}}`;
    expect(isSameText(shown(''), shown(',"attrs":{"dir":null,"align":null}'))).toBe(true);
    expect(isSameText(shown(',"attrs":{"align":"end"}'), shown(',"attrs":{"dir":null,"align":"end"}'))).toBe(
      true,
    );
    expect(isSameText(shown(''), shown(',"attrs":{"dir":null,"align":"end"}'))).toBe(false);
  });
  it('depends on the order of the words', () => {
    const turned =
      '{"title":"Plan","document":{"type":"doc","content":[{"type":"text","text":"two"},{"type":"text","text":"one"}]}}';
    expect(isSameText(turned, typed)).toBe(false);
  });
});

describe('the copy the browser keeps of a text', () => {
  const stored = new Map<string, string>();
  const copy = (title: string, at = 'now') => JSON.stringify({ title, document: { type: 'doc' }, at });
  beforeEach(() => {
    stored.clear();
    vi.stubGlobal('localStorage', {
      get length() {
        return stored.size;
      },
      key: (at: number) => [...stored.keys()][at] ?? null,
      getItem: (key: string) => stored.get(key) ?? null,
      setItem: (key: string, value: string) => stored.set(key, value),
      removeItem: (key: string) => stored.delete(key),
    });
  });
  afterEach(() => vi.unstubAllGlobals());

  it('stays when a newer text took its place before the answer came', () => {
    stored.set('page', copy('newer'));
    forgetCopy('page', copy('older'));
    expect(stored.get('page')).toBe(copy('newer'));
  });
  it('goes once the server has that very text', () => {
    stored.set('page', copy('this'));
    forgetCopy('page', copy('this'));
    expect(stored.has('page')).toBe(false);
  });
  it('goes also when the same text was kept again later', () => {
    stored.set('page', copy('this', 'later'));
    forgetCopy('page', copy('this'));
    expect(stored.has('page')).toBe(false);
  });
  it('is replaced by the next one of the same editor', () => {
    keepCopy('page', copy('first'), null);
    keepCopy('page', copy('second'), copy('first'));
    expect(keptCopies('page')).toEqual([copy('second')]);
  });
  it('stays beside a text it was not made of, also once that text is saved', () => {
    stored.set('page', copy('from before'));
    keepCopy('page', copy('typed now'), null);
    expect(keptCopies('page')).toHaveLength(2);
    forgetCopy('page', copy('typed now'));
    expect(keptCopies('page')).toEqual([copy('from before')]);
  });
  it('goes when the person throws it away, and the text typed meanwhile stays', () => {
    stored.set('page', copy('from before'));
    keepCopy('page', copy('typed now'), null);
    dropCopy('page', copy('from before'));
    expect(keptCopies('page')).toEqual([copy('typed now')]);
  });
  it('stays when another text took its place while it was being saved', () => {
    keepCopy('page', copy('replaced'), null);
    keepReplaced('page', copy('replaced', 'later'));
    forgetCopy('page', copy('replaced'));
    expect(keptCopies('page')).toEqual([copy('replaced', 'later')]);
  });
  it('is not mixed up with the copy of another page', () => {
    stored.set('page-2', copy('this'));
    forgetCopy('page', copy('this'));
    expect(keptCopies('page')).toEqual([]);
    expect(stored.has('page-2')).toBe(true);
  });
  it('leaves what something else wrote there alone', () => {
    stored.set('page', 'not a copy');
    forgetCopy('page', copy('this'));
    expect(stored.get('page')).toBe('not a copy');
  });
});
