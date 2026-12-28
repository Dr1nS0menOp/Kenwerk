// SPDX-License-Identifier: Apache-2.0
import { pagePath } from '../addresses';
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  api,
  ApiError,
  type DiffBlock,
  type Me,
  type PageDetail,
  type SignatureView,
  type Version,
} from '../api';
import { Signatures } from '../components/signatures';
import { Link, navigate, useLocation } from '../router';
import { DiffDocument } from '../components/editor/diff-view';
import { DocumentView } from '../components/editor/editor';
import { BoardVersion } from '../components/whiteboard/board-version';
import { ConfirmButton, Dialog, ErrorNote, Field, Loading } from '../components/ui';
import { useDates } from '../dates';
import { TableBox } from '../components/table-box';
import { pageTitle } from '../page-name';
import { useReleaseStatus } from '../components/release-band';

/** For a leaked secret. The number stays, and the audit log keeps who, when and why. */
function RemoveVersionDialog({
  pageId,
  number,
  onClose,
}: {
  pageId: string;
  number: number;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [reason, setReason] = useState('');
  const remove = useMutation({
    mutationFn: () => api.del(`/admin/pages/${pageId}/versions/${number}`, { reason }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: ['versions', pageId] });
      onClose();
    },
  });
  return (
    <Dialog title={t('history.removeTitle', { number })} onClose={onClose}>
      <ErrorNote error={remove.error} />
      <p>{t('history.removeHelp')}</p>
      <Field label={t('history.reason')}>
        <input value={reason} required autoFocus onChange={(e) => setReason(e.target.value)} />
      </Field>
      <div className="dialog-actions">
        <button type="button" className="quiet" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button type="button" className="danger" disabled={!reason.trim()} onClick={() => remove.mutate()}>
          {t('history.remove')}
        </button>
      </div>
    </Dialog>
  );
}

interface Comparison {
  from: Version;
  to: Version;
  blocks: DiffBlock[];
}

export const comparisonQuery = (
  pageId: string,
  from: string | number | null,
  to: string | number | null,
) => ({
  queryKey: ['compare', pageId, String(from), String(to)],
  queryFn: () => api.get<Comparison>(`/pages/${pageId}/compare?from=${from}&to=${to}`),
});

