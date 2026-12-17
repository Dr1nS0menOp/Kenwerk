// SPDX-License-Identifier: Apache-2.0
// The workers that carry out what the server may not (spec 118): the Worker section of
// Overview, and the workers on the upgrade page. Both only show.
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { api, type Me } from '../api';
import { ErrorNote, formatSize, Loading } from '../components/ui';
import { WorkerTasks } from './worker-tasks';
import { TableBox } from '../components/table-box';
import { Notice } from '../components/notice';
import { useDates } from '../dates';

/** The Worker section reads again as the other pages of what runs do. */
const WORKER_POLL_MS = 15_000;

export type WorkerPlatform = 'compose' | 'kubernetes' | 'systemd' | 'unknown';

export interface WorkerRow {
  id: string;
  platform: WorkerPlatform;
  version: string;
  max_migration: number;
  started_at: string;
  seen_at: string;
  live: boolean;
  log_level: string;
  key_present: boolean;
  capabilities: string[];
  targets: { name: string; kind: string; free_bytes: number; total_bytes: number }[];
  problem: string;
  events_checked_at: string | null;
  events_breach: string;
}

export interface WorkersArea {
  workers: WorkerRow[];
  earlier: { seen_at: string; key_present: boolean; recent: boolean } | null;
  live: number;
  platform: WorkerPlatform;
}

/** The capabilities a worker of this release can name, in the order the section lists them. */
const CAPABILITIES = ['migrate', 'backup', 'restore', 'checkpoint', 'events_check'] as const;

function Capabilities({ worker }: { worker: WorkerRow }) {
  const { t } = useTranslation();
  const known = CAPABILITIES.filter((c) => worker.capabilities.includes(c));
  if (known.length === 0) return <span className="muted">{t('worker.capabilitiesNone')}</span>;
  return <>{known.map((c) => t(`worker.capability_${c}`)).join(', ')}</>;
}

function Target({ worker }: { worker: WorkerRow }) {
  const { t } = useTranslation();
  const target = worker.targets[0];
  if (!target) return <span className="muted">{t('worker.targetNone')}</span>;
  return (
    <>
      {t('worker.targetFree', { free: formatSize(target.free_bytes), total: formatSize(target.total_bytes) })}
    </>
  );
}

/** Every worker that reported, with what it can do. */
export function WorkersTable({ workers }: { workers: WorkerRow[] }) {
  const { t } = useTranslation();
  const dates = useDates();
  return (
    <TableBox>
      <table>
        <thead>
          <tr>
            <th>{t('worker.colPlatform')}</th>
            <th>{t('installation.colVersion')}</th>
            <th>{t('installation.colMigration')}</th>
            <th>{t('worker.colCan')}</th>
            <th>{t('worker.colKey')}</th>
            <th>{t('worker.colTarget')}</th>
            <th>{t('installation.colLogLevel')}</th>
            <th>{t('installation.colLastSeen')}</th>
            <th>{t('installation.colState')}</th>
          </tr>
        </thead>
        <tbody>
          {workers.map((w) => (
            <tr key={w.id}>
              <td>{t(`worker.platform_${w.platform}`)}</td>
              <td>{w.version}</td>
              <td>{w.max_migration}</td>
              <td>
                <Capabilities worker={w} />
              </td>
              <td>{w.key_present ? t('worker.keyHeld') : t('worker.keyMissing')}</td>
              <td>
                <Target worker={w} />
              </td>
              <td>{w.log_level ? t(`installation.level_${w.log_level}`) : ''}</td>
              <td>
                <time dateTime={w.seen_at}>{dates.moment(w.seen_at)}</time>
              </td>
              <td>
                <span className="lozenge">{w.live ? t('installation.live') : t('installation.gone')}</span>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableBox>
  );
}

/** The warnings that hold for the workers: an earlier release, two at once, a problem of one. */
export function WorkerWarnings({ area }: { area: WorkersArea }) {
  const { t } = useTranslation();
  const dates = useDates();
  const problems = area.workers.filter((w) => w.live && w.problem);
  return (
    <>
      {area.earlier && (
        <Notice kind="warning" title={t('worker.earlierTitle')}>
          {t('worker.earlier', { when: dates.moment(area.earlier.seen_at) })}{' '}
          {area.earlier.key_present ? t('worker.keyHeldSentence') : t('worker.keyMissingSentence')}
        </Notice>
      )}
      {area.live > 1 && (
        <Notice kind="warning" title={t('worker.twoTitle')}>
          {t('worker.two', { count: area.live })}
        </Notice>
      )}
      {problems.map((w) => (
        <Notice key={w.id} kind="warning" title={t('worker.problemTitle')}>
          {w.problem}
        </Notice>
      ))}
    </>
  );
}

/** What to do when no worker reported: the way each platform starts one. */
function NoWorker() {
  const { t } = useTranslation();
  return (
    <Notice kind="warning" title={t('worker.noneTitle')}>
      <p>{t('worker.none')}</p>
      <ul>
        <li>{t('worker.noneCompose')}</li>
        <li>{t('worker.noneKubernetes')}</li>
        <li>{t('worker.noneSystemd')}</li>
      </ul>
    </Notice>
  );
}

/** Overview, Worker (spec 118, D16): every worker that reported, read-only. */
export function WorkerTab({ me }: { me: Me }) {
  const { t } = useTranslation();
  const q = useQuery({
    queryKey: ['workers'],
    queryFn: () => api.poll<WorkersArea>('/admin/workers'),
    refetchInterval: WORKER_POLL_MS,
  });
  if (q.error) return <ErrorNote error={q.error} />;
  if (!q.data) return <Loading />;
  const area = q.data;
  return (
    <>
      <WorkerWarnings area={area} />
      {area.workers.length === 0 && !area.earlier ? <NoWorker /> : null}
      {area.workers.length > 0 && <WorkersTable workers={area.workers} />}
      <p className="muted">{t('worker.foot')}</p>
      <WorkerTasks workers={area.workers} me={me} />
    </>
  );
}
