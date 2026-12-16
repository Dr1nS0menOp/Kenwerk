// SPDX-License-Identifier: Apache-2.0
// The settings of a For each step (spec 121, AU5; PLT-071, PLT-137): which pages it goes through.
// Each set has the fields its kind needs, and the rows of criteria are the filters of the Content
// screen, one row of each kind. What is missing is said beside its field, as the server's check
// said it (PLT-149).
import { useTranslation } from 'react-i18next';
import { IconClose } from '../../components/icons';
import { PagePicker, SubjectPicker } from '../../components/picker';
import { Field } from '../../components/ui';
import {
  CRITERION_KINDS,
  CRITERION_PEOPLE_MAX,
  INACTIVE_MONTHS,
  QUERY_LANGUAGE,
  RELATED_KINDS,
  SCOPE_KINDS,
  type Criterion,
  type Problem,
  type RuleSet,
} from '../rule-definition';
import type { Names } from './sentences';
import { useRequired } from './value-fields';
import { useProblemWords } from './words';

const REMOVE_ICON_SIZE = 16;

/** The codes of the problems a set can have; the form of the set says them beside its fields. */
export const SET_CODES = [
  'choose_months',
  'choose_related',
  'needs_criteria',
  'criterion_twice',
  'not_a_criterion',
  'choose_people',
  'needs_value',
  'give_dates',
  'choose_scope',
  'choose_page',
  'query_too_long',
  'query_not_understood',
  'choose_language',
];

/** The words of the problems with some codes, one after the other, or nothing when there are none. */
function useCodeError(problems: Problem[]) {
  const { t } = useTranslation();
  const words = useProblemWords();
  return (...codes: string[]) => {
    const found = problems.filter((p) => p.kind !== 'fit' && p.code !== undefined && codes.includes(p.code));
    // A row of criteria has its own words for a missing value: the condition's would speak of a condition.
    return found.length > 0
      ? found
          .map((p) => (p.code === 'needs_value' ? t('ruleChain.setProblem.needs_value') : words(p)))
          .join(' ')
      : undefined;
  };
}

/** A row that begins with what it has no field for yet. */
function freshCriterion(kind: Criterion['kind']): Criterion {
  return kind === 'inactive' ? { kind, months: INACTIVE_MONTHS[2] } : { kind };
}

function MonthsField({
  months,
  error,
  onChange,
}: {
  months: number | undefined;
  error: string | undefined;
  onChange: (months: number) => void;
}) {
  const { t } = useTranslation();
  const required = useRequired();
  return (
    <Field label={required(t('ruleChain.forEach.months'))} error={error}>
      <select value={months ?? ''} aria-invalid={!!error} onChange={(e) => onChange(Number(e.target.value))}>
        {months === undefined && <option value="">{t('ruleChain.forEach.chooseMonths')}</option>}
        {INACTIVE_MONTHS.map((count) => (
          <option key={count} value={count}>
            {t('ruleChain.forEach.month', { count })}
          </option>
        ))}
      </select>
    </Field>
  );
}

function CheckBox({
  label,
  checked,
  onChange,
}: {
  label: string;
  checked: boolean;
  onChange: (checked: boolean) => void;
}) {
  return (
    <label className="check">
      <input type="checkbox" checked={checked} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  );
}

function PeopleField({
  people,
  names,
  label,
  onChange,
}: {
  people: string[];
  names: Names;
  label: string;
  onChange: (people: string[]) => void;
}) {
  const { t } = useTranslation();
  return (
    <>
      <ul className="plain-list people-chosen">
        {people.map((id) => {
          const name = names[id] ?? t('ruleChain.unseen.person');
          return (
            <li key={id} className="people-chip">
              <span>{name}</span>
              <button
                type="button"
                className="icon"
                aria-label={t('ruleChain.forEach.removePerson', { name })}
                title={t('ruleChain.forEach.removePerson', { name })}
                onClick={() => onChange(people.filter((other) => other !== id))}
              >
                <IconClose size={REMOVE_ICON_SIZE} />
              </button>
            </li>
          );
        })}
      </ul>
      {people.length < CRITERION_PEOPLE_MAX && (
        <SubjectPicker
          label={label}
          usersOnly
          onPick={(entry) => onChange(people.includes(entry.id) ? people : [...people, entry.id])}
        />
      )}
    </>
  );
}

