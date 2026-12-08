// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { keptNote, limitState, rankRules, type UsedRule } from './usage-model';

const used = (change: Partial<UsedRule>): UsedRule => ({
  id: 'r',
  name: 'Rule',
  space_id: null,
  enabled: true,
  paused: false,
  owner_id: 'u',
  owner_name: 'Amy',
  runs: 1,
  steps: 1,
  peak_hour: 1,
  ...change,
});

describe('the most runs a rule had in one hour, against its limit (PLT-127)', () => {
  it('stands out before the rule pauses, from four fifths of the limit on', () => {
    expect(limitState(10, 60)).toBe('fine');
    expect(limitState(47, 60)).toBe('fine');
    expect(limitState(48, 60)).toBe('near');
    expect(limitState(59, 60)).toBe('near');
  });
  it('says the limit was reached at the limit and beyond it', () => {
    expect(limitState(60, 60)).toBe('reached');
    expect(limitState(75, 60)).toBe('reached');
  });
  it('has nothing to say without a limit', () => {
    expect(limitState(100, 0)).toBe('fine');
  });
});

describe('the ranking of the rules that did most', () => {
  const list = [
    used({ id: 'a', name: 'alpha', steps: 5, runs: 9, owner_name: 'Zed' }),
    used({ id: 'b', name: 'Beta', steps: 12, runs: 2, owner_name: 'amy' }),
    used({ id: 'c', name: 'gamma', steps: 5, runs: 30, owner_name: 'Bob', enabled: false }),
  ];
  const order = (key: string, ascending: boolean) => rankRules(list, key, ascending).map((r) => r.id);
  it('starts with the most steps, which is how the server gives it', () => {
    expect(order('steps', false)).toEqual(['b', 'a', 'c']);
  });
  it('sorts every column both ways, text by the language and numbers by size, ties by name', () => {
    expect(order('steps', true)).toEqual(['a', 'c', 'b']);
    expect(order('runs', false)).toEqual(['c', 'a', 'b']);
    expect(order('rule', true)).toEqual(['a', 'b', 'c']);
    expect(order('owner', true)).toEqual(['b', 'c', 'a']);
    expect(order('on', false)).toEqual(['a', 'b', 'c']);
  });
  it('leaves the list as it is for a column it does not know', () => {
    expect(order('nonsense', true)).toEqual(['a', 'b', 'c']);
  });
});

describe('a period that starts before the log does', () => {
  it('says from which day the figures are counted', () => {
    expect(keptNote('2026-11-01', '2026-11-08T10:00:00Z')).toBe('2026-11-08');
  });
  it('says nothing when the log reaches back as far as the period, or holds nothing yet', () => {
    expect(keptNote('2026-11-08', '2026-11-08T10:00:00Z')).toBeNull();
    expect(keptNote('2026-11-20', '2026-11-08T10:00:00Z')).toBeNull();
    expect(keptNote('2026-11-01', null)).toBeNull();
  });
});
