// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { forgetCopy } from './kept-copy';

describe('the copy the browser keeps of a text', () => {
  const stored = new Map<string, string>();
  beforeEach(() => {
    stored.clear();
    vi.stubGlobal('localStorage', {
      getItem: (key: string) => stored.get(key) ?? null,
      removeItem: (key: string) => stored.delete(key),
    });
  });
  afterEach(() => vi.unstubAllGlobals());

  it('stays when a newer text took its place before the answer came', () => {
    stored.set('page', 'newer');
    forgetCopy('page', 'older');
    expect(stored.get('page')).toBe('newer');
  });
  it('goes once the server has that very text', () => {
    stored.set('page', 'this');
    forgetCopy('page', 'this');
    expect(stored.has('page')).toBe(false);
  });
});
