// SPDX-License-Identifier: Apache-2.0
// The typed settings of the console, one form per section (spec 013, F11), and who
// holds which global permission.
import { useState, type FormEvent, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, type Category, type Me } from '../api';
import { ConfirmFields, needsConfirmation, type Confirmation } from '../components/confirm-change';
import { ErrorNote, Field, fieldHelpId, Loading } from '../components/ui';
import { Notice } from '../components/notice';
import { differs, SaveReset } from '../components/save-reset';
import { useDates } from '../dates';
import { permissionLabel } from '../permission-words';
import { RolesTab } from './roles';
import { TableBox } from '../components/table-box';
import { IdentityProviderPart } from './admin-connections';

const FEATURES = [
  'comments',
  'reactions',
  'blogs',
  'invitations',
  'personal_spaces',
  'self_signup',
  'analytics',
  'automation',
  'tokens',
  'presence',
] as const;
const SECOND_FACTOR_RULES = ['administrators_after_grace', 'none', 'administrators', 'members'];

interface General {
  default_language: string;
  default_time_zone: string;
  help_url: string;
  embed_hosts: string[];
  /** The working week for due dates of document control, as ISO days; empty is Monday to Friday. */
  working_days?: number[];
  /** Where a finder reports a weakness, published in security.txt; empty publishes nothing (spec 113). */
  security_contact?: string;
}

const WEEK_DAYS = [1, 2, 3, 4, 5, 6, 7] as const;
const DEFAULT_WORKING_DAYS = [1, 2, 3, 4, 5];

type Features = Record<(typeof FEATURES)[number], boolean>;

interface Access {
  second_factor: string;
  idle_minutes: number;
  signup_domains: string[];
  guest_invites: boolean;
}

interface Retention {
  audit_days: number;
  longer_because: string;
  /** A shorter time a system administrator confirmed, which holds from its time on (spec 076). */
  lowering?: { audit_days: number; because: string; from: string } | null;
}

/** Loads a section, and hands the form to the screen once it is there. A change that lets more
 * through than before asks a system administrator for a second factor, and goes to the route
 * that checks it (spec 076). */
export function SectionForm<T extends object>({
  section,
  title,
  intro,
  canConfirm = false,
  confirmNote = '',
  withReason = false,
  children,
}: {
  section: string;
  title: string;
  /** A line under the heading that says what the part is for. */
  intro?: string;
  /** Whether this person is a system administrator, who may confirm such a change. */
  canConfirm?: boolean;
  confirmNote?: string;
  withReason?: boolean;
  children: (form: T, set: (change: Partial<T>) => void) => ReactNode;
}) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const key = ['section', section];
  const q = useQuery({ queryKey: key, queryFn: () => api.get<T>(`/admin/settings/${section}`) });
  const [changes, setChanges] = useState<Partial<T>>({});
  const [confirm, setConfirm] = useState<Confirmation | null>(null);
  const save = useMutation({
    mutationFn: (form: T) =>
      confirm
        ? api.put<T>(`/admin/settings/${section}/confirmed`, {
            settings: form,
            code: confirm.code.trim(),
            reason: confirm.reason,
          })
        : api.put<T>(`/admin/settings/${section}`, form),
    onSuccess: async () => {
      setChanges({});
      setConfirm(null);
      await client.invalidateQueries({ queryKey: key });
      await client.invalidateQueries({ queryKey: ['appearance'] });
    },
    onError: (error) => {
      if (canConfirm && needsConfirmation(error)) setConfirm((c) => c ?? { code: '', reason: '' });
    },
  });
  if (q.error) return <ErrorNote error={q.error} />;
  if (!q.data) return <Loading />;
  const form: T = { ...q.data, ...changes };
  // Resetting takes the confirmation away too: it belonged to the change that is gone.
  const reset = () => {
    setChanges({});
    setConfirm(null);
    save.reset();
  };
  return (
    <section className="settings-unit">
      <h2>{title}</h2>
      {intro && <p className="muted">{intro}</p>}
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          save.mutate(form);
        }}
      >
        <ErrorNote error={save.error} />
        {save.isSuccess && <Notice kind="info">{t('admin.saved')}</Notice>}
        {children(form, (change) => setChanges({ ...changes, ...change }))}
        {confirm && (
          <ConfirmFields value={confirm} onChange={setConfirm} note={confirmNote} withReason={withReason} />
        )}
        <SaveReset
          changed={differs(q.data, form)}
          busy={save.isPending}
          saveLabel={confirm ? t('rules.confirmButton') : undefined}
          onReset={reset}
        />
      </form>
    </section>
  );
}

