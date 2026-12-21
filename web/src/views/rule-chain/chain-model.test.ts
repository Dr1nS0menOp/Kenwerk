// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { ACTIONS, CONDITION_KINDS, DANGEROUS_ACTIONS, TRIGGERS, type Definition } from '../rule-definition';
import { CATALOGUE } from '../automation/catalogue-for-tests';
import {
  addAfter,
  armOf,
  blockAt,
  canonical,
  changeBetween,
  copyAt,
  emptyChain,
  isPlaceholder,
  kindsAfter,
  orderRefusal,
  placeDangerous,
  placeOf,
  placeProblems,
  placeholderCount,
  removeAt,
  restoreAt,
  setCard,
  stepCard,
  stepNumber,
  toChain,
  toDefinition,
  valuesPlace,
  whereOf,
  type Card,
} from './chain-model';
import { moveTo } from './chain-moves';

const labelled = (label: string) => ({ kind: 'has_label', value: label });

const rule: Definition = {
  trigger: { kind: 'page.published' },
  conditions: { kind: 'all', items: [labelled('a'), labelled('b')] },
  actions: [{ type: 'find_pages' }, { type: 'add_label', label: 'x' }, { type: 'archive' }],
};

describe('a rule as cards and back', () => {
  it('gives the same definition for every template', () => {
    expect(CATALOGUE.length).toBeGreaterThan(0);
    for (const template of CATALOGUE) {
      expect(toDefinition(toChain(template.definition))).toEqual(template.definition);
    }
  });

  it('gives the same definition for every trigger, condition kind and action type', () => {
    for (const kind of TRIGGERS) {
      const d: Definition = { trigger: { kind }, actions: [{ type: 'archive' }] };
      expect(toDefinition(toChain(d))).toEqual(d);
    }
    const every: Definition = {
      trigger: { kind: 'schedule', every: 'daily', at: '09:00' },
      conditions: { kind: 'all', items: CONDITION_KINDS.map((kind) => ({ kind, value: 'v', days: 2 })) },
      actions: ACTIONS.map((type) => ({ type, text: 't', label: 'l', to: 'owner' })),
      spaces: ['s1', 's2'],
    };
    expect(toDefinition(toChain(every))).toEqual(every);
  });

  it('gives the same definition for each of the conditions of wave AU6', () => {
    const person = '0190a0a0-0000-7000-8000-000000000001';
    const d: Definition = {
      trigger: { kind: 'page.commented' },
      conditions: {
        kind: 'all',
        items: [
          {
            kind: 'compare',
            first: '{page.title}',
            compare: 'matches_pattern',
            second: 'Plan [0-9]+',
            match_case: true,
          },
          {
            kind: 'page',
            match_case: true,
            criteria: [
              { field: 'label', compare: 'not_equals', value: 'x' },
              { field: 'author', people: [person] },
              { field: 'created', compare: 'less', value: '2026-12-07' },
            ],
          },
          { kind: 'person', who: 'actor', people: [person], groups: [person] },
          { kind: 'query', language: 'search', value: 'label:review AND NOT draft' },
          { kind: 'not', items: [{ kind: 'query', language: 'search', value: 'plan' }] },
        ],
      },
      actions: [{ type: 'archive' }],
    };
    expect(toDefinition(toChain(d))).toEqual(d);
    expect(toChain(d).cards.map((c) => c.kind)).toEqual([
      'trigger',
      'condition',
      'condition',
      'condition',
      'condition',
      'group',
      'action',
    ]);
  });

  it('keeps a tree another client saved: a single leaf, an any group and a nested group', () => {
    const shapes: Definition[] = [
      { trigger: { kind: 'manual' }, conditions: labelled('a'), actions: [] },
      {
        trigger: { kind: 'manual' },
        conditions: { kind: 'any', items: [labelled('a'), labelled('b')] },
        actions: [],
      },
      {
        trigger: { kind: 'manual' },
        conditions: {
          kind: 'all',
          items: [labelled('a'), { kind: 'not', items: [{ kind: 'any', items: [labelled('b')] }] }],
        },
        actions: [],
      },
      { trigger: { kind: 'manual' }, conditions: { kind: 'all', items: [] }, actions: [] },
    ];
    for (const d of shapes) expect(toDefinition(toChain(d))).toEqual(d);
  });

  it('makes one card per item of an all group, and one group card of any other tree', () => {
    expect(toChain(rule).cards.map((c) => c.kind)).toEqual([
      'trigger',
      'condition',
      'condition',
      'action',
      'action',
      'action',
    ]);
    const anyTree = toChain({ ...rule, conditions: { kind: 'any', items: [labelled('a'), labelled('b')] } });
    expect(anyTree.cards.map((c) => c.kind)).toEqual(['trigger', 'group', 'action', 'action', 'action']);
  });

  it('keeps a For each step whole: its set, its conditions and the steps inside it (spec 121)', () => {
    const forEach: Definition = {
      trigger: { kind: 'schedule', every: 'weekly', at: '09:00' },
      actions: [
        {
          type: 'for_each',
          set: {
            kind: 'criteria',
            criteria: [
              { kind: 'label', value: 'old' },
              { kind: 'changed', until: '2026-01-31' },
            ],
          },
          when: { kind: 'has_status', value: 'Draft' },
          steps: [
            { type: 'add_label', label: 'check' },
            { type: 'notify', to: 'owner', text: '{page.title}' },
          ],
        },
        { type: 'notify', to: 'owner', text: 'Done.' },
      ],
    };
    const back = toDefinition(toChain(forEach));
    expect(back).toEqual(forEach);
    expect(canonical(back)).toBe(canonical(forEach));
  });

  it('leaves placeholders out of the definition', () => {
    const { chain } = addAfter(toChain(rule), 4, 'action');
    expect(placeholderCount(chain)).toBe(1);
    expect(toDefinition(chain)).toEqual(rule);
  });
});

