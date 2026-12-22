// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import en from '../../locales/en.json';
import {
  ACTIONS,
  FOR_EACH_SETS,
  COMPARISONS,
  CONDITION_KINDS,
  PAGE_FIELDS,
  PERSON_KINDS,
  TRIGGERS,
  comparisonsOfField,
  type Condition,
  type RuleAction,
  type RuleSet,
} from '../rule-definition';
import type { Card } from './chain-model';
import {
  actsOnPage,
  cardSentence,
  kindKey,
  lookOf,
  problemKey,
  titleKey,
  wordKind,
  type Sentence,
} from './sentences';

/** The words under a key, with the plural forms i18next picks from a count. */
function words(key: string, count?: number): string | undefined {
  const find = (k: string) =>
    k
      .split('.')
      .reduce<unknown>(
        (o, p) => (o && typeof o === 'object' ? (o as Record<string, unknown>)[p] : undefined),
        en,
      );
  const plain = find(key);
  if (typeof plain === 'string') return plain;
  const plural = find(`${key}_${count === 1 ? 'one' : 'other'}`);
  return typeof plural === 'string' ? plural : undefined;
}

/** Checks that a sentence exists, is not blank, and names exactly the values it is given. */
function expectWhole(sentence: Sentence) {
  const count = typeof sentence.values.count === 'number' ? sentence.values.count : undefined;
  const text = words(sentence.key, count);
  expect(text, sentence.key).toBeTruthy();
  expect(text?.trim(), sentence.key).not.toBe('');
  const named = new Set([...(text ?? '').matchAll(/\{\{(\w+)\}\}/g)].map((m) => m[1]));
  for (const name of Object.keys(sentence.values)) {
    if (name !== 'count') expect(named.has(name), `${sentence.key} names ${name}`).toBe(true);
  }
  for (const name of named)
    expect((name ?? '') in sentence.values, `${sentence.key} gets ${name ?? ''}`).toBe(true);
  for (const value of Object.values(sentence.values)) {
    if (typeof value === 'object') expect(words(value.key), value.key).toBeTruthy();
  }
}

const trigger = (kind: string, more: Partial<{ every: string; at: string }> = {}): Card => ({
  kind: 'trigger',
  key: 'k',
  trigger: { kind, ...more },
});
const condition = (c: Condition): Card => ({ kind: 'condition', key: 'k', condition: c });
const action = (a: RuleAction): Card => ({ kind: 'action', key: 'k', action: a });
const ID = '0190a0a0-0000-7000-8000-000000000001';

/** A condition of each kind with everything its card needs. */
function filledCondition(kind: string): Condition {
  switch (kind) {
    case 'compare':
      return { kind, first: '{page.title}', compare: 'contains', second: 'draft' };
    case 'page':
      return { kind, criteria: [{ field: 'title', value: 'x' }] };
    case 'person':
      return { kind, who: 'author', people: [ID] };
    case 'query':
      return { kind, language: 'search', value: 'label:review' };
    default:
      return { kind, value: ID, days: 3 };
  }
}

const filledActions: RuleAction[] = ACTIONS.map((type) => ({
  type,
  text: 'Hello',
  label: 'x',
  to: 'group',
  target_id: ID,
  parent_id: ID,
  title: 'T',
  older_days: 3,
  address: 'https://example.com/x',
  restricted: 'view',
  mode: type === 'set_review' ? 'set' : 'close',
  days: 30,
}));

describe('the title of every card', () => {
  it('exists for every trigger, condition kind and action type', () => {
    for (const kind of TRIGGERS) expect(words(titleKey(trigger(kind))), kind).toBeTruthy();
    for (const kind of [...CONDITION_KINDS, 'any', 'all', 'not']) {
      expect(words(titleKey(condition({ kind }))), kind).toBeTruthy();
    }
    for (const type of ACTIONS) expect(words(titleKey(action({ type }))), type).toBeTruthy();
    for (const card of [trigger(''), condition({ kind: '' }), action({ type: '' })]) {
      expect(words(titleKey(card))).toBeTruthy();
    }
  });

  it('has its kind in words for screen readers', () => {
    for (const card of [trigger('manual'), condition({ kind: 'has_label' }), action({ type: 'archive' })]) {
      expect(words(kindKey(card))).toBeTruthy();
    }
  });
});

