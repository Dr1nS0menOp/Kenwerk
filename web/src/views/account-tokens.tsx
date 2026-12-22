// SPDX-License-Identifier: Apache-2.0
// Tokens, a screen below Security (spec 102, ACC-079 to ACC-084): the person's live tokens in a
// table, Create token in a dialog, and Revoke all tokens. A secret shows once, when it is made.
import { useRef, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError, type Me, type Space, type Token } from '../api';
import { useDates } from '../dates';
import { AccountSectionHead } from '../components/account-frame';
import { useCopy, useToast } from '../components/toast';
import { ConfirmButton, Dialog, ErrorNote, Field, RelativeTime } from '../components/ui';
import { Notice } from '../components/notice';
import { TableBox, TableEmpty } from '../components/table-box';
import {
  atTokenLimit,
  offeredScopes,
  revokeAllShown,
  scopeKey,
  scopeSummary,
  scopeText,
  type ScopePart,
  type ScopeText,
} from './tokens-model';

const DAY_MS = 86_400_000;
const DEFAULT_TOKEN_DAYS = 90;
const MAX_TOKEN_DAYS = 365;
const TOKEN_COLUMNS = 6;
/** What a new token reads by default: read only. */
const READ_SCOPES = ['content:read', 'people:read', 'account:read'];
/** How many spaces a token may be limited to. */
const MAX_TOKEN_SPACES = 50;
const TOKENS_KEY = ['tokens'];

/** The text of a scope an app or a token holds, classic or granular (spec 129). */
export function useScopeText() {
  const { t } = useTranslation();
  const catalogue = useQuery({
    queryKey: ['scopes'],
    queryFn: () => api.get<{ scopes: ScopeText[] }>('/scopes'),
    staleTime: Infinity,
  });
  return (scope: string) => scopeText(scope, catalogue.data?.scopes ?? [], (key) => t(key));
}

/** The summary of a token's scopes in words, such as "Read and write, Export". */
export function useScopeWords() {
  const { t } = useTranslation();
  return (scopes: readonly string[]) =>
    scopeSummary(scopes)
      .map((part: ScopePart) => t(`tokens.summary_${part}`))
      .join(', ');
}

/** The spaces a credential reaches: every space the person sees, or a chosen few. */
export function TokenSpaces({
  chosen,
  onChange,
}: {
  chosen: string[] | null;
  onChange: (next: string[] | null) => void;
}) {
  const { t } = useTranslation();
  const spaces = useQuery({ queryKey: ['spaces'], queryFn: () => api.get<{ spaces: Space[] }>('/spaces') });
  const list = chosen ?? [];
  const nameOf = (id: string) => spaces.data?.spaces.find((s) => s.id === id)?.name ?? id;
  const left = (spaces.data?.spaces ?? []).filter((s) => !list.includes(s.id));
  return (
    <>
      <fieldset className="matrix">
        <legend>{t('account.tokenSpaces')}</legend>
        <label className="check">
          <input type="radio" name="token-spaces" checked={chosen === null} onChange={() => onChange(null)} />
          {t('account.tokenEverySpace')}
        </label>
        <label className="check">
          <input type="radio" name="token-spaces" checked={chosen !== null} onChange={() => onChange(list)} />
          {t('account.tokenChosenSpaces')}
        </label>
      </fieldset>
      {chosen !== null && (
        <>
          <ul className="chip-list">
            {list.map((id) => (
              <li key={id} className="chip">
                {nameOf(id)}
                <button
                  type="button"
                  className="ghost"
                  aria-label={t('account.tokenRemoveSpace', { name: nameOf(id) })}
                  onClick={() => onChange(list.filter((s) => s !== id))}
                >
                  {t('common.remove')}
                </button>
              </li>
            ))}
          </ul>
          {list.length < MAX_TOKEN_SPACES ? (
            <Field label={t('account.tokenAddSpace')}>
              <select value="" onChange={(e) => e.target.value && onChange([...list, e.target.value])}>
                <option value="">{t('account.tokenPickSpace')}</option>
                {left.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.name}
                  </option>
                ))}
              </select>
            </Field>
          ) : (
            <p className="muted">{t('account.tokenSpacesMost', { most: MAX_TOKEN_SPACES })}</p>
          )}
          {list.length === 0 && <p className="muted">{t('account.tokenNoSpaceYet')}</p>}
        </>
      )}
    </>
  );
}

