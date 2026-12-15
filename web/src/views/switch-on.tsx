// SPDX-License-Identifier: Apache-2.0
// Switching on a rule that has a dangerous step (spec 121, PLT-178): the holder tries the steps
// first, sees what each dangerous one would touch, and confirms. The server is the judge: it
// refuses a switching on without a fresh try of the same steps by the holder, and without this
// confirmation, whatever this dialog does.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation } from '@tanstack/react-query';
import { api } from '../api';
import { Notice } from '../components/notice';
import { PagePicker } from '../components/picker';
import { Dialog, ErrorNote } from '../components/ui';
import { type DangerousStep, type DryRun, type Rule, type RuleAction, type Touch } from './rule-definition';
import { sweeps, useScopeTest } from './scope-test';

/** The line for one dangerous step: its place and what it is, then what the try would touch. */
function TouchLine({ step, touch }: { step: DangerousStep; touch: Touch | undefined }) {
  const { t } = useTranslation();
  const what = t(`rules2.action_${step.type}`);
  let touched = t('switchOn.touchedNothing');
  if (touch && touch.pages > 0) touched = t('switchOn.touchedPages', { count: touch.pages });
  else if (touch && touch.runs > 0) touched = t('switchOn.touchedRuns', { count: touch.runs });
  return (
    <li>
      {t('switchOn.step', { place: step.step + 1, what })}
      {': '}
      <strong>{touched}</strong>
    </li>
  );
}

/** What the holder sees and does once the rule can be tried: the page, the try, its result. */
function TryIt({ rule, onTried }: { rule: Rule; onTried: (result: DryRun) => void }) {
  const { t } = useTranslation();
  const [pageId, setPageId] = useState('');
  const needsPage = rule.gives === 'page';
  const run = useMutation({
    mutationFn: () => api.post<DryRun>(`/rules/${rule.id}/test`, { page_id: pageId || null }),
    onSuccess: onTried,
  });
  return (
    <>
      {needsPage && (
        <PagePicker
          label={t('switchOn.page')}
          help={t('switchOn.pageHelp')}
          value={pageId}
          onChange={setPageId}
        />
      )}
      <div className="row">
        <button
          type="button"
          disabled={run.isPending || (needsPage && pageId === '')}
          onClick={() => run.mutate()}
        >
          {run.data ? t('switchOn.tryAgain') : t('switchOn.try')}
        </button>
        {needsPage && pageId === '' && <span className="muted">{t('switchOn.choosePageFirst')}</span>}
      </div>
      <ErrorNote error={run.error} />
    </>
  );
}

/** The try of a rule that goes through every page of a scope: one job over the whole scope. */
function TryScope({ scope }: { scope: ReturnType<typeof useScopeTest> }) {
  const { t } = useTranslation();
  const { tried } = scope;
  return (
    <>
      <div className="row">
        <button type="button" disabled={scope.running} onClick={scope.start}>
          {tried ? t('switchOn.tryAgain') : t('switchOn.tryScope')}
        </button>
        {scope.running && (
          <span className="muted" role="status">
            {t('switchOn.tryingScope')}
          </span>
        )}
      </div>
      {tried?.kind === 'tried' && (
        <p className="muted">{t('switchOn.scopeLookedAt', { count: tried.lookedAt })}</p>
      )}
      {tried?.kind === 'tried' && tried.result.warnings.includes('scope_cut_off') && (
        <p className="note">{t('rules2.warning_scope_cut_off', { count: tried.lookedAt })}</p>
      )}
      {tried?.kind === 'failed' && <Notice kind="error">{tried.message || t('switchOn.scopeFailed')}</Notice>}
      <ErrorNote error={scope.error} />
    </>
  );
}

/** The result of the try: why it does not count, or what each dangerous step would touch. */
function TryResult({ rule, result }: { rule: Rule; result: DryRun }) {
  const { t } = useTranslation();
  if (!result.counted) {
    return (
      <Notice kind="warning" title={t('switchOn.doesNotCount')}>
        <p>{t(`rules2.outcome_${result.outcome}`, { defaultValue: result.outcome })}</p>
        <p>{t('switchOn.doesNotCountWhy')}</p>
      </Notice>
    );
  }
  return (
    <section aria-label={t('switchOn.resultTitle')}>
      <h3>{t('switchOn.resultTitle')}</h3>
      <ul className="plain-list">
        {rule.dangerous_steps.map((step) => (
          <TouchLine
            key={step.where}
            step={step}
            touch={result.touches.find((x) => x.where === step.where)}
          />
        ))}
      </ul>
    </section>
  );
}

