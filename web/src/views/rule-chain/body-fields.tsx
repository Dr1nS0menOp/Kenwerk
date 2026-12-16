// SPDX-License-Identifier: Apache-2.0
// The fields of the body of a signed call, in the settings of the trigger incoming (spec 121, AU9,
// PLT-181): a name and a JSON Pointer each, and the placeholder later steps write for it. A problem
// of the server's check sits beside the field it names (fields/2/path).
import { useTranslation } from 'react-i18next';
import { IconClose, IconPlus } from '../../components/icons';
import { Field } from '../../components/ui';
import { MAX_BODY_FIELDS, type BodyField } from '../rule-definition';
import { placeholderOf, withField, withNewField, withoutField } from './hook-fields';

export function BodyFields({
  fields,
  errorOf,
  onChange,
}: {
  fields: BodyField[];
  errorOf: (field: string) => string | undefined;
  onChange: (next: BodyField[] | undefined) => void;
}) {
  const { t } = useTranslation();
  const listError = errorOf('fields');
  return (
    <fieldset>
      <legend>{t('ruleHook.fieldsTitle')}</legend>
      <p className="muted">{t('ruleHook.fieldsHelp')}</p>
      {listError && <p className="field-error">{listError}</p>}
      <ol className="criteria">
        {fields.map((field, i) => (
          <li key={i} className="criteria-row">
            <span className="criteria-lead">{i + 1}</span>
            <div className="criteria-fields">
              <Field label={t('ruleHook.fieldName')} error={errorOf(`fields/${i}/name`)}>
                <input
                  value={field.name}
                  aria-invalid={!!errorOf(`fields/${i}/name`)}
                  onChange={(e) => onChange(withField(fields, i, { ...field, name: e.target.value }))}
                />
              </Field>
              <Field
                label={t('ruleHook.fieldPath')}
                help={t('ruleHook.fieldPathHelp')}
                error={errorOf(`fields/${i}/path`)}
              >
                <input
                  value={field.path}
                  aria-invalid={!!errorOf(`fields/${i}/path`)}
                  onChange={(e) => onChange(withField(fields, i, { ...field, path: e.target.value }))}
                />
              </Field>
              {field.name !== '' && (
                <p className="muted">{t('ruleHook.fieldWrite', { placeholder: placeholderOf(field) })}</p>
              )}
            </div>
            <button
              type="button"
              className="icon"
              aria-label={t('ruleHook.removeField', { number: i + 1 })}
              title={t('ruleHook.removeField', { number: i + 1 })}
              onClick={() => onChange(withoutField(fields, i))}
            >
              <IconClose size={16} />
            </button>
          </li>
        ))}
      </ol>
      {fields.length < MAX_BODY_FIELDS ? (
        <button type="button" className="quiet" onClick={() => onChange(withNewField(fields))}>
          <IconPlus size={16} /> {t('ruleHook.addField')}
        </button>
      ) : (
        <p className="muted">{t('ruleHook.fieldsFull', { count: MAX_BODY_FIELDS })}</p>
      )}
    </fieldset>
  );
}
