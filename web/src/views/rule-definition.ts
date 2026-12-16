// SPDX-License-Identifier: Apache-2.0
// What a rule does, as the server stores it (internal/automation/definition.go), and the lists
// of its kinds that both editors offer: the form, and the chain of cards (spec 091).

export interface Trigger {
  kind: string;
  every?: string;
  at?: string;
  /** For the trigger incoming (spec 121, AU9): the fields of the body later steps may write. */
  fields?: BodyField[];
}

/** One field of the body of a signed call: {hook.<name>} is what a JSON Pointer names there. */
export interface BodyField {
  name: string;
  path: string;
}

/** The most fields of a body a rule may name, as the server allows. */
export const MAX_BODY_FIELDS = 20;

/** The incoming address of a rule, as its Settings tab shows it. */
export interface HookState {
  signed: boolean;
  /** The whole address of a signed one; empty for an unsigned one, whose token is not kept. */
  address: string;
  /** The calls the address refused since the hour began. */
  refused_this_hour: number;
}

export interface Condition {
  kind: string;
  value?: string;
  days?: number;
  items?: Condition[];
  /** For a compare condition (spec 121, AU6): the first value, how it is compared, and the second. */
  first?: string;
  compare?: string;
  second?: string;
  /** For a compare or page condition: whether letters of another case are another letter. */
  match_case?: boolean;
  /** For a page condition: rows that must all match. */
  criteria?: PageCriterion[];
  /** For a person condition: whom it tests, and the people or groups that person must be, or be in. */
  who?: string;
  people?: string[];
  groups?: string[];
  /** For a query condition: the language of `value`; only the search syntax exists. */
  language?: string;
}

/** One row of a page condition: a field of the page, how it is compared, and the value. */
export interface PageCriterion {
  field: string;
  compare?: string;
  value?: string;
  people?: string[];
}

export interface RuleAction {
  type: string;
  text?: string;
  label?: string;
  color?: string;
  to?: string;
  target_id?: string;
  space_id?: string;
  parent_id?: string;
  title?: string;
  older_days?: number;
  address?: string;
  body?: string;
  with_text?: boolean;
  restricted?: string;
  /** Of a review date or the comments of a page: set or clear, close or open. */
  mode?: string;
  /** Of a review date: how many days from the run until the page is due for review. */
  days?: number;
  /** For a For each step (spec 121, AU4): the pages it goes through. */
  set?: RuleSet;
  /** For a For each step: the conditions each page must meet. */
  when?: Condition;
  /** For a For each step: the steps done on each page; none of them is a For each step. */
  steps?: RuleAction[];
}

/** The pages a For each step goes through (spec 121, D26 to D29). */
export interface RuleSet {
  kind: 'inactive' | 'owner_disabled' | 'related' | 'pages_with_tasks' | 'criteria' | 'scope';
  months?: number;
  with_parents?: boolean;
  related?: 'children' | 'below' | 'links_to' | 'linked_from';
  overdue?: boolean;
  /** The rows of a set of criteria, and of a scope of criteria. */
  criteria?: Criterion[];
  /** Of a scope (spec 121, PLT-172): which pages of the space it goes through, in batches. */
  of?: ScopeKind;
  /** Of a scope below a page: that page. */
  page_id?: string;
  /** Of a scope of a query: the query, and its language. */
  query?: string;
  language?: string;
}

/** What a scope holds: the whole space, the pages below one, the pages of criteria or of a query. */
export type ScopeKind = 'space' | 'below' | 'criteria' | 'query';

/** The kinds of scope, as the form of a sweep offers them. */
export const SCOPE_KINDS: ScopeKind[] = ['space', 'below', 'criteria', 'query'];

/** One row of criteria: a filter of the Content screen; every row must match. */
export interface Criterion {
  kind: 'authors' | 'owners' | 'owner_disabled' | 'status' | 'label' | 'inactive' | 'changed' | 'created';
  people?: string[];
  value?: string;
  months?: number;
  with_parents?: boolean;
  /** A day as 2026-12-07. */
  from?: string;
  until?: string;
}

