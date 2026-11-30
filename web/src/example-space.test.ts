// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { exampleActions } from './example-space';

const space = { id: '1', key: 'WELCOME', name: 'Welcome to Kenwerk' };

describe('the actions of the example space section', () => {
  it('offers only Remove while the space exists, because a second one would have no key', () => {
    expect(exampleActions({ space, people: 4 })).toEqual({ add: false, remove: true });
  });

  it('offers only Add when nothing of the example exists', () => {
    expect(exampleActions({ space: null, people: 0 })).toEqual({ add: true, remove: false });
  });

  it('offers both when only the example people are left, to add the space again or to clean up', () => {
    expect(exampleActions({ space: null, people: 4 })).toEqual({ add: true, remove: true });
  });
});