describe('a new rule', () => {
  it('starts with the trigger placeholder alone, and offers nothing after it', () => {
    const chain = emptyChain();
    expect(chain.cards).toHaveLength(1);
    expect(placeholderCount(chain)).toBe(1);
    expect(kindsAfter(chain, 0)).toEqual([]);
  });
});

describe('adding a step', () => {
  it('offers a condition, a For each step and an action after the trigger and the last condition', () => {
    const chain = toChain(rule);
    expect(kindsAfter(chain, 0)).toEqual(['condition']);
    expect(kindsAfter(chain, 2)).toEqual(['condition', 'for_each', 'action']);
    expect(kindsAfter(toChain({ ...rule, conditions: undefined }), 0)).toEqual([
      'condition',
      'for_each',
      'action',
    ]);
  });

  it('offers a For each step and an action after an action, until conditions after actions exist (E1)', () => {
    expect(kindsAfter(toChain(rule), 3)).toEqual(['for_each', 'action']);
  });

  it('puts the placeholder right after the step, and nothing can follow it', () => {
    const { chain, index } = addAfter(toChain(rule), 1, 'condition');
    expect(index).toBe(2);
    expect(chain.cards[2]?.kind).toBe('condition');
    expect(kindsAfter(chain, 2)).toEqual([]);
    expect(addAfter(chain, 2, 'action').chain).toBe(chain);
  });

  it('refuses a kind that may not go there', () => {
    const chain = toChain(rule);
    expect(addAfter(chain, 3, 'condition').chain).toBe(chain);
  });

  it('gives every new card a key of its own', () => {
    let { chain } = addAfter(toChain(rule), 3, 'action');
    ({ chain } = addAfter(
      setCard(chain, 4, { kind: 'action', key: chain.cards[4]?.key ?? '', action: { type: 'archive' } }),
      4,
      'action',
    ));
    const keys = chain.cards.map((c) => c.key);
    expect(new Set(keys).size).toBe(keys.length);
  });
});

