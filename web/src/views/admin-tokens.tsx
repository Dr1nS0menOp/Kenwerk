// SPDX-License-Identifier: Apache-2.0
// Administration, Tokens (spec 102, ADM-194 to ADM-196): every personal token and every token of
// a service account, what is stored about it and never its secret, and revoking one with a
// reason, a fresh login and a second factor.
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useDates } from '../dates';
import { ErrorNote, Dialog, Field, Loading, RelativeTime } from '../components/ui';
import { TableBox, TableEmpty } from '../components/table-box';
import { FilterPerson, ToolRow, usePersonWords, type ToolFilter } from '../components/tool-row';
import { choiceFilter } from '../components/tool-row-model';
import { SortHeading } from '../components/sort-heading';
import { BOTH_WAYS, nextSort, queryOf, sortStateOf, useListAddress } from '../components/list-address';
import { IconApps, IconClock, IconKey, IconPeople, IconPerson, IconStatus } from '../components/icons';
import { useScopeWords } from './scope-words';
import { StyleMark } from './style-mark';
import { endsSoon } from './tokens-model';

/** A token as `GET /admin/tokens` gives it: never its secret. */
interface ListedToken {
  id: string;
  name: string;
  scopes: string[];
  style: 'classic' | 'granular' | 'mixed';
  spaces: { id: string; name: string }[];
  assistant: boolean;
  created_at: string;
  expires_at: string;
  last_used_at: string | null;
  revoked_at: string | null;
  ended: boolean;
  owner: { id: string; display_name: string; email: string; type: string; active: boolean };
}

/** The parameters of GET /admin/tokens that the screen sends (spec 102). */
const TOKEN_PARAMS = [
  'q',
  'state',
  'reach',
  'style',
  'owner_id',
  'owner_type',
  'assistant',
  'unused_days',
  'sort',
];
const TOKEN_SORT_DEFAULT = 'last_used';
const STATES = ['live', 'ended'];
const REACHES = ['administration', 'changes', 'reads'];
const STYLES = ['classic', 'granular', 'mixed'];
const OWNER_TYPES = ['member', 'guest', 'service'];
const ASSISTANT = ['true', 'false'];
const UNUSED_DAYS = [30, 90, 180];
/** How many rows one page of the list holds; above it, the screen asks to narrow the list. */
const PAGE_SIZE = 200;
const TOKEN_COLUMNS = 7;
const FILTER_ICON = 16;
const SERVICE = 'service';

function useTokenFilters(): ToolFilter[] {
  const { t } = useTranslation();
  const { params } = useListAddress();
  const owner = usePersonWords(params.get('owner_id') ?? '');
  return [
    choiceFilter({
      param: 'state',
      label: t('tokens.filterState'),
      icon: <IconStatus size={FILTER_ICON} />,
      place: 'row',
      values: STATES,
      name: (s) => t(`tokens.state_${s}`),
    }),
    choiceFilter({
      param: 'reach',
      label: t('account.tokenScope'),
      icon: <IconKey size={FILTER_ICON} />,
      place: 'row',
      values: REACHES,
      name: (r) => t(`tokens.reach_${r}`),
    }),
    choiceFilter({
      param: 'style',
      label: t('tokens.style'),
      icon: <IconKey size={FILTER_ICON} />,
      place: 'more',
      values: STYLES,
      name: (s) => t(`tokens.style_${s}`),
    }),
    {
      kind: 'field',
      params: ['owner_id'],
      label: t('tokens.owner'),
      icon: <IconPerson size={FILTER_ICON} />,
      place: 'row',
      valueText: owner,
      field: <FilterPerson param="owner_id" label={t('tokens.owner')} />,
    },
    choiceFilter({
      param: 'owner_type',
      label: t('tokens.ownerType'),
      icon: <IconPeople size={FILTER_ICON} />,
      place: 'more',
      values: OWNER_TYPES,
      name: (o) => t(`tokens.ownerType_${o}`),
    }),
    choiceFilter({
      param: 'assistant',
      label: t('account.tokenAssistant'),
      icon: <IconApps size={FILTER_ICON} />,
      place: 'more',
      values: ASSISTANT,
      name: (a) => t(`tokens.assistant_${a}`),
    }),
    choiceFilter({
      param: 'unused_days',
      label: t('tokens.unusedFor'),
      icon: <IconClock size={FILTER_ICON} />,
      place: 'more',
      values: UNUSED_DAYS,
      name: (d) => t('tokens.days', { count: d }),
    }),
  ];
}

