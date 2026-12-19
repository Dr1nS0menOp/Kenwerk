// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { cn } from './cn';

describe('cn', () => {
  it('leaves out the classes a condition turned off', () => {
    const isOpen = false;
    expect(cn('cn-menu', isOpen && 'cn-menu-open', null, undefined, '')).toBe('cn-menu');
  });

  it('joins the classes in the order given, the caller last', () => {
    expect(cn('cn-button', 'cn-button-size-sm', 'ms-2')).toBe('cn-button cn-button-size-sm ms-2');
  });

  it('gives an empty name when nothing is left', () => {
    expect(cn(false, null)).toBe('');
  });
});
