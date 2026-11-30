// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { TINT_COUNT, tintIndex, withTint } from './tint';

describe('the colour of an avatar', () => {
  it('is the same for the same text and is one of the tints', () => {
    for (const name of ['Anna Visser', 'Bram de Vries', 'x', '']) {
      expect(tintIndex(name)).toBe(tintIndex(name));
      expect(tintIndex(name)).toBeGreaterThanOrEqual(0);
      expect(tintIndex(name)).toBeLessThan(TINT_COUNT);
    }
  });

  it('can be chosen by one letter, whatever the name is', () => {
    for (const name of ['settingsmgx1y30', 'keeper', 'Robin Vos', 'a', '']) {
      for (let tint = 0; tint < TINT_COUNT; tint++) {
        const named = withTint(name, tint);
        expect(named.startsWith(name)).toBe(true);
        expect(named).toHaveLength(name.length + 1);
        expect(tintIndex(named)).toBe(tint);
      }
    }
  });

  it('stays the same when a fixed text is added after the chosen name', () => {
    expect(tintIndex(withTint('settings1', 0) + ' Admin')).toBe(
      tintIndex(withTint('settings99999', 0) + ' Admin'),
    );
  });
});
