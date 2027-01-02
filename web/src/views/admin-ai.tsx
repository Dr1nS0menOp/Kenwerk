// SPDX-License-Identifier: Apache-2.0
// AI model, in the Security group of the administration (spec 127, PLT-185 to PLT-187): the one AI
// this instance asks to write pages. A system administrator connects it, checks it, turns it on and
// removes it; a change needs a second factor, because it decides where people's text goes.
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import type { TFunction } from 'i18next';
import { useMutation, useQuery, useQueryClient, type QueryClient } from '@tanstack/react-query';
import { api, ApiError, type Group } from '../api';
import { Link } from '../router';
import { ConfirmFields, type Confirmation } from '../components/confirm-change';
import { EmptyState } from '../components/empty-state';
import { Notice } from '../components/notice';
import { SubjectPicker } from '../components/picker';
import { changesSince, differs, SaveReset } from '../components/save-reset';
import { SecretField, type SecretChange, type SecretWords } from '../components/secret-field';
import { ConfirmButton, ErrorNote, Field, Loading } from '../components/ui';

type WhoMayUse = 'everyone_but_guests' | 'chosen_groups';

/** The connection as `GET /admin/ai-connection` gives it: never the key. */
interface AIConnection {
  id: string;
  kind: 'openai_compatible';
  name: string;
  address: string;
  model: string;
  key_set: boolean;
  internal_network: boolean;
  who: WhoMayUse;
  groups: string[];
  daily_limit: number;
  at_once: number;
  enabled: boolean;
}

interface AIOverview {
  connection: AIConnection | null;
  key_locked: { setting: string; source: string } | null;
}

/** What a check found: the model that answered, or why none did. */
interface AICheck {
  works: boolean;
  model?: string;
  milliseconds: number;
  message?: string;
}

const OVERVIEW_KEY = ['ai-connection'];
const ROUTE = '/admin/ai-connection';
const NO_CONFIRMATION: Confirmation = { code: '', reason: '' };
/** The limits of the server (internal/ai/connection.go). */
const MAX_NAME = 40;
const MAX_MODEL = 200;
const MAX_DAILY = 1000;
const MAX_AT_ONCE = 20;

/** The fields of the form, as the server takes them. */
interface AIForm {
  name: string;
  address: string;
  model: string;
  key: SecretChange;
  internal_network: boolean;
  who: WhoMayUse;
  groups: string[];
  daily_limit: number;
  at_once: number;
}

const EMPTY_FORM: AIForm = {
  name: '',
  address: '',
  model: '',
  key: { action: 'keep' },
  internal_network: false,
  who: 'everyone_but_guests',
  groups: [],
  daily_limit: 50,
  at_once: 4,
};

function formOf(conn: AIConnection | null): AIForm {
  if (!conn) return EMPTY_FORM;
  return {
    name: conn.name,
    address: conn.address,
    model: conn.model,
    key: { action: 'keep' },
    internal_network: conn.internal_network,
    who: conn.who,
    groups: conn.groups,
    daily_limit: conn.daily_limit,
    at_once: conn.at_once,
  };
}

function keyWords(t: TFunction): SecretWords {
  return {
    label: t('aiModel.key'),
    isSet: t('aiModel.keySet'),
    notSet: t('aiModel.keyNotSet'),
    keep: t('aiModel.keyKeep'),
    none: t('aiModel.keyNone'),
    change: t('aiModel.keyChange'),
    remove: t('aiModel.keyRemove'),
    newValue: t('aiModel.keyNew'),
  };
}

/** After every change: the section, which it waits for, and the create menu, which names the AI. */
function refresh(client: QueryClient): Promise<void> {
  void client.invalidateQueries({ queryKey: ['me'] });
  void client.invalidateQueries({ queryKey: ['ai'] });
  return client.invalidateQueries({ queryKey: OVERVIEW_KEY });
}

/** What leaves the instance, in the section where it is decided (PLT-187). */
function LeavesNotice() {
  const { t } = useTranslation();
  return (
    <Notice kind="warning" title={t('aiModel.leavesTitle')}>
      {t('aiModel.leaves')}
    </Notice>
  );
}

/** Who may use the AI: everyone but guests, or the members of chosen groups (PLT-186). */
function WhoFields({ form, set }: { form: AIForm; set: (change: Partial<AIForm>) => void }) {
  const { t } = useTranslation();
  const groups = useQuery({
    queryKey: ['admin-groups'],
    queryFn: () => api.get<{ groups: Group[] }>('/admin/groups'),
    enabled: form.who === 'chosen_groups',
  });
  const nameOf = (id: string) => groups.data?.groups.find((group) => group.id === id)?.name ?? id;
  return (
    <>
      <Field label={t('aiModel.who')}>
        <select value={form.who} onChange={(e) => set({ who: e.target.value as WhoMayUse })}>
          <option value="everyone_but_guests">{t('aiModel.whoEveryone')}</option>
          <option value="chosen_groups">{t('aiModel.whoGroups')}</option>
        </select>
      </Field>
      {form.who === 'chosen_groups' && (
        <div role="group" aria-label={t('aiModel.groups')}>
          <SubjectPicker
            groupsOnly
            label={t('aiModel.addGroup')}
            onPick={(entry) => !form.groups.includes(entry.id) && set({ groups: [...form.groups, entry.id] })}
          />
          <ul className="plain-list">
            {form.groups.map((id) => (
              <li key={id} className="row">
                <span id={`ai-group-${id}`}>{nameOf(id)}</span>
                <button
                  type="button"
                  className="ghost"
                  aria-describedby={`ai-group-${id}`}
                  onClick={() => set({ groups: form.groups.filter((other) => other !== id) })}
                >
                  {t('common.remove')}
                </button>
              </li>
            ))}
          </ul>
        </div>
      )}
    </>
  );
}

