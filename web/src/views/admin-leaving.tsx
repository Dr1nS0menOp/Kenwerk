// SPDX-License-Identifier: Apache-2.0
// What an administrator does when someone left (spec 114): since when the account is disabled,
// a reminder once that is long ago, and the hand-over of the pages the person owns.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, type UserDetail } from '../api';
import { useDates } from '../dates';
import { Notice } from '../components/notice';
import { SubjectPicker } from '../components/picker';
import { Dialog, ErrorNote } from '../components/ui';

/** What a hand-over did: the pages that went, and those that stay. */
interface HandOver {
  handed: number;
  kept: number;
}

/** Since when a disabled account is disabled, and the reminder once that is long ago (SEC-913). */
export function LeftNote({ user }: { user: UserDetail }) {
  const { t } = useTranslation();
  const dates = useDates();
  if (user.status !== 'disabled' || !user.disabled_at) return null;
  const since = t('admin.leftSince', { date: dates.day(user.disabled_at) });
  if (!user.left_long_ago) return <p className="muted">{since}</p>;
  return (
    <Notice kind="warning" title={t('admin.leftLongAgoTitle')}>
      {since} {t('admin.leftLongAgo')}
    </Notice>
  );
}

/**
 * Hands over the pages a person owns to a colleague, as far as the colleague may see them
 * (ADM-010). Nobody's access changes; the answer says how many went and how many stay.
 */
export function HandOverButton({ user }: { user: UserDetail }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [asking, setAsking] = useState(false);
  const hand = useMutation({
    mutationFn: (to: string) => api.post<HandOver>(`/admin/users/${user.id}/handover`, { to }),
    onSuccess: () => client.invalidateQueries({ queryKey: ['user-reach', user.id] }),
  });
  return (
    <>
      <button type="button" onClick={() => setAsking(true)}>
        {t('admin.handOver')}
      </button>
      {asking && (
        <Dialog
          title={t('admin.handOverTitle', { name: user.display_name })}
          onClose={() => setAsking(false)}
        >
          <p className="muted">{t('admin.handOverHelp')}</p>
          <ErrorNote error={hand.error} />
          {hand.data && (
            <Notice kind="info">
              {t('admin.handOverDone', { handed: hand.data.handed, kept: hand.data.kept })}
            </Notice>
          )}
          <SubjectPicker label={t('admin.handOverTo')} usersOnly onPick={(e) => hand.mutate(e.id)} />
        </Dialog>
      )}
    </>
  );
}
