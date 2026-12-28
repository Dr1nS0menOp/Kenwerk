// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { forgetCopy } from './kept-copy';

describe('the copy the browser keeps of a text', () => {
  const stored = new Map<string, string>();
  const copy = (title: string, at = 'now') => JSON.stringify({ title, document: { type: 'doc' }, at });
  beforeEach(() => {
    stored.clear();
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => stored.get(key) ?? null,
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
});
