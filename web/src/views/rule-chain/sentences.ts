// SPDX-License-Identifier: Apache-2.0
// The title and second line of every card (PLT-135, PLT-141). Each line is one translated
// sentence with named values, so a translation orders its words freely. Pure: it gives keys and
// values, and the screen translates them.
import {
  INACTIVE_MONTHS,
  PERSON_KINDS,
  type Condition,
  type RuleAction,
  type RuleSet,
  type Trigger,
} from '../rule-definition';
import { isForEach, isGroup, isPlaceholder, type Card } from './chain-model';

/** A value of a sentence: plain text, a number, or words that need translating first. */
export type SentenceValue = string | number | { key: string };

/** How a line reads: quiet for what a step does, needs for what is missing (PLT-141). */
export type Tone = 'muted' | 'plain' | 'needs';

export interface Sentence {
  key: string;
  values: Record<string, SentenceValue>;
  tone: Tone;
}

/** What a sentence may name: the names the viewer may see (E4), by id. */
export type Names = Record<string, string>;

type Unseen = 'page' | 'space' | 'person' | 'group' | 'template';

const line = (name: string, tone: Tone, values: Record<string, SentenceValue> = {}): Sentence => ({
  key: `ruleChain.line.${name}`,
  values,
  tone,
});

const needs = (name: string): Sentence => line(`needs_${name}`, 'needs');

/** A name the viewer may see, or words saying they may not: never the id, never a title they may not see. */
function named(names: Names, id: string | undefined, unseen: Unseen): SentenceValue {
  const name = id ? names[id] : undefined;
  return name ?? { key: `ruleChain.unseen.${unseen}` };
}

const filled = (value: string | undefined): value is string => (value ?? '').trim() !== '';

function triggerName(kind: string): string {
  return kind.replaceAll('.', '_');
}

/** The key of a card's title: the type in words (PLT-135). */
export function titleKey(card: Card): string {
  if (isPlaceholder(card)) return `ruleChain.title.placeholder_${wordKind(card)}`;
  switch (card.kind) {
    case 'trigger':
      return `ruleChain.title.trigger_${triggerName(card.trigger.kind)}`;
    case 'action':
      // A For each step is named by the pages it goes through, which are its types (PLT-146).
      return isForEach(card)
        ? `ruleChain.title.set_${card.action.set?.kind ?? ''}`
        : `ruleChain.title.action_${card.action.type}`;
    default:
      return `ruleChain.title.condition_${card.condition.kind}`;
  }
}

function triggerSentence(trigger: Trigger): Sentence {
  if (trigger.kind === '') return line('placeholder_trigger', 'muted');
  if (trigger.kind !== 'schedule') return line(`trigger_${triggerName(trigger.kind)}`, 'muted');
  if (!trigger.every) return needs('every');
  if (trigger.every === 'hourly') return line('schedule_hourly', 'muted');
  if (!filled(trigger.at)) return needs('at');
  return line(`schedule_${trigger.every}`, 'muted', { at: trigger.at ?? '' });
}

function leafSentence(c: Condition, names: Names): Sentence {
  const value = c.value ?? '';
  switch (c.kind) {
    case 'has_label':
    case 'has_status':
    case 'title_contains':
    case 'text_contains':
      return filled(value) ? line(`condition_${c.kind}`, 'muted', { value }) : needs(c.kind);
    case 'older_than':
      return (c.days ?? 0) >= 1
        ? line('condition_older_than', 'muted', { count: c.days ?? 0 })
        : needs('days');
    case 'in_space':
      return filled(value)
        ? line('condition_in_space', 'muted', { name: named(names, value, 'space') })
        : needs('space');
    case 'below_page':
      return filled(value)
        ? line('condition_below_page', 'muted', { name: named(names, value, 'page') })
        : needs('page');
    case 'created_by':
      return filled(value)
        ? line('condition_created_by', 'muted', { name: named(names, value, 'person') })
        : needs('person');
    case 'member_of':
    case 'group_is':
      return filled(value)
        ? line(`condition_${c.kind}`, 'muted', { name: named(names, value, 'group') })
        : needs('group');
    case 'compare':
      return compareSentence(c);
    case 'page':
      return (c.criteria ?? []).length > 0
        ? line('condition_page', 'muted', { count: (c.criteria ?? []).length })
        : needs('criteria');
    case 'person':
      return personSentence(c);
    case 'query':
      return filled(value) ? line('condition_query', 'muted', { value }) : needs('query');
    default:
      return needs('condition');
  }
}

