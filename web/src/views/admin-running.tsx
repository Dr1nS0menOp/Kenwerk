// SPDX-License-Identifier: Apache-2.0
import { useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type Me } from '../api';
import { useCapabilities } from '../capabilities';
import { ExperimentalOff } from '../components/experimental-off';
import { ConfirmDialog, ErrorNote, Field, formatSize, Loading } from '../components/ui';
import { Notice } from '../components/notice';
import { useDates } from '../dates';
import { TableBox } from '../components/table-box';
import { WorkerCode } from '../components/worker-code';
import { ConfirmFields, needsConfirmation, type Confirmation } from '../components/confirm-change';
import { platformWays, restoreWorks, useWorkers } from './worker-platform';
import type { WorkerPlatform } from './admin-worker';
import {
  differingOnThisNode,
  otherProcesses,
  THIS_NODE,
  type ProcessesArea,
} from './configuration-processes';
import { DiffersMark, ProcessPanel, ProcessTabs, ReportedSettings } from './configuration-tabs';

/** How often the backup page reads the worker's state again: a request is taken within a minute. */
const BACKUPS_POLL_MS = 15_000;

interface BackupRun {
  name: string;
  reason: 'schedule' | 'request' | 'manual';
  started_at: string;
  finished_at: string;
  ok: boolean;
  size_bytes: number | null;
  message: string;
  restore_ok: boolean | null;
  restore_at: string | null;
  restore_seconds: number | null;
}

interface BackupOverview {
  settings: { interval_hours: number; keep: number };
  worker: {
    seen_at: string;
    absent: boolean;
    default_interval_hours: number;
    default_keep: number;
    key_present: boolean;
    key_fingerprint: string;
    /** What the backup service holds to; 0 until it said (spec 076). */
    held_keep: number;
    held_interval_hours: number;
  } | null;
  /** An ask for fewer backups or fewer rounds that waits for the code from the log. */
  confirmation: {
    asked_at: string;
    keep: number;
    interval_hours: number;
    code_shown: boolean;
    code_entered: boolean;
    wrong_codes: number;
  } | null;
  confirmation_tries: number;
  request: { requested_at: string; claimed_at: string | null } | null;
  runs: BackupRun[];
  restore_check: {
    name: string;
    checked_at: string;
    ok: boolean;
    seconds: number | null;
    message: string;
  } | null;
  requests_per_hour: number;
  restore: Restore | null;
  installation_name: string;
  restores_per_day: number;
  restore_code_tries: number;
}

interface Restore {
  id: string;
  backup_name: string;
  requested_by_name: string;
  requested_at: string;
  state:
    | 'requested'
    | 'preparing'
    | 'stopping'
    | 'backing_up'
    | 'restoring'
    | 'checking'
    | 'done'
    | 'refused'
    | 'failed';
  step: string;
  safety_name: string;
  changed: boolean;
  updated_at: string;
  finished_at: string | null;
  /** The backup service wrote the confirmation code to its log (spec 070). */
  code_shown: boolean;
  /** A code was entered and waits for the backup service to compare it. */
  code_entered: boolean;
  wrong_codes: number;
}

/** A whole number of 1 or more from a field, or 0 for "as the installation was started". */
function wholeOrDefault(text: string): number {
  const n = Number.parseInt(text, 10);
  return Number.isFinite(n) && n > 0 ? n : 0;
}

/** Whether the backup service holds to more backups, or more rounds, than the schedule asks:
 * fewer take effect only with the code from its log (spec 076). */
function holdsMore(data: BackupOverview): boolean {
  const w = data.worker;
  if (!w || w.held_keep === 0) return false;
  const keep = data.settings.keep || w.default_keep;
  const hours = data.settings.interval_hours || w.default_interval_hours;
  return w.held_keep > keep || w.held_interval_hours < hours;
}

