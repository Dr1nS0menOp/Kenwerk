// SPDX-License-Identifier: Apache-2.0
// The button in the text that runs an automation rule (spec 121, D196 to D207). The server decides
// who may run it, when the page asks for its rules and again at the press.
import { createContext, useContext, useId } from 'react';
import { useTranslation } from 'react-i18next';
import { NodeViewWrapper } from '@tiptap/react';
import {
  useButtonChoice,
  usePageRules,
  useRunRule,
  type ButtonChoice,
  type PageRule,
} from '../../rule-press';
import { Field } from '../../ui';
import { usePageId } from './page-id';

type Settings = Record<string, unknown>;

/** The kind of the block; the server knows it by the same name. */
export const RULE_BUTTON = 'rule_button';

/**
 * The page whose rules a button may start. Only the page as it is read sets it; text shown from
 * another page, a version or a preview does not, so a button there is not drawn (D204).
 */
export const RuleButtonPage = createContext<string | null>(null);

const textOf = (value: unknown): string => (typeof value === 'string' ? value : '');

function RuleButton({ rule, pageId, words }: { rule: PageRule; pageId: string; words: string }) {
  const { t } = useTranslation();
  const nameId = useId();
  const { run, running } = useRunRule(pageId);
  const saysItsName = words === '' || words === rule.name;
  return (
    <>
      {/* It keeps the focus while the rule runs, which a disabled button would lose. */}
      <button
        type="button"
        aria-disabled={running}
        aria-describedby={saysItsName ? undefined : nameId}
        onClick={() => void run(rule)}
      >
        {words || rule.name}
      </button>
      {!saysItsName && (
        <span id={nameId} className="muted">
          {t('blocks.ruleRuns', { name: rule.name })}
        </span>
      )}
    </>
  );
}

/** The block for a reader: the button, or nothing at all until the server lists its rule. */
export function RuleButtonBlock({ settings }: { settings: Settings }) {
  const pageId = useContext(RuleButtonPage);
  const ruleId = textOf(settings.rule);
  const rules = usePageRules(ruleId ? pageId : null);
  const rule = rules.data?.rules.find((one) => one.id === ruleId);
  return (
    <NodeViewWrapper as="div" className="rule-button" hidden={!rule} contentEditable={false}>
      {rule && pageId && <RuleButton rule={rule} pageId={pageId} words={textOf(settings.label)} />}
    </NodeViewWrapper>
  );
}

export type ButtonProblem = 'choose' | 'held' | 'automationOff' | 'off' | 'unusable';

/** Why readers would see no button, as far as the server told the writer (D206). */
export function buttonProblem(ruleId: string, choice: ButtonChoice | undefined): ButtonProblem | null {
  if (!ruleId) return 'choose';
  if (!choice) return null;
  if (choice.held) return 'held';
  if (choice.automation === false) return 'automationOff';
  if (choice.rules.some((rule) => rule.id === ruleId)) return null;
  return choice.off?.includes(ruleId) ? 'off' : 'unusable';
}

/** The block for its writer: how the button looks, and what it does or why it is not there. */
export function RuleButtonWriting({ settings }: { settings: Settings }) {
  const { t } = useTranslation();
  const ruleId = textOf(settings.rule);
  const choice = useButtonChoice(usePageId() ?? null).data;
  const problem = buttonProblem(ruleId, choice);
  const rule = choice?.rules.find((one) => one.id === ruleId);
  return (
    <div className="rule-button">
      <button type="button" disabled>
        {textOf(settings.label) || rule?.name || t('blocks.ruleButtonWords')}
      </button>
      {problem && <span className="muted">{t(`blocks.ruleProblem_${problem}`)}</span>}
      {!problem && rule && <span className="muted">{t('blocks.ruleRuns', { name: rule.name })}</span>}
    </div>
  );
}

/** The setting that chooses the rule, from those a reader could start on this page. */
export function RuleField({ value, onChange }: { value: unknown; onChange: (next: string) => void }) {
  const { t } = useTranslation();
  const rules = useButtonChoice(usePageId() ?? null).data?.rules;
  const chosen = textOf(value);
  const isListed = rules?.some((rule) => rule.id === chosen) ?? false;
  return (
    <Field
      label={t('blocks.field_rule')}
      help={t(rules?.length === 0 ? 'blocks.ruleNone' : 'blocks.ruleHelp')}
    >
      <select value={chosen} onChange={(e) => onChange(e.target.value)}>
        <option value="">{t('common.none')}</option>
        {chosen && !isListed && <option value={chosen}>{t('blocks.ruleNotListed')}</option>}
        {rules?.map((rule) => (
          <option key={rule.id} value={rule.id}>
            {rule.name}
          </option>
        ))}
      </select>
    </Field>
  );
}