/** The type of a step that holds steps (spec 121, AU4). It is no entry of ACTIONS: its types are its sets. */
export const FOR_EACH = 'for_each';

/** The sets of a For each step, as the types it is offered by (PLT-146). */
export const FOR_EACH_SETS: RuleSet['kind'][] = [
  'inactive',
  'owner_disabled',
  'related',
  'pages_with_tasks',
  'criteria',
  'scope',
];

/** How the pages of a related set hang together with the page of the trigger (D27). */
export const RELATED_KINDS: NonNullable<RuleSet['related']>[] = [
  'children',
  'below',
  'links_to',
  'linked_from',
];

/** The choices of "not active for", in months, as the Content screen offers them. */
export const INACTIVE_MONTHS = [1, 3, 6, 12];

/** The kinds of row of criteria, one row of each kind at most (D29). */
export const CRITERION_KINDS: Criterion['kind'][] = [
  'authors',
  'owners',
  'owner_disabled',
  'status',
  'label',
  'inactive',
  'changed',
  'created',
];

/** The people one row of criteria may name, as the server allows (D29). */
export const CRITERION_PEOPLE_MAX = 20;

/** The actions an arm may not hold: Find pages would make one run go through many sets (D30). */
export const ARM_FORBIDDEN_ACTIONS = ['find_pages'];

export interface Definition {
  trigger: Trigger;
  conditions?: Condition;
  actions: RuleAction[];
  /** For a rule of the instance: the spaces it acts in, or none for every space. */
  spaces?: string[];
}

/** Something a rule still needs. `where`, `kind` and `code` place it on a card (spec 091). */
export interface Problem {
  step: number;
  message: string;
  where?: string;
  kind?: 'input' | 'fit';
  code?: string;
  /** For a query that cannot be understood: the character where it went wrong, from 1, and why. */
  at?: number;
  reason?: string;
  /** The text of the step the problem is about, and the value in it: for a value that is not right. */
  field?: string;
  value?: string;
}

export interface Rule {
  id: string;
  space_id: string | null;
  name: string;
  enabled: boolean;
  definition: Definition;
  owner_id: string;
  owner_name: string;
  account_id: string;
  paused_at: string | null;
  last_run_at: string | null;
  last_state: string;
  has_hook: boolean;
  /** The incoming address of a rule with the trigger incoming, or null when it has none. */
  hook: HookState | null;
  problems: Problem[];
  /** Whether the person asking holds the rule (spec 092); only the holder changes it. */
  you_hold: boolean;
  /** The oldest format that holds the definition: 2 once it has a For each step (spec 121). */
  format: number;
  /** The steps that are hard to undo (spec 121, PLT-177), by place and type. */
  dangerous_steps: DangerousStep[];
  /** What the trigger gives the steps; a dry run asks for a page only when it is "page". */
  gives: TriggerGives;
  /** What the holder's dry run and the switching on name: the steps, the holder and the account. */
  definition_hash: string;
  dry_run_at: string | null;
  /** Whether a dry run by the holder still counts for switching the rule on (PLT-178). */
  dry_run_fresh: boolean;
  updated_at: string;
  /** The labels of the rule, which sort and filter the list of rules (PLT-084). */
  labels: string[];
  /** What the rule is for (PLT-079). */
  description: string;
  /** Who may change the rule when someone else holds it (PLT-082). */
  who_may_change: ChangeWho;
  /** What a failed run tells the owner (PLT-080). */
  failure_notice: FailureNotice;
  /** The key of the template the rule was made from; empty when it was made another way (PLT-088). */
  from_template: string;
  /** Whether the person asking may save changes: they hold the rule, or its holder let managers change it. */
  you_may_change: boolean;
  /** When someone other than the holder last changed the rule; set until the holder confirms its steps and switches it on. */
  changed_by_other_at: string | null;
  /** The space a rule of a space acts in; null for a rule of the instance. */
  space: RulePlace | null;
  /** A rule of the instance shown in the list of a space: the person reads it there and changes nothing. */
  read_only: boolean;
}