function BackupSchedule({ data, isSystem }: { data: BackupOverview; isSystem: boolean }) {
  const { t } = useTranslation();
  const qc = useQueryClient();
  const [hours, setHours] = useState(
    data.settings.interval_hours ? String(data.settings.interval_hours) : '',
  );
  const [keep, setKeep] = useState(data.settings.keep ? String(data.settings.keep) : '');
  const [confirm, setConfirm] = useState<Confirmation | null>(null);
  useEffect(() => {
    setHours(data.settings.interval_hours ? String(data.settings.interval_hours) : '');
    setKeep(data.settings.keep ? String(data.settings.keep) : '');
  }, [data.settings.interval_hours, data.settings.keep]);
  const save = useMutation({
    mutationFn: () => {
      const schedule = { interval_hours: wholeOrDefault(hours), keep: wholeOrDefault(keep) };
      return confirm
        ? api.put('/admin/settings/backups/confirmed', { settings: schedule, code: confirm.code.trim() })
        : api.put('/admin/settings/backups', schedule);
    },
    onSuccess: () => {
      setConfirm(null);
      return qc.invalidateQueries({ queryKey: ['backups'] });
    },
    onError: (error) => {
      if (isSystem && needsConfirmation(error)) setConfirm((c) => c ?? { code: '', reason: '' });
    },
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    save.mutate();
  };
  const w = data.worker;
  return (
    <form onSubmit={submit} className="settings-form">
      <h2>{t('running.schedule')}</h2>
      {w && holdsMore(data) && (
        <Notice kind="info">
          {t('running.heldMore', { keep: w.held_keep, hours: w.held_interval_hours })}
        </Notice>
      )}
      <Field
        label={t('running.intervalHours')}
        help={
          w
            ? t('running.intervalHelp', { hours: w.default_interval_hours })
            : t('running.intervalHelpNoWorker')
        }
      >
        <input inputMode="numeric" value={hours} onChange={(e) => setHours(e.target.value)} />
      </Field>
      <Field
        label={t('running.keep')}
        help={w ? t('running.keepHelp', { keep: w.default_keep }) : t('running.keepHelpNoWorker')}
      >
        <input inputMode="numeric" value={keep} onChange={(e) => setKeep(e.target.value)} />
      </Field>
      <ErrorNote error={save.error} />
      {confirm && <ConfirmFields value={confirm} onChange={setConfirm} note={t('running.fewerNote')} />}
      <div>
        <button type="submit" className="primary" disabled={save.isPending}>
          {confirm ? t('rules.confirmButton') : t('common.save')}
        </button>
      </div>
    </form>
  );
}

/** Where an ask for fewer backups stands: waiting for the code in the log, or for its check. */
function FewerBackups({ data, isSystem }: { data: BackupOverview; isSystem: boolean }) {
  const { t } = useTranslation();
  const c = data.confirmation;
  if (!c) return null;
  if (!c.code_shown) {
    return <Notice kind="info">{t('running.fewerAsked')}</Notice>;
  }
  if (!isSystem) {
    return <Notice kind="info">{t('running.fewerSystemOnly')}</Notice>;
  }
  return (
    <LogCode
      path="/admin/backups/schedule/code"
      entered={c.code_entered}
      wrongCodes={c.wrong_codes}
      tries={data.confirmation_tries}
      button={t('running.fewerCodeButton')}
    />
  );
}

function WorkerState({ data }: { data: BackupOverview }) {
  const { t } = useTranslation();
  const dates = useDates();
  const ways = platformWays(useWorkers()?.platform ?? 'unknown');
  const w = data.worker;
  if (!w) {
    return <Notice kind="info">{t('running.workerNone')}</Notice>;
  }
  return (
    <>
      {w.absent ? (
        <Notice kind="warning" title={t('running.workerAbsentTitle')}>
          {t('running.workerAbsent', { when: dates.moment(w.seen_at) })}
        </Notice>
      ) : (
        <p role="status" className="muted">
          {t('running.workerSeen', { when: dates.moment(w.seen_at) })}
        </p>
      )}
      {w.key_present ? (
        <p className="muted">{t('running.keyPresent', { fingerprint: w.key_fingerprint })}</p>
      ) : (
        <Notice kind="warning" title={t('running.keyMissingTitle')}>
          {t(`running.keyMissing${ways.words}`)}
        </Notice>
      )}
    </>
  );
}

function BackUpNow({ data }: { data: BackupOverview }) {
  const { t } = useTranslation();
  const dates = useDates();
  const qc = useQueryClient();
  const ask = useMutation({
    mutationFn: () => api.post('/admin/backups/request'),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['backups'] }),
  });
  const r = data.request;
  return (
    <>
      {r ? (
        <p role="status">
          {r.claimed_at
            ? t('running.making', { when: dates.moment(r.requested_at) })
            : t('running.requested', { when: dates.moment(r.requested_at) })}
        </p>
      ) : (
        <p>
          <button type="button" onClick={() => ask.mutate()} disabled={ask.isPending}>
            {t('running.backUpNow')}
          </button>{' '}
          <small className="muted">{t('running.backUpNowHelp', { count: data.requests_per_hour })}</small>
        </p>
      )}
      <ErrorNote error={ask.error} />
    </>
  );
}

