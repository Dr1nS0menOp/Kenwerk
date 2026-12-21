// SPDX-License-Identifier: Apache-2.0
// Starting a rule from the Automation screen: with the chain of cards the editor opens at once, with
// the form the rule is made first (spec 091, the part `rule_cards`). A rule from a template is made
// by the server from its catalogue: the request names the template, never its steps (PLT-190).
import { useMutation } from '@tanstack/react-query';
import { useTranslation } from 'react-i18next';
import { api } from '../../api';
import { useCapabilities } from '../../capabilities';
import { navigate } from '../../router';
import { EMPTY_RULE, ruleListPath, type Rule } from '../rule-definition';
import { templateLink } from './templates-model';
import { whereBase, whereSpaceId, type Where } from './automation-where';

/** Starts an empty rule, or one from a template of the library when its key is given. */
export function useStartRule(where: Where) {
  const { t } = useTranslation();
  const cards = useCapabilities().rule_cards;
  const base = whereBase(where);
  const make = useMutation({
    mutationFn: (templateKey?: string) =>
      api.post<Rule>(
        ruleListPath(whereSpaceId(where)),
        templateKey
          ? { from_template: templateKey }
          : { name: t('rules2.newName'), enabled: false, definition: EMPTY_RULE },
      ),
    onSuccess: (rule) => navigate(`/rules/${rule.id}`),
  });
  const start = (templateKey?: string) => {
    if (cards) {
      navigate(templateKey ? templateLink(base, templateKey) : `${base}/new`);
      return;
    }
    make.mutate(templateKey);
  };
  return { start, error: make.error, cards };
}
