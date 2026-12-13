// SPDX-License-Identifier: Apache-2.0
// The pages one step of a run acted on, fifty at a time, each named as the reader may see it
// (spec 121, wave AU2, PLT-170): what "Show each page" opens under a step of the Runs tab.
import { useTranslation } from 'react-i18next';
import { useInfiniteQuery } from '@tanstack/react-query';
import { api } from '../../api';
import { ErrorNote, Loading } from '../../components/ui';
import { stepNote, type LoggedRun, type LoggedStep, type RunStepPagesPage } from './run-types';

/** What happened to one page: its state, and the reason when the step has one in words. */
function PageOutcome({ step }: { step: LoggedStep }) {
  const { t } = useTranslation();
  const note = stepNote(step.note);
  return (
    <span className="muted">
      {t(`automation.step_${step.state}`, { defaultValue: step.state })}
      {note && note.key !== 'found' && `: ${t(`automation.note_${note.key}`)}`}
    </span>
  );
}

export function RunStepPages({ run, place }: { run: LoggedRun; place: string }) {
  const { t } = useTranslation();
  const path = `/rules/${run.rule_id}/runs/${run.id}/steps/${place}/pages`;
  const q = useInfiniteQuery({
    queryKey: ['rule-run-pages', run.rule_id, run.id, place],
    initialPageParam: '',
    queryFn: ({ pageParam }) =>
      api.get<RunStepPagesPage>(pageParam ? `${path}?${new URLSearchParams({ cursor: pageParam })}` : path),
    getNextPageParam: (last) => last.next || undefined,
  });
  const steps = q.data?.pages.flatMap((page) => page.pages) ?? [];
  return (
    <div className="run-step-pages">
      <ErrorNote error={q.error} />
      {q.isPending && <Loading />}
      {q.data && steps.length === 0 && <p className="muted">{t('automation.noPagesOfStep')}</p>}
      <ul className="plain-list">
        {steps.map((step, i) => (
          <li key={`${step.page_id ?? 'hidden'}-${i}`}>
            {step.page_hidden ? <span className="muted">{t('automation.pageHidden')}</span> : step.page_title}{' '}
            <PageOutcome step={step} />
          </li>
        ))}
      </ul>
      {q.hasNextPage && (
        <p>
          <button type="button" onClick={() => void q.fetchNextPage()} disabled={q.isFetchingNextPage}>
            {t('common.more')}
          </button>
        </p>
      )}
    </div>
  );
}