describe('removing and copying', () => {
  it('never removes the trigger', () => {
    const chain = toChain(rule);
    expect(removeAt(chain, 0)).toBe(chain);
  });

  it('removes a step, and Undo puts it back in its place', () => {
    const chain = toChain(rule);
    const card = chain.cards[4];
    const removed = removeAt(chain, 4);
    expect(toDefinition(removed).actions).toEqual([{ type: 'find_pages' }, { type: 'archive' }]);
    expect(card && toDefinition(restoreAt(removed, 4, [card]))).toEqual(rule);
  });

  it('puts a copy right after the step, with the same settings', () => {
    const { chain, index } = copyAt(toChain(rule), 4);
    expect(index).toBe(5);
    expect(toDefinition(chain).actions.map((a) => a.type)).toEqual([
      'find_pages',
      'add_label',
      'add_label',
      'archive',
    ]);
    expect(chain.cards[5]?.key).not.toBe(chain.cards[4]?.key);
  });

  it('copies neither the trigger nor a placeholder', () => {
    const chain = toChain(rule);
    expect(copyAt(chain, 0).chain).toBe(chain);
    const withPlaceholder = addAfter(chain, 5, 'action').chain;
    expect(copyAt(withPlaceholder, 6).chain).toBe(withPlaceholder);
  });
});

describe('where a problem shows', () => {
  it('puts each problem on its card, counting saved cards only', () => {
    const { chain } = addAfter(toChain(rule), 1, 'condition');
    const placed = placeProblems(chain, [
      { step: -1, message: 'm', where: 'trigger' },
      { step: -2, message: 'm', where: 'condition/1' },
      { step: 1, message: 'm', where: 'step/1' },
      { step: 0, message: 'm', where: 'steps' },
    ]);
    expect(placed.byCard.map((list) => list.length)).toEqual([1, 0, 0, 1, 0, 1, 0]);
    expect(placed.general).toHaveLength(1);
  });

  it('puts a problem of all the conditions on every condition card', () => {
    const placed = placeProblems(toChain(rule), [
      { step: -2, message: 'm', where: 'conditions', kind: 'fit' },
    ]);
    expect(placed.byCard.map((list) => list.length)).toEqual([0, 1, 1, 0, 0, 0]);
  });

  it('puts a problem of a step inside a For each step on the card of that For each step', () => {
    const placed = placeProblems(toChain(rule), [
      { step: 2, message: 'm', where: 'step/2/step/0' },
      { step: 2, message: 'm', where: 'step/2/set' },
    ]);
    expect(placed.byCard.map((list) => list.length)).toEqual([0, 0, 0, 0, 0, 2]);
  });

  it('puts a problem of a row of a page condition on the card of that condition', () => {
    const page = { kind: 'page', criteria: [{ field: 'title', value: 'x' }, { field: 'archived' }] };
    const chain = toChain({ ...rule, conditions: { kind: 'all', items: [labelled('a'), page] } });
    const placed = placeProblems(chain, [
      { step: -2, message: 'm', where: 'condition/1/criterion/1', code: 'choose_flag' },
      { step: -2, message: 'm', where: 'conditions/criterion/0', code: 'needs_value' },
    ]);
    expect(placed.byCard.map((list) => list.length)).toEqual([0, 1, 2, 0, 0, 0]);
  });

  it('keeps a problem without a place for the summary', () => {
    const placed = placeProblems(toChain(rule), [{ step: 0, message: 'm' }]);
    expect(placed.general).toHaveLength(1);
  });
});

