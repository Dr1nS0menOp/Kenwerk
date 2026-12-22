// SPDX-License-Identifier: Apache-2.0
// Connected apps, a screen below Security (spec 096, MC4b): every connection the person approved
// for an app of an assistant, what it may do, where, until when and when it was last used, and
// End, which stops it on its next request.
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useDates } from '../dates';
import { AccountSectionHead } from '../components/account-frame';
import { TableBox, TableEmpty } from '../components/table-box';
import { ConfirmButton, ErrorNote } from '../components/ui';
import { useScopeText } from './account-tokens';

export interface Grant {
  id: string;
  client_id: string;
  client_name: string;
  scopes: string[];
  spaces: string[];
  created_at: string;
  ends_at: string;
  last_used_at: string | null;
  person?: { id: string; display_name: string };
}

const GRANT_COLUMNS = 6;

/** The host of an app's client id, which may be an address or an id an administrator gave it. */
export function clientHost(clientID: string): string {
  try {
    return new URL(clientID).host;
  } catch {
    return '';
  }
}

/** One connection's row: the app, what it may do, its spaces, its dates, and End. */
export function GrantRow({
  grant,
  onEnd,
  withPerson,
}: {
  grant: Grant;
  onEnd: () => void;
  withPerson?: boolean;
}) {
  const { t } = useTranslation();
  const scopeText = useScopeText();
  const dates = useDates();
  const host = clientHost(grant.client_id);
  return (
    <tr>
      <td>
        <span className="two-lines">
          <span>{grant.client_name}</span>
          {host && <span className="muted">{host}</span>}
        </span>
      </td>
      {withPerson && <td>{grant.person?.display_name}</td>}
      <td>{grant.scopes.map(scopeText).join(', ')}</td>
      <td>
        {grant.spaces.length === 0
          ? t('account.tokenEverySpaceShort')
          : t('account.tokenSomeSpaces', { count: grant.spaces.length })}
      </td>
      <td>{dates.day(grant.ends_at)}</td>
      <td>{grant.last_used_at ? dates.moment(grant.last_used_at) : t('connectedApps.neverUsed')}</td>
      <td>
        <ConfirmButton
          label={t('connectedApps.end')}
          message={t('connectedApps.endConfirm', { name: grant.client_name })}
          className="ghost"
          onConfirm={onEnd}
        />
      </td>
    </tr>
  );
}

/** The heading row of a list of connections. */
export function GrantHead({ withPerson }: { withPerson?: boolean }) {
  const { t } = useTranslation();
  return (
    <thead>
      <tr>
        <th>{t('connectedApps.app')}</th>
        {withPerson && <th>{t('connectedApps.person')}</th>}
        <th>{t('connectedApps.may')}</th>
        <th>{t('account.tokenSpaces')}</th>
        <th>{t('connectedApps.ends')}</th>
        <th>{t('admin.lastUsed')}</th>
        <th>
          <span className="visually-hidden">{t('common.actions')}</span>
        </th>
      </tr>
    </thead>
  );
}

export function ConnectedAppsView() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const q = useQuery({
    queryKey: ['connected-apps'],
    queryFn: () => api.get<{ grants: Grant[] }>('/me/connected-apps'),
  });
  const end = useMutation({
    mutationFn: (id: string) => api.del(`/me/connected-apps/${id}`),
    onSettled: () => client.invalidateQueries({ queryKey: ['connected-apps'] }),
  });
  const grants = q.data?.grants ?? [];
  return (
    <AccountSectionHead id="apps">
      <section className="account-part">
        <p className="muted">{t('connectedApps.help')}</p>
        <ErrorNote error={q.error ?? end.error} />
        <TableBox>
          <table className="airy">
            <GrantHead />
            <tbody>
              {q.data && grants.length === 0 && (
                <TableEmpty columns={GRANT_COLUMNS}>{t('connectedApps.none')}</TableEmpty>
              )}
              {grants.map((g) => (
                <GrantRow key={g.id} grant={g} onEnd={() => end.mutate(g.id)} />
              ))}
            </tbody>
          </table>
        </TableBox>
      </section>
    </AccountSectionHead>
  );
}
