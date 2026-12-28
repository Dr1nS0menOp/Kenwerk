// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dropOldDrafts, forgetPersonalData } from '../../personal';
import { dropBoardCopy, keepBoardCopy, readBoardCopy } from './board-copy';

const DAY_MS = 86_400_000;

/** A store as the browser has one, with room for `room` characters in one value. */
function storeOf(room = Infinity) {
  const values = new Map<string, string>();
  return {
    get length() {
      return values.size;
    },
    key: (at: number) => [...values.keys()][at] ?? null,
    getItem: (key: string) => values.get(key) ?? null,
    setItem: (key: string, value: string) => {
      if (value.length > room) throw new Error('QuotaExceededError');
      values.set(key, value);
    },
    removeItem: (key: string) => values.delete(key),
    clear: () => values.clear(),
  };
}

beforeEach(() => {
  vi.stubGlobal('localStorage', storeOf());
  vi.stubGlobal('sessionStorage', storeOf());
});
afterEach(() => vi.unstubAllGlobals());

describe('the copy of a drawing in this browser', () => {
  it('says so when the browser has no room for it', () => {
    vi.stubGlobal('localStorage', storeOf(100));
    expect(keepBoardCopy('anna', 'b1', 'x'.repeat(200))).toBe(false);
    expect(readBoardCopy('anna', 'b1')).toBeNull();
  });

  it('is offered to the person who drew it and to nobody else', () => {
    expect(keepBoardCopy('anna', 'b1', 'mine', 5)).toBe(true);
    expect(readBoardCopy('anna', 'b1')).toEqual({ drawing: 'mine', saved: 5 });
    expect(readBoardCopy('bruno', 'b1')).toBeNull();
    expect(readBoardCopy('anna', 'b2')).toBeNull();
  });

  it('survives logging out, and goes after a week', () => {
    keepBoardCopy('anna', 'b1', 'mine', 0);
    forgetPersonalData();
    dropOldDrafts(6 * DAY_MS);
    expect(readBoardCopy('anna', 'b1')?.drawing).toBe('mine');
    dropOldDrafts(8 * DAY_MS);
    expect(readBoardCopy('anna', 'b1')).toBeNull();
  });

  it('is no copy when something else wrote there', () => {
    keepBoardCopy('anna', 'b1', 'mine');
    const key = localStorage.key(0) ?? '';
    for (const other of ['not json', '7', '{"document":{}}', '{"drawing":3,"saved":1}']) {
      localStorage.setItem(key, other);
      expect(readBoardCopy('anna', 'b1')).toBeNull();
    }
  });

  it('goes when it is dropped', () => {
    keepBoardCopy('anna', 'b1', 'mine');
    dropBoardCopy('anna', 'b1');
    expect(readBoardCopy('anna', 'b1')).toBeNull();
  });
});
