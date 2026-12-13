// SPDX-License-Identifier: Apache-2.0
// The three tabs of the screen of a saved rule and their addresses (spec 121, wave AU2, PLT-169).

export const RULE_TABS = ['rule', 'runs', 'settings'] as const;
export type RuleTab = (typeof RULE_TABS)[number];

/** The address of a tab of a rule: Rule sits at the rule's own address, the others under it. */
export function ruleTabAddress(ruleId: string, tab: RuleTab): string {
  return tab === 'rule' ? `/rules/${ruleId}` : `/rules/${ruleId}/${tab}`;
}

/** The tab a last part of an address names. Rule has no part of its own. */
export function ruleTabNamed(part: string | undefined): RuleTab | null {
  const named = RULE_TABS.find((tab) => tab === part);
  return named && named !== 'rule' ? named : null;
}

/**
 * Whether going to an address stays on the screen of this rule, on any of its tabs, whatever the
 * query. The draft belongs to the screen and not to a tab, so moving between the tabs keeps the
 * changes and asks nothing; only leaving the screen asks (spec 121, D9).
 */
export function staysOnRule(to: string, ruleId: string): boolean {
  const path = to.split(/[?#]/, 1)[0] ?? '';
  return RULE_TABS.some((tab) => path === ruleTabAddress(ruleId, tab));
}
