// SPDX-License-Identifier: Apache-2.0
// The settings of the four conditions of spec 121, wave AU6: compare two values, criteria of a page,
// a person, and a query in the search syntax. Labels above their fields, what is missing beside its
// field or its row, as the server's check said (PLT-149).
import { useTranslation } from 'react-i18next';
import { GuideLink } from '../../components/guide-link';
import { IconClose, IconPlus } from '../../components/icons';
import { SubjectPicker } from '../../components/picker';
import { Field } from '../../components/ui';
import {
  COMPARISONS,
  MAX_CRITERIA,
  PAGE_FIELDS,
  PATTERN_COMPARISONS,
  PERSON_KINDS,
  QUERY_LANGUAGE,
  comparisonsOfField,
  type Condition,
  type PageCriterion,
  type Problem,
} from '../rule-definition';
import type { Chain } from './chain-model';
import type { Names } from './sentences';
import { TextWithValues, useRequired, type PlaceValues } from './value-fields';
import { useProblemWords } from './words';

const SEARCH_GUIDE = 'guide/searching.md';
const VALUES_GUIDE = 'guide/rule-conditions.md#values';
const PATTERNS_GUIDE = 'guide/rule-conditions.md#patterns';
const PAGE_GUIDE = 'guide/rule-conditions.md#details-of-the-page';
const PERSON_GUIDE = 'guide/rule-conditions.md#a-person';
const QUERY_GUIDE = 'guide/rule-conditions.md#a-search';

/** The kinds this file makes the settings of. */
export const NEW_CONDITION_KINDS = ['compare', 'page', 'person', 'query'];

/** A condition just chosen: its kind, and what its kind needs to start from. */
export function freshCondition(kind: string): Condition {
  return kind === 'query' ? { kind, language: QUERY_LANGUAGE } : { kind };
}

interface FieldsProps {
  condition: Condition;
  names: Names;
  problems: Problem[];
  chain: Chain;
  /** The values of the run that a text may take, such as the title of the page, as the check offers them. */
  offered: PlaceValues;
  /** The words of the field a problem belongs to, if it has one (PLT-149). */
  errorOf: (field: string) => string | undefined;
  onSet: (next: Condition) => void;
  onSay: (words: string) => void;
}

/** The problems of a condition that its own settings do not show beside a field or a row. */
export function problemsWithoutAPlace(condition: Condition, problems: Problem[]): Problem[] {
  if (!NEW_CONDITION_KINDS.includes(condition.kind) || condition.kind === 'page') return [];
  if (condition.kind === 'person') {
    return problems.filter((p) => p.code !== 'choose_who' && p.code !== 'choose_subjects');
  }
  return problems;
}

/** The settings of a compare, page, person or query condition, or nothing for another kind. */

export function NewConditionFields(props: FieldsProps) {
  switch (props.condition.kind) {
    case 'compare':
      return <CompareFields {...props} />;
    case 'page':
      return <PageFields {...props} />;
    case 'person':
      return <PersonFields {...props} />;
    case 'query':
      return <QueryFields {...props} />;
    default:
      return null;
  }
}

function MatchCase({ condition, onSet }: Pick<FieldsProps, 'condition' | 'onSet'>) {
  const { t } = useTranslation();
  return (
    <label className="check">
      <input
        type="checkbox"
        checked={condition.match_case ?? false}
        onChange={(e) => onSet({ ...condition, match_case: e.target.checked })}
      />
      {t('ruleChain.matchCase')}
    </label>
  );
}

