// SPDX-License-Identifier: Apache-2.0
// The rows of a list that a person ticked for an action on several at once.
import { useState } from 'react';

/** The ticked rows that are still on screen. Without a list nothing is on screen. */
export function stillShown(picked: string[], shown: string[] | undefined): string[] {
  const onScreen = new Set(shown);
  return picked.filter((id) => onScreen.has(id));
}

/**
 * A selection that holds only what the person can see: a row that a filter hides leaves it, and
 * does not come back when the filter goes. Shown is undefined while the list is being read.
 */
export function useSelection(shown: string[] | undefined) {
  const [stored, setStored] = useState<string[]>([]);
  const picked = stillShown(stored, shown);
  if (shown && picked.length < stored.length) setStored(picked);
  return {
    picked,
    toggle: (id: string) =>
      setStored((now) => (now.includes(id) ? now.filter((other) => other !== id) : [...now, id])),
    choose: setStored,
    clear: () => setStored([]),
  };
}
