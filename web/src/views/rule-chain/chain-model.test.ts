// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import {
  ACTIONS,
  CONDITION_KINDS,
  DANGEROUS_ACTIONS,
  RULE_TEMPLATES,
  TRIGGERS,
  type Definition,
} from '../rule-definition';
import {
  addAfter,
  canonical,
  changeBetween,
  copyAt,
  dropRefusal,
  dropSlot,
  emptyChain,
  kindsAfter,
  landingIndex,
  mayMove,
  moveAt,
  moveTo,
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
} from './chain-model';

const labelled = (label: string) => ({ kind: 'has_label', value: label });

const rule: Definition = {
  trigger: { kind: 'page.published' },
  conditions: { kind: 'all', items: [labelled('a'), labelled('b')] },
  actions: [{ type: 'find_pages' }, { type: 'add_label', label: 'x' }, { type: 'archive' }],
};

describe('a rule as cards and back', () => {
  it('gives the same definition for every template', () => {
    for (const template of RULE_TEMPLATES) {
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
  it('offers a condition and an action after the trigger and the last condition', () => {
    const chain = toChain(rule);
    expect(kindsAfter(chain, 0)).toEqual(['condition']);
    expect(kindsAfter(chain, 2)).toEqual(['condition', 'action']);
    expect(kindsAfter(toChain({ ...rule, conditions: undefined }), 0)).toEqual(['condition', 'action']);
  });

  it('offers only an action after an action, until conditions after actions exist (E1)', () => {
    expect(kindsAfter(toChain(rule), 3)).toEqual(['action']);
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
    expect(card && toDefinition(restoreAt(removed, 4, card))).toEqual(rule);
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

describe('moving a step', () => {
  it('cannot move the first condition up, or the last action down', () => {
    const chain = toChain(rule);
    expect(mayMove(chain, 1, -1)).toBe(false);
    expect(mayMove(chain, 5, 1)).toBe(false);
    expect(mayMove(chain, 0, 1)).toBe(false);
  });

  it('keeps a condition among the conditions and an action among the actions', () => {
    const chain = toChain(rule);
    expect(mayMove(chain, 2, 1)).toBe(false);
    expect(mayMove(chain, 3, -1)).toBe(false);
    expect(moveAt(chain, 2, 1).chain).toBe(chain);
  });

  it('moves a step one place and says where it went', () => {
    const { chain, index } = moveAt(toChain(rule), 4, 1);
    expect(index).toBe(5);
    expect(toDefinition(chain).actions.map((a) => a.type)).toEqual(['find_pages', 'archive', 'add_label']);
    expect(placeOf(chain, 5)).toEqual({ place: 3, of: 3 });
    const swapped = moveAt(toChain(rule), 2, -1).chain;
    expect(toDefinition(swapped).conditions).toEqual({ kind: 'all', items: [labelled('b'), labelled('a')] });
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

  it('marks a For each step that holds a dangerous step in its arm', () => {
    const { chain } = addAfter(toChain(rule), 4, 'action');
    const marked = placeDangerous(chain, [{ step: 1, where: 'step/1/step/0', type: 'archive' }]);
    expect(marked).toEqual([false, false, false, false, true, false, true]);
  });

  it('never marks the trigger or a condition, whatever number the check gives', () => {
    expect(placeDangerous(toChain(rule), [{ step: 0, where: 'step/0', type: 'copy' }]).slice(0, 3)).toEqual([
      false,
      false,
      false,
    ]);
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

// The chain of `rule`: 0 trigger, 1 and 2 conditions, 3 to 5 actions. A slot is the gap before a card.
describe('dragging a step into a slot', () => {
  const chain = toChain(rule);
  const order = (c: typeof chain) => c.cards.map((card) => card.key.replace('card-', '')).join(' ');

  it('never lets the trigger be dragged, and says so', () => {
    for (const slot of [0, 1, 3, 6]) expect(dropRefusal(chain, 0, slot)).toBe('trigger_stays');
    expect(dropRefusal(chain, 9, 1)).toBe('trigger_stays');
    expect(moveTo(chain, 0, 3).chain).toBe(chain);
  });

  it('refuses a place above the trigger', () => {
    expect(dropRefusal(chain, 1, 0)).toBe('above_trigger');
    expect(dropRefusal(chain, 5, 0)).toBe('above_trigger');
    expect(moveTo(chain, 5, 0).chain).toBe(chain);
  });

  it('refuses a place outside the chain', () => {
    expect(dropRefusal(chain, 1, -1)).toBe('nowhere');
    expect(dropRefusal(chain, 1, chain.cards.length + 1)).toBe('nowhere');
    expect(dropRefusal(chain, 1, 1.5)).toBe('nowhere');
  });

  it('keeps the conditions above the actions: a condition may not go below an action, nor an action above a condition', () => {
    expect(dropRefusal(chain, 1, 4)).toBe('wrong_group');
    expect(dropRefusal(chain, 2, 6)).toBe('wrong_group');
    expect(dropRefusal(chain, 3, 1)).toBe('wrong_group');
    expect(dropRefusal(chain, 5, 2)).toBe('wrong_group');
    expect(moveTo(chain, 1, 4).chain).toBe(chain);
  });

  it('allows the last place of its own kind, at the edge between the kinds', () => {
    expect(dropRefusal(chain, 1, 3)).toBeNull();
    expect(dropRefusal(chain, 3, 3)).toBeNull();
    expect(dropRefusal(chain, 3, 6)).toBeNull();
    expect(dropRefusal(chain, 5, 3)).toBeNull();
  });

  it('counts the gaps beside the step as its own place, and leaves the chain as it is', () => {
    expect(dropRefusal(chain, 4, 4)).toBeNull();
    expect(dropRefusal(chain, 4, 5)).toBeNull();
    expect(moveTo(chain, 4, 4)).toEqual({ chain, index: 4 });
    expect(moveTo(chain, 4, 5).chain).toBe(chain);
  });

  it('puts a step into a slot above it, and says where it landed', () => {
    const moved = moveTo(chain, 5, 3);
    expect(moved.index).toBe(3);
    expect(order(moved.chain)).toBe('0 1 2 5 3 4');
    expect(toDefinition(moved.chain).actions.map((a) => a.type)).toEqual([
      'archive',
      'find_pages',
      'add_label',
    ]);
  });

  it('puts a step into a slot below it, and says where it landed', () => {
    const moved = moveTo(chain, 3, 6);
    expect(moved.index).toBe(5);
    expect(order(moved.chain)).toBe('0 1 2 4 5 3');
  });

  it('moves a condition among the conditions, as Move up does', () => {
    const dragged = moveTo(chain, 2, 1);
    expect(order(dragged.chain)).toBe('0 2 1 3 4 5');
    expect(dragged.chain).toEqual(moveAt(chain, 2, -1).chain);
  });

  it('keeps every card and its key', () => {
    const moved = moveTo(chain, 5, 3).chain;
    expect([...moved.cards.map((c) => c.key)].sort()).toEqual([...chain.cards.map((c) => c.key)].sort());
  });

  it('says the index a step lands on', () => {
    expect(landingIndex(5, 3)).toBe(3);
    expect(landingIndex(3, 6)).toBe(5);
    expect(landingIndex(3, 3)).toBe(3);
    expect(landingIndex(3, 4)).toBe(3);
  });
});

describe('the slot under the pointer', () => {
  const middles = [10, 30, 50, 70];

  it('is the number of cards whose middle lies above the pointer', () => {
    expect(dropSlot(middles, 0)).toBe(0);
    expect(dropSlot(middles, 11)).toBe(1);
    expect(dropSlot(middles, 60)).toBe(3);
    expect(dropSlot(middles, 500)).toBe(4);
  });

  it('puts a pointer exactly on a middle before that card', () => {
    expect(dropSlot(middles, 30)).toBe(1);
  });

  it('has no slot but 0 for no cards', () => {
    expect(dropSlot([], 40)).toBe(0);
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
