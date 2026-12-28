// SPDX-License-Identifier: Apache-2.0
import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest';
import { dropOldDrafts, forgetPersonalData } from '../../personal';
import { dropArrivedCopies, dropBoardCopy, keepBoardCopy, readBoardCopies } from './board-copy';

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

const BASE = { savedAt: '2026-12-28T10:00:00.123456Z', version: 3 };
const mine = (drawing = 'mine') => ({ drawing, base: BASE });
const drawings = () => readBoardCopies('anna', 'b1').map((copy) => copy.drawing);

describe('the copy of a drawing in this browser', () => {
  it('says so when the browser has no room for it', () => {
    vi.stubGlobal('localStorage', storeOf(200));
    expect(keepBoardCopy('anna', 'b1', 'one', mine('x'.repeat(200)))).toBe(false);
    expect(drawings()).toEqual([]);
  });

  it('is none where the browser allows no storage', () => {
    vi.stubGlobal('localStorage', undefined);
    expect(keepBoardCopy('anna', 'b1', 'one', mine())).toBe(false);
    expect(drawings()).toEqual([]);
  });

  it('is offered to the person who drew it and to nobody else', () => {
    expect(keepBoardCopy('anna', 'b1', 'one', mine(), 5)).toBe(true);
    expect(readBoardCopies('anna', 'b1')).toEqual([{ id: 'one', drawing: 'mine', base: BASE, saved: 5 }]);
    expect(readBoardCopies('bruno', 'b1')).toEqual([]);
    expect(readBoardCopies('anna', 'b2')).toEqual([]);
    expect(readBoardCopies('anna', 'b')).toEqual([]);
  });

  it('writes over that of the same screen and of no other', () => {
    keepBoardCopy('anna', 'b1', 'one', mine('not answered yet'), 1);
    keepBoardCopy('anna', 'b1', 'two', mine('first'), 2);
    keepBoardCopy('anna', 'b1', 'two', mine('second'), 3);
    expect(drawings()).toEqual(['second', 'not answered yet']);
    dropBoardCopy('anna', 'b1', 'two');
    expect(drawings()).toEqual(['not answered yet']);
  });

  it('survives logging out, and goes after a week', () => {
    keepBoardCopy('anna', 'b1', 'one', mine(), 0);
    forgetPersonalData();
    dropOldDrafts(6 * DAY_MS);
    expect(drawings()).toEqual(['mine']);
    dropOldDrafts(8 * DAY_MS);
    expect(drawings()).toEqual([]);
  });

  it('is no copy when something else wrote there', () => {
    keepBoardCopy('anna', 'b1', 'one', mine());
    const key = localStorage.key(0) ?? '';
    for (const other of [
      'not json',
      '7',
      '{"document":{}}',
      '{"drawing":3,"saved":1,"base":{"version":1}}',
      '{"drawing":"mine","saved":1}',
    ]) {
      localStorage.setItem(key, other);
      expect(drawings(), other).toEqual([]);
    }
  });

  it('goes when the board holds the same drawing, for then it did arrive', () => {
    keepBoardCopy('anna', 'b1', 'one', mine('arrived'), 1);
    keepBoardCopy('anna', 'b1', 'two', mine('lost'), 2);
    expect(dropArrivedCopies('anna', 'b1', 'arrived').map((copy) => copy.drawing)).toEqual(['lost']);
    expect(drawings()).toEqual(['lost']);
  });
});
