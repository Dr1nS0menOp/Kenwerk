// SPDX-License-Identifier: Apache-2.0
// The tasks the console asks of the worker (spec 118, wave CS2b): what each does in a sentence,
// where it stands, the code its worker wrote for a task of the third tier, and Cancel until it
// runs. No request form: a release has no kind of task before the waves that bring them.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError, type Me } from '../api';
import { Notice } from '../components/notice';
import { ConfirmDialog, ErrorNote } from '../components/ui';
import { SortTable, type SortColumn } from '../components/sort-table';
import { WorkerCode } from '../components/worker-code';
import { useDates } from '../dates';
import type { WorkerRow } from './admin-worker';
import {
  canCancel,
  progressOf,
  waitingFor,
  waitsForCode,
  type WorkerTask,
  type WorkerTaskList,
} from './worker-tasks-model';

/** The tasks read again as the workers do: a worker takes one within a minute. */
const TASKS_POLL_MS = 15_000;

/** The key of the list, which a change of a task reads again. */
const TASKS_KEY = ['worker-tasks'] as const;

/** Taking a task back, behind a question that repeats what it would do. */
function CancelTask({ task }: { task: WorkerTask }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [asking, setAsking] = useState(false);
  const cancel = useMutation({
    mutationFn: () => api.post(`/admin/worker-tasks/${task.id}/cancel`, {}),
    onSettled: () => qc.invalidateQueries({ queryKey: TASKS_KEY }),
  });
  // The worker took the task between the list and the click: say that it began, not a general failure.
  const began = cancel.error instanceof ApiError && cancel.error.code === 'task_begun';
  return (
    <>
      <button type="button" className="ghost" onClick={() => setAsking(true)} disabled={cancel.isPending}>
        {t('worker.taskCancel')}
      </button>
      {asking && (
        <ConfirmDialog
          title={t('worker.taskCancelTitle')}
          message={t('worker.taskCancelMessage', { words: task.words })}
          confirmLabel={t('worker.taskCancelConfirm')}
          onConfirm={() => cancel.mutate()}
          onClose={() => setAsking(false)}
        />
      )}
      {began ? <Notice kind="error">{t('worker.taskBegun')}</Notice> : <ErrorNote error={cancel.error} />}
    </>
  );
}

/** Where a task stands, in words: waiting, running with its count, or how it ended. */
function Standing({ task, workers }: { task: WorkerTask; workers: readonly WorkerRow[] }) {
  const { t } = useTranslation();
  const dates = useDates();
  const waiting = waitingFor(task, workers, Date.now());
  const progress = progressOf(task);
  return (
    <>
      {task.state === 'running' && (
        <p role="status">
          {progress
            ? t('worker.taskProgress', { step: task.step, done: progress.done, of: progress.of })
            : t('worker.taskRunning', { step: task.step })}
        </p>
      )}
      {task.state === 'failed' && <p>{t('worker.taskFailedStep', { step: task.step })}</p>}
      {(task.state === 'refused' || task.state === 'cancelled') && task.step && <p>{task.step}</p>}
      {waiting === 'worker' && <p className="note">{t('worker.taskWaitsForWorker')}</p>}
      {waiting === 'date' && task.not_before && (
        <p className="note">{t('worker.taskWaitsForDate', { when: dates.moment(task.not_before) })}</p>
      )}
    </>
  );
}

/** The code of a task of the third tier, from the worker's log, for a system administrator. */
function TaskCode({ task, list }: { task: WorkerTask; list: WorkerTaskList }) {
  const { t } = useTranslation();
  return (
    <WorkerCode
      path={`/admin/worker-tasks/${task.id}/code`}
      entered={false}
      wrongCodes={list.tries - task.tries_left}
      tries={list.tries}
      invalidate={TASKS_KEY}
      words={{
        shown: t('worker.taskCodeShown', { minutes: list.code_lifetime_minutes }),
        waits: t('worker.taskCodeWaits'),
        label: t('worker.taskCodeLabel'),
        button: t('worker.taskCodeButton'),
        wrong: (count) => t('worker.taskCodeWrong', { count }),
      }}
    />
  );
}

/** The cell of what the request does: its sentence, and for the third tier why it waits for a code. */
function What({ task }: { task: WorkerTask }) {
  const { t } = useTranslation();
  return (
    <>
      <p>{task.words}</p>
      {task.tier === 3 && <small className="muted">{t('worker.taskNeedsCode')}</small>}
    </>
  );
}

/** Every task the console asked of the worker, newest first, once there is one. */
export function WorkerTasks({ workers, me }: { workers: readonly WorkerRow[]; me: Me }) {
  const { t } = useTranslation();
  const dates = useDates();
  const isSystem = me.global_permissions.includes('system_administrator');
  const q = useQuery({
    queryKey: TASKS_KEY,
    queryFn: () => api.poll<WorkerTaskList>('/admin/worker-tasks'),
    refetchInterval: TASKS_POLL_MS,
  });
  if (q.error) return <ErrorNote error={q.error} />;
  const list = q.data;
  // A release with no kind of task has none to show, and the section stays as it was.
  if (!list || list.tasks.length === 0) return null;
  const columns: SortColumn<WorkerTask>[] = [
    { key: 'what', label: t('worker.taskColWhat'), value: (r) => r.words, show: (r) => <What task={r} /> },
    {
      key: 'asked',
      label: t('worker.taskColAsked'),
      value: (r) => r.requested_at,
      show: (r) => (
        <>
          {r.requested_by_name || t('worker.taskByCommand')}
          <br />
          <small className="muted">
            <time dateTime={r.requested_at}>{dates.moment(r.requested_at)}</time>
          </small>
        </>
      ),
    },
    {
      key: 'state',
      label: t('worker.taskColState'),
      value: (r) => t(`worker.taskState_${r.state}`),
      show: (r) => (
        <>
          <span className="lozenge">{t(`worker.taskState_${r.state}`)}</span>
          <Standing task={r} workers={workers} />
          {isSystem && waitsForCode(r) && <TaskCode task={r} list={list} />}
          {!isSystem && waitsForCode(r) && <p className="note">{t('worker.taskCodeSystemOnly')}</p>}
        </>
      ),
    },
    {
      key: 'actions',
      label: t('worker.taskColActions'),
      value: () => '',
      actions: true,
      show: (r) => (canCancel(r) ? <CancelTask task={r} /> : null),
    },
  ];
  const newestFirst = [...list.tasks].sort((a, b) => b.requested_at.localeCompare(a.requested_at));
  return (
    <>
      <h2>{t('worker.tasksTitle')}</h2>
      <SortTable caption={t('worker.tasksTitle')} columns={columns} rows={newestFirst} rowKey={(r) => r.id} />
    </>
  );
}
