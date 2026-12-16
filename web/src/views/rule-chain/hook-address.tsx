// SPDX-License-Identifier: Apache-2.0
// The incoming address of a rule (spec 121, wave AU9, PLT-179 and PLT-180): signed, with a secret
// shown once, or the unsigned address of before with the way to replace it. Only the holder sees it.
import { useState } from 'react';
import { useTranslation } from 'react-i18next';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { api } from '../../api';
import { GuideLink } from '../../components/guide-link';
import { Notice } from '../../components/notice';
import { ConfirmButton, Dialog, ErrorNote } from '../../components/ui';
import type { Rule } from '../rule-definition';

/** A signed address and its secret, as the server shows them once. */
interface MadeHook {
  address: string;
  secret: string;
}

const HOOKS_GUIDE = 'guide/incoming-webhooks.md';

/** What the holder asks for: a new secret at the same address, or a new address. */
type HookRequest = { signed: true } | { signed: true; new_address: true };

export function HookAddress({ rule }: { rule: Rule }) {
  const { t } = useTranslation();
  const client = useQueryClient();
  const [made, setMade] = useState<MadeHook | null>(null);
  const make = useMutation({
    mutationFn: (request: HookRequest) => api.post<MadeHook>(`/rules/${rule.id}/hook`, request),
    onSuccess: (answer) => {
      setMade(answer);
      void client.invalidateQueries({ queryKey: ['rule', rule.id] });
    },
  });
  const hook = rule.hook;
  const makeSigned = (
    <button
      type="button"
      className="primary"
      disabled={make.isPending}
      onClick={() => make.mutate({ signed: true })}
    >
      {t('ruleHook.makeSigned')}
    </button>
  );
  return (
    <section>
      <h2>{t('ruleHook.title')}</h2>
      <ErrorNote error={make.error} />
      {hook?.signed ? (
        <>
          <div className="details-row">
            <span className="details-label">{t('ruleHook.address')}</span>
            <span>
              <code>{hook.address}</code> <span className="lozenge">{t('ruleHook.signed')}</span>
            </span>
          </div>
          <div className="details-row">
            <span className="details-label">{t('ruleHook.refused')}</span>
            <span>{t('ruleHook.refusedCount', { count: hook.refused_this_hour })}</span>
          </div>
          <div className="details-row">
            <span className="details-label">{t('ruleHook.secret')}</span>
            <span>
              <button type="button" disabled={make.isPending} onClick={() => make.mutate({ signed: true })}>
                {t('ruleHook.newSecret')}
              </button>{' '}
              <ConfirmButton
                label={t('ruleHook.newAddress')}
                message={t('ruleHook.newAddressConfirm')}
                onConfirm={() => make.mutate({ signed: true, new_address: true })}
              />
            </span>
          </div>
          <p className="muted">{t('ruleHook.signedHelp')}</p>
        </>
      ) : hook ? (
        <Notice kind="warning" title={t('ruleHook.unsignedTitle')} actions={makeSigned}>
          {t('ruleHook.unsignedHelp')}
        </Notice>
      ) : (
        <>
          <p className="muted">{t('ruleHook.noneHelp')}</p>
          {makeSigned}
        </>
      )}
      {made && (
        <Dialog title={t('ruleHook.shownTitle')} onClose={() => setMade(null)}>
          <p>{t('ruleHook.shownOnce')}</p>
          <p className="details-label">{t('ruleHook.address')}</p>
          <p>
            <code>{made.address}</code>
          </p>
          <p className="details-label">{t('ruleHook.secret')}</p>
          <p>
            <code>{made.secret}</code>
          </p>
          <p className="muted">
            {t('ruleHook.headers')} <GuideLink path={HOOKS_GUIDE}>{t('ruleHook.guide')}</GuideLink>
          </p>
          <div className="dialog-actions">
            <button type="button" className="primary" onClick={() => setMade(null)}>
              {t('common.close')}
            </button>
          </div>
        </Dialog>
      )}
    </section>
  );
}
