// SPDX-License-Identifier: Apache-2.0
// The parts of a form that take a value from the run, put into a text at the cursor (PLT-152, E6),
// and the label of a required field (PLT-149). Shared by the forms of steps and of conditions.
import { useId, useRef } from 'react';
import { useTranslation } from 'react-i18next';
import { IconPlus } from '../../components/icons';
import { Menu, MenuItem } from '../../components/menu';
import { Field } from '../../components/ui';
/** The label of a required field: its name, an asterisk, and "required" in words (PLT-149). */
export function useRequired() {
  const { t } = useTranslation();
  return (label: string) => t('ruleChain.required', { label });
}

/** A value from the rule's run, put into a text at the cursor (PLT-152, E6). */
function ValuePicker({
  values,
  fieldName,
  field,
  onPut,
  onSay,
}: {
  values: string[];
  fieldName: string;
  field: React.RefObject<HTMLInputElement | HTMLTextAreaElement | null>;
  onPut: (text: string) => void;
  onSay: (words: string) => void;
}) {
  const { t } = useTranslation();
  const put = (value: string) => {
    const box = field.current;
    const text = box?.value ?? '';
    const start = box?.selectionStart ?? text.length;
    const end = box?.selectionEnd ?? text.length;
    onPut(text.slice(0, start) + value + text.slice(end));
    onSay(
      t('ruleChain.valuePut', {
        value: t(`ruleChain.value.${value.slice(1, -1).replace('.', '_')}`),
        field: fieldName,
      }),
    );
    // The focus goes back to the field, with the cursor after the value.
    requestAnimationFrame(() => {
      box?.focus();
      box?.setSelectionRange(start + value.length, start + value.length);
    });
  };
  return (
    <Menu
      label={t('ruleChain.putValue', { field: fieldName })}
      className="icon value-button"
      floating
      trigger={<IconPlus size={16} />}
      onLeave={() => field.current?.focus()}
    >
      {values.map((value) => (
        <MenuItem key={value} onClick={() => put(value)}>
          {t(`ruleChain.value.${value.slice(1, -1).replace('.', '_')}`)}
        </MenuItem>
      ))}
    </Menu>
  );
}

/** A text field that takes values from the run, with its picker at the end. */
export function TextWithValues({
  label,
  value,
  error,
  long,
  values,
  onChange,
  onSay,
}: {
  label: string;
  value: string;
  error?: string;
  long?: boolean;
  values: string[];
  onChange: (text: string) => void;
  onSay: (words: string) => void;
}) {
  const id = useId();
  const field = useRef<HTMLInputElement & HTMLTextAreaElement>(null);
  return (
    <div className="field-with-values">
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
      <ValuePicker values={values} fieldName={label} field={field} onPut={onChange} onSay={onSay} />
    </div>
  );
}
