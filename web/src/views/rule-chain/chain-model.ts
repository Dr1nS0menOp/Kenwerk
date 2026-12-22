// SPDX-License-Identifier: Apache-2.0
// A rule as a chain of cards (spec 091), apart from how it looks: a definition becomes cards
// and back, and steps are added, copied and removed. Pure, so every rule is tested. Where a step
// may go, and moving it, is in chain-moves.ts.
//
// Today's model holds the trigger, then the conditions, then the actions (E1): a condition
// never follows an action, so conditions move among conditions and actions among actions.
//
// A For each step (spec 121, wave AU5) is an action card followed by the cards of its arm: its
// conditions, then its steps. The list stays flat, so a card is still found by its place in it;
// each card of an arm names the For each card that holds it (`arm`).
import {
  DANGEROUS_ACTIONS,
  FOR_EACH,
  type Condition,
  type DangerousStep,
  type Definition,
  type Problem,
  type RuleAction,
  type RuleSet,
  type Trigger,
} from '../rule-definition';

export type Card =
  | { kind: 'trigger'; key: string; trigger: Trigger }
  | { kind: 'condition'; key: string; condition: Condition; arm?: string }
  | { kind: 'group'; key: string; condition: Condition; arm?: string }
  | { kind: 'action'; key: string; action: RuleAction; arm?: string };

export type CardKind = Card['kind'];

/** What a step added after another can be. A group is made from a condition's settings. */
export type AddKind = 'condition' | 'for_each' | 'action';

/** Where a step goes: on the main line, or inside the arm of a For each step. */
export type Depth = 'top' | 'arm';

/** How the conditions of a rule, or of an arm, are stored: as an all group of cards, or as one tree. */
export type ConditionRoot = 'all' | 'single';

export interface Chain {
  cards: Card[];
  /**
   * How the conditions are stored: as an all group of the cards, or as the one tree a card
   * holds, as another client may have saved it. Kept, so cards and back give the same rule.
   */
  conditionRoot: ConditionRoot;
  /** The same for the conditions (`when`) of each For each step, by the key of its card. */
  armRoots: Record<string, ConditionRoot>;
  spaces?: string[];
  /** The number of the next card made, so every card keeps its key while the chain changes. */
  nextKey: number;
}

const GROUP_KINDS = ['all', 'any', 'not'];

export function isGroup(condition: Condition): boolean {
  return GROUP_KINDS.includes(condition.kind);
}

/** The key of the For each card that holds a card, if it is in an arm. */
export function armOf(card: Card): string | undefined {
  return card.kind === 'trigger' ? undefined : card.arm;
}

/** The trigger the rule has now, or "" while none is chosen. */
export function triggerKindOf(chain: Chain): string {
  const first = chain.cards[0];
  return first?.kind === 'trigger' ? first.trigger.kind : '';
}

/** Whether a card is inside the arm of a For each step. */
export function isInArm(card: Card): boolean {
  return armOf(card) !== undefined;
}

/** Whether a card is a For each step on the main line, even one whose set is not chosen yet. */
export function isForEach(card: Card): boolean {
  return card.kind === 'action' && card.action.type === FOR_EACH && card.arm === undefined;
}

export function depthOf(card: Card): Depth {
  return isInArm(card) ? 'arm' : 'top';
}

/** A card whose type is not chosen yet. It is never saved (point 32). */
export function isPlaceholder(card: Card): boolean {
  switch (card.kind) {
    case 'trigger':
      return card.trigger.kind === '';
    case 'action':
      // A For each step has the sets as its types, so it has none until a set is chosen.
      return card.action.type === '' || (card.action.type === FOR_EACH && !card.action.set?.kind);
    default:
      return card.condition.kind === '';
  }
}

/** The family of a card: a group is a condition. */
export function family(card: Card): 'trigger' | 'condition' | 'action' {
  return card.kind === 'group' ? 'condition' : card.kind;
}

/** The index after the last card of the step at an index: the step itself and, for a For each step, its arm. */
export function blockEnd(chain: Chain, index: number): number {
  const card = chain.cards[index];
  if (!card || !isForEach(card)) return index + 1;
  const stop = chain.cards.findIndex((c, i) => i > index && armOf(c) !== card.key);
  return stop < 0 ? chain.cards.length : stop;
}

/** The cards of the step at an index, with its arm. */
export function blockAt(chain: Chain, index: number): Card[] {
  return chain.cards.slice(index, blockEnd(chain, index));
}

