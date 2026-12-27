// SPDX-License-Identifier: Apache-2.0
// The screen of one rule as a chain of cards (spec 091, PLT-129 to PLT-152): a header strip, a
// canvas with the steps, and a panel. It saves through the routes every client uses, and what a
// rule still needs comes only from the server's check (D5).
import { useEffect, useRef, useState, type ReactNode } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError, type Space } from '../../api';
import { useKnownCapabilities } from '../../capabilities';
import { ExperimentalOff } from '../../components/experimental-off';
import { spaceByKeyQuery } from '../../components/frame';
import { IconArrowBack, IconAutomation } from '../../components/icons';
import { Menu, MenuItem, MenuSeparator } from '../../components/menu';
import { Notice } from '../../components/notice';
import { useDelayed } from '../../components/quick-search';
import { SplitButton } from '../../components/split-button';
import { Tabs } from '../../components/tabs';
import { useToast } from '../../components/toast';
import { ConfirmDialog, Dialog, ErrorNote, Loading } from '../../components/ui';
import { guardLeaving, navigate, useLocation } from '../../router';
import { AdminFrame } from '../admin-lazy';
import { ruleTemplatesQuery } from '../automation/rule-templates';
import {
  SWITCH_ON_ASKS,
  ruleCheckPath,
  ruleListPath,
  type Checked,
  type Definition,
  type Rule,
} from '../rule-definition';
import { RuleView, TestRun } from '../rules';
import { SpaceToolFrame } from '../space-settings-frame';
import { SwitchOnDialog } from '../switch-on';
import { Canvas, focusCard } from './chain';
import {
  canonical,
  emptyChain,
  isPlaceholder,
  placeDangerous,
  placeholderCount,
  placeProblems,
  toChain,
  toDefinition,
  type Chain,
} from './chain-model';
import { Panel } from './panel';
import { RULE_TABS, ruleTabAddress, staysOnRule, type RuleTab } from './rule-tabs';
import { RuleRunsTab } from './rule-runs-tab';
import { NEW_RULE_DETAILS, detailsBody, detailsOf, sameDetails, type RuleDetails } from './rule-details';
import { RuleSettingsTab } from './rule-settings-tab';
import { TakeOverDialog } from './take-over-dialog';
import { HistoryButtons, useHistoryKeys, useHistorySteps } from './history-steps';
import { useDraft } from './use-draft';
import { useStepActions } from './use-step-actions';

/** How long the screen waits after the last change before it asks the server to check (point 27). */
const CHECK_PAUSE_MS = 400;

/** The element that shows the content of the chosen tab of a saved rule. */
const TAB_PANEL_ID = 'rule-tab-panel';

/** Where a rule is kept: its space, or the instance. */
interface Place {
  spaceId: string | null;
  /** The address of the list of rules, where Back leads. */
  listAddress: string;
}

/** A rule, as the form or as cards, whichever the installation has on (D1). */
export function RuleScreen({ ruleId, tab }: { ruleId: string; tab: RuleTab }) {
  const capabilities = useKnownCapabilities();
  if (!capabilities) return <Loading />;
  // The tabs belong to the cards (PLT-169): the form has one screen, whatever the address says.
  if (!capabilities.rule_cards) return <RuleView ruleId={ruleId} />;
  return <SavedRuleChain ruleId={ruleId} tab={tab} />;
}

function SavedRuleChain({ ruleId, tab }: { ruleId: string; tab: RuleTab }) {
  const { t } = useTranslation();
  const q = useQuery({ queryKey: ['rule', ruleId], queryFn: () => api.get<Rule>(`/rules/${ruleId}`) });
  // Someone who may not manage a rule learns nothing of it, not even that it exists.
  const refused = q.error instanceof ApiError && (q.error.status === 403 || q.error.status === 404);
  if (q.error) {
    return (
      <main id="main" className="plain reading">
        {refused ? <p role="alert">{t('app.notFound')}</p> : <ErrorNote error={q.error} />}
      </main>
    );
  }
  if (!q.data) return <Loading />;
  const rule = q.data;
  return (
    <RuleFrame spaceId={rule.space_id}>
      {(place) => (
        <RuleEditor
          key={rule.id}
          place={place}
          saved={rule}
          tab={tab}
          start={toChain(rule.definition)}
          startName={rule.name}
        />
      )}
    </RuleFrame>
  );
}

