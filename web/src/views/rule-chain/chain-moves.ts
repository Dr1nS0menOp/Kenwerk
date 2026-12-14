// SPDX-License-Identifier: Apache-2.0
// Where a step of the chain may go, and moving it (PLT-139, PLT-166, PLT-138): by one place with
// Move up and Move down, or into a slot by dragging. Both go through the one rule of where cards
// may stand (`orderRefusal`), so a drag, a key and the menu can never disagree. A step moves with
// its arm, and into or out of an arm where the model allows it. Pure, so every move is tested.
import { ARM_FORBIDDEN_ACTIONS } from '../rule-definition';
import { armOf, blockEnd, isForEach, orderRefusal, type Card, type Chain, type Depth } from './chain-model';

/** Why a dragged step may not land at a place; each is said in words, never by colour alone. */
export type DropRefusal =
  'trigger_stays' | 'above_trigger' | 'wrong_group' | 'nowhere' | 'for_each_in_arm' | 'find_in_arm';

/** Where a step lands once it is put into a slot, which is the gap before the card of that number. */
export function landingIndex(from: number, slot: number, size = 1): number {
  // A slot inside the step's own block is the place it already has.
  return slot >= from + size ? slot - size : Math.min(slot, from);
}

/** Cards in a new order, and the place of the step that moved. */
interface Arranged {
  cards: Card[];
  index: number;
}

/** The arm that a step put at an index of these cards would join: that of the card before it. */
function armBefore(cards: Card[], at: number): string | undefined {
  const before = cards[at - 1];
  if (!before) return undefined;
  return isForEach(before) ? before.key : armOf(before);
}

function inArm(card: Card, arm: string | undefined): Card {
  if (card.kind === 'trigger') return card;
  if (arm !== undefined) return { ...card, arm };
  const outside = { ...card };
  delete outside.arm;
  return outside;
}

/** The cards that stay when the step at `from`, with its arm, is lifted out, and how many it was. */
function without(chain: Chain, from: number): { rest: Card[]; size: number } {
  const size = blockEnd(chain, from) - from;
  return { rest: chain.cards.filter((_, i) => i < from || i >= from + size), size };
}

/**
 * The arm a step would join if it were put into a slot: that of the card above the slot, once the
 * step has left its own place. The cards beside the step itself do not count.
 */
export function armAbove(chain: Chain, from: number, slot: number): string | undefined {
  const { rest, size } = without(chain, from);
  return armBefore(rest, landingIndex(from, slot, size));
}

/** The step at `from` put into a slot at a depth, or why it may not go there. */
function arrange(chain: Chain, from: number, slot: number, depth: Depth): Arranged | DropRefusal {
  const card = chain.cards[from];
  if (!card || card.kind === 'trigger') return 'trigger_stays';
  const { rest, size } = without(chain, from);
  const at = landingIndex(from, slot, size);
  const arm = depth === 'arm' ? armBefore(rest, at) : undefined;
  if (depth === 'arm') {
    if (isForEach(card)) return 'for_each_in_arm';
    if (card.kind === 'action' && ARM_FORBIDDEN_ACTIONS.includes(card.action.type)) return 'find_in_arm';
    if (arm === undefined) return 'wrong_group';
  }
  const block = chain.cards.slice(from, from + size).map((c, i) => (i === 0 ? inArm(c, arm) : c));
  const cards = [...rest.slice(0, at), ...block, ...rest.slice(at)];
  return orderRefusal(cards) ?? { cards, index: at };
}

/**
 * Whether a step may be put into a slot at a depth, counted from 0 as the gap before the card of
 * that number (so the last slot is after the last card). Null means it may; the same place counts.
 */
export function dropRefusal(
  chain: Chain,
  from: number,
  slot: number,
  depth: Depth = 'top',
): DropRefusal | null {
  const card = chain.cards[from];
  if (!card || card.kind === 'trigger') return 'trigger_stays';
  if (!Number.isInteger(slot) || slot < 0 || slot > chain.cards.length) return 'nowhere';
  const arranged = arrange(chain, from, slot, depth);
  return typeof arranged === 'string' ? arranged : null;
}

/** What a list of cards is, in order and arms, so two arrangements can be told apart. */
function arrangementId(cards: Card[]): string {
  return cards.map((card) => `${card.key}>${armOf(card) ?? ''}`).join();
}

/** Puts a step into a slot at a depth, or leaves the chain as it is when it may not go there. */
export function moveTo(
  chain: Chain,
  from: number,
  slot: number,
  depth: Depth = 'top',
): { chain: Chain; index: number } {
  if (dropRefusal(chain, from, slot, depth) !== null) return { chain, index: from };
  const arranged = arrange(chain, from, slot, depth);
  if (typeof arranged === 'string') return { chain, index: from };
  // The same cards in the same arms are no move: leaving an arm from its last place changes no index.
  if (arrangementId(arranged.cards) === arrangementId(chain.cards)) return { chain, index: from };
  return { chain: { ...chain, cards: arranged.cards }, index: arranged.index };
}

const DEPTHS: Depth[] = ['arm', 'top'];

/**
 * The next arrangement a step can take one place up (-1) or down (+1): the places it may stand,
 * in the order of the screen, where a gap that ends an arm offers the arm's last place before the
 * place below it. A step so reaches every place a drag does, one place at a time (WCAG 2.5.7).
 */
function neighbour(chain: Chain, index: number, delta: -1 | 1): Arranged | null {
  const seen = new Set<string>();
  const places: Arranged[] = [];
  for (let slot = 1; slot <= chain.cards.length; slot++) {
    for (const depth of DEPTHS) {
      const arranged = arrange(chain, index, slot, depth);
      if (typeof arranged === 'string' || seen.has(arrangementId(arranged.cards))) continue;
      seen.add(arrangementId(arranged.cards));
      places.push(arranged);
    }
  }
  const here = places.findIndex((place) => arrangementId(place.cards) === arrangementId(chain.cards));
  return here < 0 ? null : (places[here + delta] ?? null);
}

/** Whether a step can move one place up (-1) or down (+1), also into or out of an arm. */
export function mayMove(chain: Chain, index: number, delta: -1 | 1): boolean {
  return neighbour(chain, index, delta) !== null;
}

/** Moves a step one place, or leaves the chain as it is when it cannot move there. */
export function moveAt(chain: Chain, index: number, delta: -1 | 1): { chain: Chain; index: number } {
  const next = neighbour(chain, index, delta);
  return next ? { chain: { ...chain, cards: next.cards }, index: next.index } : { chain, index };
}

/**
 * The slot under a pointer, from where the middles of the cards are on the screen, top to
 * bottom: the slot is the number of cards whose middle lies above the pointer.
 */
export function dropSlot(middles: number[], pointer: number): number {
  return middles.filter((middle) => middle < pointer).length;
}

/** Where the pointer is across the chain: over the arm of a For each step, or on the main line. */
export type Beside = 'arm' | 'line';

/**
 * The depth a pointer means at a slot. Most gaps allow one depth. The gap at the end of an arm, and
 * the one in an empty arm, allow both, and there the pointer says which: beside the arm or not.
 */
export function slotDepth(chain: Chain, from: number, slot: number, beside: Beside): Depth {
  const fits = DEPTHS.filter((depth) => dropRefusal(chain, from, slot, depth) === null);
  const [only] = fits;
  if (only && fits.length === 1) return only;
  return beside === 'arm' ? 'arm' : 'top';
}