/** Who may change a rule that someone else holds: its owner only, or everyone who manages automation there. */
export type ChangeWho = 'owner' | 'managers';
export const CHANGE_WHO: ChangeWho[] = ['owner', 'managers'];

/** What a failed run tells the owner: the first failure after a good run, every failure, or none. */
export type FailureNotice = 'first' | 'every' | 'never';
export const FAILURE_NOTICES: FailureNotice[] = ['first', 'every', 'never'];

/** The space a rule of a space belongs to, as the list names it. */
export interface RulePlace {
  key: string;
  name: string;
  icon: string;
  has_icon: boolean;
}

/** One step that is hard to undo: its place in the rule (from 0) and its type. */
export interface DangerousStep {
  step: number;
  /** Its place as a problem names it: step/2, or step/2/step/0 inside a For each step. */
  where: string;
  type: string;
}

/** What a trigger gives the steps after it (PLT-077). */
export type TriggerGives = 'page' | 'post' | 'space' | 'person' | 'none';

/** The answer of the check: what a definition still needs, and names the viewer may see. */
/** A value a step may write into its texts, as the server's check offers it (spec 121). */
export interface RuleValue {
  /** What goes between the braces, such as page.title. */
  name: string;
  /** What the value is about: page, comment, task, and so on. */
  kind: string;
  /** What gives it: the trigger, the rule, or the place of a step such as step/1. */
  from: string;
}

export interface Checked {
  problems: Problem[];
  names: Record<string, string>;
  format: number;
  gives: TriggerGives;
  /** The values each step or condition that takes words may use, by its place (step/0, condition/1). */
  values: Record<string, RuleValue[]>;
  dangerous: DangerousStep[];
}

/** What one dangerous step would touch in a dry run: pages, or runs for a step without a page. */
export interface Touch extends DangerousStep {
  pages: number;
  runs: number;
}

/** The answer of a test: what would happen, and whether it counts as a dry run (PLT-178). */
export interface DryRun {
  outcome: string;
  steps: { key: string; action: string; state: string; note?: string }[];
  warnings: string[];
  hash: string;
  touches: Touch[];
  counted: boolean;
}

/** The words the server answers with when a rule with a dangerous step is switched on too soon. */
export const SWITCH_ON_ASKS = ['rule_needs_dry_run', 'rule_needs_confirmation', 'rule_needs_review'];

export const EVENT_TRIGGERS = [
  'page.published',
  'page.edited',
  'page.moved',
  'page.copied',
  'page.archived',
  'page.deleted',
  'page.commented',
  'page.labelled',
  'page.status_changed',
  'page.owner_changed',
  'blog.published',
  'blog.commented',
  'blog.labelled',
  'attachment.added',
  'attachment.removed',
  'task.created',
  'task.ticked',
  'person.mentioned',
  'group.member_added',
  'group.member_removed',
  'space.created',
  'space.archived',
  // Wave AU11 (PLT-059, PLT-060).
  'database.created',
  'folder.created',
  'task.reopened',
  'task.changed',
  'attachment.added_page',
  'attachment.added_post',
  'attachment.removed_page',
  'attachment.removed_post',
];

/**
 * The triggers a person is offered. The two for files and the two for a task that were there before
 * stay known, so a rule that has one still reads and runs; the list shows their successors: files by
 * the kind of page, and one row for a task whose state changes (PLT-060).
 */
const FORMER_TRIGGERS = ['attachment.added', 'attachment.removed', 'task.ticked', 'task.reopened'];
export const OFFERED_EVENT_TRIGGERS = EVENT_TRIGGERS.filter((kind) => !FORMER_TRIGGERS.includes(kind));