function CriterionFields({
  row,
  names,
  errorOf,
  onChange,
}: {
  row: Criterion;
  names: Names;
  errorOf: (...codes: string[]) => string | undefined;
  onChange: (row: Criterion) => void;
}) {
  const { t } = useTranslation();
  const required = useRequired();
  // The check names the first row that is wrong, not which one, so only a row still lacking its value says so.
  const peopleCount = (row.people ?? []).length;
  const wrongPeople = (peopleCount === 0 || peopleCount > CRITERION_PEOPLE_MAX) && errorOf('choose_people');
  const missingValue = (row.value ?? '').trim() === '' ? errorOf('needs_value') : undefined;
  switch (row.kind) {
    case 'authors':
    case 'owners':
      return (
        <>
          <PeopleField
            people={row.people ?? []}
            names={names}
            label={required(t('ruleChain.forEach.pickPerson'))}
            onChange={(people) => onChange({ ...row, people })}
          />
          {wrongPeople && <p className="field-error">{wrongPeople}</p>}
        </>
      );
    case 'owner_disabled':
      return <p className="muted">{t('ruleChain.forEach.ownerDisabled')}</p>;
    case 'status':
    case 'label':
      return (
        <Field label={required(t(`ruleChain.criterion.${row.kind}`))} error={missingValue}>
          <input
            value={row.value ?? ''}
            aria-invalid={!!missingValue}
            onChange={(e) => onChange({ ...row, value: e.target.value })}
          />
        </Field>
      );
    case 'inactive':
      return (
        <>
          <MonthsField
            months={row.months}
            error={errorOf('choose_months')}
            onChange={(months) => onChange({ ...row, months })}
          />
          <CheckBox
            label={t('ruleChain.forEach.withParents')}
            checked={row.with_parents ?? false}
            onChange={(withParents) => onChange({ ...row, with_parents: withParents })}
          />
        </>
      );
    default:
      return (
        <>
          <Field label={t('ruleChain.forEach.from')} help={t('ruleChain.forEach.day')}>
            <input
              type="date"
              value={row.from ?? ''}
              aria-invalid={!!errorOf('give_dates')}
              onChange={(e) => onChange({ ...row, from: e.target.value })}
            />
          </Field>
          <Field label={t('ruleChain.forEach.until')} help={t('ruleChain.forEach.day')}>
            <input
              type="date"
              value={row.until ?? ''}
              aria-invalid={!!errorOf('give_dates')}
              onChange={(e) => onChange({ ...row, until: e.target.value })}
            />
          </Field>
          {errorOf('give_dates') && <p className="field-error">{errorOf('give_dates')}</p>}
        </>
      );
  }
}

/** The rows of a set of criteria: each kind of row at most once, added from the kinds still free. */
function CriteriaRows({
  rows,
  names,
  errorOf,
  onChange,
}: {
  rows: Criterion[];
  names: Names;
  errorOf: (...codes: string[]) => string | undefined;
  onChange: (rows: Criterion[]) => void;
}) {
  const { t } = useTranslation();
  const free = CRITERION_KINDS.filter((kind) => !rows.some((row) => row.kind === kind));
  const rowsError = errorOf('needs_criteria', 'criterion_twice', 'not_a_criterion');
  return (
    <>
      <p className="muted">{t('ruleChain.forEach.rowsHelp')}</p>
      {rows.length === 0 && <p className="muted">{t('ruleChain.forEach.noRows')}</p>}
      <ol className="criteria">
        {rows.map((row, i) => (
          <li key={row.kind} className="criteria-row">
            <span className="criteria-lead">
              {i === 0 ? t('ruleChain.lead_if') : t('ruleChain.lead_all')}
            </span>
            <div className="criteria-fields">
              <strong>{t(`ruleChain.criterion.${row.kind}`)}</strong>
              <CriterionFields
                row={row}
                names={names}
                errorOf={errorOf}
                onChange={(next) => onChange(rows.map((other, k) => (k === i ? next : other)))}
              />
            </div>
            <button
              type="button"
              className="icon"
              aria-label={t('ruleChain.forEach.removeRow', {
                number: i + 1,
                kind: t(`ruleChain.criterion.${row.kind}`),
              })}
              title={t('ruleChain.forEach.removeRow', {
                number: i + 1,
                kind: t(`ruleChain.criterion.${row.kind}`),
              })}
              onClick={() => onChange(rows.filter((_, k) => k !== i))}
            >
              <IconClose size={REMOVE_ICON_SIZE} />
            </button>
          </li>
        ))}
      </ol>
      {rowsError && <p className="field-error">{rowsError}</p>}
      {free.length > 0 && (
        <Field label={t('ruleChain.forEach.addRow')}>
          <select
            value=""
            onChange={(e) => {
              const kind = free.find((candidate) => candidate === e.target.value);
              if (kind) onChange([...rows, freshCriterion(kind)]);
            }}
          >
            <option value="">{t('ruleChain.forEach.chooseRow')}</option>
            {free.map((kind) => (
              <option key={kind} value={kind}>
                {t(`ruleChain.criterion.${kind}`)}
              </option>
            ))}
          </select>
        </Field>
      )}
    </>
  );
}

