// SPDX-License-Identifier: Apache-2.0
// The question before a rule that someone else holds is taken over (spec 121, wave AU11, PLT-083): the
// person says why, and the reason is kept in the audit log, as the reason of a recovery of access is.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { Dialog, Field } from '../../components/ui';

/** The longest reason the server takes. */
export const MAX_REASON = 500;

export function TakeOverDialog({
  holder,
  onConfirm,
  onClose,
}: {
  /** The name of the person the rule acts as now. */
  holder: string;
  onConfirm: (reason: string) => void;
  onClose: () => void;
}) {
  const { t } = useTranslation();
  const [reason, setReason] = useState('');
  const clean = reason.trim();
  return (
    <Dialog title={t('ruleChain.takeOverTitle')} onClose={onClose}>
      <p>{t('ruleChain.takeOverMessage', { name: holder })}</p>
      <Field label={t('ruleChain.takeOverReason')} help={t('ruleChain.takeOverReasonHelp')}>
        <textarea
          rows={3}
          required
          aria-required="true"
          maxLength={MAX_REASON}
          value={reason}
          onChange={(e) => setReason(e.target.value)}
        />
      </Field>
      <div className="dialog-actions">
        <button type="button" className="quiet" onClick={onClose}>
          {t('common.cancel')}
        </button>
        <button
          type="button"
          className="primary"
          disabled={clean === ''}
          onClick={() => {
            onClose();
            onConfirm(clean);
          }}
        >
          {t('ruleChain.takeOver')}
        </button>
      </div>
    </Dialog>
  );
}
