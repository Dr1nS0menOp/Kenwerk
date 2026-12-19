// SPDX-License-Identifier: Apache-2.0
import { useState, type FormEvent } from 'react';
import { useTranslation } from 'react-i18next';
import { Dialog, ErrorNote, Field } from './ui';

/** A dialog that asks for one name and makes something with it, such as a group. */
export function NameDialog({
  title,
  label,
  error,
  busy,
  onCreate,
  onClose,
}: {
  title: string;
  label: string;
  error: unknown;
  busy: boolean;
  onCreate: (name: string) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [name, setName] = useState('');
  return (
    <Dialog title={title} onClose={onClose}>
      <form
        onSubmit={(e: FormEvent) => {
          e.preventDefault();
          onCreate(name);
        }}
      >
        <ErrorNote error={error} />
        <Field label={label}>
          <input value={name} onChange={(e) => setName(e.target.value)} required autoFocus />
        </Field>
        <div className="dialog-actions">
          <button type="submit" className="primary" disabled={busy}>
            {t('common.create')}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