function conditionCard(condition: Condition, key: string, arm: string | undefined): Card {
  const kind = isGroup(condition) ? 'group' : 'condition';
  return arm === undefined ? { kind, key, condition } : { kind, key, condition, arm };
}

/** The cards of a tree of conditions: one for each item of an all group, or one for any other tree. */
function conditionCards(
  tree: Condition | undefined,
  key: () => string,
  arm: string | undefined,
): { cards: Card[]; root: ConditionRoot } {
  if (!tree) return { cards: [], root: 'all' };
  if (tree.kind === 'all' && (tree.items ?? []).length > 0) {
    return { cards: (tree.items ?? []).map((c) => conditionCard(c, key(), arm)), root: 'all' };
  }
  return { cards: [conditionCard(tree, key(), arm)], root: 'single' };
}

/** A For each step without the conditions and steps of its arm, which the cards after it hold. */
function withoutInside(action: RuleAction): RuleAction {
  const rest = { ...action };
  delete rest.when;
  delete rest.steps;
  return rest;
}

/** The cards of an action: itself and, for a For each step, its conditions and its steps. */
function actionCards(action: RuleAction, key: () => string, armRoots: Record<string, ConditionRoot>): Card[] {
  const own = key();
  if (action.type !== FOR_EACH) return [{ kind: 'action', key: own, action }];
  const when = conditionCards(action.when, key, own);
  armRoots[own] = when.root;
  const steps = (action.steps ?? []).map((step): Card => ({
    kind: 'action',
    key: key(),
    action: step,
    arm: own,
  }));
  return [{ kind: 'action', key: own, action: withoutInside(action) }, ...when.cards, ...steps];
}

/** The cards of a definition: the trigger, each condition, each action (a For each step with its arm), in that order. */
export function toChain(definition: Definition): Chain {
  let next = 0;
  const key = () => `card-${next++}`;
  const trigger: Card = { kind: 'trigger', key: key(), trigger: definition.trigger };
  const conditions = conditionCards(definition.conditions, key, undefined);
  const armRoots: Record<string, ConditionRoot> = {};
  const actions = definition.actions.flatMap((action) => actionCards(action, key, armRoots));
  return {
    cards: [trigger, ...conditions.cards, ...actions],
    conditionRoot: conditions.root,
    armRoots,
    spaces: definition.spaces,
    nextKey: next,
  };
}

/** A new rule: only the trigger's placeholder, which the screen selects (PLT-136). */
export function emptyChain(): Chain {
  return {
    cards: [{ kind: 'trigger', key: 'card-0', trigger: { kind: '' } }],
    conditionRoot: 'all',
    armRoots: {},
    nextKey: 1,
  };
}

/** The tree the saved conditions make: the one tree a client saved, or an all group of them. */
function conditionTree(conditions: Condition[], root: ConditionRoot): Condition | undefined {
  const [only] = conditions;
  if (only && conditions.length === 1 && root === 'single') return only;
  return conditions.length > 0 ? { kind: 'all', items: conditions } : undefined;
}

function savedConditions(cards: Card[]): Condition[] {
  return cards.flatMap((card) =>
    (card.kind === 'condition' || card.kind === 'group') && !isPlaceholder(card) ? [card.condition] : [],
  );
}

function savedActions(cards: Card[]): RuleAction[] {
  return cards.flatMap((card) => (card.kind === 'action' && !isPlaceholder(card) ? [card.action] : []));
}

function triggerOf(chain: Chain): Trigger {
  const first = chain.cards[0];
  return first?.kind === 'trigger' ? first.trigger : { kind: '' };
}

/** The For each step at an index as a rule stores it: its set, its conditions and its steps. */
function forEachAction(chain: Chain, index: number, card: Extract<Card, { kind: 'action' }>): RuleAction {
  const arm = blockAt(chain, index).slice(1);
  const action: RuleAction = { ...card.action };
  const when = conditionTree(savedConditions(arm), chain.armRoots[card.key] ?? 'all');
  const steps = savedActions(arm);
  if (when) action.when = when;
  if (steps.length > 0) action.steps = steps;
  return action;
}

/** The actions at the top, in order: a placeholder is left out, with its arm, which it cannot have. */
function topActions(chain: Chain): RuleAction[] {
  const out: RuleAction[] = [];
  chain.cards.forEach((card, i) => {
    if (card.kind !== 'action' || isInArm(card) || isPlaceholder(card)) return;
    out.push(isForEach(card) ? forEachAction(chain, i, card) : card.action);
  });
  return out;
}

