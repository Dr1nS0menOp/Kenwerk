// SPDX-License-Identifier: Apache-2.0
// The fix in one step of PLT-174 (spec 121, AU13): when the trigger gives no page, the conditions and
// the steps that need one go inside a For each step over every page of the space. Pure, so the fix is
// tested; the draft keeps it in its history, so Undo takes it back.
import { FOR_EACH } from '../rule-definition';
import { family, isForEach, isInArm, isPlaceholder, type Card, type Chain } from './chain-model';

/** The steps that act on no page, as the server's needsPage says (internal/automation/definition.go). */
const PAGELESS_ACTIONS = ['find_pages', 'new_from_template', 'webhook', 'chat'];

function needsPage(card: Card): boolean {
  return card.kind === 'action' && !isForEach(card) && !PAGELESS_ACTIONS.includes(card.action.type);
}

/** Whether a card on the main line moves into the sweep: a condition, or a step that acts on a page. */
function moves(card: Card): boolean {
  if (card.kind === 'trigger' || isInArm(card) || isPlaceholder(card)) return false;
  return family(card) === 'condition' || needsPage(card);
}

/**
 * Whether the fix can be offered: something on the main line needs a page, and the rule holds neither
 * a For each step, whose arm the moved steps could not join, nor a Find pages step, which a rule that
 * goes through a scope may not hold.
 */
export function canSweepTheSpace(chain: Chain): boolean {
  const top = chain.cards.filter((card) => !isInArm(card));
  if (top.some((card) => isForEach(card) || (card.kind === 'action' && card.action.type === 'find_pages'))) {
    return false;
  }
  return chain.cards.some(moves);
}

/**
 * The chain with its conditions and the steps that need a page inside a new For each step over every
 * page of the space, where the first of those steps stood. Steps that need no page stay where they
 * were, around it; the conditions keep the way they are stored, now as those of the arm.
 */
export function sweepTheSpace(chain: Chain): Chain {
  if (!canSweepTheSpace(chain)) return chain;
  const key = `card-${chain.nextKey}`;
  const moved = chain.cards.filter(moves);
  const conditions = moved
    .filter((card) => family(card) === 'condition')
    .map((card) => ({ ...card, arm: key }));
  const steps = moved.filter((card) => family(card) === 'action').map((card) => ({ ...card, arm: key }));
  const sweep: Card = {
    kind: 'action',
    key,
    action: { type: FOR_EACH, set: { kind: 'scope', of: 'space' } },
  };
  const block: Card[] = [sweep, ...conditions, ...steps];
  const kept = chain.cards.filter((card) => !moves(card));
  // The For each step stands where the first moved step stood among the steps that stay.
  const firstStep = chain.cards.findIndex((card) => moves(card) && family(card) === 'action');
  const before =
    firstStep < 0 ? kept.length : kept.filter((card) => chain.cards.indexOf(card) < firstStep).length;
  const cards = [...kept.slice(0, before), ...block, ...kept.slice(before)];
  return {
    ...chain,
    cards,
    conditionRoot: 'all',
    armRoots: { ...chain.armRoots, [key]: chain.conditionRoot },
    nextKey: chain.nextKey + 1,
  };
}
