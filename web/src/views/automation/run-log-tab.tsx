// SPDX-License-Identifier: Apache-2.0
// The Run log tab (PLT-118 to PLT-120): the runs of every rule the viewer may manage, newest first,
// with the row of filters, a line that says which rows are shown out of how many, and the table
// of runs that the Runs tab of one rule shares.
import type { TFunction } from 'i18next';
import { useTranslation } from 'react-i18next';
import { useInfiniteQuery } from '@tanstack/react-query';
import { api } from '../../api';
import { useListAddress } from '../../components/list-address';
import { ToolRow } from '../../components/tool-row';
import { ErrorNote, Loading } from '../../components/ui';
import { runCountLine, runsQuery, type RunCountLine } from './automation-model';
import { runsPath, type Where } from './automation-where';
import { useRunFilters } from './filters';
import { RunTable } from './run-table';
import type { RunLogPage } from './run-types';
import { TabHead } from './tab-head';

/** The line under the row of filters: which rows are shown, out of how many (PLT-119). */
function countWords(t: TFunction, line: RunCountLine): string | undefined {
  switch (line.key) {
    case 'none':
      return undefined;
    case 'all':
      return t('automation.runsAll', { count: line.shown });
    case 'capped':
      return t('automation.runsCapped', { shown: line.shown, total: line.total });
    default:
      return t('automation.runsSome', { shown: line.shown, total: line.total });
  }
}

export function RunLogTab({ where }: { where: Where }) {
  const { t } = useTranslation();
  const { params } = useListAddress();
  const filters = useRunFilters(where);
  const spaceId = where.kind === 'space' ? where.space.id : null;
  // The period is part of the key, so a new day asks again.
  const query = runsQuery(params, new Date());
  const q = useInfiniteQuery({
    queryKey: ['runs', spaceId, query],
    initialPageParam: '',
    queryFn: ({ pageParam }) =>
      api.get<RunLogPage>(`${runsPath(where)}?${runsQuery(params, new Date(), pageParam)}`),
    getNextPageParam: (last) => last.next || undefined,
    placeholderData: (previous) => previous,
  });
  const pages = q.data?.pages ?? [];
  const runs = pages.flatMap((page) => page.runs);
  const first = pages[0];
  const count = first ? countWords(t, runCountLine(runs.length, first.total, first.total_capped)) : undefined;
  return (
    <>
      <TabHead title={t('automation.tab_runs')} />
      <ToolRow label={t('automation.findRuns')} filters={filters} count={count} />
      <ErrorNote error={q.error} />
      {q.isPending && <Loading />}
      {first && (
        <RunTable
          runs={runs}
          showRule
          empty={t('automation.noRuns')}
          caption={t('automation.runsCaption')}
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
