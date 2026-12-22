// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { placeLabel, stepLines, stepNote, type LoggedStep } from './run-types';

describe('the note of a step', () => {
  it('says how many pages a find step found', () => {
    expect(stepNote('3 found')).toEqual({ key: 'found', count: 3 });
    expect(stepNote('0 found')).toEqual({ key: 'found', count: 0 });
  });
  it('names a reason that has words of its own', () => {
    expect(stepNote('conditions_not_met')).toEqual({ key: 'conditions_not_met' });
    expect(stepNote('limit_of_actions')).toEqual({ key: 'limit_of_actions' });
  });
  it('has words for a step that wrote no value and for a message with no reader', () => {
    expect(stepNote('value_not_available')).toEqual({ key: 'value_not_available' });
    expect(stepNote('nobody_may_hear')).toEqual({ key: 'nobody_may_hear' });
  });
  it('leaves out a code it has no words for, so an error code never shows as it is', () => {
    expect(stepNote('internal_error_42')).toBeNull();
    expect(stepNote('3 found, then more')).toBeNull();
    expect(stepNote('')).toBeNull();
    expect(stepNote(undefined)).toBeNull();
  });
});

describe('the lines of the steps of a run', () => {
  const told = (place: string, state: string, count: number, pages: number): LoggedStep => ({
    index: Number(place.split('.')[0]),
    place,
    action: 'archive',
    state,
    count,
    pages,
  });

  it('counts people from 1 and the steps inside a step as 4.2', () => {
    expect(placeLabel('0')).toBe('1');
    expect(placeLabel('3.1')).toBe('4.2');
    expect(placeLabel('11')).toBe('12');
  });

  it('offers every page of a place once, on its first line, summed over its lines', () => {
    const lines = stepLines([
      told('1', 'done', 998, 998),
      told('1', 'skipped', 2, 2),
      told('2', 'done', 1, 0),
    ]);
    expect(lines.map((line) => line.label)).toEqual(['2', '2', '3']);
    expect(lines.map((line) => line.showPages)).toEqual([1000, 0, 0]);
  });

  it('offers nothing for a step that was told without counts, and numbers it by its index', () => {
    const lines = stepLines([{ index: 4, action: 'archive', state: 'done', page_title: 'A page' }]);
    expect(lines).toHaveLength(1);
    expect(lines[0]?.label).toBe('5');
    expect(lines[0]?.showPages).toBe(0);
  });
});
