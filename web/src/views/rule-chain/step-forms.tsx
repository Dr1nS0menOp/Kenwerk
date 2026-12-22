// SPDX-License-Identifier: Apache-2.0
// The settings of each type of step (point 22): labels above their fields, what is missing beside
// its field, as the server's check said (PLT-149). The fields are those the rule model holds.
import type { SetStateAction } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { api, type Space, type TemplateSummary } from '../../api';
import { IconClose, IconPlus } from '../../components/icons';
import { PagePicker, SubjectPicker } from '../../components/picker';
import { Field } from '../../components/ui';
import {
  PERSON_TRIGGERS,
  SCHEDULES,
  type Condition,
  type Problem,
  type Rule,
  type RuleAction,
  type Trigger,
} from '../rule-definition';
import { freshCondition } from './chain-types';
import {
  isForEach,
  isGroup,
  setCard,
  triggerKindOf,
  valuesPlace,
  type Card,
  type Chain,
} from './chain-model';
import { cardSentence, type Names } from './sentences';
import type { Offered } from './value-picker';
import { PageStepFields } from './step-forms-pages';
import { BodyFields } from './body-fields';
import { SET_CODES, SetFields } from './set-forms';
import { isTaskTrigger, TaskStateChoice } from './task-state-choice';
import { useProblemWords, useSentence } from './words';
import { NEW_CONDITION_KINDS, NewConditionFields, problemsWithoutAPlace } from './condition-forms';
import { conditionValues, TextWithValues, useRequired, type PlaceValues } from './value-fields';

/** Which field a problem belongs to, so its words sit beside that field (PLT-149). */
const FIELD_OF_CODE: Record<string, string> = {
  choose_every: 'every',
  give_time: 'at',
  needs_value: 'value',
  choose_subject: 'value',
  give_days: 'days',
  give_label: 'label',
  give_status: 'text',
  write_text: 'text',
  text_too_long: 'text',
  choose_recipient: 'to',
  choose_host: 'address',
  host_not_allowed: 'address',
  choose_place: 'place',
  choose_template: 'template',
  needs_title: 'title',
  choose_restriction: 'restricted',
  choose_group: 'group',
  group_gone: 'group',
  choose_owner: 'owner',
  needs_first: 'first',
  choose_comparison: 'compare',
  needs_second: 'second',
  pattern_too_long: 'second',
  pattern_not_valid: 'second',
  query_too_long: 'value',
  query_not_understood: 'value',
  give_new_title: 'title',
  choose_review: 'mode',
  give_review_days: 'days',
  choose_comments: 'mode',
  value_in_address: 'address',
};

interface FormProps {
  chain: Chain;
  card: Card;
  index: number;
  place: { spaceId: string | null };
  saved: Rule | null;
  names: Names;
  problems: Problem[];
  offered: Offered;
  onChange: (next: SetStateAction<Chain>) => void;
  onSay: (words: string) => void;
}

/** The field a problem sits beside: the one the server names (a value that is not right), or the one its code belongs to. */
function fieldOf(p: Problem): string | undefined {
  return p.field ?? (p.code ? FIELD_OF_CODE[p.code] : undefined);
}

/** The words of every problem of a field, one after the other. */
function useFieldError(problems: Problem[]) {
  const words = useProblemWords();
  return (field: string) => {
    const found = problems.filter((p) => p.kind !== 'fit' && fieldOf(p) === field);
    return found.length > 0 ? found.map(words).join(' ') : undefined;
  };
}

/** The problems of a step that belong to no field, shown above its form. */
function OtherProblems({ problems }: { problems: Problem[] }) {
  const words = useProblemWords();
  const rest = problems.filter((p) => p.kind !== 'fit' && !fieldOf(p));
  return (
    <>
      {rest.map((p) => (
        <p key={`${p.where ?? ''}-${p.code ?? p.message}`} className="field-error">
          {words(p)}
        </p>
      ))}
    </>
  );
}

