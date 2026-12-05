// SPDX-License-Identifier: Apache-2.0
// The virus scanner in the administration (spec 111, D12): whether a scanner is set up and
// answers, never where it runs, then the files the quarantine holds, each with Scan again.
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useCapabilities } from '../capabilities';
import { ExperimentalOff } from '../components/experimental-off';
import { Notice } from '../components/notice';
import { TableBox, TableEmpty } from '../components/table-box';
import { ErrorNote, Loading, RelativeTime } from '../components/ui';

type HeldState = 'pending' | 'rejected';

/** One file in quarantine, as `GET /admin/virus-scanner` gives it. */
interface Held {
  id: string;
  attachment_id: string;
  filename: string;
  version: number;
  space_name: string;
  uploader_name: string;
  state: HeldState;
  finding: string;
  /** A code of the last try without a verdict, or empty. */
  problem: string;
  attempts: number;
  queued_at: string;
  scanned_at: string | null;
  trashed: boolean;
}

interface ScannerView {
  configured: boolean;
  protocol: '' | 'clamd' | 'icap';
  /** What the last check of helpers found; null before the first check. */
  answering: boolean | null;
  checked_at: string | null;
  counts: { pending: number; rejected: number; stuck: number };
  files: Held[];
}

const viewKey = ['admin-virus-scanner'];
const COLUMNS = 6;

/** Whether files can pass now, in one notice: no scanner, one that does not answer, or one that does. */
function ScannerState({ view }: { view: ScannerView }) {
  const { t } = useTranslation();
  if (!view.configured) {
    return (
      <Notice kind="warning" title={t('virusScanner.noneTitle')}>
        {t('virusScanner.none')}
      </Notice>
    );
  }
  if (view.answering === false) {
    return (
      <Notice kind="warning" title={t('virusScanner.downTitle')}>
        {t('virusScanner.down', { protocol: t(`virusScanner.protocol_${view.protocol}`) })}
      </Notice>
    );
  }
  return (
    <Notice kind="info">
      {view.answering
        ? t('virusScanner.answering', { protocol: t(`virusScanner.protocol_${view.protocol}`) })
        : t('virusScanner.notCheckedYet', { protocol: t(`virusScanner.protocol_${view.protocol}`) })}
    </Notice>
  );
}

/** What happened to a file, in words: what was found, or why it still waits. */
function HeldWhy({ file }: { file: Held }) {
  const { t } = useTranslation();
  if (file.state === 'rejected') return <>{t('virusScanner.found', { finding: file.finding })}</>;
  if (!file.problem) return <>{t('virusScanner.inLine')}</>;
  return (
    <>
      {t(`virusScanner.problem_${file.problem}`, { defaultValue: t('virusScanner.problem_no_verdict') })}{' '}
      <span className="muted">{t('virusScanner.attempts', { count: file.attempts })}</span>
    </>
  );
}

export function VirusScannerTab() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const on = useCapabilities().virus_scanner;
  const q = useQuery({
    queryKey: viewKey,
    queryFn: () => api.get<ScannerView>('/admin/virus-scanner'),
    enabled: on,
  });
  const again = useMutation({
    mutationFn: (id: string) => api.post(`/admin/virus-scanner/files/${id}/scan`),
    onSettled: () => client.invalidateQueries({ queryKey: viewKey }),
  });
  if (!on) return <ExperimentalOff />;
  if (q.error) return <ErrorNote error={q.error} />;
  if (!q.data) return <Loading />;
  const view = q.data;
  return (
    <>
      <ScannerState view={view} />
      <ErrorNote error={again.error} />
      <h2>{t('virusScanner.held')}</h2>
      <p className="muted">
        {t('virusScanner.counts', { pending: view.counts.pending, rejected: view.counts.rejected })}
      </p>
      <TableBox>
        <table>
          <thead>
            <tr>
              <th>{t('virusScanner.file')}</th>
              <th>{t('virusScanner.space')}</th>
              <th>{t('virusScanner.state')}</th>
              <th>{t('virusScanner.why')}</th>
              <th>{t('virusScanner.since')}</th>
              <th>
                <span className="visually-hidden">{t('common.actions')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {view.files.length === 0 && <TableEmpty columns={COLUMNS}>{t('virusScanner.empty')}</TableEmpty>}
            {view.files.map((file) => (
              <tr key={file.id}>
                <td>
                  {file.filename}{' '}
                  <span className="muted">
                    {t('virusScanner.version', { version: file.version })}
                    {file.trashed ? ` ${t('virusScanner.trashed')}` : ''}
                  </span>
                  <br />
                  <span className="muted">{t('virusScanner.uploadedBy', { name: file.uploader_name })}</span>
                </td>
                <td>{file.space_name}</td>
                <td>
                  <span className="lozenge">{t(`virusScanner.state_${file.state}`)}</span>
                </td>
                <td>
                  <HeldWhy file={file} />
                </td>
                <td>
                  <RelativeTime value={file.scanned_at ?? file.queued_at} />
                </td>
                <td>
                  <button
                    type="button"
                    className="ghost"
                    disabled={again.isPending || !view.configured}
                    onClick={() => again.mutate(file.id)}
                  >
                    {t('virusScanner.scanAgain')}
                  </button>
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableBox>
    </>
  );
}
