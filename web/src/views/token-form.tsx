// SPDX-License-Identifier: Apache-2.0
// The dialog Create token (ACC-083, spec 129 section 7), for a person's own token and, from
// Administration, for a service account's (D14). The secret shows once, when it is made.
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api, ApiError, type Me } from '../api';
import { useCopy } from '../components/toast';
import { ChoiceTiles } from '../components/choice-tiles';
import { Dialog, ErrorNote, Field, Loading } from '../components/ui';
import { ClassicScopes, ScopeMatrix } from './scope-choice';
import { useScopeCatalogue } from './scope-words';
import { TokenSpaces } from './token-spaces';
import { offeredScopes, toClassic, toGranular, withoutAdmin, type ScopeCatalogue } from './tokens-model';

const DAY_MS = 86_400_000;
const DEFAULT_TOKEN_DAYS = 90;
const MAX_TOKEN_DAYS = 365;
/** What a new token reads by default: read only. */
const READ_SCOPES = ['content:read', 'people:read', 'account:read'];

type Style = 'classic' | 'granular';

/** Whom the token is for: where it is made, and what to refresh and say afterwards. */
export interface TokenTarget {
  /** The route that makes the token. */
  path: string;
  /** The list that shows it, to read again. */
  listKey: string[];
  /** The name the form starts with. */
  name?: string;
}

interface ScopeState {
  style: Style;
  classic: string[];
  granular: string[];
  /** Some granular choices did not fit a classic scope at the last switch. */
  dropped: boolean;
}

/** The chosen style and scopes of both styles, carried over when the style changes. */
function useScopeState(catalogue: ScopeCatalogue, permissions: readonly string[]) {
  const offered = {
    classic: offeredScopes(catalogue.scopes, 'classic', permissions),
    granular: offeredScopes(catalogue.scopes, 'granular', permissions),
  };
  const [state, setState] = useState<ScopeState>({
    style: 'classic',
    classic: READ_SCOPES,
    granular: [],
    dropped: false,
  });
  const switchTo = (style: Style) => {
    if (style === 'granular') {
      setState({ ...state, style, granular: toGranular(state.classic, offered.granular), dropped: false });
    } else {
      setState({ ...state, style, ...toClassic(state.granular, offered.classic, offered.granular) });
    }
  };
  const choose = (next: string[]) => setState({ ...state, [state.style]: next });
  /** A token limited to spaces holds nothing of Administration. */
  const dropAdmin = () => {
    const without = (held: string[]) => withoutAdmin(held, catalogue.scopes);
    setState({ ...state, classic: without(state.classic), granular: without(state.granular) });
  };
  return { ...state, offered, switchTo, choose, dropAdmin, held: state[state.style] };
}

function NewTokenForm({
  me,
  target,
  catalogue,
  onCreated,
  onTokensOff,
}: {
  me: Me;
  target: TokenTarget;
  catalogue: ScopeCatalogue;
  onCreated: (secret: string) => void;
  onTokensOff?: () => void;
}) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const dayAfter = (days: number) => new Date(Date.now() + days * DAY_MS).toISOString().slice(0, 10);
  const [name, setName] = useState(target.name ?? '');
  const scopes = useScopeState(catalogue, me.global_permissions);
  // null is every space the person reaches, the default (decided by the product owner on 2026-11-22).
  const [spaces, setSpaces] = useState<string[] | null>(null);
  const [assistant, setAssistant] = useState(false);
  const [until, setUntil] = useState(() => dayAfter(DEFAULT_TOKEN_DAYS));
  const create = useMutation({
    mutationFn: () =>
      api.post<{ secret: string }>(target.path, {
        name,
        scopes: scopes.held,
        ...(spaces === null ? {} : { spaces }),
        assistant,
        expires_at: new Date(until).toISOString(),
      }),
    onSuccess: async (r) => {
      onCreated(r.secret);
      await client.invalidateQueries({ queryKey: target.listKey });
    },
    onError: (error) => {
      if (error instanceof ApiError && error.code === 'tokens_off') onTokensOff?.();
    },
  });
  const limited = spaces !== null;
  // The server reads an empty list as the words of before spec 096, so nothing is not sent.
  const nothing = scopes.held.length === 0;
  const choice = {
    held: scopes.held,
    onChange: scopes.choose,
    noAdmin: limited,
    resources: catalogue.resources,
  };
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
      <ChoiceTiles<Style>
        legend={t('tokens.what')}
        value={scopes.style}
        onChange={scopes.switchTo}
        tiles={(['classic', 'granular'] as const).map((style) => ({
          value: style,
          title: t(`tokens.style_${style}`),
          help: t(`tokens.style_${style}Help`),
        }))}
      />
      {scopes.style === 'classic' ? (
        <>
          {scopes.dropped && (
            <p className="muted" role="status">
              {t('tokens.dropped')}
            </p>
          )}
          <ClassicScopes offered={scopes.offered.classic} {...choice} />
        </>
      ) : (
        <ScopeMatrix actions={catalogue.actions} offered={scopes.offered.granular} {...choice} />
      )}
      <TokenSpaces
        chosen={spaces}
        onChange={(next) => {
          setSpaces(next);
          if (next !== null) scopes.dropAdmin();
        }}
      />
      <label className="check">
        <input type="checkbox" checked={assistant} onChange={(e) => setAssistant(e.target.checked)} />
        {t('account.tokenAssistant')}
      </label>
      <p className="muted">{t('account.tokenAssistantHelp')}</p>
      {nothing && <p className="muted">{t('tokens.chooseSomething')}</p>}
      <div className="dialog-actions">
        <button
          type="submit"
          className="primary"
          disabled={create.isPending || nothing || (limited && spaces.length === 0)}
        >
          {t('tokens.create')}
        </button>
      </div>
    </form>
  );
}

/** Create token: the form, then the secret once, with Copy (ACC-083). */
export function CreateTokenDialog({
  me,
  target,
  onClose,
  onTokensOff,
}: {
  me: Me;
  target: TokenTarget;
  onClose: () => void;
  onTokensOff?: () => void;
}) {
  const { t } = useTranslation();
  const copy = useCopy();
  const [secret, setSecret] = useState<string | null>(null);
  const catalogue = useScopeCatalogue();
  return (
    <Dialog title={t('tokens.createTitle')} onClose={onClose} wide>
      {secret === null ? (
        <>
          <ErrorNote error={catalogue.error} />
          {catalogue.isPending && <Loading />}
          {catalogue.data && (
            <NewTokenForm
              me={me}
              target={target}
              catalogue={catalogue.data}
              onCreated={setSecret}
              // Only the person's own screen says that tokens are off; elsewhere the dialog keeps
              // the refusal in view.
              onTokensOff={
                onTokensOff &&
                (() => {
                  onClose();
                  onTokensOff();
                })
              }
            />
          )}
        </>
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
