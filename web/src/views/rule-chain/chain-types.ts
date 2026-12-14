// SPDX-License-Identifier: Apache-2.0
// The type of a step of the chain, and what a card becomes when its type is chosen (PLT-145 to
// PLT-147). Pure, so that choosing a type can be tested: a card keeps its key and the arm it is in.
import { FOR_EACH, FOR_EACH_SETS, QUERY_LANGUAGE, type Condition } from '../rule-definition';
import { armOf, freshSet, isForEach, type Card } from './chain-model';

/** A condition just chosen: its kind, and what its kind needs to start from. */
export function freshCondition(kind: string): Condition {
  return kind === 'query' ? { kind, language: QUERY_LANGUAGE } : { kind };
}

/** The type a card has: its trigger, condition kind or action type, or the set of a For each step. */
export function typeOf(card: Card): string {
  switch (card.kind) {
    case 'trigger':
      return card.trigger.kind;
    case 'action':
      return isForEach(card) ? (card.action.set?.kind ?? '') : card.action.type;
    default:
      return card.condition.kind;
  }
}

/** The card a chosen type makes, keeping the values that still apply (point 15). */
function chosen(card: Card, id: string): Card {
  switch (card.kind) {
    case 'trigger':
      return { ...card, trigger: { kind: id } };
    case 'action': {
      // The types of a For each step are its sets (PLT-146); the steps of its arm stay as they are.
      if (!isForEach(card)) {
        return { ...card, action: { type: id, ...(card.action.text ? { text: card.action.text } : {}) } };
      }
      const kind = FOR_EACH_SETS.find((set) => set === id);
      return kind ? { ...card, action: { type: FOR_EACH, set: freshSet(kind) } } : card;
    }
    default:
      if (id === 'any') return { kind: 'group', key: card.key, condition: { kind: 'any', items: [] } };
      return {
        kind: 'condition',
        key: card.key,
        condition: {
          ...freshCondition(id),
          ...(card.condition.value ? { value: card.condition.value } : {}),
        },
      };
  }
}

/** The card a chosen type makes. It stays in the arm the card was in: a type never moves a step. */
export function withType(card: Card, id: string): Card {
  const made = chosen(card, id);
  const arm = armOf(card);
  return arm === undefined || made.kind === 'trigger' ? made : { ...made, arm };
}
