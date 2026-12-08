// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import {
  canRedo,
  canUndo,
  endField,
  HISTORY_LIMIT,
  record,
  redo,
  startTimeline,
  undo,
  type Timeline,
} from './draft-history';

/** A timeline that went through the numbers 1 to n, one change each. */
function counted(n: number): Timeline<number> {
  let line = startTimeline(0);
  for (let i = 1; i <= n; i++) line = record(line, i);
  return line;
}

describe('a history with nothing in it', () => {
  it('cannot be undone or redone, and returns the same timeline', () => {
    const line = startTimeline('a');
    expect(canUndo(line)).toBe(false);
    expect(canRedo(line)).toBe(false);
    expect(undo(line)).toBe(line);
    expect(redo(line)).toBe(line);
  });
});

describe('recording changes', () => {
  it('keeps the older states and makes the new one present', () => {
    const line = counted(3);
    expect(line.present).toBe(3);
    expect(line.past).toEqual([0, 1, 2]);
    expect(canUndo(line)).toBe(true);
  });

  it('records nothing for the state that is already present', () => {
    const line = counted(2);
    expect(record(line, 2)).toBe(line);
  });

  it('keeps the newest 100 changes and drops the oldest', () => {
    const line = counted(HISTORY_LIMIT + 5);
    expect(line.past).toHaveLength(HISTORY_LIMIT);
    expect(line.past[0]).toBe(5);
    expect(line.present).toBe(HISTORY_LIMIT + 5);
    let back = line;
    while (canUndo(back)) back = undo(back);
    expect(back.present).toBe(5);
  });

  it('keeps exactly 100 when the limit is reached and no more', () => {
    expect(counted(HISTORY_LIMIT).past).toHaveLength(HISTORY_LIMIT);
    expect(counted(HISTORY_LIMIT).past[0]).toBe(0);
  });

  it('keeps 100 changes, as the spec says, whatever the constant is called', () => {
    const line = counted(105);
    expect(line.past).toHaveLength(100);
    expect(line.past[0]).toBe(5);
  });

  it('ends what could still be redone', () => {
    const back = undo(counted(3));
    expect(canRedo(back)).toBe(true);
    const changed = record(back, 9);
    expect(canRedo(changed)).toBe(false);
    expect(changed.past).toEqual([0, 1, 2]);
  });
});

describe('Undo and Redo', () => {
  it('takes one change back and then repeats it', () => {
    const line = counted(3);
    const back = undo(line);
    expect(back.present).toBe(2);
    expect(back.future).toEqual([3]);
    const again = redo(back);
    expect(again.present).toBe(3);
    expect(again.past).toEqual([0, 1, 2]);
    expect(canRedo(again)).toBe(false);
  });

  it('goes back through every change in order and forward again', () => {
    let line = counted(4);
    const seen: number[] = [];
    while (canUndo(line)) {
      line = undo(line);
      seen.push(line.present);
    }
    expect(seen).toEqual([3, 2, 1, 0]);
    seen.length = 0;
    while (canRedo(line)) {
      line = redo(line);
      seen.push(line.present);
    }
    expect(seen).toEqual([1, 2, 3, 4]);
  });

  it('does not lose the present state past the limit when it is redone', () => {
    let line = counted(HISTORY_LIMIT + 3);
    for (let i = 0; i < HISTORY_LIMIT; i++) line = undo(line);
    expect(line.future).toHaveLength(HISTORY_LIMIT);
    for (let i = 0; i < HISTORY_LIMIT; i++) line = redo(line);
    expect(line.present).toBe(HISTORY_LIMIT + 3);
    expect(line.past).toHaveLength(HISTORY_LIMIT);
  });
});

describe('typing in one field', () => {
  it('is one change until the focus leaves the field', () => {
    let line = startTimeline('');
    for (const text of ['a', 'ab', 'abc']) line = record(line, text, 'name');
    expect(line.past).toEqual(['']);
    expect(undo(line).present).toBe('');
  });

  it('is a new change when the focus returned to the field', () => {
    let line = record(startTimeline(''), 'ab', 'name');
    line = endField(line);
    line = record(line, 'abc', 'name');
    expect(line.past).toEqual(['', 'ab']);
  });

  it('is a new change in another field', () => {
    let line = record(startTimeline(''), 'ab', 'name');
    line = record(line, 'abc', 'label');
    expect(line.past).toEqual(['', 'ab']);
  });

  it('is a new change when something else was changed in between', () => {
    let line = record(startTimeline('a'), 'ab', 'name');
    line = record(line, 'ab+'); // not typing: a click on a button
    line = record(line, 'ab+c', 'name');
    expect(line.past).toEqual(['a', 'ab', 'ab+']);
  });

  it('ends what could be redone, as every change does', () => {
    let line = record(startTimeline(''), 'a', 'name');
    line = endField(record(line, 'ab', 'other'));
    line = undo(line);
    expect(canRedo(line)).toBe(true);
    line = record(line, 'ax', 'name');
    expect(canRedo(line)).toBe(false);
  });

  it('starts anew after Undo and after Redo, so the next keystroke is its own change', () => {
    let line = record(startTimeline(''), 'ab', 'name');
    line = undo(line);
    expect(line.field).toBeNull();
    line = redo(line);
    expect(line.field).toBeNull();
  });

  it('is left alone by endField when no field is open', () => {
    const line = counted(2);
    expect(endField(line)).toBe(line);
  });
});
