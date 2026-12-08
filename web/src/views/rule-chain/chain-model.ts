// SPDX-License-Identifier: Apache-2.0
// A rule as a chain of cards (spec 091), apart from how it looks: a definition becomes cards
// and back, and steps are added, copied, removed and moved. Pure, so every rule is tested.
//
// Today's model holds the trigger, then the conditions, then the actions (E1): a condition
// never follows an action, so conditions move among conditions and actions among actions.
import {
  DANGEROUS_ACTIONS,
  type Condition,
  type DangerousStep,
  type Definition,
  type Problem,
  type RuleAction,
  type Trigger,
} from '../rule-definition';

export type Card =
  | { kind: 'trigger'; key: string; trigger: Trigger }
  | { kind: 'condition'; key: string; condition: Condition }
  | { kind: 'group'; key: string; condition: Condition }
  | { kind: 'action'; key: string; action: RuleAction };

export type CardKind = Card['kind'];

/** What a step added after another can be. A group is made from a condition's settings. */
export type AddKind = 'condition' | 'action';

export interface Chain {
  cards: Card[];
  /**
   * How the conditions are stored: as an all group of the cards, or as the one tree a card
   * holds, as another client may have saved it. Kept, so cards and back give the same rule.
   */
  conditionRoot: 'all' | 'single';
  spaces?: string[];
  /** The number of the next card made, so every card keeps its key while the chain changes. */
  nextKey: number;
}

const GROUP_KINDS = ['all', 'any', 'not'];

export function isGroup(condition: Condition): boolean {
  return GROUP_KINDS.includes(condition.kind);
}

/** A card whose type is not chosen yet. It is never saved (point 32). */
export function isPlaceholder(card: Card): boolean {
  switch (card.kind) {
    case 'trigger':
      return card.trigger.kind === '';
    case 'action':
      return card.action.type === '';
    default:
      return card.condition.kind === '';
  }
}

function conditionCard(condition: Condition, key: string): Card {
  return isGroup(condition) ? { kind: 'group', key, condition } : { kind: 'condition', key, condition };
}

/** The cards of a definition: the trigger, each condition, each action, in that order. */
export function toChain(definition: Definition): Chain {
  const conditions = definition.conditions;
  let conditionCards: Condition[] = [];
  let conditionRoot: Chain['conditionRoot'] = 'all';
  if (conditions && conditions.kind === 'all' && (conditions.items ?? []).length > 0) {
    conditionCards = conditions.items ?? [];
  } else if (conditions) {
    conditionCards = [conditions];
    conditionRoot = 'single';
  }
  let next = 0;
  const key = () => `card-${next++}`;
  const cards: Card[] = [
    { kind: 'trigger', key: key(), trigger: definition.trigger },
    ...conditionCards.map((c) => conditionCard(c, key())),
    ...definition.actions.map((action): Card => ({ kind: 'action', key: key(), action })),
  ];
  return { cards, conditionRoot, spaces: definition.spaces, nextKey: next };
}

/** A new rule: only the trigger's placeholder, which the screen selects (PLT-136). */
export function emptyChain(): Chain {
  return {
    cards: [{ kind: 'trigger', key: 'card-0', trigger: { kind: '' } }],
    conditionRoot: 'all',
    nextKey: 1,
  };
}

function savedConditions(chain: Chain): Condition[] {
  return chain.cards.flatMap((card) =>
    (card.kind === 'condition' || card.kind === 'group') && !isPlaceholder(card) ? [card.condition] : [],
  );
}

function savedActions(chain: Chain): RuleAction[] {
  return chain.cards.flatMap((card) => (card.kind === 'action' && !isPlaceholder(card) ? [card.action] : []));
}

function triggerOf(chain: Chain): Trigger {
  const first = chain.cards[0];
  return first?.kind === 'trigger' ? first.trigger : { kind: '' };
}