function Switch({
  label,
  value,
  onChange,
}: {
  label: string;
  value: boolean;
  onChange: (next: boolean) => void;
}) {
  return (
    <label className="check">
      <input type="checkbox" checked={value} onChange={(e) => onChange(e.target.checked)} />
      {label}
    </label>
  );
}

function GeneralForm() {
  const { t } = useTranslation();
  return (
    <SectionForm<General> section="general" title={t('rules.languageTimeHelp')}>
      {(form, set) => (
        <>
          <Field label={t('rules.defaultLanguage')}>
            <select value={form.default_language} onChange={(e) => set({ default_language: e.target.value })}>
              <option value="en">{t('preferences.language_en')}</option>
            </select>
          </Field>
          <Field label={t('rules.defaultTimeZone')}>
            <select
              value={form.default_time_zone}
              onChange={(e) => set({ default_time_zone: e.target.value })}
            >
              {['UTC', ...Intl.supportedValuesOf('timeZone')].map((zone) => (
                <option key={zone} value={zone}>
                  {zone}
                </option>
              ))}
            </select>
          </Field>
          <fieldset className="choices">
            <legend>{t('rules.workingDays')}</legend>
            <p className="muted">{t('rules.workingDaysHelp')}</p>
            {WEEK_DAYS.map((day) => {
              const week = form.working_days?.length ? form.working_days : DEFAULT_WORKING_DAYS;
              return (
                <Switch
                  key={day}
                  label={t(`rules.weekDay_${day}`)}
                  value={week.includes(day)}
                  onChange={(on) =>
                    set({
                      working_days: on ? [...week, day].sort((a, b) => a - b) : week.filter((d) => d !== day),
                    })
                  }
                />
              );
            })}
          </fieldset>
          <Field label={t('rules.helpUrl')}>
            <input type="url" value={form.help_url} onChange={(e) => set({ help_url: e.target.value })} />
          </Field>
          <Field
            label={t('rules.securityContact')}
            help={t('rules.securityContactHelp')}
            id="security-contact"
          >
            <input
              id="security-contact"
              type="text"
              inputMode="url"
              aria-describedby={fieldHelpId('security-contact')}
              value={form.security_contact ?? ''}
              onChange={(e) => set({ security_contact: e.target.value.trim() })}
            />
          </Field>
        </>
      )}
    </SectionForm>
  );
}

/**
 * The outside addresses that link cards and embeds may show (ADM-024). They are part of the
 * general settings, and sit with the outgoing calls because both say what may leave (D20).
 */
export function EmbedHostsForm() {
  const { t } = useTranslation();
  return (
    <SectionForm<General> section="general" title={t('rules.embedHosts')} intro={t('rules.embedHostsHelp')}>
      {(form, set) => (
        <Field label={t('rules.embedHostsField')}>
          <textarea
            rows={3}
            value={form.embed_hosts.join('\n')}
            onChange={(e) => set({ embed_hosts: e.target.value.split('\n').filter(Boolean) })}
          />
        </Field>
      )}
    </SectionForm>
  );
}

