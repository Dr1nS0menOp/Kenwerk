// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { stepLines } from './switch-on';

describe('the steps a holder confirms after someone else changed the rule', () => {
  it('lists every step in order, the steps of a For each step after it, dangerous or not', () => {
    const lines = stepLines([
      { type: 'add_label' },
      { type: 'for_each', steps: [{ type: 'archive' }, { type: 'status' }] },
      { type: 'notify' },
    ]);
    expect(lines).toEqual([
      { place: '1', type: 'add_label' },
      { place: '2', type: 'for_each' },
      { place: '2.1', type: 'archive' },
      { place: '2.2', type: 'status' },
      { place: '3', type: 'notify' },
    ]);
  });

  it('lists nothing for a rule without steps', () => {
    expect(stepLines([])).toEqual([]);
  });
});