/** How much the AI may be used. */
function LimitFields({ form, set }: { form: AIForm; set: (change: Partial<AIForm>) => void }) {
  const { t } = useTranslation();
  return (
    <>
      <Field label={t('aiModel.dailyLimit')} help={t('aiModel.dailyLimitHelp')}>
        <input
          type="number"
          min={1}
          max={MAX_DAILY}
          value={form.daily_limit}
          onChange={(e) => set({ daily_limit: Number(e.target.value) })}
        />
      </Field>
      <Field label={t('aiModel.atOnce')} help={t('aiModel.atOnceHelp')}>
        <input
          type="number"
          min={1}
          max={MAX_AT_ONCE}
          value={form.at_once}
          onChange={(e) => set({ at_once: Number(e.target.value) })}
        />
      </Field>
    </>
  );
}

/** Rows to copy from. Examples and no recommendation: a provider names its own models. */
function Examples() {
  const { t } = useTranslation();
  return (
    <div className="muted">
      <p>{t('aiModel.examples')}</p>
      <ul>
        <li>{t('aiModel.exampleClaude')}</li>
        <li>{t('aiModel.exampleOpenai')}</li>
        <li>{t('aiModel.exampleOwn')}</li>
      </ul>
    </div>
  );
}

/** Where the AI is, and the key it asks for. */
function ServerFields({
  view,
  form,
  set,
}: {
  view: AIOverview;
  form: AIForm;
  set: (change: Partial<AIForm>) => void;
}) {
  const { t } = useTranslation();
  return (
    <>
      <Field label={t('aiModel.name')} help={t('aiModel.nameHelp')}>
        <input value={form.name} maxLength={MAX_NAME} onChange={(e) => set({ name: e.target.value })} />
      </Field>
      <Field label={t('aiModel.address')} help={t('aiModel.addressHelp')}>
        <input type="url" value={form.address} onChange={(e) => set({ address: e.target.value })} />
      </Field>
      <label className="check">
        <input
          type="checkbox"
          checked={form.internal_network}
          onChange={(e) => set({ internal_network: e.target.checked })}
        />
        {t('aiModel.internalNetwork')}
      </label>
      <p className="muted">{t('aiModel.internalNetworkHelp')}</p>
      <Field label={t('aiModel.model')} help={t('aiModel.modelHelp')}>
        <input
          value={form.model}
          maxLength={MAX_MODEL}
          autoComplete="off"
          onChange={(e) => set({ model: e.target.value })}
        />
      </Field>
      <Examples />
      {view.key_locked ? (
        <Notice kind="info" title={t('connections.lockedTitle')}>
          {t('connections.locked', { setting: view.key_locked.setting, source: view.key_locked.source })}
        </Notice>
      ) : (
        <SecretField
          words={keyWords(t)}
          isSet={view.connection?.key_set ?? false}
          value={form.key}
          disabled={false}
          onChange={(key) => set({ key })}
        />
      )}
      <p className="muted">{t('aiModel.keyHelp')}</p>
      {view.connection && <p className="muted">{t('aiModel.moveNote')}</p>}
    </>
  );
}

/** The form that connects the AI or changes the connection. */
function ConnectionUnit({ view }: { view: AIOverview }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const conn = view.connection;
  const stored = formOf(conn);
  const [changes, setChanges] = useState<Partial<AIForm>>({});
  const [confirm, setConfirm] = useState<Confirmation>(NO_CONFIRMATION);
  const form: AIForm = { ...stored, ...changes };
  const set = (change: Partial<AIForm>) => setChanges((now) => ({ ...now, ...change }));
  const clear = () => {
    setChanges({});
    setConfirm(NO_CONFIRMATION);
  };
  const save = useMutation({
    mutationFn: (sent: AIForm) =>
      api.put<AIOverview>(ROUTE, { kind: 'openai_compatible', ...sent, code: confirm.code.trim() }),
    onSuccess: async (_, sent) => {
      setConfirm(NO_CONFIRMATION);
      await refresh(client);
      setChanges((now) => changesSince(now, sent));
    },
  });
  const changed = !conn || differs(stored, form);
  return (
    <section className="settings-unit">
      <h2>{conn ? t('aiModel.changeTitle') : t('aiModel.connect')}</h2>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          save.mutate(form);
        }}
      >
        <ErrorNote error={save.error} />
        {save.isSuccess && <Notice kind="info">{t('admin.saved')}</Notice>}
        <p className="muted">{t('aiModel.kind')}</p>
        <ServerFields view={view} form={form} set={set} />
        <WhoFields form={form} set={set} />
        <LimitFields form={form} set={set} />
        {changed && <ConfirmFields value={confirm} onChange={setConfirm} note={t('aiModel.confirmNote')} />}
        <SaveReset
          changed={changed}
          busy={save.isPending}
          saveLabel={conn ? undefined : t('aiModel.connect')}
          onReset={() => {
            clear();
            save.reset();
          }}
        />
      </form>
    </section>
  );
}

