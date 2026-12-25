// SPDX-License-Identifier: Apache-2.0
// Tokens, a screen below Security (spec 102, ACC-079 to ACC-084): the person's live tokens in a
// table, Create token in a dialog, and Revoke all tokens. A secret shows once, when it is made.
import { useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type Me, type Token } from '../api';
import { useDates } from '../dates';
import { AccountSectionHead } from '../components/account-frame';
import { useToast } from '../components/toast';
import { ConfirmButton, ErrorNote, RelativeTime } from '../components/ui';
import { Notice } from '../components/notice';
import { TableBox, TableEmpty } from '../components/table-box';
import { useScopeWords } from './scope-words';
import { StyleMark } from './style-mark';
import { CreateTokenDialog } from './token-form';
import { atTokenLimit, revokeAllShown } from './tokens-model';

const TOKEN_COLUMNS = 6;
const TOKENS_KEY = ['tokens'];
function TokenRow({ token, onRevoke }: { token: Token; onRevoke: () => void }) {
  const { t } = useTranslation();
  const dates = useDates();
  const scopeWords = useScopeWords();
  return (
    <tr>
      <td className="token-name">
        {token.name}
        {token.assistant && <span className="lozenge neutral">{t('tokens.assistantMark')}</span>}
      </td>
      <td>
        <span className="two-lines">
          <span>
            {scopeWords(token.scopes)}
            <StyleMark kind={token.style} />
          </span>
          <span className="muted">
            {token.spaces.length === 0
              ? t('account.tokenEverySpaceShort')
              : t('account.tokenSomeSpaces', { count: token.spaces.length })}
          </span>
        </span>
      </td>
      <td>{dates.day(token.created_at)}</td>
      <td>{dates.day(token.expires_at)}</td>
      <td>{token.last_used_at ? <RelativeTime value={token.last_used_at} /> : t('tokens.neverUsed')}</td>
      <td className="row-actions">
        <ConfirmButton
          label={t('admin.revoke')}
          message={t('account.tokenRevokeHelp', { name: token.name })}
          className="ghost"
          tone="danger"
          onConfirm={onRevoke}
        />
      </td>
    </tr>
  );
}

/** Tokens (ACC-079 to ACC-084), in the frame of Your account. */
export function TokensView({ me }: { me: Me }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const toast = useToast();
  const createButton = useRef<HTMLButtonElement>(null);
  const [creating, setCreating] = useState(false);
  // The server says that tokens are off only when one is asked for (spec 084, D14).
  const [tokensOff, setTokensOff] = useState(false);
  const q = useQuery({
    queryKey: TOKENS_KEY,
    queryFn: () => api.get<{ tokens: Token[]; limit: number }>('/me/tokens'),
  });
  const refresh = () => client.invalidateQueries({ queryKey: TOKENS_KEY });
  const revoke = useMutation({ mutationFn: (id: string) => api.del(`/me/tokens/${id}`), onSettled: refresh });
  const revokeAll = useMutation({
    mutationFn: () => api.post<{ revoked: number }>('/me/tokens/revoke-all'),
    onSuccess: (r) => toast({ message: t('tokens.revokedAll', { count: r.revoked }) }),
    onSettled: refresh,
  });
  const tokens = q.data?.tokens ?? [];
  const limit = q.data?.limit ?? 0;
  const full = q.data !== undefined && atTokenLimit(tokens.length, limit);
  const busy = revoke.isPending || revokeAll.isPending;
  return (
    <AccountSectionHead id="tokens">
      {tokensOff ? (
        <Notice kind="info">{t('tokens.off')}</Notice>
      ) : (
        <div className="token-buttons">
          <button
            ref={createButton}
            type="button"
            className="primary"
            disabled={!q.data || full}
            onClick={() => setCreating(true)}
          >
            {t('tokens.create')}
          </button>
          {revokeAllShown(tokens.length) && (
            <ConfirmButton
              label={t('tokens.revokeAll')}
              message={t('tokens.revokeAllConfirm', { count: tokens.length })}
              className="danger"
              tone="danger"
              onConfirm={() => revokeAll.mutate()}
            />
          )}
        </div>
      )}
      {q.data && (
        <p className="muted">
          {full ? t('tokens.atLimit', { limit }) : t('tokens.held', { count: tokens.length, limit })}
        </p>
      )}
      <ErrorNote error={q.error ?? revoke.error ?? revokeAll.error} />
      <TableBox>
        <table className="airy token-table" aria-busy={busy}>
          <caption className="visually-hidden">{t('tokens.yours')}</caption>
          <thead>
            <tr>
              <th>{t('common.name')}</th>
              <th>{t('account.tokenScope')}</th>
              <th>{t('tokens.created')}</th>
              <th>{t('account.tokenExpires')}</th>
              <th>{t('admin.lastUsed')}</th>
              <th>
                <span className="visually-hidden">{t('common.actions')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {q.data && tokens.length === 0 && (
              <TableEmpty columns={TOKEN_COLUMNS}>{t('tokens.none')}</TableEmpty>
            )}
            {tokens.map((token) => (
              <TokenRow key={token.id} token={token} onRevoke={() => revoke.mutate(token.id)} />
            ))}
          </tbody>
        </table>
      </TableBox>
      {creating && (
        <CreateTokenDialog
          me={me}
          target={{ path: '/me/tokens', listKey: TOKENS_KEY }}
          onClose={() => {
            setCreating(false);
            // The modal dialog keeps the rest of the page inert until it is gone, so the focus
            // goes back once the dialog has left the page.
            requestAnimationFrame(() => createButton.current?.focus());
          }}
          onTokensOff={() => setTokensOff(true)}
        />
      )}
    </AccountSectionHead>
  );
}
