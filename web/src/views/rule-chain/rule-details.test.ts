// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import {
  NEW_RULE_DETAILS,
  detailsBody,
  detailsOf,
  labelsOf,
  sameDetails,
  type RuleDetails,
} from './rule-details';
import { OFFERED_EVENT_TRIGGERS, TASK_TRIGGERS, EVENT_TRIGGERS, type Rule } from '../rule-definition';
import { CATALOGUE } from '../automation/catalogue-for-tests';

const saved = (change: Partial<Rule> = {}): Rule =>
  ({
    description: 'Tells the owner',
    labels: ['b-label', 'a-label'],
    who_may_change: 'managers',
    failure_notice: 'every',
    you_hold: true,
    ...change,
  }) as Rule;

const details = (change: Partial<RuleDetails> = {}): RuleDetails => ({ ...NEW_RULE_DETAILS, ...change });

describe('the labels typed into a rule', () => {
  it('are cleaned like the server writes them: small letters, dashes, once each, in order', () => {
    expect(labelsOf(' Zeta , alpha  beta,, ALPHA beta ,')).toEqual(['alpha-beta', 'zeta']);
    expect(labelsOf('   ')).toEqual([]);
  });
});

describe('the details of a rule', () => {
  it('start for a new rule with only the owner changing it and the first failure told', () => {
    expect(detailsOf(null)).toEqual(NEW_RULE_DETAILS);
    expect(NEW_RULE_DETAILS.whoMayChange).toBe('owner');
    expect(NEW_RULE_DETAILS.failureNotice).toBe('first');
  });
  it('are read from the saved rule, with the labels as one line', () => {
    expect(detailsOf(saved())).toEqual({
      description: 'Tells the owner',
      labels: 'b-label, a-label',
      whoMayChange: 'managers',
      failureNotice: 'every',
    });
  });
  it('count as unchanged when only spacing, case or order of the labels differ', () => {
    expect(sameDetails(details({ labels: 'a, b' }), details({ labels: ' B,a ' }))).toBe(true);
    expect(sameDetails(details({ description: 'x ' }), details({ description: 'x' }))).toBe(true);
  });
  it('count as changed when a word, a label, who may change or the failure notice differs', () => {
    expect(sameDetails(details(), details({ description: 'x' }))).toBe(false);
    expect(sameDetails(details(), details({ labels: 'x' }))).toBe(false);
    expect(sameDetails(details(), details({ whoMayChange: 'managers' }))).toBe(false);
    expect(sameDetails(details(), details({ failureNotice: 'never' }))).toBe(false);
  });
});

describe('what a save sends of the details', () => {
  const all = details({ description: 'x', labels: 'b, a', whoMayChange: 'managers', failureNotice: 'never' });
  it('is all four for a new rule and for the holder', () => {
    const expected = {
      description: 'x',
      labels: ['a', 'b'],
      who_may_change: 'managers',
      failure_notice: 'never',
    };
    expect(detailsBody(all, null)).toEqual(expected);
    expect(detailsBody(all, saved({ you_hold: true }))).toEqual(expected);
  });
  it('is the description and the labels only for someone who changes a rule they do not hold', () => {
    expect(detailsBody(all, saved({ you_hold: false }))).toEqual({ description: 'x', labels: ['a', 'b'] });
  });
});

describe('the triggers a rule offers (PLT-059, PLT-060)', () => {
  it('leave out the former ones, which old rules keep, and offer the new ones', () => {
    for (const former of ['attachment.added', 'attachment.removed', 'task.ticked', 'task.reopened']) {
      expect(EVENT_TRIGGERS).toContain(former);
      expect(OFFERED_EVENT_TRIGGERS).not.toContain(former);
    }
    for (const added of [
      'database.created',
      'folder.created',
      'task.changed',
      'attachment.added_page',
      'attachment.added_post',
      'attachment.removed_page',
      'attachment.removed_post',
    ]) {
      expect(OFFERED_EVENT_TRIGGERS).toContain(added);
    }
  });
  it('treat the three task triggers as one choice', () => {
    expect(TASK_TRIGGERS).toEqual(['task.ticked', 'task.reopened', 'task.changed']);
  });
});

describe('the templates (PLT-086)', () => {
  it('start only from a trigger that is offered, the schedule, or the button', () => {
    for (const template of CATALOGUE) {
      const kind = template.definition.trigger.kind;
      expect(['schedule', 'manual', 'incoming'].includes(kind) || OFFERED_EVENT_TRIGGERS.includes(kind)).toBe(
        true,
      );
    }
  });
  it('hold the earlier ones and the new ones, each once', () => {
    const keys = CATALOGUE.map((t) => t.key);
    for (const key of [
      'newOwner',
      'archiveInactive',
      'replaceLabel',
      'ownerOnMove',
      'restrictOnMove',
      'labelByPeople',
      'sendPublished',
      'readyForReview',
    ]) {
      expect(keys.filter((k) => k === key)).toHaveLength(1);
    }
  });
});