describe('which cards are dangerous (PLT-177)', () => {
  it('only names types a rule can have', () => {
    for (const type of DANGEROUS_ACTIONS) expect(ACTIONS, type).toContain(type);
  });

  it('marks a step of a type that is always dangerous, and no condition or safe step', () => {
    // The cards: the trigger, two conditions, Find pages, Add label and Archive.
    expect(placeDangerous(toChain(rule), [])).toEqual([false, false, false, false, false, true]);
  });

  it('marks the step the check names, counting saved actions and not placeholders', () => {
    const { chain } = addAfter(toChain(rule), 4, 'action');
    const marked = placeDangerous(chain, [{ step: 1, where: 'step/1', type: 'copy' }]);
    // Add label is saved action 1, and the placeholder before Archive is no action at all.
    expect(marked).toEqual([false, false, false, false, true, false, true]);
  });

  it('marks the step inside an arm the check names by its own place, and not the For each step', () => {
    const chain = toChain({
      trigger: { kind: 'schedule', every: 'daily', at: '02:00' },
      actions: [
        { type: 'for_each', set: { kind: 'owner_disabled' }, steps: [{ type: 'copy' }, { type: 'copy' }] },
      ],
    });
    const marked = placeDangerous(chain, [{ step: 0, where: 'step/0/step/1', type: 'copy' }]);
    expect(marked).toEqual([false, false, false, true]);
  });

  it('never marks the trigger or a condition, whatever number the check gives', () => {
    expect(placeDangerous(toChain(rule), [{ step: 0, where: 'step/0', type: 'copy' }]).slice(0, 3)).toEqual([
      false,
      false,
      false,
    ]);
  });
});

// The chain of `sweep`: 0 trigger, 1 the For each step, 2 and 3 its conditions, 4 and 5 its steps, 6 Notify.
const sweep: Definition = {
  trigger: { kind: 'schedule', every: 'daily', at: '02:00' },
  actions: [
    {
      type: 'for_each',
      set: { kind: 'inactive', months: 6 },
      when: { kind: 'all', items: [labelled('old'), labelled('x')] },
      steps: [{ type: 'archive' }, { type: 'add_label', label: 'done' }],
    },
    { type: 'notify', to: 'owner', text: 'Done.' },
  ],
};