/** One step of a rule as the dialog lists it: its place, with a step of an arm as 2.1, and its type. */
interface StepLine {
  place: string;
  type: string;
}

/** Every step of the rule in order, the steps of a For each step after it: what the holder confirms. */
export function stepLines(actions: RuleAction[]): StepLine[] {
  return actions.flatMap((action, i) => [
    { place: String(i + 1), type: action.type },
    ...(action.steps ?? []).map((inner, j) => ({ place: `${i + 1}.${j + 1}`, type: inner.type })),
  ]);
}

/** The steps of a rule that someone else changed: the holder looks at all of them before switching it on. */
function ChangedByOther({ rule }: { rule: Rule }) {
  const { t } = useTranslation();
  return (
    <Notice kind="warning" title={t('switchOn.reviewTitle')}>
      <p>{t('switchOn.reviewNote')}</p>
      <ul className="plain-list">
        {stepLines(rule.definition.actions).map((line) => (
          <li key={line.place}>
            {t('switchOn.step', { place: line.place, what: t(`rules2.action_${line.type}`) })}
          </li>
        ))}
      </ul>
    </Notice>
  );
}

/**
 * Asks the holder to try a rule with dangerous steps, then to confirm switching it on. A rule that
 * someone else changed also asks the holder to look at all its steps and confirm them (spec 121, D134);
 * with no dangerous step there is nothing to try, so the confirmation is the whole of it.
 */
export function SwitchOnDialog({
  rule,
  onClose,
  onDone,
}: {
  rule: Rule;
  onClose: () => void;
  onDone: (rule: Rule) => void;
}) {
  const { t } = useTranslation();
  const [pageResult, setResult] = useState<DryRun | null>(null);
  const sweeping = sweeps(rule.definition);
  const scope = useScopeTest(rule.id);
  const scopeResult = scope.tried?.kind === 'tried' ? scope.tried.result : null;
  const result = sweeping ? scopeResult : pageResult;
  const confirm = useMutation({
    mutationFn: (hash: string) =>
      api.put<Rule>(`/rules/${rule.id}`, {
        name: rule.name,
        enabled: true,
        definition: rule.definition,
        confirm_dangerous: hash,
      }),
    onSuccess: onDone,
  });
  const mustTry = rule.dangerous_steps.length > 0;
  const changedByOther = rule.changed_by_other_at !== null;
  const tried = result !== null && result.counted && result.hash === rule.definition_hash;
  const confirmed = mustTry ? tried : changedByOther;
  return (
    <Dialog title={t('switchOn.title', { name: rule.name })} onClose={onClose}>
      {changedByOther && <ChangedByOther rule={rule} />}
      {mustTry && (
        <Notice kind="warning" title={t('switchOn.dangerTitle', { count: rule.dangerous_steps.length })}>
          <p>{t('switchOn.dangerNote')}</p>
          <ul className="plain-list">
            {rule.dangerous_steps.map((step) => (
              <li key={step.step}>
                {t('switchOn.step', { place: step.step + 1, what: t(`rules2.action_${step.type}`) })}
              </li>
            ))}
          </ul>
        </Notice>
      )}
      {!rule.you_hold && <p>{t('switchOn.holderOnly', { name: rule.owner_name })}</p>}
      {rule.you_hold && mustTry && (
        <>
          <p>{t('switchOn.howItGoes')}</p>
          {rule.dry_run_fresh && <p className="muted">{t('switchOn.alreadyTried')}</p>}
          {sweeping ? <TryScope scope={scope} /> : <TryIt rule={rule} onTried={setResult} />}
          {result && <TryResult rule={rule} result={result} />}
        </>
      )}
      <ErrorNote error={confirm.error} />
      {!confirmed && rule.you_hold && <p className="muted">{t('switchOn.confirmWaits')}</p>}
      <div className="dialog-actions">
        <button type="button" className="quiet" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          type="button"
          className="primary"
          disabled={!confirmed || !rule.you_hold || confirm.isPending}
          onClick={() => confirm.mutate(rule.definition_hash)}
        >
          {mustTry ? t('switchOn.confirm') : t('switchOn.confirmReview')}
        </button>
      </div>
    </Dialog>
  );
}