function CompareFields({ condition, chain, offered, errorOf, onSet, onSay }: FieldsProps) {
  const { t } = useTranslation();
  const required = useRequired();
  const how = condition.compare || 'equals';
  return (
    <>
      <TextWithValues
        label={required(t('ruleChain.field.first'))}
        name={t('ruleChain.field.first')}
        value={condition.first ?? ''}
        error={errorOf('first') ?? errorOf('text')}
        chain={chain}
        offered={offered}
        onChange={(first) => onSet({ ...condition, first })}
        onSay={onSay}
      />
      <Field label={required(t('ruleChain.field.compare'))} error={errorOf('compare')}>
        <select value={how} onChange={(e) => onSet({ ...condition, compare: e.target.value })}>
          {COMPARISONS.map((kind) => (
            <option key={kind} value={kind}>
              {t(`ruleChain.compare.${kind}`)}
            </option>
          ))}
        </select>
      </Field>
      <TextWithValues
        label={t('ruleChain.field.second')}
        name={t('ruleChain.field.second')}
        value={condition.second ?? ''}
        error={errorOf('second')}
        chain={chain}
        offered={offered}
        onChange={(second) => onSet({ ...condition, second })}
        onSay={onSay}
      />
      {PATTERN_COMPARISONS.includes(how) && <p className="muted">{t('ruleChain.patternHint')}</p>}
      {(how === 'equals' || how === 'not_equals') && <p className="muted">{t('ruleChain.emptyHint')}</p>}
      <MatchCase condition={condition} onSet={onSet} />
      <details className="explain">
        <summary>{t('ruleChain.howItWorks')}</summary>
        <p>{t('ruleChain.explainCompare')}</p>
        <p>{t('ruleChain.explainComparePattern')}</p>
        <p>{t('ruleChain.explainCompareNumbers')}</p>
        <p>
          <GuideLink path={VALUES_GUIDE}>{t('ruleChain.valuesHelp')}</GuideLink>{' '}
          <GuideLink path={PATTERNS_GUIDE}>{t('ruleChain.patternsHelp')}</GuideLink>
        </p>
      </details>
    </>
  );
}

/** The problems of one row of a page condition: the server says which, in `where`. */
function rowProblems(problems: Problem[], row: number): Problem[] {
  return problems.filter((p) => (p.where ?? '').endsWith(`criterion/${row}`));
}

function PageFields({ condition, names, problems, chain, offered, onSet, onSay }: FieldsProps) {
  const { t } = useTranslation();
  const rows = condition.criteria ?? [];
  const setRows = (criteria: PageCriterion[]) => onSet({ ...condition, criteria });
  const setRow = (i: number, next: PageCriterion) => setRows(rows.map((row, k) => (k === i ? next : row)));
  const ownProblems = problems.filter((p) => !(p.where ?? '').includes('criterion/'));
  return (
    <>
      <OwnProblems problems={ownProblems} />
      <ol className="criteria">
        {rows.map((row, i) => (
          <li key={i} className="criteria-row">
            <span className="criteria-lead">
              {i === 0 ? t('ruleChain.lead_if') : t('ruleChain.lead_all')}
            </span>
            <div className="criteria-fields">
              <CriterionFields
                row={row}
                number={i + 1}
                names={names}
                chain={chain}
                offered={offered}
                problems={rowProblems(problems, i)}
                onSet={(next) => setRow(i, next)}
                onSay={onSay}
              />
            </div>
            <button
              type="button"
              className="icon"
              aria-label={t('ruleChain.removeCriterion', { number: i + 1 })}
              title={t('ruleChain.removeCriterion', { number: i + 1 })}
              onClick={() => setRows(rows.filter((_, k) => k !== i))}
            >
              <IconClose size={16} />
            </button>
          </li>
        ))}
      </ol>
      {rows.some((row) => ['text', 'labels'].includes(PAGE_FIELDS[row.field] ?? '')) && (
        <MatchCase condition={condition} onSet={onSet} />
      )}
      {rows.length < MAX_CRITERIA ? (
        <button type="button" className="quiet" onClick={() => setRows([...rows, { field: '' }])}>
          <IconPlus size={16} /> {t('ruleChain.addCriterion')}
        </button>
      ) : (
        <p className="muted">{t('ruleChain.criteriaFull', { count: MAX_CRITERIA })}</p>
      )}
      <details className="explain">
        <summary>{t('ruleChain.howItWorks')}</summary>
        <p>{t('ruleChain.explainPage')}</p>
        <p>{t('ruleChain.explainPageDates')}</p>
        <p>
          <GuideLink path={PAGE_GUIDE}>{t('ruleChain.pageHelp')}</GuideLink>
        </p>
      </details>
    </>
  );
}