function BackupList({ runs }: { runs: BackupRun[] }) {
  const { t } = useTranslation();
  const dates = useDates();
  if (runs.length === 0) return <p className="muted">{t('running.empty')}</p>;
  return (
    <TableBox>
      <table>
        <thead>
          <tr>
            <th>{t('running.colTime')}</th>
            <th>{t('running.colReason')}</th>
            <th>{t('running.colSize')}</th>
            <th>{t('running.colState')}</th>
            <th>{t('running.colRestore')}</th>
          </tr>
        </thead>
        <tbody>
          {runs.map((r) => (
            <tr key={`${r.name}-${r.finished_at}`}>
              <td>
                <time dateTime={r.finished_at}>{dates.moment(r.finished_at)}</time>
                <br />
                <small className="muted">{r.name}</small>
              </td>
              <td>{t(`running.reason_${r.reason}`)}</td>
              <td>{r.size_bytes === null ? '' : formatSize(r.size_bytes)}</td>
              <td>{r.ok ? t('running.stateOk') : t('running.stateFailed', { message: r.message })}</td>
              <td>
                {r.restore_ok === null
                  ? t('running.restoreNotTested')
                  : r.restore_ok
                    ? t('running.restoreTestedOk', { seconds: r.restore_seconds ?? 0 })
                    : t('running.restoreTestedFailed')}
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableBox>
  );
}

function RestoreCheck({ data }: { data: BackupOverview }) {
  const { t } = useTranslation();
  const dates = useDates();
  const c = data.restore_check;
  return (
    <>
      <h2>{t('running.restoreTitle')}</h2>
      {!c ? (
        <Notice kind="info">{t('running.restoreNone')}</Notice>
      ) : c.ok ? (
        <p>
          {t('running.restoreOk', {
            name: c.name,
            when: dates.moment(c.checked_at),
            seconds: c.seconds ?? 0,
          })}
        </p>
      ) : (
        <Notice kind="error">
          {t('running.restoreFailed', { name: c.name, when: dates.moment(c.checked_at), message: c.message })}
        </Notice>
      )}
    </>
  );
}

/** The code the backup service wrote to its log, typed in by someone who can read that log
 * (specs 070 and 076). Only a system administrator, who could ask for what it confirms,
 * enters it. */
function LogCode({
  path,
  entered,
  wrongCodes,
  tries,
  button,
}: {
  path: string;
  entered: boolean;
  wrongCodes: number;
  tries: number;
  button: string;
}) {
  const { t } = useTranslation();
  const ways = platformWays(useWorkers()?.platform ?? 'unknown');
  return (
    <WorkerCode
      path={path}
      entered={entered}
      wrongCodes={wrongCodes}
      tries={tries}
      invalidate={['backups']}
      words={{
        shown: t(`running.restoreCodeShown${ways.words}`),
        waits: t('running.restoreCodeWaits'),
        label: t('running.restoreCodeLabel'),
        button,
        wrong: (count) => t('running.restoreCodeWrong', { count }),
      }}
    />
  );
}

/** Where the latest restore stands: waiting for the worker, running, done, or stopped. Only a
 * system administrator confirms or takes back a restore (spec 076). */
function RestoreState({
  r,
  tries,
  canConfirm,
  canCancel,
}: {
  r: Restore;
  tries: number;
  canConfirm: boolean;
  canCancel: boolean;
}) {
  const { t } = useTranslation();
  const dates = useDates();
  const qc = useQueryClient();
  const ways = platformWays(useWorkers()?.platform ?? 'unknown');
  const cancel = useMutation({
    mutationFn: () => api.del('/admin/backups/restore'),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['backups'] }),
  });
  if (r.state === 'requested') {
    return (
      <>
        <p role="status">
          {t('running.restoreAsked', { name: r.backup_name, when: dates.moment(r.requested_at) })}
        </p>
        {canConfirm && r.code_shown && (
          <LogCode
            path="/admin/backups/restore/code"
            entered={r.code_entered}
            wrongCodes={r.wrong_codes}
            tries={tries}
            button={t('running.restoreCodeButton')}
          />
        )}
        {canCancel && (
          <p>
            <button type="button" onClick={() => cancel.mutate()} disabled={cancel.isPending}>
              {t('running.restoreCancel')}
            </button>
          </p>
        )}
        <ErrorNote error={cancel.error} />
      </>
    );
  }
  if (r.state === 'done') {
    return (
      <p role="status" className="muted">
        {t('running.restoreDone', {
          name: r.backup_name,
          when: dates.moment(r.finished_at ?? r.updated_at),
          safety: r.safety_name,
        })}
      </p>
    );
  }
  if (r.state === 'refused') {
    return <Notice kind="info">{t('running.restoreRefused', { name: r.backup_name, step: r.step })}</Notice>;
  }
  if (r.state === 'failed') {
    return (
      <Notice kind="error">
        <p>{t(`running.restoreBroke${ways.words}`, { name: r.backup_name, step: r.step })}</p>
        {ways.wayBack && (
          <pre>
            <code>{ways.wayBack}</code>
          </pre>
        )}
      </Notice>
    );
  }
  return <p role="status">{t('running.restoreRunning', { name: r.backup_name, step: r.step })}</p>;
}

/** A restore over the live installation (spec 059): the worker stops every node, makes a
 * safety backup, restores and checks. It asks for the installation's name typed out and a
 * second factor; a passkey confirmed just before counts too. */
function RestoreOver({ data }: { data: BackupOverview }) {
  const { t } = useTranslation();
  const dates = useDates();
  const qc = useQueryClient();
  const workers = useWorkers();
  const ways = platformWays(workers?.platform ?? 'unknown');
  const good = data.runs.filter((r) => r.ok);
  const [name, setName] = useState('');
  const [confirm, setConfirm] = useState('');
  const [code, setCode] = useState('');
  const chosen = good.find((r) => r.name === name) ?? good[0];
  const ask = useMutation({
    mutationFn: () =>
      api.post('/admin/backups/restore', { name: chosen?.name ?? '', confirm, code: code.trim() }),
    onSuccess: () => {
      setConfirm('');
      setCode('');
      return qc.invalidateQueries({ queryKey: ['backups'] });
    },
  });
  const open = data.restore !== null && data.restore.finished_at === null;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    ask.mutate();
  };
  return (
    <>
      <h2>{t('running.restoreHowTitle')}</h2>
      {data.restore && <RestoreState r={data.restore} tries={data.restore_code_tries} canConfirm canCancel />}
      {!restoreWorks(workers) && (
        // A platform without a restore command restores by hand; elsewhere the worker misses
        // something it needs, which the Worker section names.
        <Notice kind="info">
          {t(ways.restoreRequest ? 'running.restoreNoWorker' : `running.restoreByCommand${ways.words}`)}
        </Notice>
      )}
      {!open && chosen && restoreWorks(workers) && (
        <form onSubmit={submit} className="settings-form">
          <Field label={t('running.restoreWhich')}>
            <select value={chosen.name} onChange={(e) => setName(e.target.value)}>
              {good.map((r) => (
                <option key={r.name} value={r.name}>
                  {r.name}
                </option>
              ))}
            </select>
          </Field>
          <Notice kind="warning" title={t('running.restoreLossTitle')}>
            {t('running.restoreLoss', { name: chosen.name, when: dates.moment(chosen.started_at) })}
          </Notice>
          <p>{t('running.restoreSafety')}</p>
          <Field label={t('running.restoreConfirmLabel', { name: data.installation_name })}>
            <input value={confirm} onChange={(e) => setConfirm(e.target.value)} autoComplete="off" />
          </Field>
          <Field label={t('running.restoreCode')} help={t('running.restoreCodeHelp')}>
            <input
              value={code}
              onChange={(e) => setCode(e.target.value)}
              autoComplete="one-time-code"
              inputMode="text"
            />
          </Field>
          <ErrorNote error={ask.error} />
          <div>
            <button
              type="submit"
              className="danger"
              disabled={ask.isPending || confirm.trim() !== data.installation_name}
            >
              {t('running.restoreButton')}
            </button>{' '}
            <small className="muted">{t('running.restoreLimit', { count: data.restores_per_day })}</small>
          </div>
        </form>
      )}
      {chosen && ways.restoreRequest && restoreWorks(workers) && (
        <>
          <p>{t(`running.restoreByCommand${ways.words}`)}</p>
          <pre>
            <code>{ways.restoreRequest(chosen.name, data.installation_name)}</code>
          </pre>
        </>
      )}
    </>
  );
}