function TriggerForm({ card, problems, onChange }: FormProps & { card: Extract<Card, { kind: 'trigger' }> }) {
  const { t } = useTranslation();
  const errorOf = useFieldError(problems);
  const required = useRequired();
  const trigger = card.trigger;
  const sentence = useSentence(cardSentence(card, {}));
  const set = (part: Partial<Trigger>) =>
    onChange((c) => setCard(c, 0, { ...card, trigger: { ...trigger, ...part } }));
  return (
    <>
      <p className="muted">{sentence.text}</p>
      {trigger.kind === 'schedule' && (
        <>
          <Field label={required(t('rules2.every'))} error={errorOf('every')}>
            <select value={trigger.every ?? ''} onChange={(e) => set({ every: e.target.value })}>
              <option value="">{t('rules2.chooseEvery')}</option>
              {SCHEDULES.map((s) => (
                <option key={s} value={s}>
                  {t(`rules2.every_${s}`)}
                </option>
              ))}
            </select>
          </Field>
          {trigger.every !== 'hourly' && (
            <Field label={required(t('rules2.at'))} help={t('rules2.atHelp')} error={errorOf('at')}>
              <input type="time" value={trigger.at ?? ''} onChange={(e) => set({ at: e.target.value })} />
            </Field>
          )}
          <details className="explain">
            <summary>{t('ruleChain.howItWorks')}</summary>
            <p>{t('ruleChain.explainSchedule')}</p>
          </details>
        </>
      )}
      {isTaskTrigger(trigger.kind) && (
        <TaskStateChoice kind={trigger.kind} onChoose={(kind) => set({ kind })} />
      )}
      {trigger.kind === 'incoming' && (
        <BodyFields fields={trigger.fields ?? []} errorOf={errorOf} onChange={(fields) => set({ fields })} />
      )}
    </>
  );
}

const TEXT_KINDS = ['has_label', 'has_status', 'title_contains', 'text_contains'];

interface LeafProps {
  condition: Condition;
  names: Names;
  problems: Problem[];
  chain: Chain;
  offered: PlaceValues;
  errorOf: (field: string) => string | undefined;
  onSet: (next: Condition) => void;
  onSay: (words: string) => void;
}

function LeafFields(props: LeafProps) {
  if (NEW_CONDITION_KINDS.includes(props.condition.kind)) return <NewConditionFields {...props} />;
  return <OldLeafFields {...props} />;
}

function OldLeafFields({ condition, names, errorOf, onSet }: LeafProps) {
  const { t } = useTranslation();
  const required = useRequired();
  const spaces = useQuery({
    queryKey: ['spaces'],
    queryFn: () => api.get<{ spaces: Space[] }>('/spaces'),
    enabled: condition.kind === 'in_space',
  });
  const value = condition.value ?? '';
  if (TEXT_KINDS.includes(condition.kind)) {
    return (
      <Field label={required(t(`ruleChain.field.${condition.kind}`))} error={errorOf('value')}>
        <input
          value={value}
          aria-invalid={!!errorOf('value')}
          onChange={(e) => onSet({ ...condition, value: e.target.value })}
        />
      </Field>
    );
  }
  if (condition.kind === 'older_than') {
    return (
      <Field label={required(t('rules2.days'))} error={errorOf('days')}>
        <input
          type="number"
          min={1}
          value={condition.days ?? ''}
          onChange={(e) => onSet({ ...condition, days: Number(e.target.value) })}
        />
      </Field>
    );
  }
  const chosen = value ? (
    <p>{names[value] ?? t(`ruleChain.unseen.${UNSEEN_OF[condition.kind] ?? 'page'}`)}</p>
  ) : null;
  switch (condition.kind) {
    case 'in_space':
      return (
        <Field label={required(t('ruleChain.field.space'))} error={errorOf('value')}>
          <select value={value} onChange={(e) => onSet({ ...condition, value: e.target.value })}>
            <option value="">{t('rules2.pickSpace')}</option>
            {value && !spaces.data?.spaces.some((s) => s.id === value) && (
              <option value={value}>{names[value] ?? t('ruleChain.unseen.space')}</option>
            )}
            {spaces.data?.spaces.map((s) => (
              <option key={s.id} value={s.id}>
                {s.name}
              </option>
            ))}
          </select>
        </Field>
      );
    case 'below_page':
      return (
        <>
          {chosen}
          <PagePicker
            label={required(t('ruleChain.field.page'))}
            help={errorOf('value') ?? ''}
            value=""
            onChange={(id) => onSet({ ...condition, value: id })}
          />
        </>
      );
    case 'created_by':
    case 'member_of':
    case 'group_is':
      return (
        <>
          {chosen}
          <SubjectPicker
            label={required(
              t(`ruleChain.field.${condition.kind === 'group_is' ? 'member_of' : condition.kind}`),
            )}
            usersOnly={condition.kind === 'created_by'}
            groupsOnly={condition.kind !== 'created_by'}
            onPick={(entry) => onSet({ ...condition, value: entry.id })}
          />
          {errorOf('value') && <p className="field-error">{errorOf('value')}</p>}
        </>
      );
    default:
      return null;
  }
}