describe('a For each step and its arm (spec 121, wave AU5)', () => {
  const chain = toChain(sweep);

  it('makes the cards of an arm follow their For each step, its conditions before its steps', () => {
    expect(chain.cards.map((c) => c.kind)).toEqual([
      'trigger',
      'action',
      'condition',
      'condition',
      'action',
      'action',
      'action',
    ]);
    expect(chain.cards.map((c) => armOf(c))).toEqual([
      undefined,
      undefined,
      'card-1',
      'card-1',
      'card-1',
      'card-1',
      undefined,
    ]);
    expect(blockAt(chain, 1)).toHaveLength(5);
    expect(blockAt(chain, 6)).toHaveLength(1);
  });

  it('gives the same rule back, and keeps the arm in the numbers of the server', () => {
    expect(toDefinition(chain)).toEqual(sweep);
    expect(canonical(toDefinition(chain))).toBe(canonical(sweep));
    expect(chain.cards.map((_, i) => stepNumber(chain, i))).toEqual([null, 0, null, null, null, null, 1]);
  });

  it('keeps the conditions of an arm as the one tree a client saved', () => {
    const single: Definition = {
      ...sweep,
      actions: [
        { ...sweep.actions[0], when: { kind: 'any', items: [labelled('a'), labelled('b')] } } as never,
      ],
    };
    expect(toChain(single).cards.map((c) => c.kind)).toEqual([
      'trigger',
      'action',
      'group',
      'action',
      'action',
    ]);
    expect(toDefinition(toChain(single))).toEqual(single);
  });

  it('shows a sweep of pages of a disabled owner that changes their owner, as one arm of cards', () => {
    const newOwner: Definition = {
      trigger: { kind: 'schedule', every: 'weekly', at: '07:00' },
      actions: [
        {
          type: 'for_each',
          set: { kind: 'owner_disabled' },
          steps: [{ type: 'set_owner', target_id: '00000000-0000-4000-8000-000000000001' }],
        },
      ],
    };
    const cards = toChain(newOwner);
    expect(cards.cards.map((c) => [c.kind, armOf(c)])).toEqual([
      ['trigger', undefined],
      ['action', undefined],
      ['action', 'card-1'],
    ]);
    expect(toDefinition(cards)).toEqual(newOwner);
    // The person of the inner step is missing: the problem is on the inner card, not on the For each card.
    const placed = placeProblems(cards, [{ step: 0, message: 'm', where: 'step/0/step/0' }]);
    expect(placed.byCard.map((list) => list.length)).toEqual([0, 0, 1]);
  });

  it('keeps a For each step another client put inside an arm, with what it holds', () => {
    const nested: Definition = {
      trigger: { kind: 'manual' },
      actions: [
        {
          type: 'for_each',
          set: { kind: 'owner_disabled' },
          steps: [{ type: 'for_each', set: { kind: 'owner_disabled' }, steps: [{ type: 'archive' }] }],
        },
      ],
    };
    expect(toDefinition(toChain(nested))).toEqual(nested);
    expect(toChain(nested).cards.map((c) => c.kind)).toEqual(['trigger', 'action', 'action']);
  });

  it('is a placeholder until a set is chosen, and is then left out with nothing in it', () => {
    const { chain: added, index } = addAfter(toChain(rule), 5, 'for_each');
    expect(placeholderCount(added)).toBe(1);
    expect(isPlaceholder(added.cards[index] as Card)).toBe(true);
    expect(toDefinition(added)).toEqual(rule);
    expect(kindsAfter(added, index)).toEqual([]);
    expect(kindsAfter(added, index, 'arm')).toEqual([]);
  });

  it('refuses the order of an arm that a rule cannot have', () => {
    const [trigger, forEach, c1, c2, a1, a2, notify] = chain.cards as [
      Card,
      Card,
      Card,
      Card,
      Card,
      Card,
      Card,
    ];
    expect(orderRefusal([trigger, forEach, c1, c2, a1, a2, notify])).toBeNull();
    expect(orderRefusal([trigger, forEach, a1, c1, c2, a2, notify])).toBe('wrong_group');
    expect(orderRefusal([trigger, notify, c1, forEach])).toBe('wrong_group');
    expect(orderRefusal([trigger, forEach, notify, a1])).toBe('wrong_group');
    expect(orderRefusal([forEach, trigger])).toBe('above_trigger');
  });
});

describe('adding a step in an arm', () => {
  const chain = toChain(sweep);

  it('offers what fits at each place: the arm before its conditions, after them, after its steps and below it', () => {
    expect(kindsAfter(chain, 1, 'arm')).toEqual(['condition']);
    expect(kindsAfter(chain, 3, 'arm')).toEqual(['condition', 'action']);
    expect(kindsAfter(chain, 5, 'arm')).toEqual(['action']);
    expect(kindsAfter(chain, 5, 'top')).toEqual(['for_each', 'action']);
    expect(kindsAfter(chain, 1, 'top')).toEqual(['for_each', 'action']);
  });

  it('offers no place below the arm after a card that is not its last, and none inside after a plain card', () => {
    expect(kindsAfter(chain, 3, 'top')).toEqual([]);
    expect(kindsAfter(chain, 6, 'arm')).toEqual([]);
    expect(kindsAfter(chain, 0, 'arm')).toEqual([]);
  });

  it('puts a step of an arm in its arm, and a step below it after the whole arm', () => {
    const inside = addAfter(chain, 5, 'action', 'arm');
    expect(inside.index).toBe(6);
    expect(armOf(inside.chain.cards[6] as Card)).toBe('card-1');
    const below = addAfter(chain, 1, 'action', 'top');
    expect(below.index).toBe(6);
    expect(armOf(below.chain.cards[6] as Card)).toBeUndefined();
    expect(toDefinition(inside.chain)).toEqual(sweep);
    expect(toDefinition(below.chain)).toEqual(sweep);
  });

  it('never puts a For each step in an arm, and nothing follows a placeholder in it', () => {
    expect(addAfter(chain, 5, 'for_each', 'arm').chain).toBe(chain);
    const inside = addAfter(chain, 5, 'action', 'arm').chain;
    expect(kindsAfter(inside, 6, 'arm')).toEqual([]);
    expect(kindsAfter(inside, 6, 'top')).toEqual([]);
    expect(kindsAfter(inside, 1, 'top')).toEqual([]);
  });
});