export function BackupsTab({ me }: { me: Me }) {
  const { t } = useTranslation();
  const capabilities = useCapabilities();
  const q = useQuery({
    queryKey: ['backups'],
    queryFn: () => api.poll<BackupOverview>('/admin/backups'),
    refetchInterval: BACKUPS_POLL_MS,
  });
  if (q.error) return <ErrorNote error={q.error} />;
  if (!q.data) return <Loading />;
  const isSystem = me.global_permissions.includes('system_administrator');
  return (
    <>
      <p>{t('running.backupsIntro')}</p>
      <WorkerState data={q.data} />
      <BackUpNow data={q.data} />
      <BackupSchedule data={q.data} isSystem={isSystem} />
      <FewerBackups data={q.data} isSystem={isSystem} />
      <h2>{t('running.list')}</h2>
      <BackupList runs={q.data.runs} />
      <RestoreCheck data={q.data} />
      {/* A restore brings back every account and grant of the backup (spec 066). Restore
          from the console is an experimental part (spec 069). */}
      {isSystem && capabilities.console_restore ? (
        <RestoreOver data={q.data} />
      ) : (
        <>
          <h2>{t('running.restoreHowTitle')}</h2>
          {q.data.restore && (
            <RestoreState
              r={q.data.restore}
              tries={q.data.restore_code_tries}
              canConfirm={false}
              canCancel={isSystem}
            />
          )}
          {capabilities.console_restore ? (
            <p className="muted">{t('running.restoreSystemOnly')}</p>
          ) : (
            <ExperimentalOff />
          )}
        </>
      )}
    </>
  );
}

