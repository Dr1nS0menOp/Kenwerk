// SPDX-License-Identifier: Apache-2.0
import { useEffect, useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError, type Space } from '../api';
import { Frame, spaceByKeyQuery } from '../components/frame';
import { SettingsSection } from '../components/settings-section';
import { SpaceToolFrame } from './space-settings-frame';
import { entryIntroKey, spaceEntryAt } from './space-sections';
import { ErrorNote, Field, Loading, RelativeTime } from '../components/ui';
import { Notice } from '../components/notice';
import { SwitchOnDialog } from './switch-on';
import { sweeps, useScopeTest } from './scope-test';
import { AutomationScreen } from './automation/automation-screen';
import type { AutomationTab } from './automation/automation-model';
import {
  SCHEDULES,
  SWITCH_ON_ASKS,
  TRIGGERS,
  type Condition,
  type Definition,
  type Problem,
  type Rule,
  type RuleAction,
} from './rule-definition';

interface Step {
  key: string;
  action: string;
  state: string;
  note?: string;
}
interface Run {
  id: string;
  state: string;
  report: string;
  page_title: string | null;
  steps: Step[];
  created_at: string;
}

const ACTIONS = [
  'find_pages',
  'add_label',
  'remove_label',
  'set_status',
  'add_comment',
  'notify',
  'email',
  'assign_task',
  'add_watcher',
  'remove_watcher',
  'archive',
  'delete',
  'copy',
  'webhook',
  'chat',
];
const CONDITION_KINDS = ['has_label', 'has_status', 'title_contains', 'text_contains', 'older_than'];
const VALUES = [
  '{page.title}',
  '{page.url}',
  '{page.author}',
  '{page.owner}',
  '{found.title}',
  '{rule.name}',
];
const RECIPIENTS = ['owner', 'author'];
const TRIGGER_STEP = -1;
const CONDITION_STEP = -2;

/** Moves a step, for those who do not drag (WCAG 2.5.7). */
export function moveStep<T>(list: T[], from: number, to: number): T[] {
  if (to < 0 || to >= list.length) return list;
  const next = [...list];
  const [item] = next.splice(from, 1);
  if (item !== undefined) next.splice(to, 0, item);
  return next;
}

/** Space settings, Automation: the screen of spec 121 in the settings of a space. */
export function RulesView({ spaceKey, tab = 'rules' }: { spaceKey: string; tab?: AutomationTab }) {
  const { t } = useTranslation();
  const q = useQuery(spaceByKeyQuery(spaceKey));
  if (q.error) {
    return (
      <main id="main" className="plain reading">
        <ErrorNote error={q.error} />
      </main>
    );
  }
  if (!q.data) return <Loading />;
  return (
    <SpaceToolFrame space={q.data} entry="automation">
      <SettingsSection
        title={t('rules2.title')}
        intro={t(entryIntroKey('automation'))}
        doc={spaceEntryAt('automation')?.doc}
      >
        <AutomationScreen where={{ kind: 'space', space: q.data }} tab={tab} />
      </SettingsSection>
    </SpaceToolFrame>
  );
}

function StepMessage({ problems, step }: { problems: Problem[]; step: number }) {
  return (
    <>
      {problems
        .filter((p) => p.step === step)
        .map((p) => (
          <p key={p.message} className="note note-error">
            {p.message}
          </p>
        ))}
    </>
  );
}

function ValuePicker({ onPick }: { onPick: (value: string) => void }) {
  const { t } = useTranslation();
  return (
    <Field label={t('rules2.insertValue')}>
      <select
        value=""
        onChange={(e) => {
          if (e.target.value) onPick(e.target.value);
        }}
      >
        <option value="">{t('rules2.chooseValue')}</option>
        {VALUES.map((v) => (
          <option key={v} value={v}>
            {v}
          </option>
        ))}
      </select>
    </Field>
  );
}

