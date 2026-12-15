// SPDX-License-Identifier: Apache-2.0
// Starting a rule from the Automation screen: with the chain of cards the editor opens at once, with
// the form the rule is made first (spec 091, the part `rule_cards`).
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { api } from '../../api';
import { useCapabilities } from '../../capabilities';
import { navigate } from '../../router';
import { EMPTY_RULE, RULE_TEMPLATES, ruleListPath, type Definition, type Rule } from '../rule-definition';
import { templateLink } from './templates-model';
import { whereBase, whereSpaceId, type Where } from './automation-where';

/** Starts an empty rule, or one from a template of the library when its key is given. */
export function useStartRule(where: Where) {
  const { t } = useTranslation();
  const cards = useCapabilities().rule_cards;
  const base = whereBase(where);
  const make = useMutation({
    mutationFn: (v: { name: string; definition: Definition; fromTemplate?: string }) =>
      api.post<Rule>(ruleListPath(whereSpaceId(where)), {
        name: v.name,
        enabled: false,
        definition: v.definition,
        ...(v.fromTemplate ? { from_template: v.fromTemplate } : {}),
      }),
    onSuccess: (rule) => navigate(`/rules/${rule.id}`),
  });
  const start = (templateKey?: string) => {
    if (cards) {
      navigate(templateKey ? templateLink(base, templateKey) : `${base}/new`);
      return;
    }
    const template = RULE_TEMPLATES.find((candidate) => candidate.key === templateKey);
    make.mutate(
      template
        ? {
            name: t(`rules2.template_${template.key}`),
            definition: template.definition,
            fromTemplate: template.key,
          }
        : { name: t('rules2.newName'), definition: EMPTY_RULE },
    );
  };
  return { start, error: make.error, cards };
}
