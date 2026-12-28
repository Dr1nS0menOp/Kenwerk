// SPDX-License-Identifier: Apache-2.0
// Connections, in the Instance group of the administration (spec 127, NC1): the one Nextcloud this
// instance connects to. A system administrator adds it with the client Nextcloud's administrator
// registered, checks it, changes it and removes it; every change needs a second factor. Kenwerk
// never runs Nextcloud.
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError } from '../api';
import { useDates } from '../dates';
import { useLocation } from '../router';
import { ConfirmButton, ErrorNote, Field, Loading } from '../components/ui';
import { Notice } from '../components/notice';
import { changesSince, differs, SaveReset } from '../components/save-reset';
import { ConfirmFields, type Confirmation } from '../components/confirm-change';
import { SecretField, type SecretChange, type SecretWords } from '../components/secret-field';

type ConnectionStatus = 'not_checked' | 'working' | 'not_reachable' | 'refused';

/** The connection as `GET /admin/tool-connections` gives it: never the secret. */
export interface ToolConnection {
  id: string;
  kind: 'nextcloud';
  name: string;
  address: string;
  client_id: string;
  client_secret_set: boolean;
  client_secret_locked: { setting: string; source: string } | null;
  internal_network: boolean;
  link_who: 'everyone_but_guests' | 'chosen_groups';
  link_groups: string[] | null;
  spaces_where: 'every' | 'chosen';
  spaces: string[] | null;
  allow_copy: boolean;
  share_links: boolean;
  share_max_days: number;
  share_password_required: boolean;
  status: ConnectionStatus;
  version: string;
  checked_at: string | null;
  linked_accounts: number;
}

interface ToolConnectionsView {
  connections: ToolConnection[];
  redirect_address: string;
}

const TOOL_CONNECTIONS_KEY = ['tool-connections'];
const ROUTE = '/admin/tool-connections';
const KEEP: SecretChange = { action: 'keep' };
const NO_CONFIRMATION: Confirmation = { code: '', reason: '' };

/** The fields of the form. The others are kept as stored until the waves that use them. */
interface ConnectionForm {
  name: string;
  address: string;
  client_id: string;
  client_secret: SecretChange;
  internal_network: boolean;
}

const EMPTY_FORM: ConnectionForm = {
  name: 'Nextcloud',
  address: '',
  client_id: '',
  client_secret: KEEP,
  internal_network: false,
};

/** What a new connection starts with besides the form: the defaults of spec 127. */
const NEW_CONNECTION = {
  link_who: 'everyone_but_guests',
  link_groups: null,
  spaces_where: 'every',
  spaces: null,
  allow_copy: true,
  share_links: false,
  share_max_days: 30,
  share_password_required: false,
};

function secretWords(t: TFunction): SecretWords {
  return {
    label: t('toolConnections.clientSecret'),
    isSet: t('toolConnections.clientSecretSet'),
    notSet: t('toolConnections.clientSecretNotSet'),
    keep: t('toolConnections.clientSecretKeep'),
    none: t('toolConnections.clientSecretNone'),
    change: t('toolConnections.clientSecretChange'),
    remove: t('toolConnections.clientSecretRemove'),
    newValue: t('toolConnections.clientSecretNew'),
  };
}

function formOf(conn: ToolConnection | undefined): ConnectionForm {
  if (!conn) return EMPTY_FORM;
  return {
    name: conn.name,
    address: conn.address,
    client_id: conn.client_id,
    client_secret: KEEP,
    internal_network: conn.internal_network,
  };
}

/** The body of a save: what is stored, the form over it, and the second factor. */
function bodyOf(conn: ToolConnection | undefined, form: ConnectionForm, code: string) {
  const rest = conn
    ? {
        link_who: conn.link_who,
        link_groups: conn.link_groups,
        spaces_where: conn.spaces_where,
        spaces: conn.spaces,
        allow_copy: conn.allow_copy,
        share_links: conn.share_links,
        share_max_days: conn.share_max_days,
        share_password_required: conn.share_password_required,
      }
    : NEW_CONNECTION;
  return { ...rest, ...form, code: code.trim() };
}

