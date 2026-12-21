// SPDX-License-Identifier: Apache-2.0
// The Runs tab of a saved rule (spec 121, wave AU2, PLT-170): the table of runs of the Automation
// screen, fixed to this rule, with the filters for the status and the period, a line that says how
// many rows show, and Test this rule in its More. The draft is not read here: the tab shows the runs
// of the saved rule, and says so while there are changes not saved.
import { useTranslation } from 'react-i18next';
import { useInfiniteQuery } from '@tanstack/react-query';
import { api } from '../../api';
import { useListAddress } from '../../components/list-address';
import { Menu, MenuItem } from '../../components/menu';
import { Notice } from '../../components/notice';
import { ToolRow } from '../../components/tool-row';
import { ErrorNote, Loading } from '../../components/ui';
import { runCountLine, ruleRunsQuery } from '../automation/automation-model';
import { useRuleRunFilters } from '../automation/filters';
import { runCountWords } from '../automation/run-count';
import { RunTable } from '../automation/run-table';
import type { RunLogPage } from '../automation/run-types';
import { TabHead } from '../automation/tab-head';

export function RuleRunsTab({
  ruleId,
  changed,
  testFirst,
  onTest,
}: {
  ruleId: string;
  /** The draft differs from the saved rule. */
  changed: boolean;
  /** The rule came from a template with steps that change or send things: it asks to be tested first. */
  testFirst: boolean;
  onTest: () => void;
}) {
  const { t } = useTranslation();
  const { params } = useListAddress();
  const filters = useRuleRunFilters();
  // The period is part of the key, so a new day asks again.
  const query = ruleRunsQuery(params, new Date());
  const q = useInfiniteQuery({
    queryKey: ['rule-runs', ruleId, query],
    initialPageParam: '',
    queryFn: ({ pageParam }) =>
      api.get<RunLogPage>(`/rules/${ruleId}/runs?${ruleRunsQuery(params, new Date(), pageParam)}`),
    getNextPageParam: (last) => last.next || undefined,
    placeholderData: (previous) => previous,
  });
  const pages = q.data?.pages ?? [];
  const runs = pages.flatMap((page) => page.runs);
  const first = pages[0];
  const count = first
    ? runCountWords(t, runCountLine(runs.length, first.total, first.total_capped))
    : undefined;
  return (
    <>
      <TabHead title={t('ruleRuns.title')}>
        <Menu label={t('ruleChain.more')} className="boxed" trigger={<span>{t('ruleChain.more')}</span>}>
          <MenuItem onClick={onTest}>{t('ruleChain.test')}</MenuItem>
        </Menu>
      </TabHead>
      {testFirst && (
        <Notice kind="info">
          {t('ruleRuns.testFirst')}{' '}
          <button type="button" className="boxed" autoFocus onClick={onTest}>
            {t('ruleChain.test')}
          </button>
        </Notice>
      )}
      {changed && <Notice kind="info">{t('ruleRuns.savedRunsOnly')}</Notice>}
      <ToolRow label={t('automation.findRuns')} filters={filters} count={count} />
      <ErrorNote error={q.error} />
      {q.isPending && <Loading />}
      {first && (
        <RunTable
          runs={runs}
          showRule={false}
          empty={t('ruleRuns.noRuns')}
          caption={t('ruleRuns.caption')}
          after={
            q.hasNextPage && (
              <p>
                <button type="button" onClick={() => void q.fetchNextPage()} disabled={q.isFetchingNextPage}>
                  {t('common.more')}
                </button>
              </p>
            )
          }
        />
      )}
    </>
  );
}