/** A new rule of a space (by key) or of the instance: a draft in the browser until saved (D8). */
export function NewRuleChainView({
  spaceKey,
  template,
}: {
  spaceKey: string | null;
  template: string | null;
}) {
  const { t } = useTranslation();
  const capabilities = useKnownCapabilities();
  const space = useQuery({ ...spaceByKeyQuery(spaceKey ?? ''), enabled: spaceKey !== null });
  // The templates are the server's catalogue (PLT-190): the editor starts from the one the link names.
  const catalogue = useQuery({
    ...ruleTemplatesQuery(spaceKey === null ? 'instance' : 'space'),
    enabled: template !== null && !!capabilities?.rule_cards,
  });
  if (!capabilities || (spaceKey !== null && !space.data && !space.error)) return <Loading />;
  if (!capabilities.rule_cards) return <ExperimentalOff />;
  if (space.error || catalogue.error) {
    return (
      <main id="main" className="plain reading">
        <ErrorNote error={space.error ?? catalogue.error} />
      </main>
    );
  }
  if (template !== null && !catalogue.data) return <Loading />;
  const chosen = catalogue.data?.templates.find((tpl) => tpl.key === template);
  const start = chosen ? toChain(chosen.definition) : emptyChain();
  const startName = chosen ? t(`rules2.template_${chosen.key}`) : t('rules2.newName');
  // A template says in a line what it does and what is left for the person to choose (PLT-088).
  const startDescription = chosen ? t(`rules2.templateHelp_${chosen.key}`) : '';
  return (
    <RuleFrame spaceId={space.data?.id ?? null} space={space.data}>
      {(place) => (
        <RuleEditor
          place={place}
          saved={null}
          start={start}
          startName={startName}
          startDescription={startDescription}
          templateKey={chosen?.key ?? ''}
          dangerousTemplate={chosen?.dangerous ?? false}
        />
      )}
    </RuleFrame>
  );
}

/** The Settings frame of the rule's space, or of the administration (E2), at full width. */
function RuleFrame({
  spaceId,
  space,
  children,
}: {
  spaceId: string | null;
  space?: Space;
  children: (place: Place) => ReactNode;
}) {
  const q = useQuery({
    queryKey: ['space-id', spaceId],
    queryFn: () => api.get<Space>(`/spaces/${spaceId}`),
    enabled: spaceId !== null && !space,
  });
  if (spaceId === null) {
    return (
      <AdminFrame current="automation" width="full">
        {children({ spaceId: null, listAddress: '/admin/automation' })}
      </AdminFrame>
    );
  }
  const shown = space ?? q.data;
  if (q.error) return <ErrorNote error={q.error} />;
  if (!shown) return <Loading />;
  return (
    <SpaceToolFrame space={shown} entry="automation">
      {children({ spaceId, listAddress: `/spaces/${shown.key}/settings/automation` })}
    </SpaceToolFrame>
  );
}

/** Whether the server refused to switch a rule on until its dangerous steps are tried and confirmed, or until the steps someone else changed are looked at. */
function askedBeforeSwitchingOn(err: ApiError): boolean {
  return err.code === 'rule_not_ready' || SWITCH_ON_ASKS.includes(err.code ?? '');
}

/** What the header says about saving (PLT-130). */
type SaveState = 'saved' | 'new' | 'changed' | 'savedOff';

/** Asks before leaving with changes. The tabs of a saved rule are not leaving: the draft belongs to the screen. */
function useLeaveGuard(dirty: boolean, ruleId: string | null, onBlocked: (to: string) => void) {
  const blocked = useRef(onBlocked);
  blocked.current = onBlocked;
  useEffect(() => {
    if (!dirty) return;
    guardLeaving((to) => {
      if (ruleId && staysOnRule(to, ruleId)) return true;
      blocked.current(to);
      return false;
    });
    // Closing or reloading the tab is warned by the browser itself (point 33).
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => {
      guardLeaving(null);
      window.removeEventListener('beforeunload', warn);
    };
  }, [dirty, ruleId]);
}

