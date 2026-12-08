// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { stepNote } from './run-types';

describe('the note of a step', () => {
  it('says how many pages a find step found', () => {
    expect(stepNote('3 found')).toEqual({ key: 'found', count: 3 });
    expect(stepNote('0 found')).toEqual({ key: 'found', count: 0 });
  });
  it('names a reason that has words of its own', () => {
    expect(stepNote('conditions_not_met')).toEqual({ key: 'conditions_not_met' });
    expect(stepNote('limit_of_actions')).toEqual({ key: 'limit_of_actions' });
  });
  it('leaves out a code it has no words for, so an error code never shows as it is', () => {
    expect(stepNote('internal_error_42')).toBeNull();
    expect(stepNote('3 found, then more')).toBeNull();
    expect(stepNote('')).toBeNull();
    expect(stepNote(undefined)).toBeNull();
  });
});
