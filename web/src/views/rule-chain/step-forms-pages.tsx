// SPDX-License-Identifier: Apache-2.0
// The settings of the steps that change a page's review date, its comments or its place in the
// archive (spec 121, PLT-176). Apart from step-forms.tsx so the two stay small.
import { useTranslation } from 'react-i18next';
import { Field } from '../../components/ui';
import { COMMENT_MODES, REVIEW_MODES, type RuleAction } from '../rule-definition';

/** The most days ahead a review date may be set, as the server allows it. */
const MAX_REVIEW_DAYS = 3650;

interface PageStepProps {
  action: RuleAction;
  set: (part: Partial<RuleAction>) => void;
  errorOf: (field: string) => string | undefined;
  required: (label: string) => string;
}

/** The fields of a review date: set it some days ahead, or clear it. */
function ReviewFields({ action, set, errorOf, required }: PageStepProps) {
  const { t } = useTranslation();
  return (
    <>
      <Field label={required(t('ruleChain.field.review'))} error={errorOf('mode')}>
        <select
          value={action.mode ?? ''}
          aria-invalid={!!errorOf('mode')}
          onChange={(e) => set({ mode: e.target.value || undefined, days: undefined })}
        >
          <option value="">{t('ruleChain.chooseReview')}</option>
          {REVIEW_MODES.map((mode) => (
            <option key={mode} value={mode}>
              {t(`ruleChain.review_${mode}`)}
            </option>
          ))}
        </select>
      </Field>
      {action.mode === 'set' && (
        <Field
          label={required(t('ruleChain.field.reviewDays'))}
          help={t('ruleChain.reviewDaysHelp', { max: MAX_REVIEW_DAYS })}
          error={errorOf('days')}
        >
          <input
            type="number"
            min={1}
            max={MAX_REVIEW_DAYS}
            value={action.days ?? ''}
            aria-invalid={!!errorOf('days')}
            onChange={(e) => set({ days: e.target.value === '' ? undefined : Number(e.target.value) })}
          />
        </Field>
      )}
    </>
  );
}

/** The fields of a page's comments: close them, or open them again. */
function CommentFields({ action, set, errorOf, required }: PageStepProps) {
  const { t } = useTranslation();
  return (
    <Field label={required(t('ruleChain.field.comments'))} error={errorOf('mode')}>
      <select
        value={action.mode ?? ''}
        aria-invalid={!!errorOf('mode')}
        onChange={(e) => set({ mode: e.target.value || undefined })}
      >
        <option value="">{t('ruleChain.chooseComments')}</option>
        {COMMENT_MODES.map((mode) => (
          <option key={mode} value={mode}>
            {t(`ruleChain.comments_${mode}`)}
          </option>
        ))}
      </select>
    </Field>
  );
}

/** The settings of a step of these types: set a review date, close comments, ask for approval, unarchive. */
export function PageStepFields(props: PageStepProps) {
  const { t } = useTranslation();
  switch (props.action.type) {
    case 'set_review':
      return <ReviewFields {...props} />;
    case 'comments_closed':
      return <CommentFields {...props} />;
    case 'unarchive':
      return (
        <details className="explain">
          <summary>{t('ruleChain.howItWorks')}</summary>
          <p>{t('ruleChain.explainUnarchive')}</p>
        </details>
      );
    case 'ask_approval':
      return (
        <details className="explain">
          <summary>{t('ruleChain.howItWorks')}</summary>
          <p>{t('ruleChain.explainApproval')}</p>
        </details>
      );
    default:
      return null;
  }
}