/** Opens on what changed in this version, because that is why people come here. */
function VersionDialog({
  pageId,
  number,
  isBoard,
  onClose,
}: {
  pageId: string;
  number: number;
  /** A whiteboard has no text to compare with the version before it. */
  isBoard: boolean;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const dates = useDates();
  const [clean, setClean] = useState(false);
  const version = useQuery({
    queryKey: ['version', pageId, number],
    queryFn: () => api.get<Version>(`/pages/${pageId}/versions/${number}`),
  });
  const comparison = useQuery({
    ...comparisonQuery(pageId, number - 1, number),
    enabled: number > 1 && !isBoard,
  });
  // An administrator can remove the version before this one, and then there is nothing to compare with.
  const previousGone = comparison.error instanceof ApiError && comparison.error.code === 'version_removed';
  const hasPrevious = number > 1 && !previousGone && !isBoard;
  const shown = version.data;
  return (
    <Dialog title={t('history.version', { number })} onClose={onClose} wide>
      <ErrorNote error={version.error ?? (previousGone ? null : comparison.error)} />
      {!shown && !version.error && <Loading />}
      {shown && (
        <>
          <p role="status" className="note">
            {t('history.oldVersion', {
              number: shown.number,
              name: shown.author_name || t('history.bySystem'),
              date: dates.moment(shown.created_at),
            })}{' '}
            <Link href={pagePath(pageId)}>{t('history.toCurrent')}</Link>
          </p>
          {hasPrevious && (
            <p>
              <button type="button" onClick={() => setClean(!clean)}>
                {clean ? t('history.showChanges') : t('history.showClean')}
              </button>
            </p>
          )}
          {isBoard ? (
            <BoardVersion pageId={pageId} number={number} />
          ) : hasPrevious && !clean ? (
            comparison.data ? (
              <Changes comparison={comparison.data} />
            ) : (
              <Loading />
            )
          ) : (
            shown.document && <DocumentView document={shown.document} plain />
          )}
        </>
      )}
    </Dialog>
  );
}

interface FileEvent {
  filename: string;
  action: 'added' | 'version' | 'removed' | 'restored' | 'moved_here' | 'moved_away';
  actor: string;
  at: string;
}

/** Files change without a new version of the page, so they get their own list (FIL-050). */
function FileHistory({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const dates = useDates();
  const q = useQuery({
    queryKey: ['file-events', pageId],
    queryFn: () => api.get<{ events: FileEvent[] }>(`/pages/${pageId}/file-events`),
  });
  if (q.data?.events.length === 0) return null;
  return (
    <section aria-label={t('history.files')}>
      <h2>{t('history.files')}</h2>
      <ErrorNote error={q.error} />
      <ul className="plain-list">
        {q.data?.events.map((event, index) => (
          <li key={`${event.at}-${index}`}>
            {t(`history.file_${event.action}`, { name: event.filename, person: event.actor })}{' '}
            <span className="muted">{dates.moment(event.at)}</span>
          </li>
        ))}
      </ul>
    </section>
  );
}

/** The signatures of a version, and their full verification on demand (DOC-740, DOC-741). */
function VersionSignatures({ pageId, version }: { pageId: string; version: Version }) {
  const { t } = useTranslation();
  const check = useMutation({
    mutationFn: () =>
      api.get<{ signatures: SignatureView[] }>(`/pages/${pageId}/versions/${version.number}/signatures`),
  });
  return (
    <>
      <Signatures list={check.data?.signatures ?? version.signatures ?? []} />
      <button type="button" className="ghost" disabled={check.isPending} onClick={() => check.mutate()}>
        {t('signing.verify')}
      </button>
      {check.data && (
        <p role="status" className="muted">
          {check.data.signatures.every((s) => s.mark === 'valid')
            ? t('signing.verifiedAll')
            : t('signing.verifiedNot')}
        </p>
      )}
      <ErrorNote error={check.error} />
    </>
  );
}

interface ControlHistoryItem {
  at: string;
  action: string;
  actor_name: string;
  system: boolean;
  details: Record<string, unknown>;
  seq: number;
  linked: boolean;
  signature?: SignatureView;
}

/**
 * The control history, for whoever reads the audit of the space (DOC-1010): every entry of
 * the audit log about the page, in time order, with its place in the chain and its mark.
 */
function ControlHistory({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const dates = useDates();
  const q = useQuery({
    queryKey: ['control-history', pageId],
    queryFn: () =>
      api.get<{ items: ControlHistoryItem[]; truncated: boolean }>(`/pages/${pageId}/control-history`),
    retry: false,
  });
  // Without the audit of the space the history is not there, and neither is its part.
  if (!q.data) return null;
  return (
    <section>
      <h2>{t('signing.controlHistory')}</h2>
      {q.data.truncated && <p className="muted">{t('signing.controlTruncated')}</p>}
      {q.data.items.length === 0 ? (
        <p className="muted">{t('signing.controlEmpty')}</p>
      ) : (
        <ol className="plain-list">
          {q.data.items.map((it, i) => (
            <li key={`${it.seq}-${i}`}>
              <span className="muted">{dates.moment(it.at)}</span> <code>{it.action}</code>{' '}
              {it.system ? t('signing.bySystem') : it.actor_name}{' '}
              {typeof it.details.version === 'number' && t('history.version', { number: it.details.version })}{' '}
              <span className={it.linked ? 'muted' : 'lozenge'}>
                {it.seq === 0
                  ? t('signing.entryWaiting')
                  : it.linked
                    ? t('signing.entryLinked', { seq: it.seq })
                    : t('signing.entryBroken', { seq: it.seq })}
              </span>
              {it.signature && <Signatures list={[it.signature]} />}
            </li>
          ))}
        </ol>
      )}
    </section>
  );
}

export function HistoryView({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const dates = useDates();
  const client = useQueryClient();
  const page = useQuery({
    queryKey: ['page', pageId],
    queryFn: () => api.get<PageDetail>(`/pages/${pageId}`),
  });
  const q = useQuery({
    queryKey: ['versions', pageId],
    queryFn: () => api.get<{ versions: Version[] }>(`/pages/${pageId}/versions`),
  });
  const [picked, setPicked] = useState<number[]>([]);
  const [shown, setShown] = useState<number | null>(null);
  const restore = useMutation({
    mutationFn: (n: number) => api.post(`/pages/${pageId}/versions/${n}/restore`),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: ['page', pageId] });
      await client.invalidateQueries({ queryKey: ['versions', pageId] });
      navigate(pagePath(pageId));
    },
  });
  const me = useQuery({ queryKey: ['me'], queryFn: () => api.get<Me>('/me') });
  const isAdministrator = me.data?.global_permissions.includes('administrator') ?? false;
  // A draft page names, beside each version that was released, the version of the published
  // page it became, for those who see the release screen (spec 073, PUB-911, PUB-1223).
  const release = useReleaseStatus(page.data, page.data ? 'draft' : undefined);
  const releasedAs = new Map((release.data?.released_as ?? []).map((r) => [r.draft_version, r]));
  const [removing, setRemoving] = useState<number | null>(null);
  const toggle = (n: number) =>
    setPicked((p) => (p.includes(n) ? p.filter((x) => x !== n) : [...p.slice(-1), n]));
  const pair = [...picked].sort((a, b) => a - b);
  const canEdit = page.data?.can['page.edit'];
  const isBoard = page.data?.kind === 'whiteboard';
  const canCompare = !!page.data && !isBoard && (q.data?.versions.length ?? 0) > 1;
  return (
    <>
      <h1>{t('history.title')}</h1>
      <p>
        <Link href={pagePath(pageId)}>{page.data ? pageTitle(t, page.data.title) : null}</Link>
      </p>
      <ErrorNote error={q.error ?? restore.error} />
      <TableBox>
        <table>
          <thead>
            <tr>
              {canCompare && <th>{t('history.pick')}</th>}
              <th>{t('common.name')}</th>
              <th>{t('common.actions')}</th>
            </tr>
          </thead>
          <tbody>
            {q.data?.versions.map((v, i) => (
              <tr key={v.number}>
                {canCompare && (
                  <td>
                    <input
                      type="checkbox"
                      aria-label={t('history.version', { number: v.number })}
                      checked={picked.includes(v.number)}
                      onChange={() => toggle(v.number)}
                    />
                  </td>
                )}
                <td>
                  <strong>{t('history.version', { number: v.number })}</strong>{' '}
                  {t('history.by', { name: v.author_name || t('history.bySystem') })}{' '}
                  <span className="muted">{dates.moment(v.created_at)}</span>{' '}
                  {i === 0 && <span className="lozenge">{t('history.current')}</span>}
                  {v.restored_from !== null && (
                    <span className="muted"> · {t('history.restoredFrom', { number: v.restored_from })}</span>
                  )}
                  {v.removed && <span className="lozenge">{t('history.removed')}</span>}
                  {v.imported && <span className="muted"> · {t('history.imported')}</span>}
                  {releasedAs.has(v.number) && (
                    <>
                      {' '}
                      <span className="lozenge">
                        {t('publishing.historyReleasedAs', {
                          number: releasedAs.get(v.number)?.twin_version,
                        })}
                      </span>{' '}
                      <span className="muted">
                        {dates.moment(releasedAs.get(v.number)?.released_at ?? '')}
                      </span>
                    </>
                  )}
                  {v.summary && <div>{v.summary}</div>}
                  {v.signatures && v.signatures.length > 0 && (
                    <VersionSignatures pageId={pageId} version={v} />
                  )}
                </td>
                <td className="row">
                  {!v.removed && (
                    <button type="button" className="ghost" onClick={() => setShown(v.number)}>
                      {t('history.view')}
                    </button>
                  )}
                  {isAdministrator && !v.removed && i > 0 && (
                    <button type="button" className="ghost" onClick={() => setRemoving(v.number)}>
                      {t('history.remove')}
                    </button>
                  )}
                  {canEdit && !v.removed && i > 0 && (
                    <ConfirmButton
                      label={t('history.restore')}
                      message={t('history.confirmRestore')}
                      className="ghost"
                      tone="primary"
                      onConfirm={() => restore.mutate(v.number)}
                    />
                  )}
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableBox>
      {pair.length === 2 && (
        <div>
          <Link
            className="button primary"
            href={pagePath(pageId, { screen: 'compare', query: `?from=${pair[0]}&to=${pair[1]}` })}
          >
            {t('history.compareSelected')}
          </Link>
        </div>
      )}
      <FileHistory pageId={pageId} />
      {page.data?.control && <ControlHistory pageId={pageId} />}
      {removing !== null && (
        <RemoveVersionDialog pageId={pageId} number={removing} onClose={() => setRemoving(null)} />
      )}
      {shown !== null && page.data && (
        <VersionDialog pageId={pageId} number={shown} isBoard={isBoard} onClose={() => setShown(null)} />
      )}
    </>
  );
}

const UNCHANGED_KEPT = 2;

export interface CompareRun {
  blocks: DiffBlock[];
  folded: boolean;
}

/** Long stretches without changes fold, and the blocks next to a change stay. */
export function foldUnchanged(blocks: DiffBlock[]): CompareRun[] {
  const runs: CompareRun[] = [];
  let at = 0;
  while (at < blocks.length) {
    let end = at;
    const same = blocks[at]?.op === 'equal';
    while (end < blocks.length && (blocks[end]?.op === 'equal') === same) end++;
    const run = blocks.slice(at, end);
    const first = at === 0;
    const last = end === blocks.length;
    const keptBefore = first ? 0 : UNCHANGED_KEPT;
    const keptAfter = last ? 0 : UNCHANGED_KEPT;
    if (same && run.length > keptBefore + keptAfter) {
      if (keptBefore) runs.push({ blocks: run.slice(0, keptBefore), folded: false });
      runs.push({ blocks: run.slice(keptBefore, run.length - keptAfter), folded: true });
      if (keptAfter) runs.push({ blocks: run.slice(-keptAfter), folded: false });
    } else {
      runs.push({ blocks: run, folded: false });
    }
    at = end;
  }
  return runs;
}

function FoldedRun({ blocks }: { blocks: DiffBlock[] }) {
  const { t } = useTranslation();
  const [open, setOpen] = useState(false);
  if (open) return <DiffDocument blocks={blocks} />;
  return (
    <p className="diff-fold">
      <button type="button" className="ghost" onClick={() => setOpen(true)}>
        {t('history.showUnchanged', { count: blocks.length })}
      </button>
    </p>
  );
}

/** What changed, in the look of the page. Long runs without changes fold. */
export function Changes({ comparison }: { comparison: Comparison }) {
  const { t } = useTranslation();
  const { from, to, blocks } = comparison;
  const changed = blocks.some((b) => b.op !== 'equal') || from.title !== to.title;
  return (
    <>
      {!changed && <p className="muted">{t('history.unchanged')}</p>}
      {from.title !== to.title && (
        <p>{t('history.titleChanged', { from: pageTitle(t, from.title), to: pageTitle(t, to.title) })}</p>
      )}
      {foldUnchanged(blocks).map((run, i) =>
        run.folded ? <FoldedRun key={i} blocks={run.blocks} /> : <DiffDocument key={i} blocks={run.blocks} />,
      )}
    </>
  );
}

export function CompareView({ pageId }: { pageId: string }) {
  const { t } = useTranslation();
  const { searchParams } = useLocation();
  const from = searchParams.get('from');
  const to = searchParams.get('to');
  const q = useQuery(comparisonQuery(pageId, from, to));
  if (q.isPending) return <Loading />;
  if (q.error) return <ErrorNote error={q.error} />;
  return (
    <>
      <h1>{t('editor.compare')}</h1>
      <p>
        <Link href={pagePath(pageId, { screen: 'history' })}>{t('history.title')}</Link>
      </p>
      <p>{t('history.comparing', { from: q.data.from.number, to: q.data.to.number })}</p>
      <Changes comparison={q.data} />
    </>
  );
}