/** Whether people may use the AI now, and the check of the connection. */
function UseUnit({ conn }: { conn: AIConnection }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const turn = useMutation({
    mutationFn: (enabled: boolean) => api.put<AIOverview>(`${ROUTE}/switch`, { enabled }),
    onSuccess: () => refresh(client),
  });
  const check = useMutation({ mutationFn: () => api.post<AICheck>(`${ROUTE}/check`) });
  return (
    <section className="settings-unit">
      <h2>{t('aiModel.useTitle')}</h2>
      <ErrorNote error={turn.error ?? check.error} />
      <label className="check">
        <input
          type="checkbox"
          checked={conn.enabled}
          disabled={turn.isPending}
          onChange={(e) => turn.mutate(e.target.checked)}
        />
        {t('aiModel.enabled', { name: conn.name })}
      </label>
      <p className="muted">{t('aiModel.checkIntro')}</p>
      {check.data?.works && (
        <Notice kind="info">
          {t('aiModel.checkWorked', {
            model: check.data.model || conn.model,
            count: check.data.milliseconds,
          })}
        </Notice>
      )}
      {check.data && !check.data.works && <Notice kind="error">{check.data.message}</Notice>}
      <p>
        <button type="button" onClick={() => check.mutate()} disabled={check.isPending}>
          {t('aiModel.check')}
        </button>
      </p>
    </section>
  );
}

/** Remove: the key and what people accepted go with the connection. */
function RemoveUnit({ conn, onRemoved }: { conn: AIConnection; onRemoved: () => void }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [confirm, setConfirm] = useState<Confirmation>(NO_CONFIRMATION);
  const remove = useMutation({
    mutationFn: () => api.del(ROUTE, { code: confirm.code.trim() }),
    onSuccess: async () => {
      await refresh(client);
      onRemoved();
    },
  });
  return (
    <section className="settings-unit">
      <h2>{t('aiModel.remove')}</h2>
      <p className="muted">{t('aiModel.removeIntro')}</p>
      <ErrorNote error={remove.error} />
      <ConfirmFields value={confirm} onChange={setConfirm} note={t('aiModel.confirmNote')} />
      <p>
        <ConfirmButton
          label={t('aiModel.remove')}
          message={t('aiModel.removeConfirm', { name: conn.name })}
          tone="danger"
          onConfirm={() => remove.mutate()}
        />
      </p>
    </section>
  );
}

/** The AI model section. Only a system administrator reads or changes it. */
export function AIModelTab({ isSystem }: { isSystem: boolean }) {
  const { t } = useTranslation();
  const [connecting, setConnecting] = useState(false);
  // The form stays the same one while an AI is connected, so what is typed meanwhile stays too. It
  // starts anew when the connection is removed.
  const [removals, setRemovals] = useState(0);
  const q = useQuery({
    queryKey: OVERVIEW_KEY,
    queryFn: () => api.get<AIOverview>(ROUTE),
    enabled: isSystem,
  });
  if (!isSystem) return <Notice kind="info">{t('aiModel.onlySystem')}</Notice>;
  // Connect an AI in the create menu leads here also while the part is off (D95).
  if (q.error instanceof ApiError && q.error.code === 'experimental_off') {
    return (
      <Notice
        kind="info"
        title={t('aiModel.offTitle')}
        actions={<Link href="/admin/organising">{t('aiModel.offLink')}</Link>}
      >
        {t('aiModel.off')}
      </Notice>
    );
  }
  if (q.error) return <ErrorNote error={q.error} />;
  if (!q.data) return <Loading />;
  const conn = q.data.connection;
  if (!conn && !connecting) {
    return (
      <EmptyState
        title={t('aiModel.emptyTitle')}
        action={
          <button type="button" className="primary" onClick={() => setConnecting(true)}>
            {t('aiModel.connect')}
          </button>
        }
      >
        {t('aiModel.empty')}
      </EmptyState>
    );
  }
  return (
    <>
      <LeavesNotice />
      {conn && <UseUnit conn={conn} />}
      <ConnectionUnit key={removals} view={q.data} />
      {conn && <RemoveUnit conn={conn} onRemoved={() => setRemovals((n) => n + 1)} />}
    </>
  );
}
