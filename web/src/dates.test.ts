// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { dayOfMoment, momentOfDay } from './dates';

// Local moments, so the tests hold in every time zone they run in.
const START = new Date(2026, 10, 5, 0, 0, 0, 0).toISOString();
const END = new Date(2026, 10, 5, 23, 59, 59, 999).toISOString();

describe('a day of a date field as a moment', () => {
  it('starts at midnight and ends just before the next one', () => {
    expect(momentOfDay('2026-11-05', 'start')).toBe(START);
    expect(momentOfDay('2026-11-05', 'end')).toBe(END);
  });
  it('gives nothing for what is no day', () => {
    expect(momentOfDay('', 'start')).toBeUndefined();
    expect(momentOfDay('soon', 'end')).toBeUndefined();
  });
  it('comes back as the same day', () => {
    expect(dayOfMoment(START)).toBe('2026-11-05');
    expect(dayOfMoment(END)).toBe('2026-11-05');
    expect(dayOfMoment('')).toBe('');
    expect(dayOfMoment('soon')).toBe('');
  });
});
