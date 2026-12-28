// SPDX-License-Identifier: Apache-2.0
import { afterEach, describe, expect, it, vi } from 'vitest';
import { randomId } from './random-id';

const UUID_VERSION_4 = /^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$/;

/** crypto as a page on plain http has it: without randomUUID. */
function onPlainHttp(fill: number) {
  vi.stubGlobal('crypto', { getRandomValues: (bytes: Uint8Array) => bytes.fill(fill) });
}

describe('randomId', () => {
  afterEach(() => vi.unstubAllGlobals());

  it('makes an id where the browser has no randomUUID', () => {
    onPlainHttp(0xff);
    expect(randomId()).toBe('ffffffff-ffff-4fff-bfff-ffffffffffff');
    onPlainHttp(0);
    expect(randomId()).toBe('00000000-0000-4000-8000-000000000000');
  });

  it('makes another id of version 4 every time', () => {
    const made = Array.from({ length: 200 }, randomId);
    expect(new Set(made).size).toBe(made.length);
    for (const id of made) expect(id).toMatch(UUID_VERSION_4);
  });
});
