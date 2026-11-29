// SPDX-License-Identifier: Apache-2.0
// Administration, Security, Assistants: the instance's switch for assistants (spec 096, D10), which
// apps may connect through OAuth, the apps an administrator added, and every connection on the
// instance (spec 096, MC4b).
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../api';
import { useDates } from '../dates';
import { TableBox, TableEmpty } from '../components/table-box';
import { ConfirmButton, Dialog, ErrorNote, Field, Loading } from '../components/ui';
import { GrantHead, GrantRow, type Grant } from './connected-apps';

type AssistantsMode = 'on' | 'read_only' | 'off';
type AssistantClients = 'any' | 'registered';

interface AssistantsSettings {
  mode: AssistantsMode;
  clients?: AssistantClients;
  blocked_domains?: string[];
  administration?: boolean;
}

interface AssistantClient {
  id: string;
  client_id: string;
  kind: 'registered' | 'metadata';
  name: string;
  redirect_uris: string[];
  trusted_admin: boolean;
  created_at: string;
}

const MODES: { mode: AssistantsMode; label: string; help: string }[] = [
  { mode: 'on', label: 'assistantsAdmin.on', help: 'assistantsAdmin.onHelp' },
  { mode: 'read_only', label: 'assistantsAdmin.readOnly', help: 'assistantsAdmin.readOnlyHelp' },
  { mode: 'off', label: 'assistantsAdmin.off', help: 'assistantsAdmin.offHelp' },
];

const CLIENTS: { value: AssistantClients; label: string; help: string }[] = [
  { value: 'any', label: 'assistantsAdmin.clientsAny', help: 'assistantsAdmin.clientsAnyHelp' },
  {
    value: 'registered',
    label: 'assistantsAdmin.clientsRegistered',
    help: 'assistantsAdmin.clientsRegisteredHelp',
  },
];

const SECTION = '/admin/settings/assistants';
const CLIENT_COLUMNS = 4;
const GRANT_COLUMNS = 7;

/** The lines of a text field, trimmed, without the empty ones. */
const linesOf = (text: string) =>
  text
    .split('\n')
    .map((line) => line.trim())
    .filter(Boolean);

function Settings({ settings }: { settings: AssistantsSettings }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [domains, setDomains] = useState((settings.blocked_domains ?? []).join('\n'));
  const save = useMutation({
    mutationFn: (next: AssistantsSettings) => api.put<AssistantsSettings>(SECTION, next),
    onSuccess: () => client.invalidateQueries({ queryKey: ['settings', 'assistants'] }),
  });
  const current: AssistantsSettings = {
    mode: settings.mode,
    clients: settings.clients ?? 'any',
    blocked_domains: settings.blocked_domains ?? [],
    administration: settings.administration ?? false,
  };
  return (
    <>
      <fieldset>
        <legend>{t('assistantsAdmin.mode')}</legend>
        {MODES.map(({ mode, label, help }) => (
          <label key={mode} className="check">
            <input
              type="radio"
              name="assistants-mode"
              checked={current.mode === mode}
              disabled={save.isPending}
              onChange={() => save.mutate({ ...current, mode })}
            />
            <span>
              {t(label)}
              <span className="muted"> {t(help)}</span>
            </span>
          </label>
        ))}
      </fieldset>
      <AdministrationSwitch current={current} />
      <fieldset>
        <legend>{t('assistantsAdmin.clients')}</legend>
        {CLIENTS.map(({ value, label, help }) => (
          <label key={value} className="check">
            <input
              type="radio"
              name="assistants-clients"
              checked={current.clients === value}
              disabled={save.isPending}
              onChange={() => save.mutate({ ...current, clients: value })}
            />
            <span>
              {t(label)}
              <span className="muted"> {t(help)}</span>
            </span>
          </label>
        ))}
      </fieldset>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          save.mutate({ ...current, blocked_domains: linesOf(domains) });
        }}
      >
        <Field label={t('assistantsAdmin.blocked')} help={t('assistantsAdmin.blockedHelp')}>
          <textarea value={domains} rows={3} onChange={(e) => setDomains(e.target.value)} />
        </Field>
        <button type="submit" disabled={save.isPending}>
          {t('common.save')}
        </button>
      </form>
      <ErrorNote error={save.error} />
      <p className="muted">
        {t('assistantsAdmin.address')} <code>{window.location.origin + '/mcp'}</code>
      </p>
    </>
  );
}