interface ConfigurationRow {
  name: string;
  value: string;
  source: string;
  /** The value or its source differs from what the server started with (CSL-601). */
  changes_at_restart: boolean;
  running: { value: string; source: string } | null;
}

interface Configuration {
  settings: ConfigurationRow[];
  problems: string[];
  tracing: { name: string; value: string; source: string }[];
  probe: { done: boolean; at: string | null; warnings: { setting: string; message: string }[] };
  /** What the nodes and the workers reported; null where the server tells none. */
  processes: ProcessesArea | null;
}

/** Why a setting the server reads at its start is shown and not changed (CSL-607). */
const WHY_NOT_HERE: Record<string, string> = {
  DATABASE_URL: 'start',
  MIGRATE_DATABASE_URL: 'start',
  LISTEN_DATABASE_URL: 'start',
  PUBLIC_URL: 'start',
  HTTP_ADDR: 'start',
  WOPI_ADDR: 'start',
  ROLE: 'start',
  DATA_DIR: 'start',
  MASTER_KEY_FILE: 'start',
  TRUSTED_PROXIES: 'start',
  SMTP_PASSWORD: 'secret',
  OIDC_CLIENT_SECRET: 'secret',
  COLLAB_TOKEN: 'secret',
  METRICS_TOKEN: 'secret',
  PDF_PASSWORD: 'secret',
  OUTWARD_ALLOW_PRIVATE: 'outward',
  PUBLISH_DIR: 'publish',
  UPGRADE_BACKUP_MAX_AGE: 'backup',
  CONTRACT_GRACE: 'grace',
  OIDC_AUTO_CREATE: 'oidc',
  OIDC_ALLOW_UNVERIFIED_EMAIL: 'oidc',
  LOG_LEVEL: 'logLevel',
};