describe('the second line of every card', () => {
  it('is a whole sentence for every trigger, filled and not', () => {
    for (const kind of TRIGGERS)
      expectWhole(cardSentence(trigger(kind, { every: 'daily', at: '09:00' }), {}));
    for (const every of ['hourly', 'daily', 'weekly', 'monthly']) {
      expectWhole(cardSentence(trigger('schedule', { every, at: '09:00' }), {}));
    }
    expectWhole(cardSentence(trigger('schedule'), {}));
    expectWhole(cardSentence(trigger('schedule', { every: 'daily' }), {}));
    expectWhole(cardSentence(trigger(''), {}));
  });

  it('is a whole sentence for every condition kind, filled and empty', () => {
    for (const kind of CONDITION_KINDS) {
      const filled = cardSentence(condition(filledCondition(kind)), { [ID]: 'Plan' });
      expectWhole(filled);
      expect(filled.tone).toBe('muted');
      const empty = cardSentence(condition({ kind }), {});
      expectWhole(empty);
      expect(empty.tone).toBe('needs');
    }
    for (const kind of ['all', 'any', 'not']) {
      expectWhole(
        cardSentence(
          { kind: 'group', key: 'k', condition: { kind, items: [{ kind: 'has_label', value: 'a' }] } },
          {},
        ),
      );
      expectWhole(cardSentence({ kind: 'group', key: 'k', condition: { kind, items: [] } }, {}));
    }
  });

  it('is a whole sentence for every action type, filled and empty', () => {
    for (const a of filledActions) {
      const filled = cardSentence(action(a), { [ID]: 'Editors' });
      expectWhole(filled);
      expect(filled.tone, a.type).not.toBe('needs');
      expectWhole(cardSentence(action({ type: a.type }), {}));
    }
    for (const to of ['owner', 'author', 'user', 'person'])
      expectWhole(cardSentence(action({ type: 'notify', to, target_id: ID, text: 'x' }), {}));
    expectWhole(
      cardSentence(
        action({ type: 'new_from_template', mode: 'trigger_space', target_id: ID, title: 'T' }),
        {},
      ),
    );
    expectWhole(cardSentence(action({ type: 'move', space_id: ID }), {}));
    expectWhole(cardSentence(action({ type: 'restrict', restricted: 'edit', target_id: ID }), {}));
    expectWhole(cardSentence(action({ type: 'find_pages', label: 'x' }), {}));
    expectWhole(cardSentence(action({ type: 'find_pages', older_days: 1 }), {}));
    expectWhole(cardSentence(action({ type: '' }), {}));
  });

  it('says what a comparison compares, and what is missing from it', () => {
    const compare = (c: Partial<Condition>) => cardSentence(condition({ kind: 'compare', ...c }), {});
    expect(compare({}).key).toBe('ruleChain.line.needs_first');
    expect(compare({ first: 'a', compare: 'contains' }).key).toBe('ruleChain.line.needs_second');
    expect(compare({ first: 'a', compare: 'equals' }).key).toBe('ruleChain.line.condition_compare_empty');
    expect(compare({ first: 'a', compare: 'not_equals' }).key).toBe(
      'ruleChain.line.condition_compare_filled',
    );
    expect(compare({ first: 'a', second: 'b' }).values.how).toEqual({ key: 'ruleChain.compare.equals' });
    for (const how of COMPARISONS) {
      expectWhole(compare({ first: 'a', compare: how, second: 'b' }));
    }
  });

  it('says what a page, person or query condition lacks', () => {
    const lacks = (c: Condition) => cardSentence(condition(c), {}).key;
    expect(lacks({ kind: 'page' })).toBe('ruleChain.line.needs_criteria');
    expect(lacks({ kind: 'person', people: [ID] })).toBe('ruleChain.line.needs_who');
    expect(lacks({ kind: 'person', who: 'owner' })).toBe('ruleChain.line.needs_subjects');
    expect(lacks({ kind: 'query', language: 'search', value: '  ' })).toBe('ruleChain.line.needs_query');
    for (const who of PERSON_KINDS) {
      expectWhole(cardSentence(condition({ kind: 'person', who, groups: [ID] }), {}));
    }
  });

  it('is a whole sentence for each way of the review and comment steps', () => {
    for (const a of [
      action({ type: 'set_review', mode: 'clear' }),
      action({ type: 'set_review', mode: 'set', days: 1 }),
      action({ type: 'comments_closed', mode: 'open' }),
      action({ type: 'comments_closed', mode: 'close' }),
      action({ type: 'ask_approval' }),
      action({ type: 'ask_approval', text: 'Please look' }),
    ]) {
      const sentence = cardSentence(a, {});
      expectWhole(sentence);
      expect(sentence.tone).toBe('plain');
    }
  });

  it('says what is missing for the new page steps', () => {
    const missing = (a: RuleAction) => cardSentence(action(a), {}).key;
    expect(missing({ type: 'rename', title: ' ' })).toBe('ruleChain.line.needs_new_title');
    expect(missing({ type: 'set_review' })).toBe('ruleChain.line.needs_review');
    expect(missing({ type: 'set_review', mode: 'set' })).toBe('ruleChain.line.needs_review_days');
    expect(missing({ type: 'set_review', mode: 'set', days: 0 })).toBe('ruleChain.line.needs_review_days');
    expect(missing({ type: 'comments_closed', mode: 'shut' })).toBe('ruleChain.line.needs_comments');
  });

  it('says what is missing for a step not fully set up', () => {
    expect(cardSentence(action({ type: 'add_label' }), {}).key).toBe('ruleChain.line.needs_label');
    expect(cardSentence(action({ type: 'notify', to: 'owner' }), {}).key).toBe('ruleChain.line.needs_text');
    expect(cardSentence(action({ type: 'notify', text: 'x' }), {}).key).toBe(
      'ruleChain.line.needs_recipient',
    );
  });
});