/** The definition the cards stand for, without placeholders. */
export function toDefinition(chain: Chain): Definition {
  const conditions = savedConditions(chain);
  const definition: Definition = { trigger: triggerOf(chain), actions: savedActions(chain) };
  const [only] = conditions;
  if (only && conditions.length === 1 && chain.conditionRoot === 'single') {
    definition.conditions = only;
  } else if (conditions.length > 0) {
    definition.conditions = { kind: 'all', items: conditions };
  }
  if (chain.spaces !== undefined) definition.spaces = chain.spaces;
  return definition;
}

/** Whether a stored value is one the server leaves out of what it stores (Go's omitempty). */
function leftOut(key: string, value: unknown): boolean {
  if (value === undefined || value === null || value === '' || value === 0 || value === false) return true;
  // The list of actions is always stored, even empty; every other empty list is left out.
  return Array.isArray(value) && value.length === 0 && key !== 'actions';
}

function cleaned(value: unknown): unknown {
  if (Array.isArray(value)) return value.map(cleaned);
  if (value === null || typeof value !== 'object') return value;
  const out: Record<string, unknown> = {};
  for (const key of Object.keys(value).sort()) {
    const inner = cleaned((value as Record<string, unknown>)[key]);
    if (!leftOut(key, inner)) out[key] = inner;
  }
  return out;
}

/**
 * A definition as the server stores it, as text: keys in order and empty values left out. Two
 * definitions that mean the same give the same text, so "Changes not saved" is only said of a change.
 */
export function canonical(definition: Definition): string {
  return JSON.stringify(cleaned(definition));
}

/** How many steps still need a type chosen. */
export function placeholderCount(chain: Chain): number {
  return chain.cards.filter(isPlaceholder).length;
}

function firstActionIndex(chain: Chain): number {
  const i = chain.cards.findIndex((card) => card.kind === 'action');
  return i < 0 ? chain.cards.length : i;
}

/**
 * The kinds a step added right after this card may be. Nothing follows a placeholder; an action
 * may follow the trigger or a condition only where the actions start.
 */
export function kindsAfter(chain: Chain, index: number): AddKind[] {
  const card = chain.cards[index];
  if (!card || isPlaceholder(card)) return [];
  if (card.kind === 'action') return ['action'];
  return index === firstActionIndex(chain) - 1 ? ['condition', 'action'] : ['condition'];
}

function withKey(chain: Chain, make: (key: string) => Card): { chain: Chain; card: Card } {
  const card = make(`card-${chain.nextKey}`);
  return { chain: { ...chain, nextKey: chain.nextKey + 1 }, card };
}

function insertAt(chain: Chain, index: number, card: Card): Chain {
  const cards = [...chain.cards];
  cards.splice(index, 0, card);
  return { ...chain, cards };
}

/** Puts a placeholder of a kind right after a card. Returns the chain unchanged if it may not go there. */
export function addAfter(chain: Chain, index: number, kind: AddKind): { chain: Chain; index: number } {
  if (!kindsAfter(chain, index).includes(kind)) return { chain, index };
  const made = withKey(chain, (key) =>
    kind === 'action'
      ? { kind: 'action', key, action: { type: '' } }
      : { kind: 'condition', key, condition: { kind: '' } },
  );
  return { chain: insertAt(made.chain, index + 1, made.card), index: index + 1 };
}

/** Replaces the card at an index, keeping its key. */
export function setCard(chain: Chain, index: number, card: Card): Chain {
  return { ...chain, cards: chain.cards.map((c, i) => (i === index ? card : c)) };
}

/** Takes a step away. The trigger cannot be removed: it is changed instead. */
export function removeAt(chain: Chain, index: number): Chain {
  const card = chain.cards[index];
  if (!card || card.kind === 'trigger') return chain;
  return { ...chain, cards: chain.cards.filter((_, i) => i !== index) };
}

/** Puts a removed card back where it was, for Undo. */
export function restoreAt(chain: Chain, index: number, card: Card): Chain {
  return insertAt(chain, Math.min(index, chain.cards.length), card);
}

/** Whether a step can be copied: not the trigger, and not a placeholder. */
export function mayCopy(chain: Chain, index: number): boolean {
  const card = chain.cards[index];
  return card !== undefined && card.kind !== 'trigger' && !isPlaceholder(card);
}