function download(name: string, definition: Definition, details: RuleDetails) {
  const link = document.createElement('a');
  const { description, labels } = detailsBody(details, null);
  const raw = JSON.stringify({ name, description, labels, definition }, null, 2);
  link.href = URL.createObjectURL(new Blob([raw], { type: 'application/json' }));
  link.download = `${name}.json`;
  link.click();
  URL.revokeObjectURL(link.href);
}

/** What saving sends: the same JSON every client sends (spec 091, "Through the API"). */
interface SaveBody {
  name: string;
  enabled: boolean;
  definition: Definition;
  take_over?: boolean;
  /** Why the rule is taken over, kept in the audit log (PLT-083). */
  take_over_reason?: string;
  /** The template a new rule was made from (PLT-088). */
  from_template?: string;
  description?: string;
  labels?: string[];
  who_may_change?: RuleDetails['whoMayChange'];
  failure_notice?: RuleDetails['failureNotice'];
}

function RuleEditor({
  place,
  saved,
  tab = 'rule',
  start,
  startName,
  startDescription = '',
  templateKey = '',
  dangerousTemplate = false,
}: {
  place: Place;
  saved: Rule | null;
  /** The tab of a saved rule; a rule not saved yet has only Rule. */
  tab?: RuleTab;
  start: Chain;
  startName: string;
  /** The description a new rule starts with: the line of its template, or none. */
  startDescription?: string;
  /** The key of the template a new rule starts from; empty when it starts from nothing. */
  templateKey?: string;
  /** The template has steps that change or send things: opening it says that the rule goes on only after a test (PLT-194). */
  dangerousTemplate?: boolean;
}) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const toast = useToast();
  // The address of a template rule that was just saved asks for its test first (PLT-194).
  const askedToTest = useLocation().searchParams.get('test') === '1';
  const history = useDraft({
    chain: start,
    name: startName,
    details: saved ? detailsOf(saved) : { ...NEW_RULE_DETAILS, description: startDescription },
  });
  const { chain, name, details } = history.draft;
  const { setChain, setName, setDetails } = history;
  // A new rule opens with its trigger placeholder selected (PLT-136).
  const [selected, setSelected] = useState<number | null>(saved ? null : 0);
  const [said, setSaid] = useState('');
  const [leaving, setLeaving] = useState<string | null>(null);
  const [asking, setAsking] = useState<'takeOver' | 'managerChange' | 'delete' | 'test' | null>(null);
  // The saved rule that waits for its holder to try its dangerous steps and confirm (PLT-178).
  const [switching, setSwitching] = useState<Rule | null>(null);

  const definition = toDefinition(chain);
  const raw = canonical(definition);
  // A new rule is compared with what it opened with: nothing is lost by leaving it untouched.
  const [opened] = useState({ raw, name, details });
  const stored = saved
    ? { raw: canonical(saved.definition), name: saved.name, details: detailsOf(saved) }
    : opened;
  const dirty = raw !== stored.raw || name !== stored.name || !sameDetails(details, stored.details);
  useLeaveGuard(dirty, saved?.id ?? null, setLeaving);

  const checkedRaw = useDelayed(raw, CHECK_PAUSE_MS);
  const check = useQuery({
    queryKey: ['rule-check', place.spaceId, checkedRaw],
    queryFn: () =>
      api.post<Checked>(ruleCheckPath(place.spaceId), { definition: JSON.parse(checkedRaw) as unknown }),
    placeholderData: (previous) => previous,
    retry: false,
  });
  const problems = check.data?.problems ?? [];
  const names = check.data?.names ?? {};
  // The values are those of the last check, so a step that was just added has none until it answers.
  const offered = { byStep: check.data?.values ?? {}, checking: checkedRaw !== raw || check.isFetching };
  const placed = placeProblems(chain, problems);
  const dangerous = placeDangerous(chain, check.data?.dangerous ?? []);
  const placeholders = placeholderCount(chain);
  const needInput = chain.cards.filter(
    (card, i) => isPlaceholder(card) || (placed.byCard[i] ?? []).length > 0,
  ).length;
  const hasTrigger = definition.trigger.kind !== '';

  // A card is focused once it is drawn: after a removal or a drag, and when a menu closes. The
  // first request of a change wins, so a menu that closes after Remove does not take it back.
  const [focusKey, setFocusKey] = useState<string | null>(null);
  useEffect(() => {
    if (focusKey === null) return;
    focusCard(focusKey);
    setFocusKey(null);
  }, [focusKey]);
  const focusOn = (key: string) => setFocusKey((now) => now ?? key);

  const { undoDraft, redoDraft } = useHistorySteps({
    history,
    selected,
    chain,
    onSelect: setSelected,
    onSay: setSaid,
  });
  const actions = useStepActions({
    chain,
    setChain,
    currentDraft: history.current,
    selected,
    onSelect: setSelected,
    onSay: setSaid,
    onFocus: focusOn,
    onUndo: undoDraft,
  });
  useHistoryKeys({ blocked: leaving !== null || asking !== null, undo: undoDraft, redo: redoDraft });

  const afterSave = (rule: Rule) => {
    client.setQueryData(['rule', rule.id], rule);
    void client.invalidateQueries({ queryKey: ['rules', place.spaceId] });
    if (!saved) {
      // The draft's address gives way to the rule's, so Back does not return to an empty draft (point 3).
      guardLeaving(null);
      // A rule made from a template opens on Runs, with the test offered first (PLT-194).
      navigate(templateKey ? `${ruleTabAddress(rule.id, 'runs')}?test=1` : `/rules/${rule.id}`, true);
    }
  };

  const save = useMutation({
    mutationFn: async (body: SaveBody) => {
      const send = (b: SaveBody) =>
        saved ? api.put<Rule>(`/rules/${saved.id}`, b) : api.post<Rule>(ruleListPath(place.spaceId), b);
      try {
        return await send(body);
      } catch (err) {
        // The server is the judge: a rule it will not switch on is saved off, and says why (D6).
        // A rule with a dangerous step is also saved off, and the holder is asked to try it (PLT-178).
        if (err instanceof ApiError && body.enabled && askedBeforeSwitchingOn(err)) {
          return send({ ...body, enabled: false });
        }
        throw err;
      }
    },
    onSuccess: (rule, body) => {
      setSaid(rule.enabled ? t('ruleChain.saidOn') : t('ruleChain.saidOff'));
      afterSave(rule);
      const asks = rule.dangerous_steps.length > 0 || rule.changed_by_other_at !== null;
      if (!body.enabled || rule.enabled || rule.problems.length > 0 || !asks) return;
      // A new rule has no screen of its own until it is saved, so its holder is told to ask again.
      if (saved) setSwitching(rule);
      else toast({ message: t('ruleChain.dangerousSavedOff') });
    },
  });

  const bodyOf = (enabled: boolean): SaveBody => ({
    name,
    enabled,
    definition,
    ...detailsBody(details, saved),
    ...(saved || templateKey === '' ? {} : { from_template: templateKey }),
  });
  const saveWith = (enable: boolean) => {
    if (!hasTrigger) return;
    // Placeholders are not saved, and a rule with open problems or placeholders stays off (D6).
    const enabled = enable && problems.length === 0 && placeholders === 0;
    if (saved && !saved.you_hold) {
      // The holder let managers change it: that change leaves it off, and only the holder switches it on
      // again (PLT-082, D24). Otherwise the way to change it is to take it over (PLT-083).
      if (!saved.you_may_change) setAsking('takeOver');
      else if (saved.enabled) setAsking('managerChange');
      else save.mutate(bodyOf(false));
      return;
    }
    save.mutate(bodyOf(enabled));
  };

  const turnOff = useMutation({
    mutationFn: () => {
      if (!saved) throw new Error('nothing saved');
      // The saved rule, unchanged and off: anyone who manages it may do this (spec 092, D2).
      return api.put<Rule>(`/rules/${saved.id}`, {
        name: saved.name,
        enabled: false,
        definition: saved.definition,
      });
    },
    onSuccess: afterSave,
  });
  const copy = useMutation({
    mutationFn: () => {
      if (!saved) throw new Error('nothing saved');
      return api.post<Rule>(ruleListPath(place.spaceId), {
        name: t('rules2.copyName', { name: saved.name }),
        enabled: false,
        definition: saved.definition,
        description: saved.description,
        labels: saved.labels,
      });
    },
    onSuccess: (rule) => {
      void client.invalidateQueries({ queryKey: ['rules', place.spaceId] });
      toast({
        message: t('ruleChain.copied'),
        action: { label: t('ruleChain.openCopy'), run: () => navigate(`/rules/${rule.id}`) },
      });
    },
  });
  const remove = useMutation({
    mutationFn: async () => {
      if (saved) await api.del(`/rules/${saved.id}`);
    },
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ['rules', place.spaceId] });
      guardLeaving(null);
      navigate(place.listAddress);
    },
  });

  // A saved rule that is off while it still needs something says so (D6); the page of a new rule
  // gives way to the rule's own after its first save, so this is read from the rule, not remembered.
  const savedOff = !!saved && !saved.enabled && needInput > 0;
  const state: SaveState = !saved ? 'new' : dirty ? 'changed' : savedOff ? 'savedOff' : 'saved';
  const failure = save.error ?? turnOff.error ?? copy.error ?? remove.error;
  return (
    <div className={saved ? 'rule-screen with-tabs' : 'rule-screen'} onBlur={history.endTyping}>
      <header className="rule-strip">
        <button type="button" className="boxed" onClick={() => navigate(place.listAddress)}>
          <IconArrowBack size={18} />
          <span className="visually-hidden">{t('ruleChain.back')}</span>
        </button>
        <span className="rule-strip-icon">
          <IconAutomation size={18} />
        </span>
        <h1 className="rule-strip-name">{name || t('rules2.newName')}</h1>
        <span className="rule-strip-state" role="status">
          {state === 'savedOff' ? (
            t('ruleChain.savedOff', { count: needInput })
          ) : (
            <>
              {saved?.enabled ? t('ruleChain.on') : t('ruleChain.off')}
              {', '}
              {t(`ruleChain.state_${state}`)}
            </>
          )}
        </span>
        <span className="lozenge">{t('adminFrame.experimental')}</span>
        <span className="rule-strip-end">
          <HistoryButtons
            canUndo={history.canUndo}
            canRedo={history.canRedo}
            onUndo={undoDraft}
            onRedo={redoDraft}
          />
          <SplitButton
            label={t('ruleChain.saveOn')}
            onClick={() => saveWith(true)}
            disabled={!hasTrigger || save.isPending}
            why={hasTrigger ? undefined : t('ruleChain.chooseTriggerFirst')}
            menuLabel={t('ruleChain.saveChoices')}
          >
            <MenuItem onClick={() => saveWith(false)}>{t('ruleChain.saveOff')}</MenuItem>
          </SplitButton>
          <Menu label={t('ruleChain.more')} className="boxed" trigger={<span>{t('ruleChain.more')}</span>}>
            {saved?.enabled && <MenuItem onClick={() => turnOff.mutate()}>{t('ruleChain.turnOff')}</MenuItem>}
            {saved && <MenuItem onClick={() => copy.mutate()}>{t('ruleChain.copy')}</MenuItem>}
            {saved && !saved.you_hold && (
              <MenuItem onClick={() => setAsking('takeOver')}>{t('ruleChain.takeOverItem')}</MenuItem>
            )}
            <MenuItem
              onClick={() => download(saved?.name ?? name, saved?.definition ?? definition, detailsOf(saved))}
            >
              {t('rules2.export')}
            </MenuItem>
            <MenuSeparator />
            <MenuItem onClick={() => setAsking('delete')}>{t('common.delete')}</MenuItem>
          </Menu>
        </span>
      </header>
      {saved && (
        <Tabs
          label={t('ruleChain.tabsLabel')}
          panel={TAB_PANEL_ID}
          tabs={RULE_TABS}
          current={tab}
          name={(name) => t(`ruleChain.tab_${name}`)}
          onChange={(next) => navigate(ruleTabAddress(saved.id, next))}
        />
      )}
      <div className="visually-hidden" role="status">
        {said}
      </div>
      <ErrorNote error={failure} />
      {saved && !saved.you_hold && (
        <Notice kind="info">
          {t(saved.you_may_change ? 'ruleChain.heldByOpen' : 'ruleChain.heldBy', { name: saved.owner_name })}
        </Notice>
      )}
      {!saved && dangerousTemplate && <Notice kind="info">{t('ruleChain.templateDangerous')}</Notice>}
      {check.isError && <p className="muted">{t('ruleChain.checkStale')}</p>}
      <div
        id={TAB_PANEL_ID}
        role={saved ? 'tabpanel' : undefined}
        aria-labelledby={saved ? `${TAB_PANEL_ID}-tab-${tab}` : undefined}
      >
        {saved && tab === 'runs' && (
          <RuleRunsTab
            ruleId={saved.id}
            changed={dirty}
            testFirst={askedToTest && !saved.enabled}
            onTest={() => setAsking('test')}
          />
        )}
        {saved && tab === 'settings' && (
          <RuleSettingsTab
            saved={saved}
            chain={chain}
            name={name}
            details={details}
            onName={setName}
            onDetails={setDetails}
            onChange={setChain}
          />
        )}
        {(!saved || tab === 'rule') && (
          <div className="rule-body">
            <Canvas
              chain={chain}
              names={names}
              problems={placed.byCard}
              dangerous={dangerous}
              selected={selected}
              actions={actions}
              onChange={setChain}
              onSelect={setSelected}
              onSay={setSaid}
              onFocus={focusOn}
            />
            <Panel
              chain={chain}
              place={place}
              saved={saved}
              name={name}
              names={names}
              problems={placed}
              offered={offered}
              dangerous={dangerous}
              needInput={needInput}
              fromTemplate={saved ? saved.from_template !== '' : templateKey !== ''}
              details={details}
              onDetails={setDetails}
              selected={selected}
              onName={setName}
              onChange={setChain}
              onSelect={setSelected}
              onSay={setSaid}
              onCheck={() => void check.refetch()}
              actions={actions}
            />
          </div>
        )}
      </div>{' '}
      {leaving !== null && (
        <ConfirmDialog
          title={t('ruleChain.leaveTitle')}
          message={t('ruleChain.leaveMessage')}
          confirmLabel={t('ruleChain.leave')}
          onConfirm={() => {
            guardLeaving(null);
            navigate(leaving);
          }}
          onClose={() => setLeaving(null)}
        />
      )}
      {switching && (
        <SwitchOnDialog
          rule={switching}
          onClose={() => setSwitching(null)}
          onDone={(rule) => {
            setSwitching(null);
            setSaid(t('ruleChain.saidOn'));
            afterSave(rule);
          }}
        />
      )}
      {asking === 'takeOver' && saved && (
        <TakeOverDialog
          holder={saved.owner_name}
          onConfirm={(reason) =>
            // A take-over always starts off (spec 092, D3); switching on is the new holder's next save.
            save.mutate({
              ...bodyOf(false),
              ...detailsBody(details, null),
              take_over: true,
              take_over_reason: reason,
            })
          }
          onClose={() => setAsking(null)}
        />
      )}
      {asking === 'managerChange' && saved && (
        <ConfirmDialog
          title={t('ruleChain.managerChangeTitle')}
          message={t('ruleChain.managerChangeMessage', { name: saved.owner_name })}
          confirmLabel={t('ruleChain.managerChange')}
          tone="primary"
          onConfirm={() => save.mutate(bodyOf(false))}
          onClose={() => setAsking(null)}
        />
      )}
      {asking === 'delete' && (
        <ConfirmDialog
          title={t('common.delete')}
          message={saved ? t('rules2.deleteConfirm', { name: saved.name }) : t('ruleChain.discardDraft')}
          confirmLabel={t('common.delete')}
          onConfirm={() => remove.mutate()}
          onClose={() => setAsking(null)}
        />
      )}
      {asking === 'test' && saved && (
        <Dialog title={t('ruleChain.test')} onClose={() => setAsking(null)}>
          <p className="muted">{saved.you_hold ? t('ruleChain.testAsAccount') : t('ruleChain.testAsYou')}</p>
          <TestRun rule={saved} />
        </Dialog>
      )}
    </div>
  );
}
