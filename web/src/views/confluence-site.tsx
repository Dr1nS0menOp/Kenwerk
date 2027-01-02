// SPDX-License-Identifier: Apache-2.0
// Reading a space straight from a Confluence Cloud site (spec 125): the address and the token, the
// choice of a space, and then the steps every import has. The token goes to the server once, in the
// form, and is never shown or kept here again.
import { useState, type FormEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery } from '@tanstack/react-query';
import {
  type ConfluenceMapping,
  api,
  ApiError,
  type SiteConnection,
  type SiteImportItem,
  type SiteRequest,
  type SiteSpace,
} from '../api';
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

function ConnectForm({ onConnected }: { onConnected: (c: SiteConnection, email: string) => void }) {
  const { t } = useTranslation();
  const [form, setForm] = useState<SiteRequest>(EMPTY_FORM);
  const connect = useMutation({
    mutationFn: (request: SiteRequest) => api.post<SiteConnection>('/admin/confluence-connections', request),
    onSuccess: (connection, sent) => {
      // The token leaves the form as soon as it has been sent.
      setForm(EMPTY_FORM);
      onConnected(connection, sent.email);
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
 * Starts or goes on with the import of a space that was read (spec 125, D50). The token of the read
 * was wiped, so it is given again, goes to the server once and is not kept here.
 */
export function SiteWrite({
  importId,
  goesOn,
  mayChooseVersions,
  firstEmail = '',
  onStarted,
}: {
  importId: string;
  /** The address typed in the form before, while that page is still open. */
  firstEmail?: string;
  /** The import stopped and goes on where it was. */
  goesOn: boolean;
  /** No page is written yet, so the older versions of files can still be chosen. */
  mayChooseVersions: boolean;
  onStarted: () => Promise<void>;
}) {
  const { t } = useTranslation();
  const [email, setEmail] = useState(firstEmail);
  const [token, setToken] = useState('');
  const [pace, setPace] = useState(0);
  // What was chosen before stays chosen: the box starts from it, and is sent only once it shows it.
  const stored = useQuery({
    queryKey: ['import-mapping', importId, 'older-files'],
    queryFn: () => api.get<ConfluenceMapping>(`/imports/${importId}/mapping`),
    enabled: mayChooseVersions,
    gcTime: 0,
  });
  const [chosen, setChosen] = useState<boolean | null>(null);
  const olderFiles = chosen ?? stored.data?.older_file_versions ?? false;
  const start = useMutation({
    mutationFn: async () => {
      if (mayChooseVersions) {
        await api.put(`/imports/${importId}/mapping`, { older_file_versions: olderFiles });
      }
      await api.put(`/admin/confluence-connections/${importId}`, { email, token, calls_per_minute: pace });
      await api.post(`/imports/${importId}/run`);
    },
    // A run that is refused keeps the token in its field, to start again with.
    onSuccess: async () => {
      setToken('');
      await onStarted();
    },
  });
  return (
    <form
      onSubmit={(e: FormEvent) => {
        e.preventDefault();
        start.mutate();
      }}
    >
      <p className="muted">{t(goesOn ? 'exchange.siteTokenGoOn' : 'exchange.siteTokenAgain')}</p>
      <Field label={t('exchange.siteEmail')} help={t('exchange.siteEmailHelp')}>
        <input value={email} autoComplete="off" onChange={(e) => setEmail(e.target.value)} />
      </Field>
      <Field label={t('exchange.siteToken')}>
        <input type="password" value={token} autoComplete="off" onChange={(e) => setToken(e.target.value)} />
      </Field>
      <Field label={t('exchange.sitePace')} help={t('exchange.sitePaceHelp')}>
        <input
          type="number"
          min={60}
          max={1200}
          value={pace || ''}
          onChange={(e) => setPace(Number(e.target.value))}
        />
      </Field>
      {mayChooseVersions && (
        <label className="check">
          <input type="checkbox" checked={olderFiles} onChange={(e) => setChosen(e.target.checked)} />{' '}
          {t('exchange.siteOlderFiles')}
        </label>
      )}
      <ErrorNote error={start.error ?? stored.error} />
      <p>
        <button
          type="submit"
          className="primary"
          disabled={start.isPending || token === '' || (mayChooseVersions && !stored.data)}
        >
          {goesOn ? t('exchange.goOn') : t('exchange.runImport')}
        </button>
      </p>
    </form>
  );
}

/** The reads of a site that wait to be imported or to go on, so they are found again. */
function UnfinishedImports({ onOpen }: { onOpen: (importId: string) => void }) {
  const { t } = useTranslation();
  const unfinished = useQuery({
    queryKey: ['confluence-site-imports'],
    queryFn: () => api.get<{ imports: SiteImportItem[] }>('/admin/confluence-imports'),
  });
  const imports = unfinished.data?.imports ?? [];
  return (
    <>
      <ErrorNote error={unfinished.error} />
      {imports.length > 0 && (
        <>
          <h3>{t('exchange.siteUnfinished')}</h3>
          <ul>
            {imports.map((run) => (
              <li key={run.id}>
                <button type="button" className="ghost" onClick={() => onOpen(run.id)}>
                  {run.name}
                </button>{' '}
                <span className="muted">{t(`exchange.siteState_${run.state}`)}</span>
              </li>
            ))}
          </ul>
        </>
      )}
    </>
  );
}

/**
 * The import from a site. The steps of a run are the same as for a backup, so the page passes them
 * in.
 */
export function SiteImport({ steps }: { steps: (importId: string, tokenEmail: string) => ReactNode }) {
  const { t } = useTranslation();
  const [connection, setConnection] = useState<SiteConnection | null>(null);
  const [started, setStarted] = useState<string | null>(null);
  // Kept while this page is open, for the form that asks for the token again. Never the token.
  const [tokenEmail, setTokenEmail] = useState('');
  const reset = () => {
    setTokenEmail('');
    setConnection(null);
    setStarted(null);
  };
  return (
    <section className="settings-unit">
      <h2>{t('exchange.fromSite')}</h2>
      <p className="muted">{t('exchange.fromSiteHelp')}</p>
      {started ? (
        <>
          {steps(started, tokenEmail)}
          <p>
            <button type="button" onClick={reset}>
              {t('exchange.siteAnother')}
            </button>
          </p>
        </>
      ) : connection ? (
        <ChooseSpace connection={connection} onStarted={setStarted} onRemoved={reset} />
      ) : (
        <>
          <UnfinishedImports onOpen={setStarted} />
          <ConnectForm
            onConnected={(made, email) => {
              setTokenEmail(email);
              setConnection(made);
            }}
          />
        </>
      )}
    </section>
  );
}
