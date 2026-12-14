// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { QUERY_LANGUAGE } from '../rule-definition';
import { armOf, toChain, toDefinition, type Card } from './chain-model';
import { freshCondition, typeOf, withType } from './chain-types';

const ARM = 'card-1';
const inner = (card: Card): Card => ({ ...card, arm: ARM }) as Card;

describe('choosing the type of a step', () => {
  it('keeps a condition inside its arm, as a leaf and as a group', () => {
    const placeholder = inner({ kind: 'condition', key: 'c', condition: { kind: '' } });
    expect(armOf(withType(placeholder, 'has_label'))).toBe(ARM);
    expect(armOf(withType(placeholder, 'any'))).toBe(ARM);
    expect(withType(placeholder, 'any').kind).toBe('group');
  });

  it('keeps an action inside its arm', () => {
    const placeholder = inner({ kind: 'action', key: 'a', action: { type: '' } });
    expect(armOf(withType(placeholder, 'archive'))).toBe(ARM);
  });

  it('leaves a step on the main line there', () => {
    const condition: Card = { kind: 'condition', key: 'c', condition: { kind: '' } };
    const action: Card = { kind: 'action', key: 'a', action: { type: '' } };
    expect(armOf(withType(condition, 'has_label'))).toBeUndefined();
    expect(armOf(withType(action, 'archive'))).toBeUndefined();
  });

  it('keeps the key, so the card stays selected and its problems stay on it', () => {
    const placeholder = inner({ kind: 'condition', key: 'c', condition: { kind: '' } });
    expect(withType(placeholder, 'has_label').key).toBe('c');
  });

  it('keeps the value a condition already had, and the text an action already had', () => {
    const condition: Card = { kind: 'condition', key: 'c', condition: { kind: 'has_label', value: 'x' } };
    const action: Card = { kind: 'action', key: 'a', action: { type: 'add_comment', text: 'hello' } };
    expect(withType(condition, 'has_status')).toMatchObject({
      condition: { kind: 'has_status', value: 'x' },
    });
    expect(withType(action, 'notify')).toMatchObject({ action: { type: 'notify', text: 'hello' } });
  });

  it('gives a For each step its set, and keeps the steps of its arm', () => {
    const chain = toChain({
      trigger: { kind: 'page.published' },
      actions: [{ type: 'for_each', set: { kind: 'owner_disabled' }, steps: [{ type: 'archive' }] }],
    });
    const head = chain.cards[1];
    if (!head) throw new Error('the For each step is missing');
    const changed = withType(head, 'inactive');
    expect(changed).toMatchObject({ action: { type: 'for_each', set: { kind: 'inactive', months: 6 } } });
    expect(typeOf(changed)).toBe('inactive');
    // The same card in the chain still saves with the step inside it.
    const saved = toDefinition({
      ...chain,
      cards: chain.cards.map((card, i) => (i === 1 ? changed : card)),
    });
    expect(saved.actions?.[0]?.steps).toEqual([{ type: 'archive' }]);
  });

  it('does not make a For each step of a set that does not exist', () => {
    const head: Card = { kind: 'action', key: 'f', action: { type: 'for_each' } };
    expect(withType(head, 'every_page')).toBe(head);
  });

  it('starts a query condition with its language', () => {
    expect(freshCondition('query')).toEqual({ kind: 'query', language: QUERY_LANGUAGE });
    expect(freshCondition('compare')).toEqual({ kind: 'compare' });
  });
});

describe('the type a step has', () => {
  it('is the kind of its trigger, condition or action, or the set of a For each step', () => {
    expect(typeOf({ kind: 'trigger', key: 't', trigger: { kind: 'schedule' } })).toBe('schedule');
    expect(typeOf({ kind: 'condition', key: 'c', condition: { kind: 'has_label' } })).toBe('has_label');
    expect(typeOf({ kind: 'action', key: 'a', action: { type: 'archive' } })).toBe('archive');
    expect(typeOf({ kind: 'action', key: 'f', action: { type: 'for_each' } })).toBe('');
  });
});