function ActionFields({ action, onChange }: { action: RuleAction; onChange: (next: RuleAction) => void }) {
  const { t } = useTranslation();
  const set = (part: Partial<RuleAction>) => onChange({ ...action, ...part });
  const hasRecipient = ['notify', 'email', 'assign_task', 'add_watcher', 'remove_watcher'].includes(
    action.type,
  );
  const hasText = ['set_status', 'add_comment', 'notify', 'email', 'assign_task', 'chat'].includes(
    action.type,
  );
  const hasAddress = action.type === 'webhook' || action.type === 'chat';
  return (
    <>
      {action.type === 'find_pages' && (
        <Field label={t('rules2.olderDays')}>
          <input
            type="number"
            min={0}
            value={action.older_days ?? 0}
            onChange={(e) => set({ older_days: Number(e.target.value) })}
          />
        </Field>
      )}
      {(action.type === 'add_label' || action.type === 'remove_label' || action.type === 'find_pages') && (
        <Field label={t('rules2.label')}>
          <input value={action.label ?? ''} onChange={(e) => set({ label: e.target.value })} />
        </Field>
      )}
      {hasRecipient && (
        <Field label={t('rules2.to')}>
          <select value={action.to ?? ''} onChange={(e) => set({ to: e.target.value })}>
            <option value="">{t('rules2.chooseWho')}</option>
            {RECIPIENTS.map((r) => (
              <option key={r} value={r}>
                {t(`rules2.to_${r}`)}
              </option>
            ))}
          </select>
        </Field>
      )}
      {hasAddress && (
        <Field label={t('rules2.address')} help={t('rules2.addressHelp')}>
          <input type="url" value={action.address ?? ''} onChange={(e) => set({ address: e.target.value })} />
        </Field>
      )}
      {action.type === 'webhook' && (
        <Field label={t('rules2.body')}>
          <textarea value={action.body ?? ''} onChange={(e) => set({ body: e.target.value })} />
        </Field>
      )}
      {hasText && (
        <>
          <Field label={t('rules2.text')}>
            <textarea value={action.text ?? ''} onChange={(e) => set({ text: e.target.value })} />
          </Field>
          <ValuePicker onPick={(v) => set({ text: `${action.text ?? ''}${v}` })} />
        </>
      )}
    </>
  );
}

