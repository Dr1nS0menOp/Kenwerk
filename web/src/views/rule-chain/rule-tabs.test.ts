// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { RULE_TABS, ruleTabAddress, ruleTabNamed, staysOnRule } from './rule-tabs';

describe('the addresses of the tabs of a rule', () => {
  it('puts Rule at the address of the rule and the others under it', () => {
    expect(RULE_TABS.map((tab) => ruleTabAddress('r1', tab))).toEqual([
      '/rules/r1',
      '/rules/r1/runs',
      '/rules/r1/settings',
    ]);
  });

  it('names a tab by the last part of its address, and Rule by none', () => {
    expect(ruleTabNamed('runs')).toBe('runs');
    expect(ruleTabNamed('settings')).toBe('settings');
    expect(ruleTabNamed('rule')).toBeNull();
    expect(ruleTabNamed('new')).toBeNull();
    expect(ruleTabNamed(undefined)).toBeNull();
  });
});

describe('staying on the screen of a rule', () => {
  it('lets every tab of the rule through, with or without a query', () => {
    expect(staysOnRule('/rules/r1', 'r1')).toBe(true);
    expect(staysOnRule('/rules/r1/runs', 'r1')).toBe(true);
    expect(staysOnRule('/rules/r1/runs?status=failed&period=7', 'r1')).toBe(true);
    expect(staysOnRule('/rules/r1/settings#where', 'r1')).toBe(true);
  });

  it('holds back every other address, the tabs of another rule included', () => {
    expect(staysOnRule('/rules/r2/runs', 'r1')).toBe(false);
    expect(staysOnRule('/rules/r1/other', 'r1')).toBe(false);
    expect(staysOnRule('/rules/r1/runs/extra', 'r1')).toBe(false);
    expect(staysOnRule('/spaces/ABC/settings/automation', 'r1')).toBe(false);
    expect(staysOnRule('', 'r1')).toBe(false);
  });
});
