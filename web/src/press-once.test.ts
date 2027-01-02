// SPDX-License-Identifier: Apache-2.0
import { MutationObserver, notifyManager, QueryClient } from '@tanstack/react-query';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { drawBeforeNextInput } from './press-once';

describe('a request that was just started', () => {
  afterEach(() => {
    vi.useRealTimers();
    notifyManager.setScheduler((callback) => setTimeout(callback, 0));
  });

  it('is told to the screen without waiting for a timer', async () => {
    // The timers stand still, as they do for input that already waits in the browser.
    vi.useFakeTimers();
    drawBeforeNextInput();
    const observer = new MutationObserver(new QueryClient(), {
      mutationFn: () => new Promise<void>(() => undefined),
    });
    const told: boolean[] = [];
    observer.subscribe(notifyManager.batchCalls((result) => told.push(result.isPending)));
    void observer.mutate();
    await Promise.resolve();
    await Promise.resolve();
    expect(told).toContain(true);
  });
});