/** The triggers that choose between a task ticked, reopened, or either (PLT-060). */
export const TASK_TRIGGERS = ['task.ticked', 'task.reopened', 'task.changed'];

/** Triggers without a space: a rule of a space never hears them (D16). */
export const INSTANCE_ONLY_TRIGGERS = ['group.member_added', 'group.member_removed', 'space.created'];

/** The triggers of the rule engine itself, as against the events of pages and people. */
export const ENGINE_TRIGGERS = ['schedule'];

/**
 * What belongs to the group "Webhooks" (PLT-145): the one trigger that another system starts, and
 * the two steps that call another system. Wave AU9's signed address joins the same trigger.
 */
export const WEBHOOK_TRIGGERS = ['incoming'];
export const WEBHOOK_ACTIONS = ['webhook', 'chat'];

export const TRIGGERS = [...EVENT_TRIGGERS, 'schedule', 'manual', 'incoming'];

export const CONDITION_KINDS = [
  'compare',
  'page',
  'person',
  'query',
  'has_label',
  'has_status',
  'title_contains',
  'text_contains',
  'older_than',
  'in_space',
  'below_page',
  'created_by',
  'member_of',
];

export const ACTIONS = [
  'find_pages',
  'add_label',
  'remove_label',
  'set_status',
  'add_comment',
  'notify',
  'email',
  'assign_task',
  'add_watcher',
  'remove_watcher',
  'archive',
  'delete',
  'copy',
  'move',
  'restrict',
  'set_owner',
  'new_from_template',
  'webhook',
  'chat',
  'rename',
  'unarchive',
  'set_review',
  'ask_approval',
  'comments_closed',
];

/**
 * The types of action that are dangerous whatever their settings (spec 121, PLT-177). The server
 * is the judge (internal/automation/dangerous.go); a test of the server keeps this list equal to
 * its own. A copy is dangerous only into another space, which only the server's check can say.
 */
export const DANGEROUS_ACTIONS = [
  'delete',
  'archive',
  'move',
  'restrict',
  'set_owner',
  'webhook',
  'chat',
  'email',
];

/** The values of `mode` that a step of each type may hold (spec 121, PLT-176). */
export const REVIEW_MODES = ['set', 'clear'];
export const COMMENT_MODES = ['close', 'open'];

export const SCHEDULES = ['hourly', 'daily', 'weekly', 'monthly'];

/** The comparisons of a compare condition and of a row of a page condition (PLT-065). */
export const TEXT_COMPARISONS = [
  'equals',
  'not_equals',
  'starts_with',
  'contains',
  'not_contains',
  'has_pattern',
  'matches_pattern',
  'not_matches_pattern',
];
export const ORDER_COMPARISONS = ['less', 'less_or_equal', 'greater', 'greater_or_equal'];
export const COMPARISONS = [...TEXT_COMPARISONS, ...ORDER_COMPARISONS];
export const PATTERN_COMPARISONS = ['has_pattern', 'matches_pattern', 'not_matches_pattern'];

/** The rows of a page condition, at most. */
export const MAX_CRITERIA = 10;

/** The fields of a page a row may pick, by the kind of value they hold (PLT-067). */
export type FieldFamily = 'text' | 'labels' | 'date' | 'people' | 'flag';
export const PAGE_FIELDS: Record<string, FieldFamily> = {
  title: 'text',
  text: 'text',
  status: 'text',
  label: 'labels',
  created: 'date',
  changed: 'date',
  review: 'date',
  author: 'people',
  owner: 'people',
  editor: 'people',
  archived: 'flag',
  restricted: 'flag',
  comments_closed: 'flag',
};