/** The status of the connection in words, with the version and when it was checked. */
function StatusLine({ conn }: { conn: ToolConnection }) {
  const { t } = useTranslation();
  const dates = useDates();
  return (
    <p>
      <strong>{t(`toolConnections.status.${conn.status}`)}</strong>
      {conn.version && (
        <span className="muted"> · {t('toolConnections.version', { version: conn.version })}</span>
      )}
      {conn.checked_at && (
        <span className="muted">
          {' '}
          · {t('toolConnections.checkedAt', { moment: dates.moment(conn.checked_at) })}
        </span>
      )}
      <span className="muted"> · {t('toolConnections.linkedAccounts', { count: conn.linked_accounts })}</span>
    </p>
  );
}

/** The form that adds the connection or changes it. */
function ConnectionUnit({ conn }: { conn: ToolConnection | undefined }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const stored = formOf(conn);
  const [changes, setChanges] = useState<Partial<ConnectionForm>>({});
  const [confirm, setConfirm] = useState<Confirmation>(NO_CONFIRMATION);
  const form: ConnectionForm = { ...stored, ...changes };
  const set = (change: Partial<ConnectionForm>) => setChanges((now) => ({ ...now, ...change }));
  const save = useMutation({
    mutationFn: (sent: ConnectionForm) => {
      const body = bodyOf(conn, sent, confirm.code);
      return conn
        ? api.put<ToolConnection>(`${ROUTE}/${conn.id}`, body)
        : api.post<ToolConnection>(ROUTE, body);
    },
    onSuccess: async (_, sent) => {
      setConfirm(NO_CONFIRMATION);
      // First what is stored, so that the fields never show the values from before the save.
      await client.invalidateQueries({ queryKey: TOOL_CONNECTIONS_KEY });
      setChanges((now) => changesSince(now, sent));
    },
  });
  const reset = () => {
    setChanges({});
    setConfirm(NO_CONFIRMATION);
    save.reset();
  };
  const changed = !conn || differs(stored, form);
  const locked = conn?.client_secret_locked ?? null;
  return (
    <section className="settings-unit">
      <h2>{conn ? t('toolConnections.changeTitle') : t('toolConnections.addTitle')}</h2>
      {conn && <StatusLine conn={conn} />}
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          save.mutate(form);
        }}
      >
        <ErrorNote error={save.error} />
        {save.isSuccess && <Notice kind="info">{t('admin.saved')}</Notice>}
        <Field label={t('toolConnections.name')} help={t('toolConnections.nameHelp')}>
          <input value={form.name} maxLength={60} onChange={(e) => set({ name: e.target.value })} />
        </Field>
        <Field label={t('toolConnections.address')} help={t('toolConnections.addressHelp')}>
          <input type="url" value={form.address} onChange={(e) => set({ address: e.target.value })} />
        </Field>
        <Field label={t('toolConnections.clientId')} help={t('toolConnections.clientIdHelp')}>
          <input
            value={form.client_id}
            autoComplete="off"
            onChange={(e) => set({ client_id: e.target.value })}
          />
        </Field>
        {locked ? (
          <Notice kind="info" title={t('connections.lockedTitle')}>
            {t('connections.locked', { setting: locked.setting, source: locked.source })}
          </Notice>
        ) : (
          <SecretField
            words={secretWords(t)}
            isSet={conn?.client_secret_set ?? false}
            value={form.client_secret}
            disabled={false}
            onChange={(client_secret) => set({ client_secret })}
          />
        )}
        <label className="check">
          <input
            type="checkbox"
            checked={form.internal_network}
            onChange={(e) => set({ internal_network: e.target.checked })}
          />
          {t('toolConnections.internalNetwork')}
        </label>
        <p className="muted">{t('toolConnections.internalNetworkHelp')}</p>
        {conn && <p className="muted">{t('toolConnections.moveNote')}</p>}
        {changed && (
          <ConfirmFields value={confirm} onChange={setConfirm} note={t('toolConnections.confirmNote')} />
        )}
        <SaveReset
          changed={changed}
          busy={save.isPending}
          saveLabel={conn ? undefined : t('toolConnections.add')}
          onReset={reset}
        />
      </form>
    </section>
  );
}

