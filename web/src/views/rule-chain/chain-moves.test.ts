// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import type { Definition } from '../rule-definition';
import { addAfter, armOf, placeOf, toChain, toDefinition, type Card, type Chain } from './chain-model';
import {
  armAbove,
  dropRefusal,
  dropSlot,
  landingIndex,
  mayMove,
  moveAt,
  moveTo,
  slotDepth,
} from './chain-moves';

const labelled = (label: string) => ({ kind: 'has_label', value: label });

const rule: Definition = {
  trigger: { kind: 'page.published' },
  conditions: { kind: 'all', items: [labelled('a'), labelled('b')] },
  actions: [{ type: 'find_pages' }, { type: 'add_label', label: 'x' }, { type: 'archive' }],
};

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

// The chain of `rule`: 0 trigger, 1 and 2 conditions, 3 to 5 actions. A slot is the gap before a card.
describe('dragging a step into a slot', () => {
  const chain = toChain(rule);
  const order = (c: Chain) => c.cards.map((card) => card.key.replace('card-', '')).join(' ');

  it('never lets the trigger be dragged, and says so', () => {
    for (const slot of [0, 1, 3, 6]) expect(dropRefusal(chain, 0, slot)).toBe('trigger_stays');
    expect(dropRefusal(chain, 9, 1)).toBe('trigger_stays');
    // The trigger is named before a slot that is not one: it is what the person tried to move.
    expect(dropRefusal(chain, 0, -1)).toBe('trigger_stays');
    expect(dropRefusal(chain, 0, chain.cards.length + 5)).toBe('trigger_stays');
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

  it('says the index of a step with an arm, which moves as one block', () => {
    expect(landingIndex(2, 7, 3)).toBe(4);
    expect(landingIndex(4, 1, 3)).toBe(1);
    expect(landingIndex(2, 3, 3)).toBe(2);
    expect(landingIndex(2, 4, 3)).toBe(2);
    expect(landingIndex(2, 5, 3)).toBe(2);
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

// The chain of `sweep`: 0 trigger, 1 For each, 2 and 3 its conditions, 4 and 5 its steps, 6 and 7 two actions.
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
    { type: 'add_comment', text: 'Hello' },
  ],
};

const arms = (chain: Chain) => chain.cards.map((c: Card) => (armOf(c) ? 'in' : 'top')).join(' ');
const keys = (chain: Chain) => chain.cards.map((c) => c.key.replace('card-', '')).join(' ');

describe('dragging into and out of an arm', () => {
  const chain = toChain(sweep);

  it('puts a step of the main line into the arm at its end, by the depth of the pointer', () => {
    expect(dropRefusal(chain, 6, 6, 'arm')).toBeNull();
    const moved = moveTo(chain, 6, 6, 'arm');
    expect(keys(moved.chain)).toBe('0 1 2 3 4 5 6 7');
    expect(arms(moved.chain)).toBe('top top in in in in in top');
    expect(moved.index).toBe(6);
    expect(toDefinition(moved.chain).actions[0]?.steps).toHaveLength(3);
  });

  it('puts a step of the arm out of it, below it, without changing the number of its place', () => {
    const moved = moveTo(chain, 5, 6, 'top');
    expect(arms(moved.chain)).toBe('top top in in in top top top');
    expect(moved.chain).not.toBe(chain);
    expect(toDefinition(moved.chain).actions.map((a) => a.type)).toEqual([
      'for_each',
      'add_label',
      'notify',
      'add_comment',
    ]);
  });

  it('puts a step of the arm out of it above the For each step, and between its conditions refuses', () => {
    const above = moveTo(chain, 4, 1, 'top');
    expect(keys(above.chain)).toBe('0 4 1 2 3 5 6 7');
    expect(dropRefusal(chain, 4, 3, 'arm')).toBe('wrong_group');
    expect(dropRefusal(chain, 4, 2, 'top')).toBe('wrong_group');
  });

  it('refuses a step between the For each step and its arm, and a condition among the steps of an arm', () => {
    expect(dropRefusal(chain, 6, 2, 'top')).toBe('wrong_group');
    expect(dropRefusal(chain, 6, 4, 'top')).toBe('wrong_group');
    expect(dropRefusal(chain, 3, 5, 'arm')).toBe('wrong_group');
  });

  it('takes a For each step with its arm, as one block, and keeps the arm with it', () => {
    const moved = moveTo(chain, 1, 8, 'top');
    expect(keys(moved.chain)).toBe('0 6 7 1 2 3 4 5');
    expect(moved.index).toBe(3);
    expect(toDefinition(moved.chain).actions.map((a) => a.type)).toEqual([
      'notify',
      'add_comment',
      'for_each',
    ]);
    expect(toDefinition(moved.chain).actions[2]).toEqual(sweep.actions[0]);
  });

  it('counts the gaps inside the block of a For each step as its own place', () => {
    for (const slot of [1, 2, 3, 4, 5, 6]) expect(moveTo(chain, 1, slot, 'top').chain).toBe(chain);
    expect(dropRefusal(chain, 1, 3, 'top')).toBeNull();
  });

  it('never puts a For each step into an arm, and says why', () => {
    expect(dropRefusal(chain, 1, 8, 'arm')).toBe('for_each_in_arm');
    const second = addAfter(chain, 7, 'for_each').chain;
    expect(dropRefusal(second, 8, 6, 'arm')).toBe('for_each_in_arm');
  });

  it('never puts Find pages into an arm, and says why', () => {
    const withFind = toChain({
      ...sweep,
      actions: [{ type: 'find_pages' }, ...sweep.actions],
    });
    expect(dropRefusal(withFind, 1, 7, 'arm')).toBe('find_in_arm');
  });

  it('refuses an arm where there is no For each step above', () => {
    expect(dropRefusal(chain, 7, 7, 'arm')).toBe('wrong_group');
    expect(dropRefusal(chain, 7, 1, 'arm')).toBe('wrong_group');
  });
});

describe('the depth a pointer means at a slot', () => {
  const chain = toChain(sweep);

  it('is the only depth that fits where only one fits', () => {
    expect(slotDepth(chain, 4, 1, 'arm')).toBe('top');
    expect(slotDepth(chain, 6, 5, 'line')).toBe('arm');
  });

  it('follows the pointer at the end of an arm, where both fit', () => {
    expect(slotDepth(chain, 6, 6, 'arm')).toBe('arm');
    expect(slotDepth(chain, 6, 6, 'line')).toBe('top');
    expect(slotDepth(chain, 5, 6, 'arm')).toBe('arm');
    expect(slotDepth(chain, 5, 6, 'line')).toBe('top');
  });

  it('follows the pointer where nothing fits, so the refusal is the one of that place', () => {
    expect(slotDepth(chain, 2, 8, 'arm')).toBe('arm');
    expect(slotDepth(chain, 2, 8, 'line')).toBe('top');
    expect(dropRefusal(chain, 2, 8, slotDepth(chain, 2, 8, 'arm'))).toBe('wrong_group');
  });
});

describe('moving a step one place into and out of an arm (WCAG 2.5.7)', () => {
  const chain = toChain(sweep);

  it('takes a step below the arm into the arm at its end, and then up through it', () => {
    const into = moveAt(chain, 6, -1);
    expect(arms(into.chain)).toBe('top top in in in in in top');
    expect(into.index).toBe(6);
    const up = moveAt(into.chain, 6, -1);
    expect(keys(up.chain)).toBe('0 1 2 3 4 6 5 7');
    expect(arms(up.chain)).toBe('top top in in in in in top');
  });

  it('takes a step up through the whole arm, and out above the For each step', () => {
    const into = moveAt(chain, 6, -1).chain;
    const first = moveAt(moveAt(into, 6, -1).chain, 5, -1).chain;
    expect(keys(first)).toBe('0 1 2 3 6 4 5 7');
    expect(mayMove(first, 4, -1)).toBe(true);
    const out = moveAt(first, 4, -1);
    expect(keys(out.chain)).toBe('0 6 1 2 3 4 5 7');
    expect(arms(out.chain)).toBe('top top top in in in in top');
  });

  it('takes the last step of an arm out of it below, and the first step of one out above', () => {
    const below = moveAt(chain, 5, 1);
    expect(arms(below.chain)).toBe('top top in in in top top top');
    expect(keys(below.chain)).toBe('0 1 2 3 4 5 6 7');
    const above = moveAt(chain, 4, -1);
    expect(arms(above.chain)).toBe('top top top in in in top top');
    expect(keys(above.chain)).toBe('0 4 1 2 3 5 6 7');
  });

  it('moves a For each step past the steps of the main line, with its arm', () => {
    const moved = moveAt(chain, 1, 1);
    expect(keys(moved.chain)).toBe('0 6 1 2 3 4 5 7');
    expect(moved.index).toBe(2);
    expect(mayMove(chain, 1, -1)).toBe(false);
    expect(mayMove(moveAt(moveAt(chain, 1, 1).chain, 2, 1).chain, 3, 1)).toBe(false);
  });

  it('keeps a condition of an arm among the conditions, or takes it out above the For each step', () => {
    const out = moveAt(chain, 2, -1);
    expect(keys(out.chain)).toBe('0 2 1 3 4 5 6 7');
    expect(arms(out.chain)).toBe('top top top in in in top top');
    expect(mayMove(chain, 3, 1)).toBe(false);
    expect(keys(moveAt(chain, 3, -1).chain)).toBe('0 1 3 2 4 5 6 7');
  });

  it('reaches every place a drag does, in the order of the screen', () => {
    let at = 6;
    let now = chain;
    const seen: string[] = [arms(now)];
    for (let i = 0; i < 12 && mayMove(now, at, -1); i++) {
      const next = moveAt(now, at, -1);
      now = next.chain;
      at = next.index;
      seen.push(arms(now));
    }
    expect(seen).toEqual([
      'top top in in in in top top',
      'top top in in in in in top',
      'top top in in in in in top',
      'top top in in in in in top',
      'top top top in in in in top',
    ]);
  });
});

describe('the arm a step would join at a slot', () => {
  const chain = toChain(sweep);

  it('is the arm of the card above the slot, or the For each step itself above its first place', () => {
    expect(armAbove(chain, 6, 6)).toBe('card-1');
    expect(armAbove(chain, 6, 2)).toBe('card-1');
    expect(armAbove(chain, 6, 8)).toBeUndefined();
    expect(armAbove(chain, 6, 1)).toBeUndefined();
  });

  it('does not count the step itself as the card above it', () => {
    // Slot 6 is the gap just below step 5, the last of the arm; once it has left, the card above is step 4.
    expect(armAbove(chain, 5, 6)).toBe('card-1');
    // Slot 7 is the gap below the first action of the main line. That action is lifted, so the card
    // above the gap is the last step of the arm, not the action itself.
    expect(armAbove(chain, 6, 7)).toBe('card-1');
    expect(armAbove(chain, 7, 8)).toBeUndefined();
  });
});