/** The fields of a scope (PLT-172): which pages of the space, and what that kind of scope needs. */
function ScopeFields({
  set,
  names,
  errorOf,
  onSet,
}: {
  set: RuleSet;
  names: Names;
  errorOf: (...codes: string[]) => string | undefined;
  onSet: (set: RuleSet) => void;
}) {
  const { t } = useTranslation();
  const required = useRequired();
  const queryError = errorOf('needs_value', 'query_too_long', 'query_not_understood', 'choose_language');
  return (
    <>
      <Field label={required(t('ruleChain.forEach.scope'))} error={errorOf('choose_scope')}>
        <select
          value={set.of ?? ''}
          aria-invalid={!!errorOf('choose_scope')}
          // A scope keeps only the fields of its own kind, so a change of kind leaves nothing behind.
          onChange={(e) => {
            const of = SCOPE_KINDS.find((kind) => kind === e.target.value);
            if (of) onSet({ kind: 'scope', of, ...(of === 'query' ? { language: QUERY_LANGUAGE } : {}) });
          }}
        >
          {SCOPE_KINDS.map((kind) => (
            <option key={kind} value={kind}>
              {t(`ruleChain.forEach.scope_${kind}`)}
            </option>
          ))}
        </select>
      </Field>
      {set.of === 'below' && (
        <>
          {set.page_id && <p>{names[set.page_id] ?? t('ruleChain.unseen.page')}</p>}
          <PagePicker
            label={required(t('ruleChain.forEach.scopePage'))}
            help={errorOf('choose_page') ?? ''}
            value=""
            onChange={(id) => onSet({ ...set, page_id: id || undefined })}
          />
        </>
      )}
      {set.of === 'criteria' && (
        <CriteriaRows
          rows={set.criteria ?? []}
          names={names}
          errorOf={errorOf}
          onChange={(criteria) => onSet({ ...set, criteria })}
        />
      )}
      {set.of === 'query' && (
        <Field label={required(t('ruleChain.field.query'))} error={queryError}>
          <textarea
            rows={3}
            value={set.query ?? ''}
            aria-invalid={!!queryError}
            onChange={(e) => onSet({ ...set, language: QUERY_LANGUAGE, query: e.target.value })}
          />
        </Field>
      )}
      <p className="muted">{t('ruleChain.forEach.scopeExplain')}</p>
    </>
  );
}

/** The fields of the set a For each step goes through, by the kind of the set. */
export function SetFields({
  set,
  names,
  problems,
  onSet,
}: {
  set: RuleSet;
  names: Names;
  problems: Problem[];
  onSet: (set: RuleSet) => void;
}) {
  const { t } = useTranslation();
  const required = useRequired();
  const errorOf = useCodeError(problems);
  switch (set.kind) {
    case 'inactive':
      return (
        <>
          <MonthsField
            months={set.months}
            error={errorOf('choose_months')}
            onChange={(months) => onSet({ ...set, months })}
          />
          <CheckBox
            label={t('ruleChain.forEach.withParents')}
            checked={set.with_parents ?? false}
            onChange={(withParents) => onSet({ ...set, with_parents: withParents })}
          />
        </>
      );
    case 'owner_disabled':
      return <p className="muted">{t('ruleChain.forEach.ownerDisabled')}</p>;
    case 'related':
      return (
        <Field label={required(t('ruleChain.forEach.related'))} error={errorOf('choose_related')}>
          <select
            value={set.related ?? ''}
            aria-invalid={!!errorOf('choose_related')}
            onChange={(e) =>
              onSet({ ...set, related: RELATED_KINDS.find((kind) => kind === e.target.value) })
            }
          >
            <option value="">{t('ruleChain.forEach.chooseRelated')}</option>
            {RELATED_KINDS.map((kind) => (
              <option key={kind} value={kind}>
                {t(`ruleChain.forEach.related_${kind}`)}
              </option>
            ))}
          </select>
        </Field>
      );
    case 'pages_with_tasks':
      return (
        <CheckBox
          label={t('ruleChain.forEach.overdue')}
          checked={set.overdue ?? false}
          onChange={(overdue) => onSet({ ...set, overdue })}
        />
      );
    case 'scope':
      return <ScopeFields set={set} names={names} errorOf={errorOf} onSet={onSet} />;
    default:
      return (
        <CriteriaRows
          rows={set.criteria ?? []}
          names={names}
          errorOf={errorOf}
          onChange={(criteria) => onSet({ ...set, criteria })}
        />
      );
  }
}