describe('removing and copying a For each step', () => {
  const chain = toChain(sweep);

  it('removes the step with its arm, and Undo puts both back where they were', () => {
    const removed = removeAt(chain, 1);
    expect(removed.cards.map((c) => c.key)).toEqual(['card-0', 'card-6']);
    expect(toDefinition(restoreAt(removed, 1, blockAt(chain, 1)))).toEqual(sweep);
  });

  it('puts nothing back inside a For each step that has been removed since', () => {
    const inner = chain.cards[5];
    if (!inner) throw new Error('the inner step is missing');
    const without = removeAt(removeAt(chain, 5), 1);
    expect(restoreAt(without, 1, [inner])).toBe(without);
  });

  it('removes one card of an arm alone', () => {
    expect(removeAt(chain, 4).cards).toHaveLength(6);
    expect(toDefinition(removeAt(chain, 4)).actions[0]?.steps).toEqual([
      { type: 'add_label', label: 'done' },
    ]);
  });

  it('copies the step with its arm below it, in an arm of its own and with keys of its own', () => {
    const copied = copyAt(chain, 1);
    expect(copied.index).toBe(6);
    const rule = toDefinition(copied.chain);
    expect(rule.actions).toHaveLength(3);
    expect(rule.actions[1]).toEqual(sweep.actions[0]);
    const keys = copied.chain.cards.map((c) => c.key);
    expect(new Set(keys).size).toBe(keys.length);
    expect(copied.chain.cards.slice(7, 11).every((c) => armOf(c) === copied.chain.cards[6]?.key)).toBe(true);
  });

  it('copies a card of an arm inside that arm, right after it', () => {
    const copied = copyAt(chain, 4);
    expect(copied.index).toBe(5);
    expect(armOf(copied.chain.cards[5] as Card)).toBe('card-1');
    expect(toDefinition(copied.chain).actions[0]?.steps).toHaveLength(3);
  });
});

describe('the place of a card of an arm', () => {
  const chain = toChain(sweep);

  it('names the step by its own place inside the step that holds it', () => {
    expect(chain.cards.map((_, i) => whereOf(chain, i))).toEqual([
      null,
      'step/0',
      'step/0/condition/0',
      'step/0/condition/1',
      'step/0/step/0',
      'step/0/step/1',
      'step/1',
    ]);
  });

  it('says where the check lists the values of a card', () => {
    expect(chain.cards.map((_, i) => valuesPlace(chain, i))).toEqual([
      null,
      'step/0',
      'step/0/conditions',
      'step/0/conditions',
      'step/0/step/0',
      'step/0/step/1',
      'step/1',
    ]);
    expect(valuesPlace(toChain(rule), 1)).toBe('conditions');
  });

  it('counts the place of a card among those of its own arm', () => {
    expect(placeOf(chain, 5)).toEqual({ place: 2, of: 2 });
    expect(placeOf(chain, 3)).toEqual({ place: 2, of: 2 });
    expect(placeOf(chain, 6)).toEqual({ place: 2, of: 2 });
  });

  it('puts each problem of an arm on the card it is about', () => {
    const placed = placeProblems(chain, [
      { step: 0, message: 'm', where: 'step/0/set' },
      { step: 0, message: 'm', where: 'step/0/steps' },
      { step: 0, message: 'm', where: 'step/0/condition/1' },
      { step: 0, message: 'm', where: 'step/0/conditions' },
      { step: 0, message: 'm', where: 'step/0/step/1' },
      { step: 1, message: 'm', where: 'step/1' },
    ]);
    expect(placed.byCard.map((list) => list.length)).toEqual([0, 2, 1, 2, 0, 1, 1]);
    expect(placed.general).toHaveLength(0);
  });

  it('shows a problem of an arm card that is not there on the For each step, and never on the main line', () => {
    const plain = placeProblems(toChain(rule), [{ step: 1, message: 'm', where: 'step/1/conditions' }]);
    expect(plain.byCard.map((list) => list.length)).toEqual([0, 0, 0, 0, 1, 0]);
  });

  it('says that a card went into an arm or out of one, as a move', () => {
    const out = moveTo(chain, 5, 6).chain;
    expect(armOf(out.cards[5] as Card)).toBeUndefined();
    expect(changeBetween(chain, out)).toMatchObject({ kind: 'moved', card: { key: 'card-5' } });
  });
});

