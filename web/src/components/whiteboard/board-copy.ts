// SPDX-License-Identifier: Apache-2.0
// The copy this browser keeps of a drawing that did not reach the server (spec 128, 7.4). It has a
// name of its own among the unsaved work, so that nothing takes it for the text of a page.
import { unsavedKey } from '../../personal';

export interface BoardCopy {
  drawing: string;
  /** When it was kept, in milliseconds. The browser forgets unsaved work by it (`dropOldDrafts`). */
  saved: number;
}

const copyKey = (person: string, id: string) => unsavedKey(person, `board.${id}`);

/** Answers whether the drawing is kept: one with pictures can be more than a browser holds. */
export function keepBoardCopy(person: string, id: string, drawing: string, now = Date.now()): boolean {
  const copy: BoardCopy = { drawing, saved: now };
  try {
    localStorage.setItem(copyKey(person, id), JSON.stringify(copy));
    return true;
  } catch {
    // No room, or no storage at all. The caller offers the drawing as a file instead.
    return false;
  }
}

export function readBoardCopy(person: string, id: string): BoardCopy | null {
  try {
    const copy = JSON.parse(localStorage.getItem(copyKey(person, id)) ?? 'null') as Partial<BoardCopy> | null;
    if (typeof copy?.drawing !== 'string' || typeof copy.saved !== 'number') return null;
    return { drawing: copy.drawing, saved: copy.saved };
  } catch {
    // Something else wrote here: there is no drawing to offer back.
    return null;
  }
}

export function dropBoardCopy(person: string, id: string): void {
  localStorage.removeItem(copyKey(person, id));
}
