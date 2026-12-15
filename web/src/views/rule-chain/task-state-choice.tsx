// SPDX-License-Identifier: Apache-2.0
// The one row of the list of triggers for a task whose state changes (spec 121, wave AU11, PLT-060) is
// settled here: the rule starts when a task is ticked, when it is reopened, or on either.
import { useId } from 'react';
import { useTranslation } from 'react-i18next';
import { TASK_TRIGGERS } from '../rule-definition';

/** The choices in the order a person reads them: either first, as that is what the row says. */
const CHOICES = ['task.changed', 'task.ticked', 'task.reopened'];

export function isTaskTrigger(kind: string): boolean {
  return TASK_TRIGGERS.includes(kind);
}

export function TaskStateChoice({ kind, onChoose }: { kind: string; onChoose: (kind: string) => void }) {
  const { t } = useTranslation();
  const group = useId();
  return (
    <fieldset className="choices">
      <legend>{t('ruleChain.taskState')}</legend>
      {CHOICES.map((choice) => (
        <label key={choice} className="check">
          <input type="radio" name={group} checked={kind === choice} onChange={() => onChoose(choice)} />
          <span>{t(`ruleChain.taskState_${choice.replace('task.', '')}`)}</span>
        </label>
      ))}
    </fieldset>
  );
}
