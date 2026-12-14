// SPDX-License-Identifier: Apache-2.0
// The Settings tab of a saved rule (spec 121, wave AU2, PLT-171): the settings form of the design
// standard, one column with small bold labels above the fields. What it changes is the draft of the
// screen, saved by the header strip like everything else.
import { useId, type SetStateAction } from 'react';
import { useTranslation } from 'react-i18next';
import { useQuery } from '@tanstack/react-query';
import { personQuery, PersonPicture } from '../../components/person';
import { Field } from '../../components/ui';
import type { Rule } from '../rule-definition';
import type { Chain } from './chain-model';
import { ActingFields } from './rule-acting';
import type { RuleDetails } from './rule-details';
import { RuleDetailsFields } from './rule-details-fields';
import { SigningSecret, callsAnotherSystem } from './signing-secret';

export function RuleSettingsTab({
  saved,
  chain,
  name,
  details,
  onName,
  onDetails,
  onChange,
}: {
  saved: Rule;
  chain: Chain;
  name: string;
  details: RuleDetails;
  onName: (name: string) => void;
  onDetails: (details: RuleDetails) => void;
  onChange: (next: SetStateAction<Chain>) => void;
}) {
  const { t } = useTranslation();
  const headingId = useId();
  const owner = useQuery({ ...personQuery(saved.owner_id), enabled: saved.owner_id !== '' }).data;
  return (
    <section className="rule-settings" aria-labelledby={headingId}>
      <h2 id={headingId}>{t('ruleSettings.title')}</h2>
      <p className="muted">{t('ruleChain.requiredNote')}</p>
      <Field label={t('ruleChain.nameRequired')}>
        <input value={name} required aria-required="true" onChange={(e) => onName(e.target.value)} />
      </Field>
      <RuleDetailsFields
        details={details}
        onChange={onDetails}
        mayDescribe={saved.you_may_change}
        mayChooseHow={saved.you_hold}
      />
      <div className="details-row">
        <span className="details-label">{t('ruleChain.owner')}</span>
        <span className="details-owner">
          {owner && <PersonPicture person={owner} size="small" />}
          <span>{saved.owner_name}</span>
        </span>
        <span className="muted">{t('ruleChain.ownerTold')}</span>
      </div>
      <ActingFields chain={chain} onChange={onChange} spaceId={saved.space_id} saved={saved} />
      {saved.you_hold && callsAnotherSystem(saved.definition.actions) && <SigningSecret rule={saved} />}
    </section>
  );
}