function ConfigurationValue({ row, differs }: { row: ConfigurationRow; differs: boolean }) {
  const { t } = useTranslation();
  if (!row.changes_at_restart) {
    return (
      <>
        {row.value}
        {differs && (
          <>
            {' '}
            <DiffersMark />
          </>
        )}
      </>
    );
  }
  return (
    <>
      {row.value} <span className="lozenge">{t('installation.changesAtRestart')}</span>
      {differs && (
        <>
          {' '}
          <DiffersMark />
        </>
      )}
      {row.running && (
        <>
          <br />
          <small className="muted">
            {t('installation.runningNow', { value: row.running.value, source: row.running.source })}
          </small>
        </>
      )}
    </>
  );
}

function ConfigurationProbe({ probe }: { probe: Configuration['probe'] }) {
  const { t } = useTranslation();
  const dates = useDates();
  if (!probe.done || !probe.at) return <p className="muted">{t('installation.probeNone')}</p>;
  if (probe.warnings.length === 0) {
    return <p>{t('installation.probeOk', { when: dates.moment(probe.at) })}</p>;
  }
  return (
    <Notice kind="warning" title={t('installation.probeWarnedTitle')}>
      <p>{t('installation.probeWarned', { when: dates.moment(probe.at) })}</p>
      <ul>
        {probe.warnings.map((w) => (
          <li key={w.setting}>
            <code>{`KENWERK_${w.setting}`}</code>: {w.message}
          </li>
        ))}
      </ul>
    </Notice>
  );
}

