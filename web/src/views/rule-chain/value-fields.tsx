// SPDX-License-Identifier: Apache-2.0
// The parts of a form that take a value from the run, put into a text at the cursor (PLT-075), and
// the label of a required field (PLT-149). One picker serves the forms of steps and of conditions;
// the values it lists are the ones the server's check offers that place.
import { useId, useRef, useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Field } from '../../components/ui';
import type { RuleValue } from '../rule-definition';
import type { Chain } from './chain-model';
import { cursorOf, useValueWords, ValueButton, ValueCard, type Offered } from './value-picker';
import { putAt } from './values';

/** The label of a required field: its name, an asterisk, and "required" in words (PLT-149). */
export function useRequired() {
  const { t } = useTranslation();
  return (label: string) => t('ruleChain.required', { label });
}

/** The values the check offers one place of the rule, and whether it is still asking. */
export interface PlaceValues {
  values: RuleValue[] | undefined;
  checking: boolean;
}

/** The values the check offers the conditions at a place, which share one list: those of the rule or of an arm. */
export function conditionValues(offered: Offered, place: string | null): PlaceValues {
  return { values: place === null ? undefined : offered.byStep[place], checking: offered.checking };
}

/**
 * A text field that takes values, with the button that opens the card of values beside it (PLT-075).
 * `name` is the plain name of the field, which the card says it puts the value into.
 */
export function TextWithValues({
  label,
  name,
  value,
  error,
  long,
  chain,
  offered,
  onChange,
  onSay,
}: {
  label: string;
  name: string;
  value: string;
  error?: string;
  long?: boolean;
  chain: Chain;
  offered: PlaceValues;
  onChange: (text: string) => void;
  onSay: (words: string) => void;
}) {
  const { t } = useTranslation();
  const wordOf = useValueWords();
  const id = useId();
  const cardId = useId();
  const field = useRef<HTMLInputElement & HTMLTextAreaElement>(null);
  const button = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const put = (valueName: string) => {
    const box = field.current;
    const { start, end } = cursorOf(box);
    const next = putAt(value, start, end, valueName);
    onChange(next.text);
    onSay(t('ruleChain.valuePut', { value: wordOf(valueName), field: name }));
    setOpen(false);
    // The focus goes back to the field, with the cursor after the value.
    requestAnimationFrame(() => {
      box?.focus();
      box?.setSelectionRange(next.cursor, next.cursor);
    });
  };
  const close = () => {
    setOpen(false);
    button.current?.focus();
  };
  return (
    <div className="field-with-values">
      <div className="field-with-values-row">
        <Field label={label} error={error} id={id}>
          {long ? (
            <textarea
              ref={field}
              value={value}
              aria-invalid={!!error}
              onChange={(e) => onChange(e.target.value)}
            />
          ) : (
            <input
              ref={field}
              value={value}
              aria-invalid={!!error}
              onChange={(e) => onChange(e.target.value)}
            />
          )}
        </Field>
        <ValueButton
          fieldName={name}
          open={open}
          controls={cardId}
          buttonRef={button}
          onToggle={() => setOpen(!open)}
        />
      </div>
      {open && (
        <ValueCard id={cardId} chain={chain} fieldName={name} offered={offered} onPut={put} onClose={close} />
      )}
    </div>
  );
}
