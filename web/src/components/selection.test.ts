// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { stillShown } from './selection';

describe('the ticked rows of a list', () => {
  it('leave the selection when they are no longer shown', () => {
    expect(stillShown(['a', 'b', 'c'], ['c', 'a', 'd'])).toEqual(['a', 'c']);
    expect(stillShown(['a'], [])).toEqual([]);
  });
  it('are none while the list is being read', () => {
    expect(stillShown(['a'], undefined)).toEqual([]);
  });
});
