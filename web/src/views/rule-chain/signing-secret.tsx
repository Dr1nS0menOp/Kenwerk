// SPDX-License-Identifier: Apache-2.0
// The signing secret of a rule's outgoing calls (spec 121, AU10, PLT-145): shown once, replaced by the
// holder alone. The server signs every call of the rule with it (Standard Webhooks).
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation } from '@tanstack/react-query';
import { api } from '../../api';
import { Dialog, ErrorNote } from '../../components/ui';
import { WEBHOOK_ACTIONS, type Rule, type RuleAction } from '../rule-definition';

/** Whether any step, one inside a For each step included, calls another system. */
export function callsAnotherSystem(actions: RuleAction[]): boolean {
  return actions.some(
    (action) => WEBHOOK_ACTIONS.includes(action.type) || callsAnotherSystem(action.steps ?? []),
  );
}

/** The row of the Settings tab: only the holder of a saved rule that makes calls sees it. */
export function SigningSecret({ rule }: { rule: Rule }) {
  const { t } = useTranslation();
  const [secret, setSecret] = useState<string | null>(null);
  const replace = useMutation({
    mutationFn: () => api.post<{ secret: string }>(`/rules/${rule.id}/secret`),
    onSuccess: (made) => setSecret(made.secret),
  });
  return (
    <>
      <div className="details-row">
        <span className="details-label">{t('ruleChain.signingSecret')}</span>
        <button type="button" disabled={replace.isPending} onClick={() => replace.mutate()}>
          {t('ruleChain.replaceSecret')}
        </button>
      </div>
      <p className="muted">{t('ruleChain.signingSecretHelp')}</p>
      <ErrorNote error={replace.error} />
      {secret !== null && (
        <Dialog title={t('ruleChain.secretTitle')} onClose={() => setSecret(null)}>
          <p>{t('ruleChain.secretShownOnce')}</p>
          <p>
            <code>{secret}</code>
          </p>
          <p className="muted">{t('ruleChain.secretOverlap')}</p>
          <div className="dialog-actions">
            <button type="button" className="primary" onClick={() => setSecret(null)}>
              {t('common.close')}
            </button>
          </div>
        </Dialog>
      )}
    </>
  );
}