const UNSEEN_OF: Record<string, string> = {
  in_space: 'space',
  below_page: 'page',
  created_by: 'person',
  member_of: 'group',
  group_is: 'group',
};

function ConditionForm({
  chain,
  card,
  index,
  names,
  problems,
  offered,
  onChange,
  onSay,
}: FormProps & { card: Extract<Card, { kind: 'condition' }> }) {
  const errorOf = useFieldError(problems);
  const set = (next: Condition) => onChange((c) => setCard(c, index, { ...card, condition: next }));
  return (
    <>
      <OtherProblems problems={problemsWithoutAPlace(card.condition, problems)} />
      <LeafFields
        condition={card.condition}
        names={names}
        problems={problems}
        chain={chain}
        offered={conditionValues(offered, valuesPlace(chain, index))}
        errorOf={errorOf}
        onSet={set}
        onSay={onSay}
      />
    </>
  );
}

/** The kinds an item of an any or not group may be: the ones that are a leaf with settings of their own. */
const GROUP_ITEM_KINDS = [
  'has_label',
  'has_status',
  'title_contains',
  'text_contains',
  'older_than',
  'group_is',
  ...NEW_CONDITION_KINDS,
];

function GroupItem({ item, names }: { item: Condition; names: Names }) {
  const sentence = useSentence(cardSentence({ kind: 'group', key: '', condition: item }, names));
  return <span className="muted">{sentence.text}</span>;
}

/** A group card as criteria rows (point 23): a lead word, the kind, the value, and remove. */
function GroupForm({
  chain,
  card,
  index,
  names,
  problems,
  offered,
  onChange,
  onSay,
}: FormProps & { card: Extract<Card, { kind: 'group' }> }) {
  const { t } = useTranslation();
  const errorOf = useFieldError(problems);
  const group = card.condition;
  const items = group.items ?? [];
  const set = (next: Condition) => onChange((c) => setCard(c, index, { ...card, condition: next }));
  const setItem = (i: number, next: Condition) =>
    set({ ...group, items: items.map((item, k) => (k === i ? next : item)) });
  return (
    <>
      {group.kind === 'not' ? (
        <p className="muted">{t('ruleChain.notGroup')}</p>
      ) : (
        <div className="toggle-pair" role="group" aria-label={t('ruleChain.matchLabel')}>
          {(['all', 'any'] as const).map((kind) => (
            <button
              key={kind}
              type="button"
              aria-pressed={group.kind === kind}
              onClick={() => set({ ...group, kind })}
            >
              {t(`ruleChain.match_${kind}`)}
            </button>
          ))}
        </div>
      )}
      <ol className="criteria">
        {items.map((item, i) => (
          <li key={i} className="criteria-row">
            <span className="criteria-lead">
              {i === 0 ? t('ruleChain.lead_if') : t(`ruleChain.lead_${group.kind}`)}
            </span>
            {isGroup(item) ? (
              <GroupItem item={item} names={names} />
            ) : (
              <div className="criteria-fields">
                <Field label={t('ruleChain.checks')}>
                  <select value={item.kind} onChange={(e) => setItem(i, freshCondition(e.target.value))}>
                    {GROUP_ITEM_KINDS.map((kind) => (
                      <option key={kind} value={kind}>
                        {t(`ruleChain.title.condition_${kind}`)}
                      </option>
                    ))}
                  </select>
                </Field>
                <LeafFields
                  condition={item}
                  names={names}
                  problems={problems}
                  chain={chain}
                  offered={conditionValues(offered, valuesPlace(chain, index))}
                  errorOf={errorOf}
                  onSet={(next) => setItem(i, next)}
                  onSay={onSay}
                />
              </div>
            )}
            <button
              type="button"
              className="icon"
              aria-label={t('ruleChain.removeCriterion', { number: i + 1 })}
              title={t('ruleChain.removeCriterion', { number: i + 1 })}
              onClick={() => set({ ...group, items: items.filter((_, k) => k !== i) })}
            >
              <IconClose size={16} />
            </button>
          </li>
        ))}
      </ol>
      {group.kind !== 'not' && (
        <button
          type="button"
          className="quiet"
          onClick={() => set({ ...group, items: [...items, { kind: 'has_label', value: '' }] })}
        >
          <IconPlus size={16} /> {t('ruleChain.addCriterion')}
        </button>
      )}
    </>
  );
}

