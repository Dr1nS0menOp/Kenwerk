// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { dayOfMoment, momentOfDay, scaleText } from './dates';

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

describe('a date on the scale of a plan', () => {
  const WEST = { language: 'en', timeZone: 'America/Los_Angeles', format: 'medium' };
  const FIRST = Date.UTC(2027, 0, 1);

  it('is as short as its unit, and keeps its day for a reader in the west', () => {
    expect(scaleText(FIRST, 'day', false, WEST)).toBe('Jan 1');
    expect(scaleText(FIRST, 'month', false, WEST)).toBe('Jan');
    expect(scaleText(FIRST, 'month', true, WEST)).toBe('Jan 2027');
    expect(scaleText(FIRST, 'year', false, WEST)).toBe('2027');
  });

  it('follows the choice for dates as 2027-01-01', () => {
    const iso = { ...WEST, format: 'iso' };
    expect(scaleText(FIRST, 'day', false, iso)).toBe('2027-01-01');
    expect(scaleText(FIRST, 'month', false, iso)).toBe('2027-01');
    expect(scaleText(FIRST, 'year', false, iso)).toBe('2027');
  });
});