/** Two values and how they compare; an empty second value asks whether the first is empty. */
function compareSentence(c: Condition): Sentence {
  const first = c.first ?? '';
  const how = c.compare || 'equals';
  if (!filled(first)) return needs('first');
  if (!filled(c.second)) {
    if (how === 'equals') return line('condition_compare_empty', 'muted', { first });
    if (how === 'not_equals') return line('condition_compare_filled', 'muted', { first });
    return needs('second');
  }
  return line('condition_compare', 'muted', {
    first,
    how: { key: `ruleChain.compare.${how}` },
    second: c.second ?? '',
  });
}

function personSentence(c: Condition): Sentence {
  const count = (c.people ?? []).length + (c.groups ?? []).length;
  if (!PERSON_KINDS.includes(c.who ?? '')) return needs('who');
  if (count === 0) return needs('subjects');
  return line('condition_person', 'muted', { who: { key: `ruleChain.who.${c.who ?? ''}` } });
}

function groupSentence(c: Condition): Sentence {
  const count = (c.items ?? []).length;
  if (count === 0) return needs('group');
  if (c.kind === 'not') return line('group_not', 'muted');
  return line(`group_${c.kind}`, 'muted', { count });
}

/** The pages a For each step goes through, in a sentence (PLT-071). */
function forEachSentence(a: RuleAction, names: Names): Sentence {
  const set = a.set;
  switch (set?.kind) {
    case 'inactive': {
      const months = set.months ?? 0;
      if (!INACTIVE_MONTHS.includes(months)) return needs('months');
      return line(set.with_parents ? 'foreach_inactive_parents' : 'foreach_inactive', 'plain', {
        count: months,
      });
    }
    case 'owner_disabled':
      return line('foreach_owner_disabled', 'plain');
    case 'related':
      return set.related ? line(`foreach_related_${set.related}`, 'plain') : needs('related');
    case 'pages_with_tasks':
      return line(set.overdue ? 'foreach_tasks_overdue' : 'foreach_tasks', 'plain');
    case 'criteria':
      return (set.criteria ?? []).length > 0
        ? line('foreach_criteria', 'plain', { count: (set.criteria ?? []).length })
        : needs('criteria');
    case 'scope':
      return scopeSentence(set, names);
    default:
      return line('placeholder_for_each', 'muted');
  }
}

/** The pages a sweep goes through, in a sentence (PLT-172). */
function scopeSentence(set: RuleSet, names: Names): Sentence {
  switch (set.of) {
    case 'space':
      return line('foreach_scope_space', 'plain');
    case 'below':
      return set.page_id
        ? line('foreach_scope_below', 'plain', { name: named(names, set.page_id, 'page') })
        : needs('page');
    case 'criteria':
      return (set.criteria ?? []).length > 0
        ? line('foreach_scope_criteria', 'plain', { count: (set.criteria ?? []).length })
        : needs('criteria');
    case 'query':
      return filled(set.query)
        ? line('foreach_scope_query', 'plain', { value: set.query ?? '' })
        : needs('query');
    default:
      return needs('scope');
  }
}

const RECIPIENT_STEPS = ['notify', 'email', 'assign_task', 'add_watcher', 'remove_watcher'];
const TEXT_STEPS = ['add_comment', 'notify', 'email', 'assign_task', 'chat'];

function recipient(a: RuleAction, names: Names): SentenceValue | null {
  switch (a.to) {
    case 'owner':
    case 'author':
    case 'person':
      return { key: `ruleChain.who.${a.to}` };
    case 'user':
      return a.target_id ? named(names, a.target_id, 'person') : null;
    case 'group':
      return a.target_id ? named(names, a.target_id, 'group') : null;
    default:
      return null;
  }
}

function findSentence(a: RuleAction): Sentence {
  const days = a.older_days ?? 0;
  if (filled(a.label) && days > 0)
    return line('action_find_pages_label_older', 'plain', { label: a.label ?? '', count: days });
  if (filled(a.label)) return line('action_find_pages_label', 'plain', { label: a.label ?? '' });
  if (days > 0) return line('action_find_pages_older', 'plain', { count: days });
  return line('action_find_pages', 'plain');
}

function placedSentence(a: RuleAction, names: Names): Sentence {
  switch (a.type) {
    case 'move':
      if (a.parent_id) return line('action_move_below', 'plain', { name: named(names, a.parent_id, 'page') });
      if (a.space_id) return line('action_move_space', 'plain', { name: named(names, a.space_id, 'space') });
      return needs('place');
    case 'restrict':
      if (a.restricted !== 'view' && a.restricted !== 'edit') return needs('restriction');
      if (!a.target_id) return needs('group');
      return line(`action_restrict_${a.restricted}`, 'plain', { name: named(names, a.target_id, 'group') });
    case 'set_owner':
      return a.target_id
        ? line('action_set_owner', 'plain', { name: named(names, a.target_id, 'person') })
        : needs('owner');
    default:
      if (!a.target_id) return needs('template');
      if (!filled(a.title)) return needs('title');
      return line(
        a.mode === 'trigger_space' ? 'action_new_from_template_new_space' : 'action_new_from_template',
        'plain',
        {
          title: a.title ?? '',
          name: named(names, a.target_id, 'template'),
        },
      );
  }
}

