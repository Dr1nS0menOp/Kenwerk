// SPDX-License-Identifier: Apache-2.0
// What a rule says about itself besides its steps (spec 121, wave AU11): a description, labels, who
// may change it, and what a failed run tells its owner. They are part of the draft of the screen, so
// Undo and the leave guard know them, and they are sent with the rule on every save.
import type { ChangeWho, FailureNotice, Rule } from '../rule-definition';

export interface RuleDetails {
  description: string;
  /** The labels as typed, separated by commas: the server writes each the one way a label is written. */
  labels: string;
  whoMayChange: ChangeWho;
  failureNotice: FailureNotice;
}

/** What a rule that is not saved yet starts with: only its owner changes it, and the first failure is told. */
export const NEW_RULE_DETAILS: RuleDetails = {
  description: '',
  labels: '',
  whoMayChange: 'owner',
  failureNotice: 'first',
};

export function detailsOf(rule: Rule | null): RuleDetails {
  if (!rule) return NEW_RULE_DETAILS;
  return {
    description: rule.description,
    labels: rule.labels.join(', '),
    whoMayChange: rule.who_may_change,
    failureNotice: rule.failure_notice,
  };
}

/** A label as the server writes it: small letters, and dashes for spaces. */
function cleanLabel(raw: string): string {
  return raw.trim().toLowerCase().split(/\s+/).join('-');
}

/** The labels of a text typed with commas: each cleaned, once, in order, none empty. */
export function labelsOf(text: string): string[] {
  const cleaned = text
    .split(',')
    .map(cleanLabel)
    .filter((label) => label !== '');
  return [...new Set(cleaned)].sort();
}

/** Whether two sets of details say the same, so a rule that was not changed is not marked as changed. */
export function sameDetails(a: RuleDetails, b: RuleDetails): boolean {
  return (
    a.description.trim() === b.description.trim() &&
    labelsOf(a.labels).join('\n') === labelsOf(b.labels).join('\n') &&
    a.whoMayChange === b.whoMayChange &&
    a.failureNotice === b.failureNotice
  );
}

/** The fields of the body of a save that hold the details. */
export interface DetailsBody {
  description?: string;
  labels?: string[];
  who_may_change?: ChangeWho;
  failure_notice?: FailureNotice;
}

/**
 * What a save sends of the details. The holder, and whoever makes the rule, sends all four. Someone
 * who may change a rule they do not hold sends the description and the labels only: the other two are
 * the holder's, and the server refuses a change of them.
 */
export function detailsBody(details: RuleDetails, saved: Rule | null): DetailsBody {
  const body: DetailsBody = { description: details.description, labels: labelsOf(details.labels) };
  if (saved && !saved.you_hold) return body;
  return { ...body, who_may_change: details.whoMayChange, failure_notice: details.failureNotice };
}
