// SPDX-License-Identifier: Apache-2.0
// The filters of the Automation screen's rows of tools (PLT-109, PLT-115, PLT-119). Each is a
// `ToolFilter`: it lives in the address, goes to the server, and has the same name on every tab.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { api, type Space } from '../../api';
import { FilterDate, FilterNumber, FilterPerson, usePersonWords } from '../../components/tool-row';
import { choiceFilter, type ToolFilter } from '../../components/tool-row-model';
import { useListAddress } from '../../components/list-address';
import {
  IconAction,
  IconAutomation,
  IconDate,
  IconFolder,
  IconList,
  IconPerson,
  IconPulse,
  IconStatus,
  IconTask,
} from '../../components/icons';
import { useDates } from '../../dates';
import { ACTIONS, TRIGGERS, ruleListPath, type Rule } from '../rule-definition';
import {
  DEFAULT_PERIOD,
  PERIOD_CHOICES,
  periodOfAddress,
  placeChoices,
  type ChosenPeriod,
  type PeriodChoice,
} from './automation-model';
import { whereSpaceId, type Where } from './automation-where';
import { RUN_STATUSES } from './run-types';

const FILTER_ICON = 16;
const FOUND_AT_MOST = 8;

/** The period in words: the name of the choice, or the two days of a range. */
export function usePeriodWords(): (period: ChosenPeriod) => string {
  const { t } = useTranslation();
  const dates = useDates();
  return (period) =>
    period.choice === 'range'
      ? t('automation.periodDays', { from: dates.day(period.from), to: dates.day(period.to) })
      : t(`insights.period_${period.choice}`);
}

/** What the period filter holds: a list of periods and, for a range, its two days. */
export function PeriodField() {
  const { t } = useTranslation();
  const { params, set, clear } = useListAddress();
  const current = periodOfAddress(params, new Date());
  const choose = (next: PeriodChoice) => {
    if (next !== 'range') clear(['from', 'to']);
    set('period', next === DEFAULT_PERIOD ? '' : next);
  };
  return (
    <>
      <label className="field">
        <span>{t('automation.period')}</span>
        <select value={current.choice} onChange={(e) => choose(e.target.value as PeriodChoice)}>
          {PERIOD_CHOICES.map((choice) => (
            <option key={choice} value={choice}>
              {choice === 'range' ? t('automation.periodRange') : t(`insights.period_${choice}`)}
            </option>
          ))}
        </select>
      </label>
      {current.choice === 'range' && (
        <>
          <FilterDate param="from" label={t('automation.from')} as="day" />
          <FilterDate param="to" label={t('automation.to')} as="day" />
        </>
      )}
    </>
  );
}

/** The period, which is the last 30 days while the address says none, and shows that (PLT-119). */
export function usePeriodFilter(): ToolFilter {
  const { t } = useTranslation();
  const { params } = useListAddress();
  const words = usePeriodWords();
  const current = periodOfAddress(params, new Date());
  return {
    kind: 'field',
    params: ['period', 'from', 'to'],
    label: t('automation.period'),
    icon: <IconDate size={FILTER_ICON} />,
    place: 'row',
    valueText: words(current),
    fallbackText: t(`insights.period_${DEFAULT_PERIOD}`),
    field: <PeriodField />,
  };
}

/** The name of the rule a filter holds, for the words on its button. */
function useRuleWords(id: string): string {
  const rule = useQuery({
    queryKey: ['rule', id],
    queryFn: () => api.get<Rule>(`/rules/${id}`),
    enabled: Boolean(id),
  }).data;
  return rule?.name ?? id;
}

/** A field that finds a rule by part of its name, and a list to pick one from (PLT-119). */
function RuleField({ where }: { where: Where }) {
  const { t } = useTranslation();
  const { set } = useListAddress();
  const [text, setText] = useState('');
  const spaceId = whereSpaceId(where);
  const found = useQuery({
    queryKey: ['rules', spaceId, 'find', text],
    // In a space only its own rules have runs there; the rules of the instance that act in it are read-only.
    queryFn: () =>
      api.get<{ rules: Rule[] }>(
        `${ruleListPath(spaceId)}?${new URLSearchParams({ q: text, ...(spaceId ? { place: 'space' } : {}) })}`,
      ),
  });
  return (
    <>
      <label className="field">
        <span>{t('automation.findRule')}</span>
        <input value={text} onChange={(e) => setText(e.target.value)} />
      </label>
      <ul className="plain-list rule-choices" aria-label={t('automation.rulesFound')}>
        {(found.data?.rules ?? []).slice(0, FOUND_AT_MOST).map((rule) => (
          <li key={rule.id}>
            <button type="button" className="ghost" onClick={() => set('rule', rule.id)}>
              {rule.name}
            </button>
          </li>
        ))}
      </ul>
    </>
  );
}

