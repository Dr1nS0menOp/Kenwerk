// SPDX-License-Identifier: Apache-2.0
// The fields of the details of a rule (spec 121, wave AU11, PLT-079, PLT-080, PLT-082, PLT-084): what it is
// for, its labels, who may change it, and what a failed run tells its owner. The Settings tab and the
// details card of the summary both show them, so a rule is described the same way wherever it is made.
import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { IconLock } from '../../components/icons';
import { Field } from '../../components/ui';
import { CHANGE_WHO, FAILURE_NOTICES } from '../rule-definition';
import type { RuleDetails } from './rule-details';

const MAX_DESCRIPTION = 1000;
const ICON_SIZE = 16;

export function RuleDetailsFields({
  details,
  onChange,
  mayDescribe,
  mayChooseHow,
}: {
  details: RuleDetails;
  onChange: (next: RuleDetails) => void;
  /** The description and the labels: whoever may change the rule. */
  mayDescribe: boolean;
  /** Who may change it and what a failure tells the owner: the holder, or whoever makes the rule. */
  mayChooseHow: boolean;
}) {
  const { t } = useTranslation();
  const group = useId();
  return (
    <>
      <Field label={t('ruleDetails.description')} help={t('ruleDetails.descriptionHelp')}>
        <textarea
          rows={5}
          maxLength={MAX_DESCRIPTION}
          value={details.description}
          disabled={!mayDescribe}
          onChange={(e) => onChange({ ...details, description: e.target.value })}
        />
      </Field>
      <Field label={t('ruleDetails.labels')} help={t('ruleDetails.labelsHelp')}>
        <input
          value={details.labels}
          disabled={!mayDescribe}
          onChange={(e) => onChange({ ...details, labels: e.target.value })}
        />
      </Field>
      <fieldset className="choices" disabled={!mayChooseHow}>
        <legend>
          <IconLock size={ICON_SIZE} /> {t('ruleDetails.whoMayChange')}
        </legend>
        {CHANGE_WHO.map((who) => (
          <label key={who} className="check">
            <input
              type="radio"
              name={`${group}-who`}
              checked={details.whoMayChange === who}
              onChange={() => onChange({ ...details, whoMayChange: who })}
            />
            <span>
              {t(`ruleDetails.who_${who}`)}
              <span className="muted"> {t(`ruleDetails.who_${who}_help`)}</span>
            </span>
          </label>
        ))}
      </fieldset>
      <fieldset className="choices" disabled={!mayChooseHow}>
        <legend>{t('ruleDetails.failureNotice')}</legend>
        {FAILURE_NOTICES.map((notice) => (
          <label key={notice} className="check">
            <input
              type="radio"
              name={`${group}-notice`}
              checked={details.failureNotice === notice}
              onChange={() => onChange({ ...details, failureNotice: notice })}
            />
            <span>{t(`ruleDetails.notice_${notice}`)}</span>
          </label>
        ))}
      </fieldset>
      {!mayChooseHow && <p className="muted">{t('ruleDetails.holderChooses')}</p>}
    </>
  );
}