/**
 * Administration through assistants (spec 096, D10): off by default. Allowing it lets more
 * through, so it is a confirmed change of a system administrator with a second factor; each
 * change an assistant asks for still waits for its person's approval.
 */
function AdministrationSwitch({ current }: { current: AssistantsSettings }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [asking, setAsking] = useState(false);
  const stop = useMutation({
    mutationFn: () => api.put<AssistantsSettings>(SECTION, { ...current, administration: false }),
    onSuccess: () => client.invalidateQueries({ queryKey: ['settings', 'assistants'] }),
  });
  return (
    <fieldset>
      <legend>{t('assistantsAdmin.administration')}</legend>
      <p className="muted">{t('assistantsAdmin.administrationHelp')}</p>
      <p>
        {t(current.administration ? 'assistantsAdmin.administrationOn' : 'assistantsAdmin.administrationOff')}
      </p>
      <ErrorNote error={stop.error} />
      {current.administration ? (
        <button type="button" disabled={stop.isPending} onClick={() => stop.mutate()}>
          {t('assistantsAdmin.administrationStop')}
        </button>
      ) : (
        <button type="button" onClick={() => setAsking(true)}>
          {t('assistantsAdmin.administrationAllow')}
        </button>
      )}
      {asking && <AllowAdministration current={current} onClose={() => setAsking(false)} />}
    </fieldset>
  );
}

function AllowAdministration({ current, onClose }: { current: AssistantsSettings; onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [code, setCode] = useState('');
  const allow = useMutation({
    mutationFn: () =>
      api.put<AssistantsSettings>(`${SECTION}/confirmed`, {
        settings: { ...current, administration: true },
        code: code.trim(),
      }),
    onSuccess: async () => {
      onClose();
      await client.invalidateQueries({ queryKey: ['settings', 'assistants'] });
    },
  });
  return (
    <Dialog title={t('assistantsAdmin.administrationAllow')} onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          allow.mutate();
        }}
      >
        <p>{t('assistantsAdmin.administrationAllowText')}</p>
        <ErrorNote error={allow.error} />
        <Field label={t('rules.confirmCode')} help={t('rules.confirmCodeHelp')}>
          <input
            value={code}
            onChange={(e) => setCode(e.target.value)}
            autoComplete="one-time-code"
            inputMode="text"
            autoFocus
          />
        </Field>
        <div className="dialog-actions">
          <button type="submit" className="primary" disabled={allow.isPending}>
            {t('assistantsAdmin.administrationAllowButton')}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

function AddApp({ onClose }: { onClose: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [name, setName] = useState('');
  const [redirects, setRedirects] = useState('');
  const [trusted, setTrusted] = useState(false);
  const add = useMutation({
    mutationFn: () =>
      api.post<AssistantClient>('/admin/assistants/clients', {
        name,
        redirect_uris: linesOf(redirects),
        trusted_admin: trusted,
      }),
    onSuccess: async () => {
      await client.invalidateQueries({ queryKey: ['assistant-clients'] });
      onClose();
    },
  });
  return (
    <Dialog title={t('assistantsAdmin.addApp')} onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          add.mutate();
        }}
      >
        <ErrorNote error={add.error} />
        <Field label={t('common.name')}>
          <input value={name} onChange={(e) => setName(e.target.value)} required />
        </Field>
        <Field label={t('assistantsAdmin.redirects')} help={t('assistantsAdmin.redirectsHelp')}>
          <textarea value={redirects} rows={3} onChange={(e) => setRedirects(e.target.value)} required />
        </Field>
        <label className="check">
          <input type="checkbox" checked={trusted} onChange={(e) => setTrusted(e.target.checked)} />
          {t('assistantsAdmin.trusted')}
        </label>
        <p className="muted">{t('assistantsAdmin.trustedHelp')}</p>
        <div className="dialog-actions">
          <button type="submit" className="primary" disabled={add.isPending}>
            {t('assistantsAdmin.addApp')}
          </button>
          <button type="button" onClick={onClose}>
            {t('common.cancel')}
          </button>
        </div>
      </form>
    </Dialog>
  );
}

