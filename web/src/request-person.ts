// SPDX-License-Identifier: Apache-2.0
// Whom this tab works for. Every request says it, so the server refuses what one person typed once
// another signed in on the same browser, and stores it under nobody's name.
import { useSyncExternalStore } from 'react';

// Module state, on purpose: the API client is used outside React, and a tab works for one person.
let person: string | null = null;
let isOver = false;
let hasChanged = false;
const listeners = new Set<() => void>();

function setChanged(next: boolean): void {
  if (hasChanged === next) return;
  hasChanged = next;
  listeners.forEach((listener) => listener());
}

/** The person the requests of this tab are for, also of screens that close after the session ended. */
export const requestPerson = () => person;

/** Notes that the session of this tab ended, so whoever signs in next may have it. */
export function endPerson(): void {
  isOver = true;
  setChanged(false);
}

/** Gives the tab to the person the server names, unless it still works for someone else. */
export function acceptPerson(next: string): boolean {
  if (person !== null && person !== next && !isOver) {
    setChanged(true);
    return false;
  }
  person = next;
  isOver = false;
  setChanged(false);
  return true;
}

/** Notes that the server refused a request because someone else signed in. */
export const notePersonChanged = () => setChanged(true);

/** Whether someone else signed in while this tab was open. */
export const hasPersonChanged = () => hasChanged;

/** The same, for a screen that follows it. */
export function usePersonChanged(): boolean {
  return useSyncExternalStore(
    (listener) => {
      listeners.add(listener);
      return () => listeners.delete(listener);
    },
    hasPersonChanged,
  );
}
