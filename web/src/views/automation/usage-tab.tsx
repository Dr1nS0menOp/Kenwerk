// SPDX-License-Identifier: Apache-2.0
// The Usage tab (PLT-125 to PLT-128): how much the rules did in a chosen period. When the figures
// were worked out, a list of periods and a refresh button at the end of the sub-heading line; a
// framed tile of the steps that ran; and a framed card that ranks the rules that did most. While the
// figures load, each number is a pale bar, so the screen keeps its shape. The tile of AI calls and
// its column wait for the AI of PLT-042, which is not built.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../../api';
import { Explain } from '../../components/explain';
import { IconMore } from '../../components/icons';
import { useListAddress } from '../../components/list-address';
import { Menu, MenuLink } from '../../components/menu';
import { SortHeading } from '../../components/sort-heading';
import { TableBox } from '../../components/table-box';
import { ErrorNote } from '../../components/ui';
import { useDates } from '../../dates';
import { Link } from '../../router';
import { tabAddress, usageQuery } from './automation-model';
import { PeriodField } from './filters';
import { usagePath, whereBase, whereSpaceId, type Where } from './automation-where';
import { TabHead } from './tab-head';
import { keptNote, limitState, rankRules, type Usage, type UsedRule } from './usage-model';

const MARK_SIZE = 16;
const PLACEHOLDER_ROWS = 3;

/** A figure that is still on its way: a pale bar that screen readers skip (PLT-128). */
function Pending() {
  return <span className="pale-bar" aria-hidden="true" />;
}

function RankRow({ rule, limit, base }: { rule: UsedRule; limit: number; base: string }) {
  const { t } = useTranslation();
  const state = limitState(rule.peak_hour, limit);
  const status = rule.paused ? 'paused' : rule.enabled ? 'on' : 'off';
  return (
    <tr>
      <td className="rule-name">
        <Link href={`/rules/${rule.id}`}>{rule.name}</Link>
      </td>
      <td>{rule.steps}</td>
      <td>{rule.runs}</td>
      <td>
        {t('automation.peakOfLimit', { peak: rule.peak_hour, limit })}
        {state !== 'fine' && <span className="lozenge">{t(`automation.limit_${state}`)}</span>}
      </td>
      <td>{rule.owner_name}</td>
      <td>{t(`rules2.${status}`)}</td>
      <td className="row-actions">
        <Menu
          label={t('automation.moreOf', { name: rule.name })}
          trigger={<IconMore size={MARK_SIZE} />}
          floating
        >
          <MenuLink href={`/rules/${rule.id}`}>{t('automation.openRule')}</MenuLink>
          <MenuLink href={`${tabAddress(base, 'runs')}?rule=${rule.id}`}>
            {t('automation.showItsRuns')}
          </MenuLink>
        </Menu>
      </td>
    </tr>
  );
}

function Ranking({ usage, base }: { usage: Usage; base: string }) {
  const { t } = useTranslation();
  const [sorted, setSorted] = useState({ column: 'steps', ascending: false });
  if (usage.rules.length === 0) {
    return <p className="ranking-empty muted">{t('automation.noRuleRan')}</p>;
  }
  const heading = (column: string, label: string) => (
    <SortHeading
      label={label}
      state={sorted.column !== column ? 'none' : sorted.ascending ? 'ascending' : 'descending'}
      onSort={() =>
        setSorted({ column, ascending: sorted.column === column ? !sorted.ascending : column !== 'steps' })
      }
    />
  );
  return (
    <TableBox>
      <table className="airy ranking-table">
        <caption className="visually-hidden">{t('automation.rankingCaption')}</caption>
        <thead>
          <tr>
            {heading('rule', t('automation.rule'))}
            {heading('steps', t('automation.steps'))}
            {heading('runs', t('automation.runs'))}
            {heading('peak', t('automation.peak'))}
            {heading('owner', t('rules2.owner'))}
            {heading('on', t('automation.switch'))}
            <th scope="col">
              <span className="visually-hidden">{t('common.actions')}</span>
            </th>
          </tr>
        </thead>
        <tbody>
          {rankRules(usage.rules, sorted.column, sorted.ascending).map((rule) => (
            <RankRow key={rule.id} rule={rule} limit={usage.limit} base={base} />
          ))}
        </tbody>
      </table>
    </TableBox>
  );
}

function PlaceholderRanking() {
  return (
    <div className="ranking-pending" aria-hidden="true">
      {Array.from({ length: PLACEHOLDER_ROWS }, (_, i) => (
        <Pending key={i} />
      ))}
    </div>
  );
}

export function UsageTab({ where }: { where: Where }) {
  const { t } = useTranslation();
  const dates = useDates();
  const client = useQueryClient();
  const { params } = useListAddress();
  const spaceId = whereSpaceId(where);
  const query = usageQuery(params, new Date());
  const q = useQuery({
    queryKey: ['usage', spaceId, query],
    queryFn: () => api.get<Usage>(`${usagePath(where)}?${query}`),
    placeholderData: (previous) => previous,
  });
  const usage = q.data;
  const since = usage ? keptNote(usage.from, usage.kept_from) : null;
  return (
    <>
      <TabHead title={t('automation.tab_usage')}>
        {usage && (
          <span className="muted">
            {t('automation.workedOut', { when: dates.moment(usage.computed_at) })}
          </span>
        )}
        <PeriodField />
        <button type="button" onClick={() => void client.invalidateQueries({ queryKey: ['usage', spaceId] })}>
          {t('automation.refresh')}
        </button>
      </TabHead>
      <ErrorNote error={q.error} />
      {q.isPending && (
        <p role="status" className="visually-hidden">
          {t('automation.loadingUsage')}
        </p>
      )}
      {since && <p className="muted">{t('automation.keptSince', { day: dates.day(since) })}</p>}
      <dl className="tiles framed">
        <div>
          <dt>
            {t('automation.stepsRan')}
            <Explain label={t('automation.aboutStepsRan')}>{t('automation.stepsRanHelp')}</Explain>
          </dt>
          <dd>{usage ? usage.steps : <Pending />}</dd>
        </div>
      </dl>
      <section className="ranking-card" aria-labelledby="ranking-title">
        <h3 id="ranking-title">{t('automation.rankingTitle')}</h3>
        {usage ? <Ranking usage={usage} base={whereBase(where)} /> : <PlaceholderRanking />}
      </section>
    </>
  );
}
