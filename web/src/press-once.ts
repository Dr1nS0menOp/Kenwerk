// SPDX-License-Identifier: Apache-2.0
// One press, one request: also the second click of a double click, which can come before anything
// was drawn again.
import { useRef } from 'react';
import { notifyManager } from '@tanstack/react-query';

/**
 * Tells the screens of a change of a request before the next click or key is handled, so a button
 * that is disabled while its request is under way is disabled in time. The library's own way waits
 * for a timer, which input that already waits goes before.
 */
export function drawBeforeNextInput(): void {
  notifyManager.setScheduler(queueMicrotask);
}

/** Starts a mutation once, for what cannot be disabled while it runs, such as a row of a list. */
export function useOneAtATime<V>(mutate: (value: V, options: { onSettled: () => void }) => void) {
  const isRunning = useRef(false);
  return (value: V) => {
    if (isRunning.current) return;
    isRunning.current = true;
    mutate(value, {
      onSettled: () => {
        isRunning.current = false;
      },
    });
  };
}