function FeaturesForm() {
  const { t } = useTranslation();
  return (
    <SectionForm<Features> section="features" title={t('rules.features')}>
      {(form, set) => (
        <>
          <p className="muted">{t('rules.featuresHelp')}</p>
          {FEATURES.map((feature) => (
            <Switch
              key={feature}
              label={t(`rules.feature_${feature}`)}
              value={form[feature]}
              onChange={(on) => set({ [feature]: on })}
            />
          ))}
        </>
      )}
    </SectionForm>
  );
}

function AccessForm({ canConfirm }: { canConfirm: boolean }) {
  const { t } = useTranslation();
  return (
    <SectionForm<Access>
      section="access"
      title={t('rules.access')}
      canConfirm={canConfirm}
      confirmNote={t('rules.confirmAccess')}
    >
      {(form, set) => (
        <>
          <Field label={t('rules.secondFactor')} help={t('rules.secondFactorHelp')}>
            <select value={form.second_factor} onChange={(e) => set({ second_factor: e.target.value })}>
              {SECOND_FACTOR_RULES.map((rule) => (
                <option key={rule} value={rule}>
                  {t(`rules.secondFactor_${rule}`)}
                </option>
              ))}
            </select>
          </Field>
          <Field label={t('rules.idleMinutes')} help={t('rules.idleMinutesHelp')}>
            <input
              type="number"
              min={0}
              value={form.idle_minutes}
              onChange={(e) => set({ idle_minutes: Number(e.target.value) })}
            />
          </Field>
          <Field label={t('rules.signupDomains')} help={t('rules.signupDomainsHelp')}>
            <textarea
              rows={2}
              value={form.signup_domains.join('\n')}
              onChange={(e) => set({ signup_domains: e.target.value.split('\n').filter(Boolean) })}
            />
          </Field>
          <Switch
            label={t('rules.guestInvites')}
            value={form.guest_invites}
            onChange={(guest_invites) => set({ guest_invites })}
          />
        </>
      )}
    </SectionForm>
  );
}

/** A shorter audit retention that waits for its time, and the way to take it back. */
function RetentionLowering({ lowering }: { lowering: NonNullable<Retention['lowering']> }) {
  const { t } = useTranslation();
  const dates = useDates();
  const client = useQueryClient();
  const takeBack = useMutation({
    mutationFn: () => api.del('/admin/settings/retention/lowering'),
    onSuccess: () => client.invalidateQueries({ queryKey: ['section', 'retention'] }),
  });
  return (
    <Notice
      kind="warning"
      title={t('rules.retentionLoweringTitle')}
      actions={
        <button type="button" onClick={() => takeBack.mutate()} disabled={takeBack.isPending}>
          {t('rules.retentionLoweringCancel')}
        </button>
      }
    >
      {t('rules.retentionLowering', {
        days: lowering.audit_days,
        when: dates.moment(lowering.from),
        because: lowering.because,
      })}
      <ErrorNote error={takeBack.error} />
    </Notice>
  );
}

function RetentionForm({ canConfirm }: { canConfirm: boolean }) {
  const { t } = useTranslation();
  return (
    <SectionForm<Retention>
      section="retention"
      title={t('rules.retention')}
      canConfirm={canConfirm}
      confirmNote={t('rules.confirmRetention')}
      withReason
    >
      {(form, set) => (
        <>
          {form.lowering && <RetentionLowering lowering={form.lowering} />}
          <Field label={t('rules.auditDays')} help={t('rules.auditDaysHelp')}>
            <input
              type="number"
              min={0}
              value={form.audit_days}
              onChange={(e) => set({ audit_days: Number(e.target.value) })}
            />
          </Field>
          <Field label={t('rules.longerBecause')} help={t('rules.longerBecauseHelp')}>
            <input value={form.longer_because} onChange={(e) => set({ longer_because: e.target.value })} />
          </Field>
        </>
      )}
    </SectionForm>
  );
}

const isSystemAdministrator = (me: Me) => me.global_permissions.includes('system_administrator');

