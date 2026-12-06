// SPDX-License-Identifier: Apache-2.0
// The restricted pages of a space that nobody can open since someone left, on the Content
// screen of the people who run it (spec 114, D4 and D5, ACC-073). Shown only while there is one.
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type Space } from '../api';
import { Notice } from '../components/notice';
import { Dialog, ErrorNote, Field, RelativeTime } from '../components/ui';

/** The reason is kept in the audit; the server takes at most this many characters. */
const MAX_REASON = 500;

/** A page nobody can open: never its title, which nobody who may read it is left to show. */
interface OrphanedPage {
  id: string;
  updated_at: string;
}

const orphanedKey = (space: Space) => ['orphaned-pages', space.id];

/** The warning with one row per page and Recover, or nothing while every page has someone. */
export function OrphanedPages({ space }: { space: Space }) {
  const { t } = useTranslation();
  const [recovering, setRecovering] = useState<OrphanedPage | null>(null);
  const q = useQuery({
    queryKey: orphanedKey(space),
    queryFn: () => api.get<{ pages: OrphanedPage[] }>(`/spaces/${space.id}/orphaned-pages`),
  });
  const pages = q.data?.pages ?? [];
  if (q.error) return <ErrorNote error={q.error} />;
  if (pages.length === 0) return null;
  return (
    <>
      <Notice kind="warning" title={t('orphaned.title', { count: pages.length })}>
        <p>{t('orphaned.help')}</p>
        <ul className="plain-list">
          {pages.map((page) => (
            <li key={page.id} className="row">
              <span>
                {t('orphaned.page')} · {t('orphaned.changed')} <RelativeTime value={page.updated_at} />
              </span>
              <button type="button" onClick={() => setRecovering(page)}>
                {t('orphaned.recover')}
              </button>
            </li>
          ))}
        </ul>
      </Notice>
      {recovering && <RecoverDialog space={space} page={recovering} onClose={() => setRecovering(null)} />}
    </>
  );
}

/** Asks the reason the audit keeps, then lets the person in (D4). */
function RecoverDialog({ space, page, onClose }: { space: Space; page: OrphanedPage; onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [reason, setReason] = useState('');
  const recover = useMutation({
    mutationFn: () => api.post(`/spaces/${space.id}/orphaned-pages/${page.id}/recover`, { reason }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: orphanedKey(space) });
      await client.invalidateQueries({ queryKey: ['content', space.id] });
      onClose();
    },
  });
  return (
    <Dialog title={t('orphaned.recoverTitle')} onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          recover.mutate();
        }}
      >
        <p className="muted">{t('orphaned.recoverHelp')}</p>
        <ErrorNote error={recover.error} />
        <Field label={t('orphaned.reason')}>
          <input
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            maxLength={MAX_REASON}
            required
            autoFocus
          />
        </Field>
        <div className="dialog-actions">
          <button type="submit" className="primary" disabled={recover.isPending}>
            {t('orphaned.recover')}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