function TracingVariables({ rows }: { rows: Configuration['tracing'] }) {
  const { t } = useTranslation();
  if (rows.length === 0) return <p className="muted">{t('installation.tracingNone')}</p>;
  return (
    <TableBox>
      <table>
        <thead>
          <tr>
            <th>{t('running.colSetting')}</th>
            <th>{t('running.colValue')}</th>
            <th>{t('running.colSource')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((s) => (
            <tr key={s.name}>
              <th scope="row">
                <code>{s.name}</code>
              </th>
              <td>{s.value}</td>
              <td>{s.source}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableBox>
  );
}

/** The settings the node that answered started with and what a restart would take. */
function ThisNodeSettings({ rows, differing }: { rows: ConfigurationRow[]; differing: ReadonlySet<string> }) {
  const { t } = useTranslation();
  return (
    <TableBox>
      <table>
        <thead>
          <tr>
            <th>{t('running.colSetting')}</th>
            <th>{t('running.colValue')}</th>
            <th>{t('running.colSource')}</th>
            <th>{t('installation.colWhy')}</th>
          </tr>
        </thead>
        <tbody>
          {rows.map((s) => (
            <tr key={s.name}>
              <th scope="row">
                <code>{s.name}</code>
              </th>
              <td>
                <ConfigurationValue row={s} differs={differing.has(s.name)} />
              </td>
              <td>{s.source}</td>
              <td>{WHY_NOT_HERE[s.name] ? t(`installation.why_${WHY_NOT_HERE[s.name]}`) : ''}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </TableBox>
  );
}

/** The sentence that says a source "environment" cannot tell what wrote the environment, naming the
 * file of the platform the workers run on (CSL-606); where none is known it names them all. */
function fromOutsideKey(platform: WorkerPlatform | undefined): string {
  return platform && platform !== 'unknown'
    ? `installation.fromOutside_${platform}`
    : 'installation.fromOutside';
}

/** Configuration (CSL-600 to CSL-612): what the server started with, read-only, with its source. */
export function ConfigurationTab() {
  const { t } = useTranslation();
  const [tab, setTab] = useState(THIS_NODE);
  const q = useQuery({
    queryKey: ['configuration'],
    queryFn: () => api.get<Configuration>('/admin/configuration'),
  });
  if (q.error) return <ErrorNote error={q.error} />;
  if (!q.data) return <Loading />;
  const area = q.data.processes;
  const others = otherProcesses(area);
  const shown = others.find((p) => p.id === tab);
  const settings = <ThisNodeSettings rows={q.data.settings} differing={differingOnThisNode(area)} />;
  return (
    <>
      <p>{t('running.configIntro')}</p>
      {q.data.problems.length > 0 && (
        <Notice kind="error">
          <p>{t('running.configProblems')}</p>
          <ul>
            {q.data.problems.map((p) => (
              <li key={p}>{p}</li>
            ))}
          </ul>
        </Notice>
      )}
      {others.length === 0 ? (
        settings
      ) : (
        <>
          <ProcessTabs others={others} current={shown ? tab : THIS_NODE} onChange={setTab} />
          <ProcessPanel tab={shown ? tab : THIS_NODE}>
            {shown ? <ReportedSettings process={shown} /> : settings}
          </ProcessPanel>
          {area && (
            <p className="muted">{t('installation.mustAgree', { names: area.must_agree.join(', ') })}</p>
          )}
        </>
      )}
      <p className="muted">{t(fromOutsideKey(area?.platform))}</p>
      <p className="muted">{t('installation.configCommand')}</p>
      <h2>{t('installation.tracingTitle')}</h2>
      <p>{t('installation.tracingIntro')}</p>
      <TracingVariables rows={q.data.tracing} />
      <h2>{t('installation.probeTitle')}</h2>
      <ConfigurationProbe probe={q.data.probe} />
    </>
  );
}

/** Logging everyone out says first how many sessions of how many people end (CSL-541). */
function EndEveryone({ onConfirm }: { onConfirm: () => void }) {
  const { t } = useTranslation();
  const [asking, setAsking] = useState(false);
  const count = useQuery({
    queryKey: ['session-count'],
    queryFn: () => api.get<{ sessions: number; people: number }>('/admin/sessions/count'),
    enabled: asking,
    staleTime: 0,
  });
  return (
    <>
      <button type="button" className="danger" onClick={() => setAsking(true)}>
        {t('running.endAll')}
      </button>
      {asking && (
        <ConfirmDialog
          title={t('running.endAll')}
          message={
            count.data
              ? t('installation.endAllCount', { sessions: count.data.sessions, people: count.data.people })
              : count.error
                ? t('running.endAllConfirm')
                : t('installation.countLoading')
          }
          confirmLabel={t('running.endAll')}
          onConfirm={onConfirm}
          onClose={() => setAsking(false)}
        />
      )}
    </>
  );
}

export function SessionsTab() {
  const { t } = useTranslation();
  const [email, setEmail] = useState('');
  const [ended, setEnded] = useState<number | null>(null);
  const end = useMutation({
    mutationFn: (body: { email: string } | { all: true }) =>
      api.post<{ ended: number }>('/admin/sessions/end', body),
    onSuccess: (out) => setEnded(out.ended),
  });
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (email.trim()) end.mutate({ email: email.trim() });
  };
  return (
    <>
      <p>{t('running.sessionsIntro')}</p>
      <form onSubmit={submit} className="settings-form">
        <Field label={t('running.oneEmail')}>
          <input type="email" value={email} onChange={(e) => setEmail(e.target.value)} />
        </Field>
        <div>
          <button type="submit" disabled={end.isPending || !email.trim()}>
            {t('running.endOne')}
          </button>
        </div>
      </form>
      <h2>{t('running.everyoneTitle')}</h2>
      <p className="warning-line">{t('running.endAllWarn')}</p>
      <EndEveryone onConfirm={() => end.mutate({ all: true })} />
      <p className="muted">{t('installation.incident')}</p>
      <ErrorNote error={end.error} />
      {ended !== null && <p role="status">{t('running.ended', { count: ended })}</p>}
    </>
  );
}