/** Where a rule of the instance acts: in every space, or in the spaces chosen (spec 033). */
export function ScopePart({
  definition,
  onChange,
}: {
  definition: Definition;
  onChange: (next: Definition) => void;
}) {
  const { t } = useTranslation();
  const spaces = useQuery({
    queryKey: ['admin-spaces'],
    queryFn: () => api.get<{ spaces: Space[] }>('/admin/spaces'),
  });
  const chosen = definition.spaces ?? [];
  const [choosing, setChoosing] = useState(chosen.length > 0);
  const set = (next: string[]) => onChange({ ...definition, spaces: next });
  const nameOf = (id: string) => spaces.data?.spaces.find((s) => s.id === id)?.name ?? id;
  const left = (spaces.data?.spaces ?? []).filter((s) => !chosen.includes(s.id));
  return (
    <section>
      <h2>{t('rules2.where')}</h2>
      <fieldset className="choice-row">
        <legend className="visually-hidden">{t('rules2.where')}</legend>
        <label className="check">
          <input
            type="radio"
            name="rule-scope"
            checked={!choosing}
            onChange={() => {
              setChoosing(false);
              set([]);
            }}
          />
          {t('rules2.everySpace')}
        </label>
        <label className="check">
          <input type="radio" name="rule-scope" checked={choosing} onChange={() => setChoosing(true)} />
          {t('rules2.chosenSpaces')}
        </label>
      </fieldset>
      {choosing && (
        <>
          <ul className="chip-list">
            {chosen.map((id) => (
              <li key={id} className="chip">
                {nameOf(id)}
                <button
                  type="button"
                  className="ghost"
                  aria-label={t('rules2.removeSpace', { name: nameOf(id) })}
                  onClick={() => set(chosen.filter((s) => s !== id))}
                >
                  {t('common.remove')}
                </button>
              </li>
            ))}
          </ul>
          <Field label={t('rules2.addSpace')}>
            <select value="" onChange={(e) => e.target.value && set([...chosen, e.target.value])}>
              <option value="">{t('rules2.pickSpace')}</option>
              {left.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
          </Field>
          {chosen.length === 0 && <p className="muted">{t('rules2.noSpaceYet')}</p>}
        </>
      )}
    </section>
  );
}

function TriggerPart({
  definition,
  problems,
  onChange,
}: {
  definition: Definition;
  problems: Problem[];
  onChange: (next: Definition) => void;
}) {
  const { t } = useTranslation();
  const trigger = definition.trigger;
  const set = (part: Partial<Definition['trigger']>) =>
    onChange({ ...definition, trigger: { ...trigger, ...part } });
  return (
    <section>
      <h2>{t('rules2.when')}</h2>
      <StepMessage problems={problems} step={TRIGGER_STEP} />
      <Field label={t('rules2.trigger')}>
        <select value={trigger.kind} onChange={(e) => set({ kind: e.target.value })}>
          {TRIGGERS.map((k) => (
            <option key={k} value={k}>
              {t(`rules2.trigger_${k.replace('.', '_')}`)}
            </option>
          ))}
        </select>
      </Field>
      {trigger.kind === 'schedule' && (
        <>
          <Field label={t('rules2.every')}>
            <select value={trigger.every ?? ''} onChange={(e) => set({ every: e.target.value })}>
              <option value="">{t('rules2.chooseEvery')}</option>
              {SCHEDULES.map((s) => (
                <option key={s} value={s}>
                  {t(`rules2.every_${s}`)}
                </option>
              ))}
            </select>
          </Field>
          <Field label={t('rules2.at')} help={t('rules2.atHelp')}>
            <input type="time" value={trigger.at ?? ''} onChange={(e) => set({ at: e.target.value })} />
          </Field>
        </>
      )}
    </section>
  );
}

function ConditionPart({
  definition,
  problems,
  onChange,
}: {
  definition: Definition;
  problems: Problem[];
  onChange: (next: Definition) => void;
}) {
  const { t } = useTranslation();
  const group = definition.conditions ?? { kind: 'all', items: [] };
  const items = group.items ?? [];
  const setGroup = (next: Condition) =>
    onChange({ ...definition, conditions: (next.items ?? []).length > 0 ? next : undefined });
  const setItem = (index: number, next: Condition) =>
    setGroup({ ...group, items: items.map((item, i) => (i === index ? next : item)) });
  return (
    <section>
      <h2>{t('rules2.if')}</h2>
      <StepMessage problems={problems} step={CONDITION_STEP} />
      <Field label={t('rules2.group')}>
        <select value={group.kind} onChange={(e) => setGroup({ ...group, kind: e.target.value })}>
          <option value="all">{t('rules2.group_all')}</option>
          <option value="any">{t('rules2.group_any')}</option>
        </select>
      </Field>
      {items.map((item, i) => (
        <fieldset key={i} className="rule-step">
          <legend>{t('rules2.conditionNumber', { number: i + 1 })}</legend>
          <Field label={t('rules2.condition')}>
            <select value={item.kind} onChange={(e) => setItem(i, { ...item, kind: e.target.value })}>
              {CONDITION_KINDS.map((k) => (
                <option key={k} value={k}>
                  {t(`rules2.condition_${k}`)}
                </option>
              ))}
            </select>
          </Field>
          {item.kind === 'older_than' ? (
            <Field label={t('rules2.days')}>
              <input
                type="number"
                min={1}
                value={item.days ?? 1}
                onChange={(e) => setItem(i, { ...item, days: Number(e.target.value) })}
              />
            </Field>
          ) : (
            <Field label={t('rules2.value')}>
              <input
                value={item.value ?? ''}
                onChange={(e) => setItem(i, { ...item, value: e.target.value })}
              />
            </Field>
          )}
          <button
            type="button"
            onClick={() => setGroup({ ...group, items: items.filter((_, k) => k !== i) })}
          >
            {t('common.remove')}
          </button>
        </fieldset>
      ))}
      <button
        type="button"
        onClick={() => setGroup({ ...group, items: [...items, { kind: 'has_label', value: '' }] })}
      >
        {t('rules2.addCondition')}
      </button>
    </section>
  );
}

function ActionPart({
  definition,
  problems,
  onChange,
}: {
  definition: Definition;
  problems: Problem[];
  onChange: (next: Definition) => void;
}) {
  const { t } = useTranslation();
  const actions = definition.actions;
  const setActions = (next: RuleAction[]) => onChange({ ...definition, actions: next });
  return (
    <section>
      <h2>{t('rules2.then')}</h2>
      {actions.map((action, i) => (
        <fieldset key={i} className="rule-step">
          <legend>{t('rules2.stepNumber', { number: i + 1 })}</legend>
          <StepMessage problems={problems} step={i} />
          <Field label={t('rules2.action')}>
            <select
              value={action.type}
              onChange={(e) => setActions(actions.map((a, k) => (k === i ? { type: e.target.value } : a)))}
            >
              {ACTIONS.map((a) => (
                <option key={a} value={a}>
                  {t(`rules2.action_${a}`)}
                </option>
              ))}
            </select>
          </Field>
          <ActionFields
            action={action}
            onChange={(next) => setActions(actions.map((a, k) => (k === i ? next : a)))}
          />
          <div className="row">
            <button type="button" disabled={i === 0} onClick={() => setActions(moveStep(actions, i, i - 1))}>
              {t('rules2.moveUp')}
            </button>
            <button
              type="button"
              disabled={i === actions.length - 1}
              onClick={() => setActions(moveStep(actions, i, i + 1))}
            >
              {t('rules2.moveDown')}
            </button>
            <button type="button" onClick={() => setActions(actions.filter((_, k) => k !== i))}>
              {t('common.remove')}
            </button>
          </div>
        </fieldset>
      ))}
      <button type="button" onClick={() => setActions([...actions, { type: 'add_label', label: '' }])}>
        {t('rules2.addStep')}
      </button>
    </section>
  );
}

/** The test of a rule that goes through every page of a scope: over the whole scope, in the background. */
function TestScope({ rule }: { rule: Rule }) {
  const { t } = useTranslation();
  const scope = useScopeTest(rule.id);
  const { tried } = scope;
  return (
    <section>
      <h2>{t('rules2.testTitle')}</h2>
      <p className="muted">{t('rules2.testScopeHelp')}</p>
      <button type="button" disabled={scope.running} onClick={scope.start}>
        {t('rules2.testScope')}
      </button>
      {scope.running && (
        <p className="muted" role="status">
          {t('switchOn.tryingScope')}
        </p>
      )}
      <ErrorNote error={scope.error} />
      {tried?.kind === 'failed' && <Notice kind="error">{tried.message || t('switchOn.scopeFailed')}</Notice>}
      {tried?.kind === 'tried' && (
        <div role="status">
          <p>{t(`rules2.outcome_${tried.result.outcome}`, { defaultValue: tried.result.outcome })}</p>
          <p>{t('switchOn.scopeLookedAt', { count: tried.lookedAt })}</p>
          <ul className="plain-list">
            {tried.result.touches.map((touch) => (
              <li key={touch.where}>
                {t('rules2.touchScope', { what: t(`rules2.action_${touch.type}`), count: touch.pages })}
              </li>
            ))}
          </ul>
          {tried.result.warnings.map((w) => (
            <p key={w} className="note">
              {t(`rules2.warning_${w}`, { count: tried.lookedAt })}
            </p>
          ))}
        </div>
      )}
    </section>
  );
}

export function TestRun({ rule }: { rule: Rule }) {
  if (sweeps(rule.definition)) return <TestScope rule={rule} />;
  return <TestOnePage rule={rule} />;
}

function TestOnePage({ rule }: { rule: Rule }) {
  const { t } = useTranslation();
  const [pageId, setPageId] = useState('');
  const run = useMutation({
    mutationFn: () =>
      api.post<{ outcome: string; steps: Step[]; warnings: string[] }>(`/rules/${rule.id}/test`, {
        page_id: pageId || null,
      }),
  });
  return (
    <section>
      <h2>{t('rules2.testTitle')}</h2>
      <Field label={t('rules2.testPage')} help={t('rules2.testHelp')}>
        <input value={pageId} onChange={(e) => setPageId(e.target.value.trim())} />
      </Field>
      <button type="button" onClick={() => run.mutate()}>
        {t('rules2.test')}
      </button>
      <ErrorNote error={run.error} />
      {run.data && (
        <div role="status">
          <p>{t(`rules2.outcome_${run.data.outcome}`)}</p>
          <ul className="plain-list">
            {run.data.steps.map((s) => (
              <li key={s.key}>
                {t(`rules2.action_${s.action}`)}: {t(`rules2.note_${s.note ?? 'none'}`)}
              </li>
            ))}
          </ul>
          {run.data.warnings.map((w) => (
            <p key={w} className="note">
              {t(`rules2.warning_${w}`)}
            </p>
          ))}
        </div>
      )}
    </section>
  );
}

export function RunLog({ rule }: { rule: Rule }) {
  const { t } = useTranslation();
  const q = useQuery({
    queryKey: ['rule-runs', rule.id],
    queryFn: () => api.get<{ runs: Run[] }>(`/rules/${rule.id}/runs`),
  });
  return (
    <section>
      <h2>{t('rules2.log')}</h2>
      <ErrorNote error={q.error} />
      {q.data?.runs.length === 0 && <p className="muted">{t('rules2.noRuns')}</p>}
      <ul className="plain-list">
        {q.data?.runs.map((r) => (
          <li key={r.id}>
            <RelativeTime value={r.created_at} />: {t(`rules2.run_${r.state}`)}
            {r.report && ` (${t(`rules2.report_${r.report}`, { defaultValue: r.report })})`}
            {r.page_title && `, ${r.page_title}`}
          </li>
        ))}
      </ul>
    </section>
  );
}

export function HookAddress({ rule }: { rule: Rule }) {
  const { t } = useTranslation();
  const make = useMutation({ mutationFn: () => api.post<{ address: string }>(`/rules/${rule.id}/hook`) });
  return (
    <section>
      <h2>{t('rules2.hookTitle')}</h2>
      <p className="muted">{t('rules2.hookHelp')}</p>
      <ErrorNote error={make.error} />
      {make.data && (
        <p>
          <code>{make.data.address}</code>
        </p>
      )}
      <button type="button" onClick={() => make.mutate()}>
        {rule.has_hook ? t('rules2.hookRenew') : t('rules2.hookMake')}
      </button>
    </section>
  );
}

function RuleForm({ rule }: { rule: Rule }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [name, setName] = useState(rule.name);
  const [enabled, setEnabled] = useState(rule.enabled);
  const [definition, setDefinition] = useState(rule.definition);
  useEffect(() => {
    setName(rule.name);
    setEnabled(rule.enabled);
    setDefinition(rule.definition);
  }, [rule]);
  // The saved rule that waits for its holder to try its dangerous steps and confirm (PLT-178).
  const [switching, setSwitching] = useState<Rule | null>(null);
  const save = useMutation({
    mutationFn: async () => {
      try {
        return await api.put<Rule>(`/rules/${rule.id}`, { name, enabled, definition });
      } catch (err) {
        // The server will not switch it on yet: the rule is saved off, and the holder is asked.
        if (enabled && err instanceof ApiError && SWITCH_ON_ASKS.includes(err.code ?? '')) {
          return api.put<Rule>(`/rules/${rule.id}`, { name, enabled: false, definition });
        }
        throw err;
      }
    },
    onSuccess: (saved) => {
      const asks = saved.dangerous_steps.length > 0 || saved.changed_by_other_at !== null;
      if (enabled && !saved.enabled && saved.problems.length === 0 && asks) {
        setSwitching(saved);
      }
    },
    onSettled: () => client.invalidateQueries({ queryKey: ['rule', rule.id] }),
  });
  return (
    <>
      {switching && (
        <SwitchOnDialog
          rule={switching}
          onClose={() => setSwitching(null)}
          onDone={() => setSwitching(null)}
        />
      )}
      <h1>{rule.name}</h1>
      {rule.paused_at && <p className="note">{t('rules2.pausedHelp')}</p>}
      {rule.problems.length > 0 && (
        <div className="note note-error" role="alert">
          <p>{t('rules2.problems', { count: rule.problems.length })}</p>
          <ul>
            {rule.problems.map((p) => (
              <li key={`${p.step}-${p.message}`}>{p.message}</li>
            ))}
          </ul>
        </div>
      )}
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          save.mutate();
        }}
      >
        <ErrorNote error={save.error} />
        <Field label={t('common.name')}>
          <input value={name} onChange={(e) => setName(e.target.value)} required />
        </Field>
        {!rule.space_id && <ScopePart definition={definition} onChange={setDefinition} />}
        <TriggerPart definition={definition} problems={rule.problems} onChange={setDefinition} />
        <ConditionPart definition={definition} problems={rule.problems} onChange={setDefinition} />
        <ActionPart definition={definition} problems={rule.problems} onChange={setDefinition} />
        <label className="check">
          <input type="checkbox" checked={enabled} onChange={(e) => setEnabled(e.target.checked)} />
          {t('rules2.enabled')}
        </label>
        <button type="submit" className="primary" disabled={save.isPending}>
          {t('common.save')}
        </button>
      </form>
      {rule.definition.trigger.kind === 'incoming' && <HookAddress rule={rule} />}
      <TestRun rule={rule} />
      <RunLog rule={rule} />
    </>
  );
}

function SpaceFrame({ spaceId, children }: { spaceId: string; children: React.ReactNode }) {
  const q = useQuery({
    queryKey: ['space-id', spaceId],
    queryFn: () => api.get<Space>(`/spaces/${spaceId}`),
  });
  if (!q.data) return <Loading />;
  return <Frame space={q.data}>{children}</Frame>;
}

/** One rule: When, If, Then, a test run and the log. */
export function RuleView({ ruleId }: { ruleId: string }) {
  const q = useQuery({ queryKey: ['rule', ruleId], queryFn: () => api.get<Rule>(`/rules/${ruleId}`) });
  if (q.error) {
    return (
      <main id="main" className="plain reading">
        <ErrorNote error={q.error} />
      </main>
    );
  }
  if (!q.data) return <Loading />;
  if (q.data.space_id) {
    return (
      <SpaceFrame spaceId={q.data.space_id}>
        <RuleForm rule={q.data} />
      </SpaceFrame>
    );
  }
  return (
    <main id="main" className="plain reading">
      <RuleForm rule={q.data} />
    </main>
  );
}
