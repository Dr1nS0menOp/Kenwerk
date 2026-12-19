// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { ChunkLoadError, loadChunk } from './chunk-load';

describe('loadChunk', () => {
  it('gives back what was loaded', async () => {
    await expect(loadChunk(() => Promise.resolve({ default: 7 }))).resolves.toEqual({ default: 7 });
  });

  it('turns a failed fetch into a ChunkLoadError that keeps the cause', async () => {
    const cause = new TypeError('Failed to fetch dynamically imported module');
    const failure = await loadChunk(() => Promise.reject(cause)).catch((error: unknown) => error);
    expect(failure).toBeInstanceOf(ChunkLoadError);
    expect((failure as ChunkLoadError).cause).toBe(cause);
  });
});