/** Revoke token: a reason and a second factor; a login older than ten minutes is asked for first. */
function RevokeDialog({ token, onClose }: { token: ListedToken; onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [reason, setReason] = useState('');
  const [code, setCode] = useState('');
  const revoke = useMutation({
    mutationFn: () => api.post(`/admin/tokens/${token.id}/revoke`, { reason, code: code.trim() }),
    onSuccess: async () => {
      onClose();
      await client.invalidateQueries({ queryKey: ['admin-tokens'] });
    },
  });
  const service = token.owner.type === SERVICE;
  return (
    <Dialog title={t('tokens.revokeTitle')} onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          revoke.mutate();
        }}
      >
        <p>
          {t(service ? 'tokens.revokeServiceText' : 'tokens.revokeText', {
            name: token.name,
            owner: token.owner.display_name,
          })}
        </p>
        <ErrorNote error={revoke.error} />
        <Field label={t('tokens.reason')} help={t('tokens.reasonHelp')}>
          <input
            value={reason}
            onChange={(e) => setReason(e.target.value)}
            maxLength={500}
            required
            autoFocus
          />
        </Field>
        <p className="muted">{t('tokens.revokeConfirmNote')}</p>
        <Field label={t('rules.confirmCode')} help={t('rules.confirmCodeHelp')}>
          <input
            value={code}
            onChange={(e) => setCode(e.target.value)}
            autoComplete="one-time-code"
            inputMode="text"
          />
        </Field>
        <div className="dialog-actions">
          <button type="submit" className="danger" disabled={revoke.isPending || reason.trim() === ''}>
            {t('tokens.revokeTitle')}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

function OwnerCell({ owner }: { owner: ListedToken['owner'] }) {
  const { t } = useTranslation();
  return (
    <span className="two-lines">
      <span>
        {owner.display_name}
        {!owner.active && <span className="lozenge neutral">{t('tokens.ownerGone')}</span>}
      </span>
      <span className="muted">{owner.type === SERVICE ? t('tokens.ownerType_service') : owner.email}</span>
    </span>
  );
}

function TokenRow({ token, onRevoke }: { token: ListedToken; onRevoke: () => void }) {
  const { t } = useTranslation();
  const dates = useDates();
  const scopeWords = useScopeWords();
  const spaces = token.spaces.map((s) => s.name).join(', ');
  return (
    <tr>
      <td className="token-name">
        {token.name}
        {token.ended && <span className="lozenge">{t('tokens.ended')}</span>}
        {token.assistant && <span className="lozenge neutral">{t('tokens.assistantMark')}</span>}
      </td>
      <td>
        <span className="two-lines">
          <span>
            {scopeWords(token.scopes)}
            <StyleMark kind={token.style} />
          </span>
          <span className="muted">{spaces || t('account.tokenEverySpaceShort')}</span>
        </span>
      </td>
      <td>
        <OwnerCell owner={token.owner} />
      </td>
      <td>{dates.day(token.created_at)}</td>
      <td>{token.last_used_at ? <RelativeTime value={token.last_used_at} /> : t('tokens.neverUsed')}</td>
      <td>
        {dates.day(token.expires_at)}
        {endsSoon(token.expires_at, token.ended, Date.now()) && (
          <span className="lozenge">{t('tokens.endsSoon')}</span>
        )}
      </td>
      <td className="row-actions">
        {!token.ended && (
          <button type="button" className="ghost" onClick={onRevoke}>
            {t('admin.revoke')}
          </button>
        )}
      </td>
    </tr>
  );
}

/** Administration, Tokens: the list with its tool row, sorted on the server. */
export function AdminTokensTab() {
  const { t } = useTranslation();
  const { params, set } = useListAddress();
  const filters = useTokenFilters();
  const [revoking, setRevoking] = useState<ListedToken | null>(null);
  const query = queryOf(params, TOKEN_PARAMS);
  const q = useQuery({
    queryKey: ['admin-tokens', query],
    queryFn: () =>
      api.get<{ tokens: ListedToken[]; total: number }>(
        `/admin/tokens?${query}${query ? '&' : ''}limit=${PAGE_SIZE}`,
      ),
    placeholderData: (previous) => previous,
  });
  const sort = params.get('sort') ?? '';
  const heading = (column: string, label: string) => (
    <SortHeading
      label={label}
      state={sortStateOf(sort, column, TOKEN_SORT_DEFAULT, BOTH_WAYS)}
      onSort={() => set('sort', nextSort(sort, column, TOKEN_SORT_DEFAULT, BOTH_WAYS))}
    />
  );
  const tokens = q.data?.tokens ?? [];
  const filtered = TOKEN_PARAMS.some((key) => key !== 'sort' && params.get(key));
  return (
    <>
      <ToolRow
        label={t('tokens.find')}
        search={{ label: t('tokens.search'), placeholder: t('tokens.search') }}
        filters={filters}
        sortParam="sort"
        count={q.data ? t('tokens.count', { count: q.data.total }) : undefined}
      />
      <ErrorNote error={q.error} />
      {q.isPending && <Loading />}
      {q.data && (
        <TableBox>
          <table className="airy token-table">
            <caption className="visually-hidden">{t('tokens.every')}</caption>
            <thead>
              <tr>
                <th>{t('common.name')}</th>
                <th>{t('account.tokenScope')}</th>
                <th>{t('tokens.owner')}</th>
                <th>{t('tokens.created')}</th>
                {heading('last_used', t('admin.lastUsed'))}
                {heading('expires', t('tokens.ends'))}
                <th>
                  <span className="visually-hidden">{t('common.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody>
              {tokens.length === 0 && (
                <TableEmpty columns={TOKEN_COLUMNS}>
                  {filtered ? t('tokens.noneFit') : t('tokens.noneYet')}
                </TableEmpty>
              )}
              {tokens.map((token) => (
                <TokenRow key={token.id} token={token} onRevoke={() => setRevoking(token)} />
              ))}
            </tbody>
          </table>
        </TableBox>
      )}
      {q.data && q.data.total > tokens.length && (
        <p className="muted">{t('tokens.narrow', { shown: tokens.length })}</p>
      )}
      {revoking && <RevokeDialog token={revoking} onClose={() => setRevoking(null)} />}
    </>
  );
}