describe('the words of a query that cannot be understood', () => {
  it('exist for every reason the search gives', () => {
    const reasons = [
      'empty',
      'unclosed_quote',
      'unclosed_bracket',
      'unexpected_bracket',
      'empty_group',
      'missing_term',
      'empty_field',
      'unknown_field',
      'field_not_allowed',
      'filter_in_choice',
      'filter_negated',
      'filter_twice',
      'leading_wildcard',
      'word_without_letters',
      'wildcard_in_quotes',
      'too_many_words',
      'too_many_wildcards',
    ];
    for (const reason of reasons) expect(words(`ruleChain.queryReason.${reason}`), reason).toBeTruthy();
  });

  it('exist for every comparison, field and report of the new conditions', () => {
    for (const how of COMPARISONS) expect(words(`ruleChain.compare.${how}`), how).toBeTruthy();
    for (const kind of PERSON_KINDS) {
      expect(words(`ruleChain.whoOption.${kind}`), kind).toBeTruthy();
      expect(words(`ruleChain.who.${kind}`), kind).toBeTruthy();
    }
    for (const field of Object.keys(PAGE_FIELDS)) {
      expect(words(`ruleChain.pageField.${field}`), field).toBeTruthy();
      for (const how of comparisonsOfField(field)) {
        const family = PAGE_FIELDS[field];
        const key = ['people', 'flag', 'date'].includes(family ?? '')
          ? `ruleChain.criterionHow.${family}_${how}`
          : `ruleChain.compare.${how}`;
        expect(words(key), key).toBeTruthy();
      }
    }
    const unjudged = [
      'not_comparable',
      'value_missing',
      'pattern_too_long',
      'pattern_not_valid',
      'no_person',
      'query_not_understood',
      'author_not_allowed',
    ];
    for (const reason of unjudged) {
      for (const prefix of ['outcome', 'report', 'note']) {
        expect(words(`rules2.${prefix}_${reason}`), `${prefix}_${reason}`).toBeTruthy();
      }
    }
    expect(words('rules2.warning_actor_is_tester')).toBeTruthy();
  });
});

describe('what a card may name', () => {
  it('never shows an id, and says so when the viewer may not see what it names', () => {
    const below = cardSentence(condition({ kind: 'below_page', value: ID }), {});
    expect(below.values.name).toEqual({ key: 'ruleChain.unseen.page' });
    expect(JSON.stringify(below)).not.toContain(ID);
    const moved = cardSentence(action({ type: 'move', parent_id: ID }), {});
    expect(moved.values.name).toEqual({ key: 'ruleChain.unseen.page' });
  });

  it('names what the viewer may see, from the check', () => {
    expect(cardSentence(condition({ kind: 'below_page', value: ID }), { [ID]: 'Plan' }).values.name).toBe(
      'Plan',
    );
  });
});