export function useRuleFilter(where: Where): ToolFilter {
  const { t } = useTranslation();
  const { params } = useListAddress();
  const name = useRuleWords(params.get('rule') ?? '');
  return {
    kind: 'field',
    params: ['rule'],
    label: t('automation.rule'),
    icon: <IconAutomation size={FILTER_ICON} />,
    place: 'row',
    valueText: name,
    field: <RuleField where={where} />,
  };
}

/** The filters of the run log, in the order of PLT-119: the rule, the period, the run, the status, the action, the trigger. */
export function useRunFilters(where: Where): ToolFilter[] {
  const { t } = useTranslation();
  const { params } = useListAddress();
  const rule = useRuleFilter(where);
  const period = usePeriodFilter();
  return [
    rule,
    period,
    {
      kind: 'field',
      params: ['run'],
      label: t('automation.runNumber'),
      icon: <IconList size={FILTER_ICON} />,
      place: 'row',
      valueText: `#${params.get('run') ?? ''}`,
      field: <FilterNumber param="run" label={t('automation.runNumber')} />,
    },
    choiceFilter({
      param: 'status',
      label: t('automation.status'),
      icon: <IconStatus size={FILTER_ICON} />,
      place: 'row',
      values: RUN_STATUSES,
      name: (status) => t(`automation.status_${status}`),
    }),
    choiceFilter({
      param: 'action',
      label: t('automation.action'),
      icon: <IconAction size={FILTER_ICON} />,
      place: 'row',
      values: ACTIONS,
      name: (action) => t(`rules2.action_${action}`),
    }),
    choiceFilter({
      param: 'trigger',
      label: t('rules2.trigger'),
      icon: <IconPulse size={FILTER_ICON} />,
      place: 'row',
      values: TRIGGERS,
      name: (trigger) => t(`rules2.trigger_${trigger.replace('.', '_')}`),
    }),
  ];
}

/** The filters of the runs of one rule (PLT-170): the period and the status. The rule is the screen itself. */
export function useRuleRunFilters(): ToolFilter[] {
  const { t } = useTranslation();
  const period = usePeriodFilter();
  return [
    period,
    choiceFilter({
      param: 'status',
      label: t('automation.status'),
      icon: <IconStatus size={FILTER_ICON} />,
      place: 'row',
      values: RUN_STATUSES,
      name: (status) => t(`automation.status_${status}`),
    }),
  ];
}

/** The filters of the list of rules, in the order of PLT-115: where it acts, owner, action, trigger, label. */
export function useRuleListFilters(where: Where, labels: string[]): ToolFilter[] {
  const { t } = useTranslation();
  const { params } = useListAddress();
  const owner = usePersonWords(params.get('owner') ?? '');
  const spaces = useQuery({
    queryKey: ['admin-spaces'],
    queryFn: () => api.get<{ spaces: Space[] }>('/admin/spaces'),
    enabled: where.kind === 'admin',
  });
  const place = placeChoices(where.kind === 'space' ? 'space' : 'admin');
  const spaceNames = new Map((spaces.data?.spaces ?? []).map((space) => [space.id, space.name]));
  const filters: ToolFilter[] = [
    choiceFilter({
      param: 'place',
      label: t('automation.place'),
      icon: <IconFolder size={FILTER_ICON} />,
      place: 'row',
      values: [...place.values, ...spaceNames.keys()],
      fallback: place.fallback,
      name: (value) => spaceNames.get(value) ?? t(`automation.place_${value}`),
    }),
    {
      kind: 'field',
      params: ['owner'],
      label: t('rules2.owner'),
      icon: <IconPerson size={FILTER_ICON} />,
      place: 'row',
      valueText: owner,
      field: <FilterPerson param="owner" label={t('rules2.owner')} />,
    },
    choiceFilter({
      param: 'action',
      label: t('automation.action'),
      icon: <IconAction size={FILTER_ICON} />,
      place: 'row',
      values: ACTIONS,
      name: (action) => t(`rules2.action_${action}`),
    }),
    choiceFilter({
      param: 'trigger',
      label: t('rules2.trigger'),
      icon: <IconPulse size={FILTER_ICON} />,
      place: 'row',
      values: TRIGGERS,
      name: (trigger) => t(`rules2.trigger_${trigger.replace('.', '_')}`),
    }),
  ];
  // A label filter is of no use until some rule has a label (PLT-084), but one that is set stays.
  const chosen = params.get('label') ?? '';
  const known = chosen && !labels.includes(chosen) ? [...labels, chosen] : labels;
  if (known.length > 0) {
    filters.push(
      choiceFilter({
        param: 'label',
        label: t('automation.labelFilter'),
        icon: <IconTask size={FILTER_ICON} />,
        place: 'row',
        values: known,
        name: (label) => label,
      }),
    );
  }
  return filters;
}
