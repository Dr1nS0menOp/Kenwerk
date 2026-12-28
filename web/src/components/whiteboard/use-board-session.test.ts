// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { NOTHING_SHOWN, showInstead } from './use-board-session';

describe('a drawing that takes the place of the one on the screen', () => {
  it('is loaded also when it reads the same as the one the frame was given', () => {
    const first = showInstead(NOTHING_SHOWN, 'start');
    const again = showInstead(first, 'start');
    expect(again.drawing).toBe('start');
    expect(again.loads).not.toBe(first.loads);
  });
});
