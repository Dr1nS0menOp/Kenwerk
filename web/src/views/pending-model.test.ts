// SPDX-License-Identifier: Apache-2.0
import { expect, it } from 'vitest';
import { decisionCounts, refusalOf } from './pending-model';

it('counts what a request accepts and rejects, each proposal once', () => {
  expect(decisionCounts({ accept: ['a', 'b', 'b'], reject: ['c'] })).toEqual([
    ['accept', 2],
    ['reject', 1],
  ]);
  expect(decisionCounts({ accept: ['a'], reject: null })).toEqual([
    ['accept', 1],
    ['reject', 0],
  ]);
});

it('names what a request withdraws only when it does', () => {
  expect(decisionCounts({ withdraw: ['a'] })).toEqual([
    ['accept', 0],
    ['reject', 0],
    ['withdraw', 1],
  ]);
});

it('counts nothing in a body without lists, which is then shown as it was sent', () => {
  for (const body of [null, undefined, 'all', { accept: 'all' }]) expect(decisionCounts(body)).toBeNull();
});

it('gives the words of a refusal, and none when an answer has none', () => {
  expect(refusalOf({ error: { code: 'proposals_changed', message: 'The words changed.' } })).toBe(
    'The words changed.',
  );
  for (const result of [null, undefined, {}, { error: {} }, { error: { message: '' } }])
    expect(refusalOf(result)).toBeNull();
});