/** Problems the form has no place for beside a field, so none is lost. */
function OwnProblems({ problems }: { problems: Problem[] }) {
  const words = useProblemWords();
  return (
    <>
      {problems.map((p) => (
        <p key={`${p.where ?? ''}-${p.code ?? p.message}`} className="field-error">
          {words(p)}
        </p>
      ))}
    </>
  );
}

interface RowProps {
  row: PageCriterion;
  number: number;
  names: Names;
  chain: Chain;
  offered: PlaceValues;
  problems: Problem[];
  onSet: (next: PageCriterion) => void;
  onSay: (words: string) => void;
}

/** The words of a comparison on a field of this sort: a day is before or after, a person is one of. */
function howKey(family: string | undefined, kind: string): string {
  return family === 'people' || family === 'flag' || family === 'date'
    ? `ruleChain.criterionHow.${family}_${kind}`
    : `ruleChain.compare.${kind}`;
}

function CriterionFields({ row, number, names, chain, offered, problems, onSet, onSay }: RowProps) {
  const { t } = useTranslation();
  const family = PAGE_FIELDS[row.field];
  const comparisons = comparisonsOfField(row.field);
  const words = useProblemWords();
  const problem = problems[0];
  return (
    <>
      <Field label={t('ruleChain.criterionField', { number })}>
        <select
          value={row.field}
          // A field of another sort starts again: its comparisons and values are not those of the last.
          onChange={(e) => onSet({ field: e.target.value })}
        >
          <option value="">{t('ruleChain.chooseField')}</option>
          {Object.keys(PAGE_FIELDS).map((field) => (
            <option key={field} value={field}>
              {t(`ruleChain.pageField.${field}`)}
            </option>
          ))}
        </select>
      </Field>
      {comparisons.length > 0 && (
        <Field label={t('ruleChain.criterionCompare', { number })}>
          <select
            value={row.compare || 'equals'}
            onChange={(e) => onSet({ ...row, compare: e.target.value })}
          >
            {comparisons.map((kind) => (
              <option key={kind} value={kind}>
                {t(howKey(family, kind))}
              </option>
            ))}
          </select>
        </Field>
      )}
      <CriterionValue
        row={row}
        number={number}
        names={names}
        chain={chain}
        offered={offered}
        onSet={onSet}
        onSay={onSay}
      />
      {problem && <p className="field-error">{words(problem)}</p>}
    </>
  );
}

function CriterionValue({
  row,
  number,
  names,
  chain,
  offered,
  onSet,
  onSay,
}: Pick<RowProps, 'row' | 'number' | 'names' | 'chain' | 'offered' | 'onSet' | 'onSay'>) {
  const { t } = useTranslation();
  switch (PAGE_FIELDS[row.field]) {
    case 'people':
      return (
        <People
          label={t('ruleChain.pick_user')}
          ids={row.people ?? []}
          names={names}
          onChange={(people) => onSet({ ...row, people })}
        />
      );
    case 'flag':
      return (
        <Field label={t('ruleChain.criterionValue', { number })}>
          <select value={row.value ?? ''} onChange={(e) => onSet({ ...row, value: e.target.value })}>
            <option value="">{t('ruleChain.chooseYesNo')}</option>
            <option value="yes">{t('ruleChain.yes')}</option>
            <option value="no">{t('ruleChain.no')}</option>
          </select>
        </Field>
      );
    case 'date':
      return (
        <>
          <TextWithValues
            label={t('ruleChain.criterionValue', { number })}
            name={t('ruleChain.criterionValue', { number })}
            value={row.value ?? ''}
            chain={chain}
            offered={offered}
            onChange={(value) => onSet({ ...row, value })}
            onSay={onSay}
          />
          <p className="muted">{t('ruleChain.dateHint')}</p>
        </>
      );
    case undefined:
      return null;
    default:
      return (
        <TextWithValues
          label={t('ruleChain.criterionValue', { number })}
          name={t('ruleChain.criterionValue', { number })}
          value={row.value ?? ''}
          chain={chain}
          offered={offered}
          onChange={(value) => onSet({ ...row, value })}
          onSay={onSay}
        />
      );
  }
}