const RECIPIENT_STEPS = ['notify', 'email', 'assign_task', 'add_watcher', 'remove_watcher'];
const TEXT_STEPS = ['add_comment', 'notify', 'email', 'assign_task', 'chat'];

/**
 * Whom a step can be for. The person in the trigger is offered to a message of a trigger that
 * names one, and stays listed where a rule already says so, so the form shows what is stored.
 */
function recipientsFor(action: RuleAction, trigger: string): string[] {
  const base = ['owner', 'author', 'user', 'group'];
  const tells = action.type === 'notify' || action.type === 'email';
  const offered = tells && PERSON_TRIGGERS.includes(trigger);
  return offered || action.to === 'person' ? [...base, 'person'] : base;
}

function ActionForm(props: FormProps & { card: Extract<Card, { kind: 'action' }> }) {
  const { chain, card, index, names, place, problems, offered, onChange, onSay } = props;
  const { t } = useTranslation();
  const errorOf = useFieldError(problems);
  const required = useRequired();
  const action = card.action;
  const set = (part: Partial<RuleAction>) =>
    onChange((c) => setCard(c, index, { ...card, action: { ...action, ...part } }));
  // The values this step may use, as the check says for the step of this card.
  const valuesAt = valuesPlace(chain, index);
  const forValues = {
    chain,
    offered: {
      values: valuesAt === null ? undefined : offered.byStep[valuesAt],
      checking: offered.checking,
    },
    onSay,
  };
  const spaces = useQuery({
    queryKey: ['spaces'],
    queryFn: () => api.get<{ spaces: Space[] }>('/spaces'),
    enabled: action.type === 'move',
  });
  const templates = useQuery({
    queryKey: ['rule-templates', place.spaceId],
    queryFn: () =>
      api.get<{ templates: TemplateSummary[] }>(
        place.spaceId ? `/spaces/${place.spaceId}/templates` : '/admin/templates',
      ),
    enabled: action.type === 'new_from_template',
  });
  const nameOf = (id: string | undefined, unseen: string) =>
    id ? (names[id] ?? t(`ruleChain.unseen.${unseen}`)) : '';
  return (
    <>
      <OtherProblems problems={problems} />
      {action.type === 'find_pages' && (
        <>
          <Field label={t('rules2.label')}>
            <input value={action.label ?? ''} onChange={(e) => set({ label: e.target.value })} />
          </Field>
          <Field label={t('rules2.olderDays')}>
            <input
              type="number"
              min={0}
              value={action.older_days ?? 0}
              onChange={(e) => set({ older_days: Number(e.target.value) })}
            />
          </Field>
          <details className="explain">
            <summary>{t('ruleChain.howItWorks')}</summary>
            <p>{t('ruleChain.explainFind')}</p>
          </details>
        </>
      )}
      {(action.type === 'add_label' || action.type === 'remove_label') && (
        <TextWithValues
          label={required(t('rules2.label'))}
          name={t('rules2.label')}
          value={action.label ?? ''}
          error={errorOf('label')}
          onChange={(label) => set({ label })}
          {...forValues}
        />
      )}
      {action.type === 'set_status' && (
        <TextWithValues
          label={required(t('ruleChain.field.status'))}
          name={t('ruleChain.field.status')}
          value={action.text ?? ''}
          error={errorOf('text')}
          onChange={(text) => set({ text })}
          {...forValues}
        />
      )}
      {RECIPIENT_STEPS.includes(action.type) && (
        <>
          <Field label={required(t('rules2.to'))} error={errorOf('to')}>
            <select
              value={action.to ?? ''}
              aria-invalid={!!errorOf('to')}
              onChange={(e) => set({ to: e.target.value, target_id: undefined })}
            >
              <option value="">{t('rules2.chooseWho')}</option>
              {recipientsFor(action, triggerKindOf(chain)).map((r) => (
                <option key={r} value={r}>
                  {t(`ruleChain.to_${r}`)}
                </option>
              ))}
            </select>
          </Field>
          {(action.to === 'user' || action.to === 'group') && (
            <>
              {action.target_id && (
                <p>{nameOf(action.target_id, action.to === 'user' ? 'person' : 'group')}</p>
              )}
              <SubjectPicker
                label={t(`ruleChain.pick_${action.to}`)}
                usersOnly={action.to === 'user'}
                groupsOnly={action.to === 'group'}
                onPick={(entry) => set({ target_id: entry.id })}
              />
            </>
          )}
        </>
      )}
      {(action.type === 'webhook' || action.type === 'chat') && (
        <Field
          label={required(t('rules2.address'))}
          help={t('rules2.addressHelp')}
          error={errorOf('address')}
        >
          <input
            type="url"
            value={action.address ?? ''}
            aria-invalid={!!errorOf('address')}
            onChange={(e) => set({ address: e.target.value })}
          />
        </Field>
      )}
      {action.type === 'webhook' && (
        <>
          <TextWithValues
            label={t('rules2.body')}
            name={t('rules2.body')}
            value={action.body ?? ''}
            error={errorOf('body')}
            long
            onChange={(body) => set({ body })}
            {...forValues}
          />
          <details className="explain">
            <summary>{t('ruleChain.howItWorks')}</summary>
            <p>{t('ruleChain.explainBody')}</p>
          </details>
        </>
      )}
      {TEXT_STEPS.includes(action.type) && (
        <TextWithValues
          label={required(t('rules2.text'))}
          name={t('rules2.text')}
          value={action.text ?? ''}
          error={errorOf('text')}
          long
          onChange={(text) => set({ text })}
          {...forValues}
        />
      )}
      {['archive', 'delete', 'copy'].includes(action.type) && (
        <p className="muted">{t('ruleChain.nothingToSet')}</p>
      )}
      {action.type === 'rename' && (
        <TextWithValues
          label={required(t('ruleChain.field.newTitle'))}
          name={t('ruleChain.field.newTitle')}
          value={action.title ?? ''}
          error={errorOf('title')}
          onChange={(title) => set({ title })}
          {...forValues}
        />
      )}
      {action.type === 'ask_approval' && (
        <TextWithValues
          label={t('ruleChain.field.approvalMessage')}
          name={t('ruleChain.field.approvalMessage')}
          value={action.text ?? ''}
          error={errorOf('text')}
          long
          onChange={(text) => set({ text })}
          {...forValues}
        />
      )}
      <PageStepFields action={action} set={set} errorOf={errorOf} required={required} />
      {action.type === 'move' && (
        <>
          {action.parent_id && <p>{t('ruleChain.belowName', { name: nameOf(action.parent_id, 'page') })}</p>}
          <PagePicker
            label={t('ruleChain.field.parent')}
            help={errorOf('place') ?? ''}
            value=""
            onChange={(id) => set({ parent_id: id || undefined, space_id: undefined })}
          />
          <Field label={t('ruleChain.field.space')} error={errorOf('place')}>
            <select
              value={action.parent_id ? '' : (action.space_id ?? '')}
              onChange={(e) => set({ space_id: e.target.value || undefined, parent_id: undefined })}
            >
              <option value="">{t('rules2.pickSpace')}</option>
              {spaces.data?.spaces.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
        </>
      )}
      {action.type === 'restrict' && (
        <>
          <Field label={required(t('ruleChain.field.restricted'))} error={errorOf('restricted')}>
            <select value={action.restricted ?? ''} onChange={(e) => set({ restricted: e.target.value })}>
              <option value="">{t('ruleChain.chooseRestriction')}</option>
              <option value="view">{t('ruleChain.restrict_view')}</option>
              <option value="edit">{t('ruleChain.restrict_edit')}</option>
            </select>
          </Field>
          {action.target_id && <p>{nameOf(action.target_id, 'group')}</p>}
          <SubjectPicker
            label={required(t('ruleChain.pick_group'))}
            groupsOnly
            onPick={(entry) => set({ target_id: entry.id })}
          />
          {errorOf('group') && <p className="field-error">{errorOf('group')}</p>}
        </>
      )}
      {action.type === 'set_owner' && (
        <>
          {action.target_id && <p>{nameOf(action.target_id, 'person')}</p>}
          <SubjectPicker
            label={required(t('ruleChain.pick_user'))}
            usersOnly
            onPick={(entry) => set({ target_id: entry.id })}
          />
          {errorOf('owner') && <p className="field-error">{errorOf('owner')}</p>}
        </>
      )}
      {action.type === 'new_from_template' && (
        <>
          {(triggerKindOf(chain) === 'space.created' || action.mode === 'trigger_space') && (
            <Field label={t('ruleChain.newPageIn')} error={errorOf('place')}>
              <select
                value={action.mode === 'trigger_space' ? action.mode : ''}
                onChange={(e) =>
                  set({ mode: e.target.value || undefined, space_id: undefined, parent_id: undefined })
                }
              >
                <option value="">{t('ruleChain.newPageHere')}</option>
                <option value="trigger_space">{t('ruleChain.newPageInNewSpace')}</option>
              </select>
            </Field>
          )}
          <Field label={required(t('ruleChain.field.template'))} error={errorOf('template')}>
            <select
              value={action.target_id ?? ''}
              onChange={(e) => set({ target_id: e.target.value || undefined })}
            >
              <option value="">{t('ruleChain.chooseTemplate')}</option>
              {action.target_id && !templates.data?.templates.some((tpl) => tpl.id === action.target_id) && (
                <option value={action.target_id}>{nameOf(action.target_id, 'template')}</option>
              )}
              {templates.data?.templates.map((tpl) => (
                <option key={tpl.id} value={tpl.id}>
                  {tpl.name}
                </option>
              ))}
            </select>
          </Field>
          <TextWithValues
            label={required(t('ruleChain.field.title'))}
            name={t('ruleChain.field.title')}
            value={action.title ?? ''}
            error={errorOf('title')}
            onChange={(title) => set({ title })}
            {...forValues}
          />
        </>
      )}
    </>
  );
}

/** The form of a For each step: the pages it goes through; its conditions and steps are cards of its arm. */
function ForEachForm({
  card,
  index,
  names,
  problems,
  onChange,
}: FormProps & { card: Extract<Card, { kind: 'action' }> }) {
  const { t } = useTranslation();
  const words = useProblemWords();
  const set = card.action.set;
  const others = problems.filter((p) => p.kind !== 'fit' && !SET_CODES.includes(p.code ?? ''));
  return (
    <>
      {others.map((p) => (
        <p key={`-${p.code ?? p.message}`} className="field-error">
          {words(p)}
        </p>
      ))}
      {set && (
        <SetFields
          set={set}
          names={names}
          problems={problems}
          onSet={(next) =>
            onChange((c) => setCard(c, index, { ...card, action: { ...card.action, set: next } }))
          }
        />
      )}
      <details className="explain">
        <summary>{t('ruleChain.howItWorks')}</summary>
        <p>{t('ruleChain.forEach.explain')}</p>
      </details>
    </>
  );
}

/** The form of the selected step, by its kind. */
export function StepForm(props: FormProps) {
  const { card } = props;
  switch (card.kind) {
    case 'trigger':
      return <TriggerForm {...props} card={card} />;
    case 'condition':
      return <ConditionForm {...props} card={card} />;
    case 'group':
      return <GroupForm {...props} card={card} />;
    default:
      return isForEach(card) ? <ForEachForm {...props} card={card} /> : <ActionForm {...props} card={card} />;
  }
}