/** The definition the cards stand for, without placeholders. */
export function toDefinition(chain: Chain): Definition {
  const top = chain.cards.filter((card) => !isInArm(card));
  const conditions = conditionTree(savedConditions(top), chain.conditionRoot);
  const definition: Definition = { trigger: triggerOf(chain), actions: topActions(chain) };
  if (conditions) definition.conditions = conditions;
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

/**
 * Whether cards stand in an order a rule can have, or why not: the trigger first, then the
 * conditions, then the actions; the cards of an arm follow their For each step, its conditions
 * before its steps. A For each step may be anywhere among the actions (E1).
 */
export function orderRefusal(cards: Card[]): 'above_trigger' | 'wrong_group' | null {
  let phase = 0;
  let open: string | undefined;
  let armStarted = false;
  for (const [i, card] of cards.entries()) {
    if (i === 0) {
      if (card.kind !== 'trigger') return 'above_trigger';
      continue;
    }
    if (card.kind === 'trigger') return 'wrong_group';
    const arm = armOf(card);
    if (arm !== undefined) {
      const isCondition = family(card) === 'condition';
      if (arm !== open || (isCondition && armStarted)) return 'wrong_group';
      armStarted = armStarted || !isCondition;
      continue;
    }
    const rank = family(card) === 'condition' ? 1 : 2;
    if (rank < phase) return 'wrong_group';
    phase = rank;
    open = isForEach(card) ? card.key : undefined;
    armStarted = false;
  }
  return null;
}

/** Where a step added after the card at an index goes, and the arm it joins: null when no such place exists. */
function insertion(
  chain: Chain,
  index: number,
  depth: Depth,
): { at: number; arm: string | undefined } | null {
  const card = chain.cards[index];
  if (!card) return null;
  if (depth === 'arm') {
    const arm = isForEach(card) ? card.key : armOf(card);
    return arm === undefined ? null : { at: index + 1, arm };
  }
  // On the main line a step goes after the whole block, so after the last card of an arm only.
  const at = blockEnd(chain, index);
  return isInArm(card) && at !== index + 1 ? null : { at, arm: undefined };
}

function placeholderFor(kind: AddKind, key: string, arm: string | undefined): Card {
  const inArm = arm === undefined ? {} : { arm };
  switch (kind) {
    case 'condition':
      return { kind: 'condition', key, condition: { kind: '' }, ...inArm };
    case 'for_each':
      return { kind: 'action', key, action: { type: FOR_EACH } };
    default:
      return { kind: 'action', key, action: { type: '' }, ...inArm };
  }
}

function insertAt(chain: Chain, index: number, ...added: Card[]): Chain {
  const cards = [...chain.cards];
  cards.splice(index, 0, ...added);
  return { ...chain, cards };
}

const ADD_KINDS: AddKind[] = ['condition', 'for_each', 'action'];

/**
 * The kinds a step added right after this card may be. Nothing follows a placeholder, and an
 * action may follow the trigger or a condition only where the actions start. Inside an arm there
 * is no For each step (D30). After a For each step, `arm` is its first place inside and `top`
 * the place below it.
 */
export function kindsAfter(chain: Chain, index: number, depth: Depth = 'top'): AddKind[] {
  const card = chain.cards[index];
  const place = insertion(chain, index, depth);
  if (!card || !place || isPlaceholder(card)) return [];
  const before = chain.cards[place.at - 1];
  if (before && isPlaceholder(before)) return [];
  return ADD_KINDS.filter(
    (kind) =>
      !(kind === 'for_each' && depth === 'arm') &&
      orderRefusal(insertAt(chain, place.at, placeholderFor(kind, 'probe', place.arm)).cards) === null,
  );
}

/** Puts a placeholder of a kind right after a card. Returns the chain unchanged if it may not go there. */
export function addAfter(
  chain: Chain,
  index: number,
  kind: AddKind,
  depth: Depth = 'top',
): { chain: Chain; index: number } {
  const place = insertion(chain, index, depth);
  if (!place || !kindsAfter(chain, index, depth).includes(kind)) return { chain, index };
  const card = placeholderFor(kind, `card-${chain.nextKey}`, place.arm);
  return { chain: { ...insertAt(chain, place.at, card), nextKey: chain.nextKey + 1 }, index: place.at };
}

/** Replaces the card at an index, keeping its key. */
export function setCard(chain: Chain, index: number, card: Card): Chain {
  return { ...chain, cards: chain.cards.map((c, i) => (i === index ? card : c)) };
}

/** Takes a step away, with its arm if it has one. The trigger cannot be removed: it is changed instead. */
export function removeAt(chain: Chain, index: number): Chain {
  const card = chain.cards[index];
  if (!card || card.kind === 'trigger') return chain;
  const end = blockEnd(chain, index);
  return { ...chain, cards: chain.cards.filter((_, i) => i < index || i >= end) };
}

/**
 * Puts a removed step back where it was, with its arm, for Undo. When the chain changed since, so
 * that the place no longer is one (the For each step it was in is gone), nothing is put back: a
 * step must never come back outside the order a rule can have.
 */
export function restoreAt(chain: Chain, index: number, cards: Card[]): Chain {
  const restored = insertAt(chain, Math.min(index, chain.cards.length), ...cards);
  return orderRefusal(restored.cards) === null ? restored : chain;
}

/** Whether a step can be copied: not the trigger, and not a placeholder. */
export function mayCopy(chain: Chain, index: number): boolean {
  const card = chain.cards[index];
  return card !== undefined && card.kind !== 'trigger' && !isPlaceholder(card);
}

/** Puts a copy with the same settings right after a step; a For each step is copied with its arm. */
export function copyAt(chain: Chain, index: number): { chain: Chain; index: number } {
  const card = chain.cards[index];
  if (!card || !mayCopy(chain, index)) return { chain, index };
  const block = blockAt(chain, index);
  let next = chain.nextKey;
  const keys = new Map(block.map((c) => [c.key, `card-${next++}`]));
  const copies = block.map((c): Card => {
    const copy = structuredClone({ ...c, key: keys.get(c.key) ?? c.key });
    const arm = armOf(c);
    // A card of the copied arm joins the new arm; a card copied alone stays in its own arm.
    return arm !== undefined && copy.kind !== 'trigger' ? { ...copy, arm: keys.get(arm) ?? arm } : copy;
  });
  const armRoots = { ...chain.armRoots };
  const root = chain.armRoots[card.key];
  const copiedKey = keys.get(card.key);
  if (root && copiedKey) armRoots[copiedKey] = root;
  // The copy follows the block of the step: a step of an arm is its own block, so its copy stays in the arm.
  const at = blockEnd(chain, index);
  return { chain: { ...insertAt(chain, at, ...copies), armRoots, nextKey: next }, index: at };
}

/** The place of a step among the steps of its kind and arm, from 1, and how many there are. */
export function placeOf(chain: Chain, index: number): { place: number; of: number } {
  const card = chain.cards[index];
  if (!card) return { place: 0, of: 0 };
  const same = chain.cards.flatMap((c, i) =>
    family(c) === family(card) && armOf(c) === armOf(card) ? [i] : [],
  );
  return { place: same.indexOf(index) + 1, of: same.length };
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

/** A card that stands in another arm than before, in the same order: it went into an arm or out of one. */
function crossedCard(before: Chain, after: Chain): Card | undefined {
  return after.cards.find((card, i) => {
    const was = before.cards[i];
    return was !== undefined && armOf(card) !== armOf(was);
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
  const crossed = crossedCard(before, after);
  if (crossed) return { kind: 'moved', card: crossed };
  const changed = after.cards.find((card, i) => JSON.stringify(card) !== JSON.stringify(before.cards[i]));
  return changed ? { kind: 'changed', card: changed } : { kind: 'none' };
}

/** Whether a page step after this card acts on the pages a Find pages step found. */
export function afterFind(chain: Chain, index: number): boolean {
  return chain.cards.slice(0, index).some((c) => c.kind === 'action' && c.action.type === 'find_pages');
}

/** The cards the server counts as steps at the top: actions whose type is chosen, in order. */
function stepCards(chain: Chain): Card[] {
  return chain.cards.filter((card) => card.kind === 'action' && !isInArm(card) && !isPlaceholder(card));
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

/** The indexes of the saved cards of a family, at the top or in the arm of the For each step at an index. */
function savedIndexes(chain: Chain, family_: 'condition' | 'action', arm: string | undefined): number[] {
  return chain.cards.flatMap((card, i) =>
    family(card) === family_ && armOf(card) === arm && !isPlaceholder(card) ? [i] : [],
  );
}

/** The place the server names a step or an arm condition by: step/2, step/2/step/0 or step/2/condition/1. */
export function whereOf(chain: Chain, index: number): string | null {
  const card = chain.cards[index];
  if (!card || isPlaceholder(card) || card.kind === 'trigger') return null;
  const arm = armOf(card);
  const owner = arm === undefined ? -1 : chain.cards.findIndex((c) => c.key === arm);
  const outer = stepNumber(chain, owner);
  if (arm === undefined) return card.kind === 'action' ? `step/${stepNumber(chain, index) ?? -1}` : null;
  if (outer === null) return null;
  const place = savedIndexes(chain, family(card) === 'condition' ? 'condition' : 'action', arm).indexOf(
    index,
  );
  return `step/${outer}/${family(card) === 'condition' ? 'condition' : 'step'}/${place}`;
}

/** The place the check lists the values a card may use under: step/2, step/2/step/0, conditions or step/2/conditions. */
export function valuesPlace(chain: Chain, index: number): string | null {
  const card = chain.cards[index];
  if (!card || card.kind === 'trigger') return null;
  if (family(card) === 'action') return whereOf(chain, index);
  const arm = armOf(card);
  if (arm === undefined) return 'conditions';
  const outer = stepNumber(
    chain,
    chain.cards.findIndex((c) => c.key === arm),
  );
  return outer === null ? null : `step/${outer}/conditions`;
}

/**
 * Which cards are dangerous steps (spec 121, PLT-177): those of a type that is always dangerous,
 * at once, and those the server's check names by place, such as a copy into another space. A step
 * inside the arm of a For each step is named by its own place, so its own card is marked and the
 * For each card is not.
 */
export function placeDangerous(chain: Chain, dangerous: DangerousStep[]): boolean[] {
  const named = new Set(dangerous.map((d) => d.where));
  return chain.cards.map((card, i) => {
    if (card.kind !== 'action' || isPlaceholder(card)) return false;
    const where = whereOf(chain, i);
    return DANGEROUS_ACTIONS.includes(card.action.type) || (where !== null && named.has(where));
  });
}

/** Problems on each card, and those of the rule as a whole, from the server's `where`. */
export interface PlacedProblems {
  byCard: Problem[][];
  general: Problem[];
}

/** The cards a problem of a place belongs to, as indexes. */
function targetsOf(chain: Chain, where: string): (number | undefined)[] {
  const [part, number, inner, innerNumber] = where.split('/');
  const at = Number(number);
  const conditions = savedIndexes(chain, 'condition', undefined);
  const owner = stepCards(chain)[at];
  const ownerIndex = owner ? chain.cards.indexOf(owner) : undefined;
  const arm = owner && isForEach(owner) ? owner.key : undefined;
  switch (part) {
    case 'trigger':
      return [0];
    case 'conditions':
      return conditions;
    case 'condition':
      return [conditions[at]];
    case 'step':
      break;
    default:
      return [];
  }
  const inArm = (kind: 'condition' | 'action') => (arm === undefined ? [] : savedIndexes(chain, kind, arm));
  const inside = Number(innerNumber);
  // A place inside an arm that holds no such card is shown on the card of its For each step.
  const found =
    inner === 'conditions'
      ? inArm('condition')
      : inner === 'condition'
        ? [inArm('condition')[inside]]
        : inner === 'step'
          ? [inArm('action')[inside]]
          : [];
  return found.some((i) => i !== undefined) ? found : [ownerIndex];
}

/**
 * Puts each problem on its card. A condition or step number counts saved cards only, because
 * the check saw the definition without placeholders.
 */
export function placeProblems(chain: Chain, problems: Problem[]): PlacedProblems {
  const byCard: Problem[][] = chain.cards.map(() => []);
  const general: Problem[] = [];
  for (const problem of problems) {
    const found = targetsOf(chain, problem.where ?? '').filter((i): i is number => i !== undefined);
    if (found.length === 0) general.push(problem);
    for (const i of found) byCard[i]?.push(problem);
  }
  return { byCard, general };
}

/** The set a For each step just given a type starts from: what its kind needs to be a set at all. */
export function freshSet(kind: RuleSet['kind']): RuleSet {
  switch (kind) {
    case 'inactive':
      return { kind, months: 6 };
    case 'scope':
      return { kind, of: 'space' };
    default:
      return { kind };
  }
}