/** The form of a new token (MC2), in the dialog Create token opens (ACC-083). */
function NewTokenForm({
  me,
  onCreated,
  onTokensOff,
}: {
  me: Me;
  onCreated: (secret: string) => void;
  onTokensOff: () => void;
}) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const dayAfter = (days: number) => new Date(Date.now() + days * DAY_MS).toISOString().slice(0, 10);
  const [name, setName] = useState('');
  const [scopes, setScopes] = useState<string[]>(READ_SCOPES);
  // null is every space the person reaches, the default (decided by the product owner on 2026-11-22).
  const [spaces, setSpaces] = useState<string[] | null>(null);
  const [assistant, setAssistant] = useState(false);
  const [until, setUntil] = useState(() => dayAfter(DEFAULT_TOKEN_DAYS));
  const create = useMutation({
    mutationFn: () =>
      api.post<{ secret: string }>('/me/tokens', {
        name,
        scopes,
        ...(spaces === null ? {} : { spaces }),
        assistant,
        expires_at: new Date(until).toISOString(),
      }),
    onSuccess: async (r) => {
      onCreated(r.secret);
      await client.invalidateQueries({ queryKey: TOKENS_KEY });
    },
    onError: (error) => {
      if (error instanceof ApiError && error.code === 'tokens_off') onTokensOff();
    },
  });
  const limited = spaces !== null;
  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        create.mutate();
      }}
    >
      <ErrorNote error={create.error} />
      <Field label={t('common.name')}>
        <input value={name} onChange={(e) => setName(e.target.value)} required autoFocus />
      </Field>
      <Field label={t('account.tokenExpires')} help={t('account.tokenExpiresHelp')}>
        <input
          type="date"
          value={until}
          min={dayAfter(1)}
          max={dayAfter(MAX_TOKEN_DAYS)}
          onChange={(e) => setUntil(e.target.value)}
          required
        />
      </Field>
      <fieldset className="matrix">
        <legend>{t('account.tokenScope')}</legend>
        {offeredScopes(me.global_permissions).map((scope) => (
          <label key={scope}>
            <input
              type="checkbox"
              checked={scopes.includes(scope)}
              // A token limited to some spaces never reaches Administration.
              disabled={limited && scope.startsWith('admin:')}
              onChange={(e) =>
                setScopes(e.target.checked ? [...scopes, scope] : scopes.filter((s) => s !== scope))
              }
            />
            {t(scopeKey(scope))}
          </label>
        ))}
      </fieldset>
      <TokenSpaces
        chosen={spaces}
        onChange={(next) => {
          setSpaces(next);
          if (next !== null) setScopes((held) => held.filter((s) => !s.startsWith('admin:')));
        }}
      />
      <label className="check">
        <input type="checkbox" checked={assistant} onChange={(e) => setAssistant(e.target.checked)} />
        {t('account.tokenAssistant')}
      </label>
      <p className="muted">{t('account.tokenAssistantHelp')}</p>
      <div className="dialog-actions">
        <button
          type="submit"
          className="primary"
          disabled={create.isPending || (limited && spaces.length === 0)}
        >
          {t('tokens.create')}
        </button>
      </div>
    </form>
  );
}

/** Create token: the form, then the secret once, with Copy (ACC-083). */
function CreateTokenDialog({
  me,
  onClose,
  onTokensOff,
}: {
  me: Me;
  onClose: () => void;
  onTokensOff: () => void;
}) {
  const { t } = useTranslation();
  const copy = useCopy();
  const [secret, setSecret] = useState<string | null>(null);
  return (
    <Dialog title={t('tokens.createTitle')} onClose={onClose}>
      {secret === null ? (
        <NewTokenForm
          me={me}
          onCreated={setSecret}
          onTokensOff={() => {
            onClose();
            onTokensOff();
          }}
        />
      ) : (
        <>
          <p>{t('tokens.secretOnce')}</p>
          <code className="secret" data-testid="token-secret">
            {secret}
          </code>
          <div className="dialog-actions">
            <button type="button" onClick={() => void copy(secret, t('account.tokenCopied'))}>
              {t('account.tokenCopy')}
            </button>
          </div>
        </>
      )}
    </Dialog>
  );
}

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
          <span>{scopeWords(token.scopes)}</span>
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
