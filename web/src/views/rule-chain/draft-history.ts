// SPDX-License-Identifier: Apache-2.0
// The history behind Undo and Redo on the screen of a rule (PLT-168): the states of the draft in
// the browser, the newest 100. Pure, so the limits and the order are tested without a screen.

/** How many changes Undo can take back (spec 121, D8). */
export const HISTORY_LIMIT = 100;

export interface Timeline<T> {
  /** Older states, the oldest first. */
  past: T[];
  present: T;
  /** States that Undo took back, the next one to redo first. */
  future: T[];
  /** The text field being typed in, so its keystrokes make one change; null when none. */
  field: string | null;
}

export function startTimeline<T>(present: T): Timeline<T> {
  return { past: [], present, future: [], field: null };
}

/**
 * Records a change. Typing in one text field is one change until the focus leaves it, so a
 * change made in the field that the last one was made in replaces the present state instead of
 * adding one. A new change ends everything that could still be redone.
 */
export function record<T>(line: Timeline<T>, next: T, field: string | null = null): Timeline<T> {
  if (Object.is(next, line.present)) return line;
  if (field !== null && field === line.field) {
    // A field that is open was opened by a change, which ended everything to redo, and Undo and Redo
    // close it, so nothing can be redone here.
    return { ...line, present: next };
  }
  const past = [...line.past, line.present].slice(-HISTORY_LIMIT);
  return { past, present: next, future: [], field };
}

/** Ends the run of keystrokes in a field, when the focus leaves it. */
export function endField<T>(line: Timeline<T>): Timeline<T> {
  return line.field === null ? line : { ...line, field: null };
}

export function canUndo<T>(line: Timeline<T>): boolean {
  return line.past.length > 0;
}

export function canRedo<T>(line: Timeline<T>): boolean {
  return line.future.length > 0;
}

/** One step back, or the same timeline when there is none. */
export function undo<T>(line: Timeline<T>): Timeline<T> {
  const previous = line.past[line.past.length - 1];
  if (previous === undefined) return line;
  return {
    past: line.past.slice(0, -1),
    present: previous,
    future: [line.present, ...line.future],
    field: null,
  };
}

/** One step forward again, or the same timeline when there is none. */
export function redo<T>(line: Timeline<T>): Timeline<T> {
  const [next, ...rest] = line.future;
  if (next === undefined) return line;
  return {
    past: [...line.past, line.present].slice(-HISTORY_LIMIT),
    present: next,
    future: rest,
    field: null,
  };
}