describe('a page step after Find pages', () => {
  it('acts on each page found; a step without a page does not', () => {
    expect(actsOnPage(action({ type: 'add_label', label: 'x' }))).toBe(true);
    expect(actsOnPage(action({ type: 'webhook' }))).toBe(false);
    expect(actsOnPage(action({ type: 'find_pages' }))).toBe(false);
    expect(words('ruleChain.onEachFound')).toBeTruthy();
  });
});

describe('the words of a problem', () => {
  it('exist for every code the server gives', () => {
    const codes = [
      'choose_trigger',
      'choose_every',
      'give_time',
      'too_deep',
      'group_empty',
      'not_takes_one',
      'give_days',
      'choose_subject',
      'needs_value',
      'not_a_condition',
      'conditions_need_page',
      'no_actions',
      'too_many_steps',
      'needs_page',
      'text_too_long',
      'choose_recipient',
      'choose_place',
      'choose_template',
      'needs_title',
      'choose_restriction',
      'choose_group',
      'give_label',
      'give_status',
      'choose_owner',
      'unknown_value',
      'value_not_given',
      'value_outside_text',
      'write_text',
      'choose_host',
      'not_an_action',
      'group_gone',
      'needs_first',
      'choose_comparison',
      'needs_second',
      'pattern_too_long',
      'pattern_not_valid',
      'needs_criteria',
      'too_many_criteria',
      'choose_field',
      'choose_people',
      'choose_flag',
      'give_date',
      'choose_who',
      'choose_subjects',
      'choose_language',
      'query_too_long',
      'query_not_understood',
      'too_many_queries',
      'person_needs_actor',
      'give_new_title',
      'choose_review',
      'give_review_days',
      'choose_comments',
      'choose_set',
      'choose_months',
      'choose_related',
      'criterion_twice',
      'not_a_criterion',
      'give_dates',
      'set_needs_page',
      'no_steps',
      'nested_for_each',
      'find_in_for_each',
      'fields_need_incoming',
      'too_many_fields',
      'field_name_not_valid',
      'field_name_twice',
      'field_path_not_valid',
      'value_in_address',
      'person_needs_person',
      'space_needs_new_space',
      'group_needs_group',
    ];
    for (const code of codes) expect(words(problemKey(code)), code).toBeTruthy();
  });
});

describe('a For each step', () => {
  const forEach = (set?: RuleSet): Card => action({ type: 'for_each', ...(set ? { set } : {}) });
  const filled: RuleSet[] = [
    { kind: 'inactive', months: 6 },
    { kind: 'inactive', months: 12, with_parents: true },
    { kind: 'owner_disabled' },
    { kind: 'related', related: 'children' },
    { kind: 'related', related: 'linked_from' },
    { kind: 'pages_with_tasks' },
    { kind: 'pages_with_tasks', overdue: true },
    { kind: 'criteria', criteria: [{ kind: 'owner_disabled' }] },
  ];

  it('has a title for each set it can go through', () => {
    for (const kind of FOR_EACH_SETS) {
      expect(words(titleKey(forEach({ kind }))), kind).toBeTruthy();
    }
  });

  it('is a whole sentence for each set, filled', () => {
    for (const set of filled) expectWhole(cardSentence(forEach(set), {}));
  });

  it('says what is missing when a set lacks its months, its relation or its rows', () => {
    const lacking: RuleSet[] = [
      { kind: 'inactive' },
      { kind: 'inactive', months: 5 },
      { kind: 'related' },
      { kind: 'criteria' },
    ];
    for (const set of lacking) {
      const sentence = cardSentence(forEach(set), {});
      expect(sentence.tone, set.kind).toBe('needs');
      expectWhole(sentence);
    }
  });

  it('is a placeholder until a set is chosen, and says so', () => {
    const card = forEach();
    expectWhole(cardSentence(card, {}));
    expect(wordKind(card)).toBe('for_each');
    expect(words(kindKey(card))).toBeTruthy();
    expect(words(titleKey(card))).toBeTruthy();
  });

  it('is its own kind and look, apart from the other actions', () => {
    expect(wordKind(forEach({ kind: 'owner_disabled' }))).toBe('for_each');
    expect(lookOf(forEach({ kind: 'owner_disabled' }))).toBe('for_each');
    expect(lookOf(action({ type: 'archive' }))).toBe('action');
    expect(wordKind(action({ type: 'archive' }))).toBe('action');
  });

  it('does not act on the pages a Find pages step found', () => {
    expect(actsOnPage(forEach({ kind: 'owner_disabled' }))).toBe(false);
  });
});
