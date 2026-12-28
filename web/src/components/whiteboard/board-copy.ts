// SPDX-License-Identifier: Apache-2.0
// The copies this browser keeps of drawings that did not reach the server (spec 128, 7.4). Each has a
// name of its own among the unsaved work, so that nothing takes it for the text of a page, and no
// drawing writes over another that its person has not answered yet.
import { personalKeys, unsavedKey } from '../../personal';
import type { BoardBase } from './session';

/** What a drawing screen keeps: its drawing, and the save of the board that it was made on. */
export interface KeptDrawing {
  drawing: string;
  base: BoardBase;
}

export interface BoardCopy extends KeptDrawing {
  /** Which screen kept it: one screen has one copy. */
  id: string;
  /** When it was kept, in milliseconds. The browser forgets unsaved work by it (`dropOldDrafts`). */
  saved: number;
}

const boardPrefix = (person: string, board: string) => unsavedKey(person, `board.${board}.`);
const copyKey = (person: string, board: string, id: string) => boardPrefix(person, board) + id;

/** Answers whether the drawing is kept: one with pictures can be more than a browser holds. */
export function keepBoardCopy(
  person: string,
  board: string,
  id: string,
  { drawing, base }: KeptDrawing,
  now = Date.now(),
): boolean {
  try {
    localStorage.setItem(copyKey(person, board, id), JSON.stringify({ drawing, base, saved: now }));
    return true;
  } catch {
    // No room, or no storage at all. The caller offers the drawing as a file instead.
    return false;
  }
}

function readCopy(prefix: string, key: string): BoardCopy | null {
  try {
    const copy = JSON.parse(localStorage.getItem(key) ?? 'null') as Partial<BoardCopy> | null;
    if (typeof copy?.drawing !== 'string' || typeof copy.saved !== 'number') return null;
    if (typeof copy.base?.version !== 'number') return null;
    return { id: key.slice(prefix.length), drawing: copy.drawing, base: copy.base, saved: copy.saved };
  } catch {
    // Something else wrote here: there is no drawing to offer back.
    return null;
  }
}

/** The copies this person has of a board, the newest first. */
export function readBoardCopies(person: string, board: string): BoardCopy[] {
  const prefix = boardPrefix(person, board);
  return personalKeys(prefix)
    .flatMap((key) => readCopy(prefix, key) ?? [])
    .sort((one, other) => other.saved - one.saved);
}

export function dropBoardCopy(person: string, board: string, id: string): void {
  localStorage.removeItem(copyKey(person, board, id));
}

/**
 * Drops the copies that hold what the board holds, and gives the others. The last request of a tab
 * can arrive while nobody hears it, so its drawing was kept and stored.
 */
export function dropArrivedCopies(person: string, board: string, stored: string): BoardCopy[] {
  const copies = readBoardCopies(person, board);
  copies
    .filter((copy) => copy.drawing === stored)
    .forEach((copy) => dropBoardCopy(person, board, copy.id));
  return copies.filter((copy) => copy.drawing !== stored);
}