/** Puts a copy with the same settings right after a step. */
export function copyAt(chain: Chain, index: number): { chain: Chain; index: number } {
  const card = chain.cards[index];
  if (!card || !mayCopy(chain, index)) return { chain, index };
  const made = withKey(chain, (key) => structuredClone({ ...card, key }));
  return { chain: insertAt(made.chain, index + 1, made.card), index: index + 1 };
}

function family(card: Card): 'trigger' | 'condition' | 'action' {
  return card.kind === 'group' ? 'condition' : card.kind;
}

/** Whether a step can move one place up (-1) or down (+1): among the steps of its own kind. */
export function mayMove(chain: Chain, index: number, delta: -1 | 1): boolean {
  const card = chain.cards[index];
  const other = chain.cards[index + delta];
  return (
    card !== undefined && other !== undefined && card.kind !== 'trigger' && family(card) === family(other)
  );
}

/** Moves a step one place, or leaves the chain as it is when it cannot move there. */
export function moveAt(chain: Chain, index: number, delta: -1 | 1): { chain: Chain; index: number } {
  if (!mayMove(chain, index, delta)) return { chain, index };
  const cards = [...chain.cards];
  const [card] = cards.splice(index, 1);
  if (card) cards.splice(index + delta, 0, card);
  return { chain: { ...chain, cards }, index: index + delta };
}

/** Why a dragged step may not land at a place; each is said in words, never by colour alone. */
export type DropRefusal = 'trigger_stays' | 'above_trigger' | 'wrong_group' | 'nowhere';

/** The order the cards must keep: the trigger, then the conditions, then the actions (E1). */
function rank(card: Card): number {
  switch (family(card)) {
    case 'trigger':
      return 0;
    case 'condition':
      return 1;
    default:
      return 2;
  }
}

/** Where a card lands when it is put into a slot, which is the gap before the card of that number. */
export function landingIndex(from: number, slot: number): number {
  return slot > from ? slot - 1 : slot;
}

/**
 * Whether a step may be put into a slot, counted from 0 as the gap before the card of that
 * number (so the last slot is after the last card). Null means it may; the same place counts.
 */
export function dropRefusal(chain: Chain, from: number, slot: number): DropRefusal | null {
  const card = chain.cards[from];
  if (!card || card.kind === 'trigger') return 'trigger_stays';
  if (!Number.isInteger(slot) || slot < 0 || slot > chain.cards.length) return 'nowhere';
  if (slot === 0) return 'above_trigger';
  const rest = chain.cards.filter((_, i) => i !== from);
  rest.splice(landingIndex(from, slot), 0, card);
  const ranks = rest.map(rank);
  return ranks.every((r, i) => i === 0 || (ranks[i - 1] ?? 0) <= r) ? null : 'wrong_group';
}

/** Puts a step into a slot, or leaves the chain as it is when it may not go there. */
export function moveTo(chain: Chain, from: number, slot: number): { chain: Chain; index: number } {
  const to = landingIndex(from, slot);
  if (dropRefusal(chain, from, slot) !== null || to === from) return { chain, index: from };
  const cards = [...chain.cards];
  const [card] = cards.splice(from, 1);
  if (card) cards.splice(to, 0, card);
  return { chain: { ...chain, cards }, index: to };
}

/**
 * The slot under a pointer, from where the middles of the cards are on the screen, top to
 * bottom: the slot is the number of cards whose middle lies above the pointer.
 */
export function dropSlot(middles: number[], pointer: number): number {
  return middles.filter((middle) => middle < pointer).length;
}

/** What one step of the history changed, said by the card it concerns. */
export type Change = { kind: 'added' | 'removed' | 'moved' | 'changed'; card: Card } | { kind: 'none' };

function keysOf(chain: Chain): string[] {
  return chain.cards.map((card) => card.key);
}

/** The card that, taken out of both lists, leaves the same order: the one that was moved. */
function movedCard(before: Chain, after: Chain): Card | undefined {
  return after.cards.find((card) => {
    const without = (chain: Chain) => keysOf(chain).filter((key) => key !== card.key);
    return without(before).join() === without(after).join();
  });
}