export function RulesTab({ me }: { me: Me }) {
  return (
    <>
      <GeneralForm />
      <FeaturesForm />
      <RetentionForm canConfirm={isSystemAdministrator(me)} />
    </>
  );
}

/** How people log in: the identity provider is set in the environment, because it holds secrets. */
function LoginMethods() {
  const { t } = useTranslation();
  const system = useQuery({
    queryKey: ['system'],
    queryFn: () => api.get<{ oidc_configured: boolean }>('/admin/system'),
  });
  return (
    <section className="settings-unit">
      <h2>{t('admin.authTitle')}</h2>
      <p className="muted">{t('admin.authHelp')}</p>
      <ErrorNote error={system.error} />
      {system.data && <p>{system.data.oidc_configured ? t('admin.oidcOn') : t('admin.oidcOff')}</p>}
    </section>
  );
}

/**
 * Login and second factor (ADM-072): the access rules with their guard, the login methods, and
 * the identity provider (spec 101).
 */
export function LoginTab({ me }: { me: Me }) {
  return (
    <>
      <AccessForm canConfirm={isSystemAdministrator(me)} />
      <LoginMethods />
      <IdentityProviderPart isSystem={isSystemAdministrator(me)} />
    </>
  );
}

interface GlobalHolder {
  permission: string;
  type: string;
  name: string;
}

/** Instance permissions (ADM-073): who holds a permission over the whole instance, read only. */
export function InstancePermissionsTab() {
  const { t } = useTranslation();
  const q = useQuery({
    queryKey: ['global-holders'],
    queryFn: () => api.get<{ holders: GlobalHolder[] }>('/admin/global-permissions'),
  });
  return (
    <section className="settings-unit">
      <h2>{t('admin.holders')}</h2>
      <ErrorNote error={q.error} />
      <TableBox>
        <table>
          <thead>
            <tr>
              <th>{t('roles.permission')}</th>
              <th>{t('common.name')}</th>
              <th>{t('common.type')}</th>
            </tr>
          </thead>
          <tbody>
            {q.data?.holders.map((h) => (
              <tr key={h.permission + h.type + h.name}>
                <td>{permissionLabel(t, 'instance', h.permission)}</td>
                <td>{h.name}</td>
                <td>{t(`roles.subject_${h.type}`)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </TableBox>
    </section>
  );
}

/** The categories that group spaces in the directory; they sit with Organising (D19). */
export function Categories() {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [name, setName] = useState('');
  const q = useQuery({
    queryKey: ['categories'],
    queryFn: () => api.get<{ categories: Category[] }>('/categories'),
  });
  const refresh = () => client.invalidateQueries({ queryKey: ['categories'] });
  const add = useMutation({
    mutationFn: () => api.post('/admin/categories', { name }),
    onSuccess: async () => {
      setName('');
      await refresh();
    },
  });
  const remove = useMutation({
    mutationFn: (id: string) => api.del(`/admin/categories/${id}`),
    onSettled: refresh,
  });
  return (
    <section className="settings-unit">
      <h2>{t('admin.categories')}</h2>
      <ErrorNote error={q.error ?? add.error ?? remove.error} />
      <ul className="plain-list">
        {q.data?.categories.map((c) => (
          <li key={c.id} className="row">
            <span className="grow">{c.name}</span>
            <button type="button" className="ghost" onClick={() => remove.mutate(c.id)}>
              {t('common.remove')}
            </button>
          </li>
        ))}
      </ul>
      <form
        className="row"
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          add.mutate();
        }}
      >
        <input
          value={name}
          aria-label={t('admin.categoryName')}
          placeholder={t('admin.categoryName')}
          onChange={(e) => setName(e.target.value)}
          required
        />
        <button type="submit">{t('common.add')}</button>
      </form>
    </section>
  );
}

/** The roles of the instance and its spaces, in words (spec 036). */
export function PermissionsTab() {
  return <RolesTab />;
}