/** The comparisons a field offers: those of text, of a day, or only "is one of" and "is none of". */
export function comparisonsOfField(field: string): string[] {
  switch (PAGE_FIELDS[field]) {
    case 'text':
    case 'labels':
      return TEXT_COMPARISONS;
    case 'date':
      return ['equals', 'not_equals', ...ORDER_COMPARISONS];
    case 'people':
    case 'flag':
      return ['equals', 'not_equals'];
    default:
      return [];
  }
}

/** Whom a person condition tests (spec 121, PLT-068). */
export const PERSON_KINDS = ['actor', 'author', 'owner', 'editor'];

/** The language of a query condition, the only one so far. */
export const QUERY_LANGUAGE = 'search';

/** Ready-made rules (PLT-033): people want a start more than an empty form. */
export const RULE_TEMPLATES: { key: string; definition: Definition }[] = [
  {
    key: 'remindOwner',
    definition: {
      trigger: { kind: 'schedule', every: 'weekly', at: '09:00' },
      actions: [
        { type: 'find_pages', older_days: 365 },
        { type: 'notify', to: 'owner', text: '{found.title} has not changed for a year.' },
      ],
    },
  },
  {
    key: 'labelNew',
    definition: { trigger: { kind: 'page.published' }, actions: [{ type: 'add_label', label: 'new' }] },
  },
  {
    key: 'tellOnPost',
    definition: {
      trigger: { kind: 'blog.published' },
      actions: [{ type: 'notify', to: 'owner', text: 'New blog post: {page.title}' }],
    },
  },
  {
    key: 'askReview',
    definition: {
      trigger: { kind: 'page.status_changed' },
      actions: [{ type: 'notify', to: 'owner', text: 'Please review {page.title}.' }],
    },
  },
  {
    key: 'manyComments',
    definition: {
      trigger: { kind: 'page.commented' },
      actions: [{ type: 'notify', to: 'owner', text: '{page.title} has a new comment.' }],
    },
  },
  // Wave AU11 (PLT-086). Each leaves one thing to choose, which the rule asks for before it goes on.
  {
    key: 'newOwner',
    definition: {
      trigger: { kind: 'schedule', every: 'daily', at: '09:00' },
      actions: [{ type: 'for_each', set: { kind: 'owner_disabled' }, steps: [{ type: 'set_owner' }] }],
    },
  },
  {
    key: 'archiveInactive',
    definition: {
      trigger: { kind: 'schedule', every: 'weekly', at: '09:00' },
      actions: [{ type: 'find_pages', older_days: 365 }, { type: 'archive' }],
    },
  },
  {
    key: 'replaceLabel',
    definition: {
      trigger: { kind: 'schedule', every: 'weekly', at: '09:00' },
      actions: [
        { type: 'find_pages', label: '' },
        { type: 'remove_label', label: '' },
        { type: 'add_label', label: '' },
      ],
    },
  },
  { key: 'ownerOnMove', definition: { trigger: { kind: 'page.moved' }, actions: [{ type: 'set_owner' }] } },
  {
    key: 'restrictOnMove',
    definition: { trigger: { kind: 'page.moved' }, actions: [{ type: 'restrict', restricted: 'view' }] },
  },
  {
    key: 'labelByPeople',
    definition: {
      trigger: { kind: 'page.published' },
      conditions: { kind: 'person', who: 'author' },
      actions: [{ type: 'add_label', label: '' }],
    },
  },
];

/** What a new rule starts as, while rules are still made in the form (a trigger and one step to fill in). */
export const EMPTY_RULE: Definition = {
  trigger: { kind: 'page.published' },
  actions: [{ type: 'add_label', label: '' }],
};

/** The address of the list of rules of a space, or of the instance. */
export function ruleListPath(spaceId: string | null): string {
  return spaceId ? `/spaces/${spaceId}/rules` : '/admin/rules';
}

/** The address of the check of a definition, for a rule of a space or of the instance. */
export function ruleCheckPath(spaceId: string | null): string {
  return `${ruleListPath(spaceId)}/check`;
}