/** The steps that change a page's title, review date, approval or comments (spec 121, PLT-176). */
function pageStepSentence(a: RuleAction): Sentence {
  switch (a.type) {
    case 'rename':
      return filled(a.title) ? line('action_rename', 'plain', { title: a.title ?? '' }) : needs('new_title');
    case 'unarchive':
      return line('action_unarchive', 'plain');
    case 'ask_approval':
      return filled(a.text)
        ? line('action_ask_approval_text', 'plain', { text: a.text ?? '' })
        : line('action_ask_approval', 'plain');
    case 'set_review':
      if (a.mode === 'clear') return line('action_review_clear', 'plain');
      if (a.mode !== 'set') return needs('review');
      return (a.days ?? 0) >= 1
        ? line('action_review_set', 'plain', { count: a.days ?? 0 })
        : needs('review_days');
    case 'comments_closed':
      if (a.mode !== 'close' && a.mode !== 'open') return needs('comments');
      return line(`action_comments_${a.mode}`, 'plain');
    default:
      return needs('action');
  }
}

function actionSentence(a: RuleAction, names: Names): Sentence {
  if (RECIPIENT_STEPS.includes(a.type)) {
    const who = recipient(a, names);
    if (!who) return needs('recipient');
    if (!TEXT_STEPS.includes(a.type)) return line(`action_${a.type}`, 'plain', { who });
    return filled(a.text) ? line(`action_${a.type}`, 'plain', { who, text: a.text ?? '' }) : needs('text');
  }
  switch (a.type) {
    case 'find_pages':
      return findSentence(a);
    case 'add_label':
    case 'remove_label':
      return filled(a.label) ? line(`action_${a.type}`, 'plain', { label: a.label ?? '' }) : needs('label');
    case 'set_status':
      return filled(a.text) ? line('action_set_status', 'plain', { text: a.text ?? '' }) : needs('status');
    case 'add_comment':
      return filled(a.text) ? line('action_add_comment', 'plain', { text: a.text ?? '' }) : needs('text');
    case 'archive':
    case 'delete':
    case 'copy':
      return line(`action_${a.type}`, 'plain');
    case 'move':
    case 'restrict':
    case 'set_owner':
    case 'new_from_template':
      return placedSentence(a, names);
    case 'webhook':
      return filled(a.address)
        ? line('action_webhook', 'plain', { address: a.address ?? '' })
        : needs('host');
    case 'chat':
      if (!filled(a.address)) return needs('host');
      return filled(a.text)
        ? line('action_chat', 'plain', { address: a.address ?? '', text: a.text ?? '' })
        : needs('text');
    default:
      return pageStepSentence(a);
  }
}

/** The second line of a card: never blank (PLT-141). */
export function cardSentence(card: Card, names: Names): Sentence {
  if (card.kind === 'trigger') return triggerSentence(card.trigger);
  if (isPlaceholder(card)) return line(`placeholder_${wordKind(card)}`, 'muted');
  if (isForEach(card) && card.kind === 'action') return forEachSentence(card.action, names);
  if (card.kind === 'action') return actionSentence(card.action, names);
  return isGroup(card.condition) ? groupSentence(card.condition) : leafSentence(card.condition, names);
}

const PAGE_FREE_STEPS = ['find_pages', 'for_each', 'new_from_template', 'webhook', 'chat'];

/** Whether a step acts on a page, so after Find pages its line starts with "On each page found". */
export function actsOnPage(card: Card): boolean {
  return card.kind === 'action' && !isPlaceholder(card) && !PAGE_FREE_STEPS.includes(card.action.type);
}

/** The words for screen readers of a card's kind: When, If or Then (PLT-135). */
export function kindKey(card: Card): string {
  return `ruleChain.kind.${wordKind(card)}`;
}

/** What a card is called in the words of the screen: a group is a condition, a For each step is its own kind. */
export function wordKind(card: Card): 'trigger' | 'condition' | 'for_each' | 'action' {
  if (isForEach(card)) return 'for_each';
  return card.kind === 'trigger' || card.kind === 'action' ? card.kind : 'condition';
}

/** The name of a card's look in the style sheet: its kind, and a For each step apart from the other actions. */
export function lookOf(card: Card): string {
  return isForEach(card) ? 'for_each' : card.kind;
}

/** The words of a problem, from its code, or the server's own words for a code not known here. */
export function problemKey(code: string | undefined): string {
  return code ? `ruleChain.problem.${code}` : '';
}
