// SPDX-License-Identifier: Apache-2.0
// The draft of a rule on its screen (the chain, the name and the details) with the history behind Undo and
// Redo (PLT-168, spec 121 D8). The draft lives in the browser until it is saved.
import { useRef, useState, type SetStateAction } from 'react';
import type { Chain } from './chain-model';
import type { RuleDetails } from './rule-details';
import {
  canRedo,
  canUndo,
  endField,
  record,
  redo,
  startTimeline,
  undo,
  type Timeline,
} from './draft-history';

export interface Draft {
  chain: Chain;
  name: string;
  /** What the rule is for, its labels, who may change it and what a failure tells its owner (wave AU11). */
  details: RuleDetails;
}

/** One step of the history that was taken: the draft before it and after it. */
export interface Taken {
  from: Draft;
  to: Draft;
}

const TEXT_INPUT_TYPES = new Set(['text', 'search', 'url', 'email', 'tel', 'number', 'password', '']);

// A cache that only gives each field the name its keystrokes are recorded under; nothing else reads it.
const fieldNames = new WeakMap<Element, string>();

/** Whether something takes typed text, where the keys of Undo and Redo are its own. */
export function isTextEntry(element: EventTarget | null): element is HTMLElement {
  return (
    element instanceof HTMLTextAreaElement ||
    (element instanceof HTMLInputElement && TEXT_INPUT_TYPES.has(element.type)) ||
    (element instanceof HTMLElement && element.isContentEditable)
  );
}

/** The text field the focus is in, by a name of its own, or null when it is in something else. */
function typingField(): string | null {
  const element = document.activeElement;
  if (!isTextEntry(element)) return null;
  let name = fieldNames.get(element);
  if (name === undefined) {
    name = crypto.randomUUID();
    fieldNames.set(element, name);
  }
  return name;
}

export function useDraft(start: Draft) {
  const [line, setLine] = useState<Timeline<Draft>>(() => startTimeline(start));
  // Several changes can follow each other before the screen is drawn again; each is made on the
  // newest draft, so this reads the latest timeline and not the one of the last drawing.
  const latest = useRef(line);

  const commit = (next: Timeline<Draft>) => {
    latest.current = next;
    setLine(next);
  };
  const change = (make: (draft: Draft) => Draft) => {
    commit(record(latest.current, make(latest.current.present), typingField()));
  };
  const step = (move: (line: Timeline<Draft>) => Timeline<Draft>): Taken | null => {
    const before = latest.current;
    const after = move(before);
    if (after === before) return null;
    commit(after);
    return { from: before.present, to: after.present };
  };

  return {
    draft: line.present,
    canUndo: canUndo(line),
    canRedo: canRedo(line),
    setChain: (action: SetStateAction<Chain>) =>
      change((draft) => ({ ...draft, chain: typeof action === 'function' ? action(draft.chain) : action })),
    setName: (name: string) => change((draft) => ({ ...draft, name })),
    setDetails: (details: RuleDetails) => change((draft) => ({ ...draft, details })),
    undo: () => step(undo),
    redo: () => step(redo),
    /** The focus left a text field: the next keystroke there is a change of its own. */
    endTyping: () => commit(endField(latest.current)),
    /** The draft as it is now, even between two drawings. */
    current: () => latest.current.present,
  };
}
