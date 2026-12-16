// SPDX-License-Identifier: Apache-2.0
// The picker of values (spec 121, PLT-075): a button beside a text that takes values, and the card
// it opens. The card names the field it puts a value into, searches by words, narrows by kind, and
// groups the values under what gives them. The values come from the server's check for that step,
// so the screen keeps no list of its own (spec 091 D5).
import { useCallback, useId, useState, type KeyboardEvent, type RefObject } from 'react';
import { useTranslation } from 'react-i18next';
import { IconClose, IconPlus } from '../../components/icons';
import { Field } from '../../components/ui';
import type { RuleValue } from '../rule-definition';
import { isForEach, stepCard, type Chain } from './chain-model';
import { titleKey } from './sentences';
import { filterValues, groupValues, kindsOf, valueKey, type ValueFilter } from './values';

type TextBox = HTMLInputElement | HTMLTextAreaElement;

/** What the screen knows of the values the check offers: by step, and whether it is still asking. */
export interface Offered {
  byStep: Record<string, RuleValue[]>;
  checking: boolean;
}

/** The words of a value, or its name for a value this screen has no words for yet. */
export function useValueWords() {
  const { t } = useTranslation();
  return (name: string) => t(valueKey(name), { defaultValue: name });
}

/** The heading above the values that one thing gives: the trigger, a step before this one, or the rule. */
function useHeadings(chain: Chain) {
  const { t } = useTranslation();
  return (from: string) => {
    if (from === 'trigger') {
      const first = chain.cards[0];
      return t('ruleChain.values.fromTrigger', { title: first ? t(titleKey(first)) : '' });
    }
    if (from === 'rule') return t('ruleChain.values.fromRule');
    if (from === 'hook') return t('ruleChain.values.fromHook');
    if (from.startsWith('step/')) {
      const number = Number(from.slice('step/'.length));
      const card = stepCard(chain, number);
      // Inside a For each step the page is that of each item it goes through, not one a step found.
      const key = card && isForEach(card) ? 'ruleChain.values.fromItem' : 'ruleChain.values.fromStep';
      return t(key, { number: number + 1, title: card ? t(titleKey(card)) : '' });
    }
    return t('ruleChain.values.fromFound');
  };
}

/** The button that opens the card of values, with the state it leaves to the card. */
export function ValueButton({
  fieldName,
  open,
  controls,
  buttonRef,
  onToggle,
}: {
  fieldName: string;
  open: boolean;
  controls: string;
  buttonRef: RefObject<HTMLButtonElement | null>;
  onToggle: () => void;
}) {
  const { t } = useTranslation();
  const label = t('ruleChain.putValue', { field: fieldName });
  return (
    <button
      ref={buttonRef}
      type="button"
      className="icon value-button"
      aria-label={label}
      title={label}
      aria-expanded={open}
      aria-controls={open ? controls : undefined}
      onClick={onToggle}
    >
      <IconPlus size={16} />
    </button>
  );
}

/** The card: a search, the kinds, and the values in groups. Choosing one puts it into the field. */
export function ValueCard({
  id,
  chain,
  fieldName,
  offered,
  onPut,
  onClose,
}: {
  id: string;
  chain: Chain;
  fieldName: string;
  /** The values of this step, or undefined while the check has not said. */
  offered: { values: RuleValue[] | undefined; checking: boolean };
  onPut: (name: string) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const wordOf = useValueWords();
  const headingOf = useHeadings(chain);
  // The search takes the focus when the card opens. The callback stays the same between renders, so a
  // click on a kind does not pull the focus back to it.
  const focusSearch = useCallback((box: HTMLInputElement | null) => box?.focus(), []);
  const [filter, setFilter] = useState<ValueFilter>({ query: '', kind: '' });
  const headingId = useId();
  const values = offered.values ?? [];
  const shown = filterValues(values, filter, wordOf);
  const leave = (e: KeyboardEvent<HTMLElement>) => {
    if (e.key !== 'Escape') return;
    // Escape closes the card only; the panel around it would take the focus further away.
    e.preventDefault();
    e.stopPropagation();
    onClose();
  };
  return (
    <section id={id} className="value-card" aria-labelledby={headingId} onKeyDown={leave}>
      <div className="value-card-head">
        <h3 id={headingId}>{t('ruleChain.values.title', { field: fieldName })}</h3>
        <button
          type="button"
          className="icon"
          aria-label={t('ruleChain.values.close')}
          title={t('ruleChain.values.close')}
          onClick={onClose}
        >
          <IconClose size={16} />
        </button>
      </div>
      <Field label={t('ruleChain.values.search')}>
        <input
          ref={focusSearch}
          type="search"
          value={filter.query}
          onChange={(e) => setFilter({ ...filter, query: e.target.value })}
        />
      </Field>
      <div className="toggle-pair value-kinds" role="group" aria-label={t('ruleChain.values.kinds')}>
        {['', ...kindsOf(values)].map((kind) => (
          <button
            key={kind}
            type="button"
            aria-pressed={filter.kind === kind}
            onClick={() => setFilter({ ...filter, kind })}
          >
            {kind === ''
              ? t('ruleChain.values.allKinds')
              : t(`ruleChain.valueKind.${kind}`, { defaultValue: kind })}
          </button>
        ))}
      </div>
      <div role="status">
        {offered.values === undefined && (
          <p className="muted">
            {offered.checking ? t('ruleChain.values.checking') : t('ruleChain.values.unknown')}
          </p>
        )}
        {offered.values !== undefined && shown.length === 0 && (
          <p className="muted">{t('ruleChain.values.none')}</p>
        )}
      </div>
      {groupValues(shown).map((group) => (
        <div key={group.from} className="value-group" role="group" aria-label={headingOf(group.from)}>
          <h4>{headingOf(group.from)}</h4>
          <ul className="value-list">
            {group.values.map((value) => (
              <li key={value.name}>
                <button type="button" className="value-choice" onClick={() => onPut(value.name)}>
                  <span>{wordOf(value.name)}</span>
                  <code>{`{${value.name}}`}</code>
                </button>
              </li>
            ))}
          </ul>
        </div>
      ))}
    </section>
  );
}

/** Where the cursor of a text field is, so a value goes there. */
export function cursorOf(box: TextBox | null): { start: number | null; end: number | null } {
  return { start: box?.selectionStart ?? null, end: box?.selectionEnd ?? null };
}