/** People or groups already chosen, each with a button that takes it away, and the picker for more. */
function People({
  label,
  ids,
  names,
  groups,
  onChange,
}: {
  label: string;
  ids: string[];
  names: Names;
  groups?: boolean;
  onChange: (ids: string[]) => void;
}) {
  const { t } = useTranslation();
  const unseen = t(groups ? 'ruleChain.unseen.group' : 'ruleChain.unseen.person');
  return (
    <>
      {ids.length > 0 && (
        <ul className="plain-list">
          {ids.map((id) => (
            <li key={id} className="criteria-row">
              <span>{names[id] ?? unseen}</span>
              <button
                type="button"
                className="icon"
                aria-label={t('ruleChain.removeChosen', { name: names[id] ?? unseen })}
                title={t('ruleChain.removeChosen', { name: names[id] ?? unseen })}
                onClick={() => onChange(ids.filter((other) => other !== id))}
              >
                <IconClose size={16} />
              </button>
            </li>
          ))}
        </ul>
      )}
      <SubjectPicker
        label={label}
        usersOnly={!groups}
        groupsOnly={groups}
        onPick={(entry) => onChange(ids.includes(entry.id) ? ids : [...ids, entry.id])}
      />
    </>
  );
}

function PersonFields({ condition, names, problems, onSet }: FieldsProps) {
  const { t } = useTranslation();
  const required = useRequired();
  const error = (code: string) => problems.find((p) => p.code === code);
  const words = useProblemWords();
  const who = error('choose_who');
  const subjects = error('choose_subjects');
  return (
    <>
      <Field label={required(t('ruleChain.field.who'))} error={who ? words(who) : undefined}>
        <select value={condition.who ?? ''} onChange={(e) => onSet({ ...condition, who: e.target.value })}>
          <option value="">{t('ruleChain.chooseWho')}</option>
          {PERSON_KINDS.map((kind) => (
            <option key={kind} value={kind}>
              {t(`ruleChain.whoOption.${kind}`)}
            </option>
          ))}
        </select>
      </Field>
      <People
        label={t('ruleChain.pick_user')}
        ids={condition.people ?? []}
        names={names}
        onChange={(people) => onSet({ ...condition, people })}
      />
      <People
        label={t('ruleChain.pick_group')}
        ids={condition.groups ?? []}
        names={names}
        groups
        onChange={(groups) => onSet({ ...condition, groups })}
      />
      {subjects && <p className="field-error">{words(subjects)}</p>}
      <p className="muted">{t('ruleChain.personHint')}</p>
      <details className="explain">
        <summary>{t('ruleChain.howItWorks')}</summary>
        <p>{t('ruleChain.explainPerson')}</p>
        <p>
          <GuideLink path={PERSON_GUIDE}>{t('ruleChain.personHelp')}</GuideLink>
        </p>
      </details>
    </>
  );
}

function QueryFields({ condition, errorOf, onSet }: FieldsProps) {
  const { t } = useTranslation();
  const required = useRequired();
  return (
    <>
      <Field label={required(t('ruleChain.field.query'))} error={errorOf('value')}>
        <textarea
          rows={3}
          value={condition.value ?? ''}
          aria-invalid={!!errorOf('value')}
          // The language is kept with the query, so another one can join later without changing it.
          onChange={(e) => onSet({ ...condition, language: QUERY_LANGUAGE, value: e.target.value })}
        />
      </Field>
      <details className="explain">
        <summary>{t('ruleChain.howItWorks')}</summary>
        <p>{t('ruleChain.explainQuery')}</p>
        <p>{t('ruleChain.explainQueryExample')}</p>
        <p>{t('ruleChain.explainQueryStrict')}</p>
        <p>
          <GuideLink path={QUERY_GUIDE}>{t('ruleChain.queryHelp')}</GuideLink>{' '}
          <GuideLink path={SEARCH_GUIDE}>{t('ruleChain.searchHelp')}</GuideLink>
        </p>
      </details>
    </>
  );
}
