// SPDX-License-Identifier: Apache-2.0
import { pagePath, spacePath } from '../addresses';
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  api,
  type DeleteImpact,
  type DirectoryEntry,
  type FileRow,
  type NamedSubject,
  type PageRef,
  type PageSummary,
  type Me,
  type Space,
  type TreeNode,
} from '../api';
import { Link, navigate } from '../router';
import { SubjectPicker } from '../components/picker';
import { useToast } from '../components/toast';
import { countBelow } from '../components/tree-model';
import { Dialog, ErrorNote, Field, formatSize, Loading } from '../components/ui';
import { OpenInCraft } from '../components/craft-frame';
import {
  RESTRICTION_STATES,
  useRestrictionState,
  type RestrictionState,
} from '../components/restriction-state';
import { FilePreviewDialog } from '../components/file-preview';
import { useDates } from '../dates';
import { FileDetailsDialog } from './file-details';
import { arrangedFiles, FILE_ORDERS, type FileOrder } from './file-list';
import { TableBox } from '../components/table-box';
import { pageTitle } from '../page-name';

/** Every file of a page. Files are added in the editor, by dropping them into the document. */
export function AttachmentsDialog({ page, onClose }: { page: PageSummary; onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const key = ['attachments', page.id];
  const q = useQuery({
    queryKey: key,
    queryFn: () => api.get<{ attachments: FileRow[] }>(`/pages/${page.id}/attachments`),
  });
  const remove = useMutation({
    mutationFn: (id: string) => api.del(`/attachments/${id}`),
    onSettled: () => client.invalidateQueries({ queryKey: key }),
  });
  const clearUp = useMutation({
    mutationFn: () =>
      api.post<{ deleted: number; skipped: number }>(`/pages/${page.id}/attachments/clear-up`),
    onSettled: () => client.invalidateQueries({ queryKey: key }),
  });
  const dates = useDates();
  const [previewId, setPreviewId] = useState<string | null>(null);
  const me = useQuery({ queryKey: ['me'], queryFn: () => api.get<Me>('/me') }).data;
  const [openId, setOpenId] = useState<string | null>(null);
  const [order, setOrder] = useState<FileOrder>('name');
  const [filter, setFilter] = useState('');
  const canAdd = page.can['attachment.add'];
  const open = q.data?.attachments.find((a) => a.id === openId);
  const shown = arrangedFiles(q.data?.attachments ?? [], order, filter);
  const clearable = q.data?.attachments.filter((a) => a.clearable).length ?? 0;
  if (previewId) {
    return <FilePreviewDialog files={shown} startId={previewId} onClose={() => setPreviewId(null)} />;
  }
  if (open) {
    return (
      <FileDetailsDialog
        file={open}
        canChange={canAdd ?? false}
        canRemove={page.can['attachment.delete_any'] ?? false}
        canMove={(page.can['attachment.delete_any'] ?? false) || open.created_by === me?.user.id}
        onChanged={() => client.invalidateQueries({ queryKey: key })}
        onClose={() => setOpenId(null)}
      />
    );
  }
  return (
    <Dialog title={t('attachments.title')} onClose={onClose}>
      {q.isPending && <Loading />}
      <ErrorNote error={q.error ?? remove.error ?? clearUp.error} />
      {clearUp.data && (
        <p role="status" className="note">
          {t('files.clearedUp', { count: clearUp.data.deleted })}{' '}
          {clearUp.data.skipped > 0 && t('files.skipped', { count: clearUp.data.skipped })}
        </p>
      )}
      {clearable > 0 && (
        <p className="row">
          <span className="muted">{t('files.clearable', { count: clearable })}</span>
          <button type="button" onClick={() => clearUp.mutate()}>
            {t('files.clearUp')}
          </button>
        </p>
      )}
      {q.data?.attachments.length === 0 && (
        <>
          <p className="muted">{t('attachments.none')}</p>
          {canAdd && page.can['page.edit'] && <p className="muted">{t('attachments.howToAdd')}</p>}
        </>
      )}
      {/* SEC-334: what a camera writes into a photo stays in it here; only a public site leaves it out. */}
      {canAdd && <p className="muted">{t('attachments.photoMetadata')}</p>}
      {(q.data?.attachments.length ?? 0) > 1 && (
        <div className="row">
          <input
            type="search"
            aria-label={t('files.search')}
            placeholder={t('files.search')}
            value={filter}
            onChange={(e) => setFilter(e.target.value)}
          />
          <select
            aria-label={t('files.orderBy')}
            value={order}
            onChange={(e) => setOrder(e.target.value as FileOrder)}
          >
            {FILE_ORDERS.map((option) => (
              <option key={option} value={option}>
                {t(`files.order_${option}`)}
              </option>
            ))}
          </select>
        </div>
      )}
      <ul className="plain-list">
        {shown.map((a) => (
          <li key={a.id} className="row">
            {a.inline && !a.quarantine && (
              <img className="thumb" src={`/api/v1/attachments/${a.id}/content`} alt="" />
            )}
            {a.quarantine ? (
              <>
                <span>{a.filename}</span>
                <span className="lozenge">
                  {a.quarantine === 'pending'
                    ? t('virusScanner.fileWaiting')
                    : t('virusScanner.fileRejected')}
                </span>
              </>
            ) : (
              <a href={`/api/v1/attachments/${a.id}/content?download=1`}>{a.filename}</a>
            )}
            <span className="muted">
              {t('attachments.version', { number: a.version })} · {formatSize(a.size)} · {a.added_by} ·{' '}
              {dates.day(a.created_at)}
              {!a.in_use && ` · ${t('files.notShown')}`}
            </span>
            <OpenInCraft file={a} address={`/api/v1/attachments/${a.id}/content`} />
            <button type="button" className="ghost" onClick={() => setPreviewId(a.id)}>
              {t('files.preview')}
            </button>
            <button type="button" className="ghost" onClick={() => setOpenId(a.id)}>
              {t('files.details')}
            </button>
            {canAdd && (
              <button type="button" className="ghost" onClick={() => remove.mutate(a.id)}>
                {t('common.delete')}
              </button>
            )}
          </li>
        ))}
      </ul>
      {(q.data?.attachments.length ?? 0) > 0 && (
        <a href={`/api/v1/pages/${page.id}/attachments.zip`}>{t('files.downloadAll')}</a>
      )}
    </Dialog>
  );
}

function SubjectList({
  title,
  subjects,
  onChange,
  editable,
}: {
  title: string;
  subjects: NamedSubject[];
  onChange: (next: NamedSubject[]) => void;
  editable: boolean;
}) {
  const { t } = useTranslation();
  return (
    <section>
      <h3>{title}</h3>
      {subjects.length === 0 && <p className="muted">{t('restrictions.everyone')}</p>}
      <ul className="plain-list">
        {subjects.map((s) => (
          <li key={s.type + s.id} className="row">
            {s.name || t('common.unknown')}
            {editable && (
              <button
                type="button"
                className="ghost"
                onClick={() => onChange(subjects.filter((x) => x.id !== s.id))}
              >
                {t('common.remove')}
              </button>
            )}
          </li>
        ))}
      </ul>
      {editable && (
        <SubjectPicker
          label={t('common.add')}
          onPick={(e: DirectoryEntry) => onChange([...subjects, { type: e.type, id: e.id, name: e.name }])}
        />
      )}
    </section>
  );
}

function WhyPanel({ page }: { page: PageSummary }) {
  const { t } = useTranslation();
  const [who, setWho] = useState<DirectoryEntry | null>(null);
  const [action, setAction] = useState('page.view');
  const q = useQuery({
    queryKey: ['why', page.id, who?.id, action],
    queryFn: () =>
      api.get<{ allowed: boolean; checks: { layer: string; rule: string; passed: boolean }[] }>(
        `/pages/${page.id}/explain?user_id=${who?.id}&action=${action}`,
      ),
    enabled: !!who,
  });
  return (
    <section>
      <h3>{t('page.why')}</h3>
      <div className="row">
        <SubjectPicker label={t('restrictions.whyUser')} usersOnly onPick={setWho} />
        <select
          aria-label={t('restrictions.action')}
          value={action}
          onChange={(e) => setAction(e.target.value)}
        >
          <option value="page.view">{t('restrictions.actions_view')}</option>
          <option value="page.edit">{t('restrictions.actions_edit')}</option>
        </select>
      </div>
      {who && <p>{who.name}</p>}
      <ErrorNote error={q.error} />
      {q.data && (
        <>
          <p className={q.data.allowed ? 'note' : 'note note-error'} role="status">
            {q.data.allowed ? t('restrictions.allowed') : t('restrictions.denied')}
          </p>
          <TableBox>
            <table>
              <tbody>
                {q.data.checks.map((c) => (
                  <tr key={c.layer + c.rule}>
                    <td>{c.layer}</td>
                    <td>{c.rule}</td>
                    <td>{c.passed ? t('restrictions.passed') : t('restrictions.failed')}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </TableBox>
        </>
      )}
    </section>
  );
}

function RestrictionChoice({
  page,
  current,
  onChoose,
}: {
  page: PageSummary;
  current: RestrictionState;
  onChoose: (state: RestrictionState) => void;
}) {
  const { t } = useTranslation();
  const tree = useQuery({
    queryKey: ['tree', page.space_id],
    queryFn: () => api.get<{ pages: TreeNode[] }>(`/spaces/${page.space_id}/tree`),
  });
  const below = countBelow(tree.data?.pages ?? [], page.id);
  return (
    <fieldset className="restriction-states">
      <legend>{t('restrictions.state')}</legend>
      {RESTRICTION_STATES.map((state) => (
        <label key={state} className="check">
          <input
            type="radio"
            name="restriction-state"
            checked={current === state}
            onChange={() => onChoose(state)}
          />
          <span>
            {t(`restrictions.state_${state}`)}
            <small className="muted"> {t(`restrictions.stateHelp_${state}`)}</small>
          </span>
        </label>
      ))}
      {below > 0 && <p className="muted">{t('restrictions.below', { count: below })}</p>}
    </fieldset>
  );
}

export function RestrictionsDialog({ page, onClose }: { page: PageSummary; onClose: () => void }) {
  const { t } = useTranslation();
  const { restrictions, loadError, state, choose, chooseError, setList, setError } =
    useRestrictionState(page);
  const editable = page.can['restriction.manage'] ?? false;
  return (
    <Dialog title={t('restrictions.title')} onClose={onClose} wide>
      <p className="muted">{t('restrictions.help')}</p>
      <ErrorNote error={setError ?? chooseError ?? loadError} />
      {restrictions && (
        <>
          {editable && <RestrictionChoice page={page} current={state} onChoose={choose} />}
          {restrictions.inherited.length > 0 && (
            <>
              <p>{t('restrictions.inherited')}</p>
              <ul className="plain-list">
                {restrictions.inherited.map((i) => (
                  <li key={i.page_id}>
                    <Link href={pagePath(i.page_id)}>{pageTitle(t, i.title)}</Link>
                  </li>
                ))}
              </ul>
            </>
          )}
          {(state === 'private' || !editable) && (
            <SubjectList
              title={t('restrictions.view')}
              subjects={restrictions.view}
              editable={editable}
              onChange={(subjects) => setList('view', subjects)}
            />
          )}
          {(state === 'view_only' || !editable) && (
            <SubjectList
              title={t('restrictions.edit')}
              subjects={restrictions.edit}
              editable={editable}
              onChange={(subjects) => setList('edit', subjects)}
            />
          )}
        </>
      )}
      {page.can['space.administer'] && <WhyPanel page={page} />}
    </Dialog>
  );
}
export function RenameDialog({ page, onClose }: { page: PageSummary; onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [title, setTitle] = useState(page.title);
  const rename = useMutation({
    mutationFn: () => api.patch(`/pages/${page.id}`, { title }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: ['page', page.id] });
      await client.invalidateQueries({ queryKey: ['tree', page.space_id] });
      onClose();
    },
  });
  return (
    <Dialog title={t('page.rename')} onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          rename.mutate();
        }}
      >
        <ErrorNote error={rename.error} />
        <Field label={t('page.newTitle')}>
          <input value={title} onChange={(e) => setTitle(e.target.value)} required autoFocus />
        </Field>
        <div className="dialog-actions">
          <button type="submit" className="primary">
            {t('common.save')}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

/** Says what a delete touches first, and offers Undo after it (spec 009, B11). */
export function DeleteDialog({ page, onClose }: { page: PageSummary; onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const toast = useToast();
  const impact = useQuery({
    queryKey: ['impact', page.id],
    queryFn: () => api.get<DeleteImpact>(`/pages/${page.id}/impact`),
    staleTime: 0,
  });
  const usedBy = useQuery({
    queryKey: ['used-by', page.id],
    queryFn: () => api.get<{ pages: PageRef[] }>(`/pages/${page.id}/used-by`),
    staleTime: 0,
  });
  const space = useQuery({
    queryKey: ['space-id', page.space_id],
    queryFn: () => api.get<Space>(`/spaces/${page.space_id}`),
  });
  const refresh = () => client.invalidateQueries({ queryKey: ['tree', page.space_id] });
  const undo = async () => {
    try {
      await api.post(`/pages/${page.id}/undo-delete`);
      await refresh();
      navigate(pagePath(page.id));
    } catch (e) {
      toast({ message: e instanceof Error ? e.message : t('app.error') });
    }
  };
  const remove = useMutation({
    mutationFn: () => api.del(`/pages/${page.id}`),
    onSuccess: async () => {
      await refresh();
      client.removeQueries({ queryKey: ['page', page.id] });
      onClose();
      const above = space.data ? spacePath(space.data.key) : '/';
      navigate(page.parent_id ? pagePath(page.parent_id) : above);
      toast({
        message: t('page.deleted', { title: pageTitle(t, page.title) }),
        action: { label: t('page.undo'), run: () => void undo() },
      });
    },
  });
  const pages = impact.data?.pages ?? 1;
  const links = impact.data?.incoming ?? [];
  const moreLinks = (impact.data?.incoming_total ?? 0) - links.length;
  return (
    <Dialog title={t('page.delete')} onClose={onClose}>
      <ErrorNote error={impact.error ?? usedBy.error ?? remove.error} />
      <p>{pages > 1 ? t('page.confirmDeleteMany', { count: pages }) : t('page.confirmDelete')}</p>
      {links.length > 0 && (
        <>
          <p>{t('page.linksWillBreak')}</p>
          <ul className="plain-list">
            {links.map((l) => (
              <li key={l.id}>
                <Link href={pagePath(l.id)}>{pageTitle(t, l.title)}</Link>
              </li>
            ))}
          </ul>
          {moreLinks > 0 && <p className="muted">{t('page.moreLinks', { count: moreLinks })}</p>}
        </>
      )}
      {(usedBy.data?.pages.length ?? 0) > 0 && (
        <>
          <p>{t('page.textIsShownOn')}</p>
          <ul className="plain-list">
            {usedBy.data?.pages.map((l) => (
              <li key={l.id}>
                <Link href={pagePath(l.id)}>{pageTitle(t, l.title)}</Link>
              </li>
            ))}
          </ul>
        </>
      )}
      <div className="dialog-actions">
        <button type="button" className="quiet" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button type="button" className="danger" disabled={remove.isPending} onClick={() => remove.mutate()}>
          {t('page.delete')}
        </button>
      </div>
    </Dialog>
  );
}
