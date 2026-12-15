// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { Definition } from '../rule-definition';
import { orderRefusal, toChain, toDefinition } from './chain-model';
import { canSweepTheSpace, sweepTheSpace } from './chain-sweep';

const weekly = { kind: 'schedule', every: 'weekly', at: '09:00' };
const labelled = (label: string) => ({ kind: 'has_label', value: label });

describe('the fix in one step: every page of the space', () => {
  it('is not offered when a Find pages step or a For each step is there', () => {
    const find: Definition = { trigger: weekly, actions: [{ type: 'find_pages' }, { type: 'archive' }] };
    const each: Definition = {
      trigger: weekly,
      actions: [{ type: 'for_each', set: { kind: 'inactive', months: 6 } }, { type: 'archive' }],
    };
    expect(canSweepTheSpace(toChain(find))).toBe(false);
    expect(canSweepTheSpace(toChain(each))).toBe(false);
    expect(sweepTheSpace(toChain(find))).toEqual(toChain(find));
  });

  it('is not offered when nothing needs a page', () => {
    const calls: Definition = {
      trigger: weekly,
      actions: [{ type: 'webhook', address: 'https://example.com/x' }],
    };
    expect(canSweepTheSpace(toChain(calls))).toBe(false);
  });

  it('puts the conditions and the steps that need a page inside, and leaves the others where they were', () => {
    const rule: Definition = {
      trigger: weekly,
      conditions: { kind: 'all', items: [labelled('archive'), labelled('old')] },
      actions: [
        { type: 'webhook', address: 'https://example.com/before' },
        { type: 'archive' },
        { type: 'add_label', label: 'archived' },
        { type: 'chat', address: 'https://example.com/after', text: 'Done' },
      ],
    };
    const fixed = sweepTheSpace(toChain(rule));
    expect(orderRefusal(fixed.cards)).toBeNull();
    expect(toDefinition(fixed)).toEqual({
      trigger: weekly,
      actions: [
        { type: 'webhook', address: 'https://example.com/before' },
        {
          type: 'for_each',
          set: { kind: 'scope', of: 'space' },
          when: { kind: 'all', items: [labelled('archive'), labelled('old')] },
          steps: [{ type: 'archive' }, { type: 'add_label', label: 'archived' }],
        },
        { type: 'chat', address: 'https://example.com/after', text: 'Done' },
      ],
    });
  });

  it('keeps one condition stored as one tree as the one tree of the arm', () => {
    const rule: Definition = {
      trigger: weekly,
      conditions: { kind: 'any', items: [labelled('a'), labelled('b')] },
      actions: [{ type: 'archive' }],
    };
    const fixed = toDefinition(sweepTheSpace(toChain(rule)));
    expect(fixed.conditions).toBeUndefined();
    expect(fixed.actions[0]?.when).toEqual({ kind: 'any', items: [labelled('a'), labelled('b')] });
  });

  it('gives the new step a key no card has', () => {
    const chain = toChain({ trigger: weekly, actions: [{ type: 'archive' }] });
    const fixed = sweepTheSpace(chain);
    const keys = fixed.cards.map((card) => card.key);
    expect(new Set(keys).size).toBe(keys.length);
    expect(fixed.nextKey).toBe(chain.nextKey + 1);
  });

  it('takes only conditions in when no step needs a page', () => {
    const rule: Definition = {
      trigger: weekly,
      conditions: labelled('a'),
      actions: [{ type: 'webhook', address: 'https://example.com/x' }],
    };
    const fixed = toDefinition(sweepTheSpace(toChain(rule)));
    expect(fixed.actions).toEqual([
      { type: 'webhook', address: 'https://example.com/x' },
      { type: 'for_each', set: { kind: 'scope', of: 'space' }, when: labelled('a') },
    ]);
  });
});
