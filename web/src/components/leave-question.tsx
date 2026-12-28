// SPDX-License-Identifier: Apache-2.0
// Asks before a screen that is saved by hand is left with changes, as the screen of a rule does.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { navigate, useLeaveGuard } from '../router';
import { ConfirmDialog } from './ui';

export function LeaveQuestion({ changed, message }: { changed: boolean; message: string }) {
  const { t } = useTranslation();
  const [leaving, setLeaving] = useState<{ to: string; replace: boolean } | null>(null);
  const release = useLeaveGuard(changed, (to, replace) => {
    setLeaving({ to, replace });
    return false;
  });
  if (leaving === null) return null;
  return (
    <ConfirmDialog
      title={t('ruleChain.leaveTitle')}
      message={message}
      confirmLabel={t('ruleChain.leave')}
      onConfirm={() => {
        release();
        navigate(leaving.to, leaving.replace);
      }}
      onClose={() => setLeaving(null)}
    />
  );
}
