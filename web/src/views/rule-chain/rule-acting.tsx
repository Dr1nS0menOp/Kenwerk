// SPDX-License-Identifier: Apache-2.0
// Where a rule acts, the account it acts as and its incoming address (spec 121, wave AU2, PLT-171).
// Spec 091 kept these in the settings of the trigger; they are the rule's own settings, so the Settings
// tab holds them, and a rule that is not saved yet, which has no tabs, shows them with its details.
import type { SetStateAction } from 'react';
import { useTranslation } from 'react-i18next';
import type { Rule } from '../rule-definition';
import { ScopePart } from '../rules';
import { HookAddress } from './hook-address';
import { toDefinition, type Chain } from './chain-model';

export function ActingFields({
  chain,
  onChange,
  spaceId,
  saved,
}: {
  chain: Chain;
  onChange: (next: SetStateAction<Chain>) => void;
  /** The space the rule is kept in, or null for a rule of the instance. */
  spaceId: string | null;
  saved: Rule | null;
}) {
  const { t } = useTranslation();
  const incoming = chain.cards[0]?.kind === 'trigger' && chain.cards[0].trigger.kind === 'incoming';
  return (
    <>
      {spaceId === null ? (
        <ScopePart
          definition={toDefinition(chain)}
          onChange={(next) => onChange((c) => ({ ...c, spaces: next.spaces }))}
        />
      ) : (
        <div className="details-row">
          <span className="details-label">{t('ruleChain.actsIn')}</span>
          <span>{t('ruleChain.thisSpace')}</span>
        </div>
      )}
      <div className="details-row">
        <span className="details-label">{t('ruleChain.actsAs')}</span>
        <span>
          {saved ? t('ruleChain.actsAsAccount', { name: saved.owner_name }) : t('ruleChain.actsAsYou')}
        </span>
      </div>
      {incoming &&
        (!saved ? (
          <p className="muted">{t('ruleChain.hookAfterSave')}</p>
        ) : saved.you_hold ? (
          <HookAddress rule={saved} />
        ) : (
          <p className="muted">{t('ruleChain.hookHolderOnly')}</p>
        ))}
    </>
  );
}