/** What changed from one state of the chain to the next, for the words Undo and Redo say. */
export function changeBetween(before: Chain, after: Chain): Change {
  const was = new Set(keysOf(before));
  const now = new Set(keysOf(after));
  const added = after.cards.find((card) => !was.has(card.key));
  if (added) return { kind: 'added', card: added };
  const removed = before.cards.find((card) => !now.has(card.key));
  if (removed) return { kind: 'removed', card: removed };
  if (keysOf(before).join() !== keysOf(after).join()) {
    const moved = movedCard(before, after);
    return moved ? { kind: 'moved', card: moved } : { kind: 'none' };
  }
  const changed = after.cards.find((card, i) => JSON.stringify(card) !== JSON.stringify(before.cards[i]));
  return changed ? { kind: 'changed', card: changed } : { kind: 'none' };
}

/** The place of a step among the steps of its kind, from 1, and how many there are. */
export function placeOf(chain: Chain, index: number): { place: number; of: number } {
  const card = chain.cards[index];
  if (!card) return { place: 0, of: 0 };
  const same = chain.cards.flatMap((c, i) => (family(c) === family(card) ? [i] : []));
  return { place: same.indexOf(index) + 1, of: same.length };
}

/** Whether a page step after this card acts on the pages a Find pages step found. */
export function afterFind(chain: Chain, index: number): boolean {
  return chain.cards.slice(0, index).some((c) => c.kind === 'action' && c.action.type === 'find_pages');
}

/** The cards the server counts as steps: actions whose type is chosen, in order. */
function stepCards(chain: Chain): Card[] {
  return chain.cards.filter((card) => card.kind === 'action' && !isPlaceholder(card));
}

/** The number the server gives a card as a step (step/<number>), or null for a card that is no step. */
export function stepNumber(chain: Chain, index: number): number | null {
  const card = chain.cards[index];
  const at = card ? stepCards(chain).indexOf(card) : -1;
  return at < 0 ? null : at;
}

/** The card of the step the server numbers, if there is one. */
export function stepCard(chain: Chain, number: number): Card | undefined {
  return stepCards(chain)[number];
}

/**
 * Which cards are dangerous steps (spec 121, PLT-177): those of a type that is always dangerous,
 * at once, and those the server's check names, such as a copy into another space. The check
 * numbers the saved actions without placeholders, so the cards are counted the same way. A step\n * inside the arm of a For each step is named by the number of that step, so its card is marked.
 */
export function placeDangerous(chain: Chain, dangerous: DangerousStep[]): boolean[] {
  let saved = -1;
  return chain.cards.map((card) => {
    if (card.kind !== 'action' || isPlaceholder(card)) return false;
    saved += 1;
    return DANGEROUS_ACTIONS.includes(card.action.type) || dangerous.some((d) => d.step === saved);
  });
}

/** Problems on each card, and those of the rule as a whole, from the server's `where`. */
export interface PlacedProblems {
  byCard: Problem[][];
  general: Problem[];
}

/**
 * Puts each problem on its card. A condition or step number counts saved cards only, because
 * the check saw the definition without placeholders.
 */
export function placeProblems(chain: Chain, problems: Problem[]): PlacedProblems {
  const byCard: Problem[][] = chain.cards.map(() => []);
  const general: Problem[] = [];
  const saved = (kind: 'condition' | 'action') =>
    chain.cards.flatMap((card, i) => (family(card) === kind && !isPlaceholder(card) ? [i] : []));
  const conditionCards = saved('condition');
  const actionCards = saved('action');
  for (const problem of problems) {
    const [where, number] = (problem.where ?? '').split('/');
    const at = Number(number);
    const targets =
      where === 'trigger'
        ? [0]
        : where === 'conditions'
          ? conditionCards
          : where === 'condition'
            ? [conditionCards[at]]
            : where === 'step'
              ? [actionCards[at]]
              : [];
    const found = targets.filter((i): i is number => i !== undefined);
    if (found.length === 0) general.push(problem);
    for (const i of found) byCard[i]?.push(problem);
  }
  return { byCard, general };
}