/** Check: reads the version, then signs in at Nextcloud with the administrator's own account. */
function CheckUnit({ conn }: { conn: ToolConnection }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const check = useMutation({
    mutationFn: () =>
      api.post<{ connection: ToolConnection; redirect?: string }>(`${ROUTE}/${conn.id}/check`),
    onSuccess: (answer) => {
      if (answer.redirect) {
        window.location.assign(answer.redirect);
        return;
      }
      void client.invalidateQueries({ queryKey: TOOL_CONNECTIONS_KEY });
    },
  });
  return (
    <section className="settings-unit">
      <h2>{t('toolConnections.checkTitle')}</h2>
      <p className="muted">{t('toolConnections.checkIntro')}</p>
      <ErrorNote error={check.error} />
      {check.isSuccess && !check.data.redirect && (
        <Notice kind="warning" title={t('toolConnections.checkNoAnswerTitle')}>
          {t('toolConnections.checkNoAnswer')}
        </Notice>
      )}
      <p>
        <button type="button" onClick={() => check.mutate()} disabled={check.isPending}>
          {t('toolConnections.check')}
        </button>
      </p>
    </section>
  );
}

/** Remove: every linked account and its tokens go with the connection. */
function RemoveUnit({ conn, onRemoved }: { conn: ToolConnection; onRemoved: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [confirm, setConfirm] = useState<Confirmation>(NO_CONFIRMATION);
  const remove = useMutation({
    mutationFn: () => api.del(`${ROUTE}/${conn.id}`, { code: confirm.code.trim() }),
    onSuccess: async () => {
      setConfirm(NO_CONFIRMATION);
      await client.invalidateQueries({ queryKey: TOOL_CONNECTIONS_KEY });
      onRemoved();
    },
  });
  return (
    <section className="settings-unit">
      <h2>{t('toolConnections.removeTitle')}</h2>
      <p className="muted">{t('toolConnections.removeIntro', { count: conn.linked_accounts })}</p>
      <ErrorNote error={remove.error} />
      <ConfirmFields value={confirm} onChange={setConfirm} note={t('toolConnections.confirmNote')} />
      <p>
        <ConfirmButton
          label={t('toolConnections.remove')}
          message={t('toolConnections.removeConfirm', { name: conn.name })}
          tone="danger"
          onConfirm={() => remove.mutate()}
        />
      </p>
    </section>
  );
}

/** What came back from the sign-in of a check, which ends on this section's address. */
function CheckReturn() {
  const { t } = useTranslation();
  const check = useLocation().searchParams.get('check');
  if (check === 'working') return <Notice kind="info">{t('toolConnections.checkWorked')}</Notice>;
  if (check === 'failed') return <Notice kind="error">{t('toolConnections.checkFailed')}</Notice>;
  return null;
}

/** The Connections section. Only a system administrator reads or changes it. */
export function ToolConnectionsTab({ isSystem }: { isSystem: boolean }) {
  const { t } = useTranslation();
  // The form stays the same one while a connection is added, so what is typed meanwhile stays too.
  // It starts anew when the connection is removed.
  const [removals, setRemovals] = useState(0);
  const q = useQuery({
    queryKey: TOOL_CONNECTIONS_KEY,
    queryFn: () => api.get<ToolConnectionsView>(ROUTE),
    enabled: isSystem,
  });
  if (!isSystem) return <Notice kind="info">{t('toolConnections.onlySystem')}</Notice>;
  // The part is off: say so and where it is turned on, rather than that the page does not exist.
  if (q.error instanceof ApiError && q.error.code === 'experimental_off') {
    return <Notice kind="info">{t('toolConnections.off')}</Notice>;
  }
  if (q.error) return <ErrorNote error={q.error} />;
  if (!q.data) return <Loading />;
  const conn = q.data.connections[0];
  return (
    <>
      <CheckReturn />
      <section className="settings-unit">
        <h2>{t('toolConnections.registerTitle')}</h2>
        <p className="muted">{t('toolConnections.registerIntro')}</p>
        <Field label={t('toolConnections.redirectAddress')}>
          <input value={q.data.redirect_address} readOnly onFocus={(e) => e.target.select()} />
        </Field>
        <p className="muted">{t('toolConnections.noScopes')}</p>
      </section>
      <ConnectionUnit key={removals} conn={conn} />
      {conn && <CheckUnit conn={conn} />}
      {conn && <RemoveUnit conn={conn} onRemoved={() => setRemovals((n) => n + 1)} />}
    </>
  );
}