function Apps() {
  const { t } = useTranslation();
  const dates = useDates();
  const client = useQueryClient();
  const [adding, setAdding] = useState(false);
  const q = useQuery({
    queryKey: ['assistant-clients'],
    queryFn: () => api.get<{ clients: AssistantClient[] }>('/admin/assistants/clients'),
  });
  const remove = useMutation({
    mutationFn: (id: string) => api.del(`/admin/assistants/clients/${id}`),
    onSettled: async () => {
      await client.invalidateQueries({ queryKey: ['assistant-clients'] });
      await client.invalidateQueries({ queryKey: ['assistant-grants'] });
    },
  });
  const apps = q.data?.clients ?? [];
  return (
    <section>
      <div className="part-head">
        <h2>{t('assistantsAdmin.apps')}</h2>
        <button type="button" onClick={() => setAdding(true)}>
          {t('assistantsAdmin.addApp')}
        </button>
      </div>
      <p className="muted">{t('assistantsAdmin.appsHelp')}</p>
      <ErrorNote error={q.error ?? remove.error} />
      <TableBox>
        <table>
          <thead>
            <tr>
              <th>{t('common.name')}</th>
              <th>{t('assistantsAdmin.clientId')}</th>
              <th>{t('assistantsAdmin.added')}</th>
              <th>
                <span className="visually-hidden">{t('common.actions')}</span>
              </th>
            </tr>
          </thead>
          <tbody>
            {q.data && apps.length === 0 && (
              <TableEmpty columns={CLIENT_COLUMNS}>{t('assistantsAdmin.appsNone')}</TableEmpty>
            )}
            {apps.map((app) => (
              <tr key={app.id}>
                <td>
                  <span className="two-lines">
                    <span>
                      {app.name}
                      {app.trusted_admin && (
                        <span className="lozenge">{t('assistantsAdmin.trustedMark')}</span>
                      )}
                    </span>
                    <span className="muted">
                      {app.kind === 'metadata'
                        ? t('assistantsAdmin.published')
                        : app.redirect_uris.join(', ')}
                    </span>
                  </span>
                </td>
                <td>
                  <code>{app.client_id}</code>
                </td>
                <td>{dates.day(app.created_at)}</td>
                <td>
                  <ConfirmButton
                    label={t('common.remove')}
                    message={t('assistantsAdmin.removeConfirm', { name: app.name })}
                    className="ghost"
                    onConfirm={() => remove.mutate(app.id)}
                  />
                </td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableBox>
      {adding && <AddApp onClose={() => setAdding(false)} />}
    </section>
  );
}

function Connections() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const q = useQuery({
    queryKey: ['assistant-grants'],
    queryFn: () => api.get<{ grants: Grant[] }>('/admin/assistants/grants'),
  });
  const end = useMutation({
    mutationFn: (id: string) => api.del(`/admin/assistants/grants/${id}`),
    onSettled: () => client.invalidateQueries({ queryKey: ['assistant-grants'] }),
  });
  const grants = q.data?.grants ?? [];
  return (
    <section>
      <h2>{t('assistantsAdmin.connections')}</h2>
      <ErrorNote error={q.error ?? end.error} />
      <TableBox>
        <table>
          <GrantHead withPerson />
          <tbody>
            {q.data && grants.length === 0 && (
              <TableEmpty columns={GRANT_COLUMNS}>{t('assistantsAdmin.connectionsNone')}</TableEmpty>
            )}
            {grants.map((g) => (
              <GrantRow key={g.id} grant={g} withPerson onEnd={() => end.mutate(g.id)} />
            ))}
          </tbody>
        </table>
      </TableBox>
    </section>
  );
}

export function AssistantsTab() {
  const q = useQuery({
    queryKey: ['settings', 'assistants'],
    queryFn: () => api.get<AssistantsSettings>(SECTION),
  });
  if (q.error) return <ErrorNote error={q.error} />;
  if (!q.data) return <Loading />;
  return (
    <>
      <Settings settings={q.data} />
      <Apps />
      <Connections />
    </>
  );
}