describe('the canonical form of a definition', () => {
  it('is the same for the server order and the order the cards make', () => {
    const stored = {
      trigger: { kind: 'page.published' },
      conditions: labelled('a'),
      actions: [{ type: 'add_label', label: 'x' }],
    };
    const made: Definition = {
      trigger: { kind: 'page.published', every: '' },
      actions: [{ label: 'x', type: 'add_label', text: '', older_days: 0 }],
      conditions: { value: 'a', kind: 'has_label', items: [] },
    };
    expect(canonical(made)).toBe(canonical(stored));
  });

  it('differs when a value changes, and keeps an empty list of actions', () => {
    expect(canonical(rule)).not.toBe(canonical({ ...rule, actions: [{ type: 'archive' }] }));
    expect(canonical({ trigger: { kind: 'manual' }, actions: [] })).toContain('"actions":[]');
  });
});

describe('what a change of the chain was', () => {
  const chain = toChain(rule);

  it('names the card that was added', () => {
    const { chain: next } = addAfter(chain, 5, 'action');
    expect(changeBetween(chain, next)).toEqual({ kind: 'added', card: next.cards[6] });
  });

  it('names the card that was removed', () => {
    expect(changeBetween(chain, removeAt(chain, 4))).toEqual({ kind: 'removed', card: chain.cards[4] });
  });

  it('names the card that was moved, wherever it went', () => {
    expect(changeBetween(chain, moveTo(chain, 5, 3).chain)).toMatchObject({
      kind: 'moved',
      card: { key: 'card-5' },
    });
    expect(changeBetween(chain, moveTo(chain, 3, 6).chain)).toMatchObject({
      kind: 'moved',
      card: { key: 'card-3' },
    });
  });

  it('names the card whose settings changed', () => {
    const next = setCard(chain, 4, {
      kind: 'action',
      key: 'card-4',
      action: { type: 'add_label', label: 'y' },
    });
    expect(changeBetween(chain, next)).toMatchObject({ kind: 'changed', card: { key: 'card-4' } });
  });

  it('is nothing for two states that are the same', () => {
    expect(changeBetween(chain, chain)).toEqual({ kind: 'none' });
    expect(changeBetween(chain, { ...chain, cards: [...chain.cards] })).toEqual({ kind: 'none' });
  });
});

describe('the number of a step, as the server counts it', () => {
  it('counts the actions that are saved, from 0, and leaves the trigger and conditions out', () => {
    const chain = toChain(rule);
    expect(chain.cards.map((_, i) => stepNumber(chain, i))).toEqual([null, null, null, 0, 1, 2]);
  });

  it('does not count a step whose type is not chosen yet, as the server never saw it', () => {
    const made = addAfter(toChain(rule), 3, 'action').chain;
    expect(made.cards.map((_, i) => stepNumber(made, i))).toEqual([null, null, null, 0, null, 1, 2]);
  });

  it('finds the step of a number, and none for a number that is not there', () => {
    const chain = toChain(rule);
    const second = stepCard(chain, 1);
    expect(second?.kind === 'action' ? second.action.type : '').toBe('add_label');
    expect(stepCard(chain, 3)).toBeUndefined();
    expect(stepCard(chain, -1)).toBeUndefined();
  });
});
