// SPDX-License-Identifier: Apache-2.0
// Reading a space straight from a Confluence Cloud site (spec 125): the address and the token, the
// choice of a space, and then the steps every import has. The token goes to the server once, in the
// form, and is never shown or kept here again.
import { useState, type FormEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery } from '@tanstack/react-query';
import { api, ApiError, type SiteConnection, type SiteRequest, type SiteSpace } from '../api';
import { ErrorNote, Field, Loading } from '../components/ui';
import { Notice } from '../components/notice';

const EMPTY_FORM: SiteRequest = {
  address: '',
  cloud_id: '',
  email: '',
  token: '',
  calls_per_minute: 0,
  allow_hosts: false,
};

/** The code the server answers with when the host of the site is not on the list of hosts it calls. */
const HOST_MISSING = 'outward_host_missing';

function ScopeList() {
  const { t } = useTranslation();
  const scopes = useQuery({
    queryKey: ['confluence-scopes'],
    queryFn: () => api.get<{ scopes: string[]; optional_scopes: string[] }>('/admin/confluence-scopes'),
  });
  return (
    <details>
      <summary>{t('exchange.siteScopes')}</summary>
      <p className="muted">{t('exchange.siteScopesHelp')}</p>
      <ErrorNote error={scopes.error} />
      <ul>
        {(scopes.data?.scopes ?? []).map((scope) => (
          <li key={scope}>
            <code>{scope}</code>
          </li>
        ))}
      </ul>
      <p className="muted">{t('exchange.siteScopesOptional')}</p>
      <ul>
        {(scopes.data?.optional_scopes ?? []).map((scope) => (
          <li key={scope}>
            <code>{scope}</code>
          </li>
        ))}
      </ul>
    </details>
  );
}

function ConnectForm({ onConnected }: { onConnected: (c: SiteConnection) => void }) {
  const { t } = useTranslation();
  const [form, setForm] = useState<SiteRequest>(EMPTY_FORM);
  const connect = useMutation({
    mutationFn: (request: SiteRequest) => api.post<SiteConnection>('/admin/confluence-connections', request),
    onSuccess: (connection) => {
      // The token leaves the form as soon as it has been sent.
      setForm(EMPTY_FORM);
      onConnected(connection);
    },
  });
  const hostError =
    connect.error instanceof ApiError && connect.error.code === HOST_MISSING ? connect.error : null;
  const submit = (e: FormEvent) => {
    e.preventDefault();
    connect.mutate(form);
  };
  return (
    <form onSubmit={submit}>
      <Field label={t('exchange.siteAddress')} help={t('exchange.siteAddressHelp')}>
        <input
          value={form.address}
          autoComplete="off"
          inputMode="url"
          onChange={(e) => setForm({ ...form, address: e.target.value })}
        />
      </Field>
      <Field label={t('exchange.siteCloudId')} help={t('exchange.siteCloudIdHelp')}>
        <input
          value={form.cloud_id}
          autoComplete="off"
          onChange={(e) => setForm({ ...form, cloud_id: e.target.value })}
        />
      </Field>
      <Field label={t('exchange.siteEmail')} help={t('exchange.siteEmailHelp')}>
        <input
          value={form.email}
          autoComplete="off"
          onChange={(e) => setForm({ ...form, email: e.target.value })}
        />
      </Field>
      <Field label={t('exchange.siteToken')}>
        <input
          type="password"
          value={form.token}
          autoComplete="off"
          onChange={(e) => setForm({ ...form, token: e.target.value })}
        />
      </Field>
      <Field label={t('exchange.sitePace')} help={t('exchange.sitePaceHelp')}>
        <input
          type="number"
          min={60}
          max={1200}
          value={form.calls_per_minute || ''}
          onChange={(e) => setForm({ ...form, calls_per_minute: Number(e.target.value) })}
        />
      </Field>
      <ScopeList />
      {hostError ? (
        <Notice
          kind="warning"
          title={t('exchange.siteHostMissing')}
          actions={
            <button
              type="button"
              className="primary"
              onClick={() => connect.mutate({ ...form, allow_hosts: true })}
            >
              {t('exchange.siteAllowHost')}
            </button>
          }
        >
          {hostError.message}
        </Notice>
      ) : (
        <ErrorNote error={connect.error} />
      )}
      <p>
        <button type="submit" className="primary" disabled={connect.isPending || form.token === ''}>
          {t('exchange.siteConnect')}
        </button>
      </p>
    </form>
  );
}

function ChooseSpace({
  connection,
  onStarted,
  onRemoved,
}: {
  connection: SiteConnection;
  onStarted: (importId: string) => void;
  onRemoved: () => void;
}) {
  const { t } = useTranslation();
  const [space, setSpace] = useState('');
  const spaces = useQuery({
    queryKey: ['confluence-site-spaces', connection.id],
    queryFn: () => api.get<{ spaces: SiteSpace[] }>(`/admin/confluence-connections/${connection.id}/spaces`),
  });
  const start = useMutation({
    mutationFn: () =>
      api.post<{ id: string }>(`/admin/confluence-connections/${connection.id}/imports`, { space_id: space }),
    onSuccess: (run) => onStarted(run.id),
  });
  const remove = useMutation({
    mutationFn: () => api.del(`/admin/confluence-connections/${connection.id}`),
    onSuccess: onRemoved,
  });
  return (
    <div>
      <p role="status">
        {t('exchange.siteConnected', { account: connection.account, host: connection.host })}
      </p>
      {spaces.isPending && <Loading />}
      <ErrorNote error={spaces.error ?? start.error ?? remove.error} />
      {spaces.data && (
        <Field label={t('exchange.siteSpace')}>
          <select value={space} onChange={(e) => setSpace(e.target.value)}>
            <option value="">{t('exchange.siteChooseSpace')}</option>
            {spaces.data.spaces.map((s) => (
              <option key={s.id} value={s.id}>
                {s.key}: {s.name}
              </option>
            ))}
          </select>
        </Field>
      )}
      <p className="row">
        <button
          type="button"
          className="primary"
          disabled={space === '' || start.isPending}
          onClick={() => start.mutate()}
        >
          {t('exchange.siteReadSpace')}
        </button>
        <button type="button" disabled={remove.isPending} onClick={() => remove.mutate()}>
          {t('exchange.siteRemove')}
        </button>
      </p>
    </div>
  );
}

/**
 * The import from a site. The steps of a run are the same as for a backup, so the page passes them
 * in.
 */
export function SiteImport({ steps }: { steps: (importId: string) => ReactNode }) {
  const { t } = useTranslation();
  const [connection, setConnection] = useState<SiteConnection | null>(null);
  const [started, setStarted] = useState<string | null>(null);
  const reset = () => {
    setConnection(null);
    setStarted(null);
  };
  return (
    <section className="settings-unit">
      <h2>{t('exchange.fromSite')}</h2>
      <p className="muted">{t('exchange.fromSiteHelp')}</p>
      {started ? (
        <>
          {steps(started)}
          <p>
            <button type="button" onClick={reset}>
              {t('exchange.siteAnother')}
            </button>
          </p>
        </>
      ) : connection ? (
        <ChooseSpace connection={connection} onStarted={setStarted} onRemoved={reset} />
      ) : (
        <ConnectForm onConnected={setConnection} />
      )}
    </section>
  );
}
