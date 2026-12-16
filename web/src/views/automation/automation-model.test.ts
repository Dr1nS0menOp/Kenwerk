// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import {
  needsConfirmingFirst,
  periodOfAddress,
  placeChoices,
  rulesQuery,
  runCountLine,
  ruleRunsQuery,
  runsQuery,
  switchState,
  tabAddress,
  tabNamed,
  tookParts,
  usageQuery,
} from './automation-model';
import type { Rule } from '../rule-definition';

const now = new Date('2026-12-07T15:00:00Z');
const params = (query: string) => new URLSearchParams(query);

function rule(change: Partial<Rule> = {}): Rule {
  return {
    id: 'r1',
    space_id: 's1',
    name: 'Label new pages',
    enabled: false,
    definition: { trigger: { kind: 'page.published' }, actions: [] },
    owner_id: 'u1',
    owner_name: 'Amy',
    account_id: 'u1',
    paused_at: null,
    last_run_at: null,
    last_state: '',
    has_hook: false,
    hook: null,
    problems: [],
    you_hold: true,
    you_may_change: true,
    who_may_change: 'owner',
    failure_notice: 'first',
    from_template: '',
    changed_by_other_at: null,
    format: 1,
    dangerous_steps: [],
    gives: 'page',
    definition_hash: '',
    dry_run_at: null,
    dry_run_fresh: false,
    updated_at: '2026-12-01T00:00:00Z',
    labels: [],
    description: '',
    space: null,
    read_only: false,
    ...change,
  };
}

const archive = { step: 1, where: 'step/1', type: 'archive' };

describe('switching a rule on from the list with a dangerous step (PLT-178)', () => {
  it('asks for a try and a confirmation when it is switched on or started again after a pause', () => {
    expect(needsConfirmingFirst(rule({ dangerous_steps: [archive] }))).toBe(true);
    const paused = rule({ enabled: true, paused_at: '2026-12-07T10:00:00Z', dangerous_steps: [archive] });
    expect(needsConfirmingFirst(paused)).toBe(true);
  });
  it('asks the holder to confirm a rule that someone else changed, whatever its steps are', () => {
    const changed = rule({ changed_by_other_at: '2026-12-14T09:00:00Z' });
    expect(needsConfirmingFirst(changed)).toBe(true);
    expect(needsConfirmingFirst({ ...changed, enabled: true })).toBe(false);
  });
  it('lets a rule go off at once, and a rule of safe steps go on at once', () => {
    expect(needsConfirmingFirst(rule({ enabled: true, dangerous_steps: [archive] }))).toBe(false);
    expect(needsConfirmingFirst(rule({ dangerous_steps: [] }))).toBe(false);
  });
});

describe('the tabs of the Automation screen', () => {
  it('give Rules the address of the screen and every other tab its own below it (PLT-107)', () => {
    const base = '/spaces/ENG/settings/automation';
    expect(tabAddress(base, 'rules')).toBe(base);
    expect(tabAddress(base, 'runs')).toBe(`${base}/runs`);
    expect(tabAddress('/admin/automation', 'usage')).toBe('/admin/automation/usage');
  });
  it('name only the tabs that exist, so the address of a new rule is never taken for one', () => {
    expect(tabNamed('templates')).toBe('templates');
    expect(tabNamed('new')).toBeNull();
    expect(tabNamed('rules')).toBeNull();
    expect(tabNamed(undefined)).toBeNull();
  });
});

describe('the period of a tab', () => {
  it('is the last 30 days while the address names none, and says so', () => {
    expect(periodOfAddress(params(''), now)).toEqual({ choice: '30', from: '2026-11-08', to: '2026-12-07' });
  });
  it('is one of the periods of the list, counted back from today', () => {
    expect(periodOfAddress(params('period=7'), now)).toEqual({
      choice: '7',
      from: '2026-12-01',
      to: '2026-12-07',
    });
    expect(periodOfAddress(params('period=year'), now)).toEqual({
      choice: 'year',
      from: '2026-01-01',
      to: '2026-12-07',
    });
  });
  it('is a range of two days, each of which may be left out', () => {
    expect(periodOfAddress(params('period=range&from=2026-11-01&to=2026-11-15'), now)).toEqual({
      choice: 'range',
      from: '2026-11-01',
      to: '2026-11-15',
    });
    expect(periodOfAddress(params('period=range&from=2026-11-20'), now)).toEqual({
      choice: 'range',
      from: '2026-11-20',
      to: '2026-12-07',
    });
  });
  it('falls back to the default for a period it does not know, a day that is none, or a range that ends before it starts', () => {
    const thirty = { choice: '30', from: '2026-11-08', to: '2026-12-07' };
    expect(periodOfAddress(params('period=forever'), now)).toEqual(thirty);
    expect(periodOfAddress(params('period=range&from=yesterday'), now)).toEqual({
      ...thirty,
      choice: 'range',
    });
    expect(periodOfAddress(params('period=range&from=2026-12-05&to=2026-12-01'), now)).toEqual({
      ...thirty,
      choice: 'range',
    });
  });
});

describe('the queries the tabs send', () => {
  it('asks for the runs of one rule by status and period only, and a page after another by its cursor', () => {
    expect(
      ruleRunsQuery(params('status=failed&rule=r2&run=4&trigger=schedule&action=archive&period=7'), now),
    ).toBe('status=failed&since=2026-12-01&until=2026-12-07');
    expect(ruleRunsQuery(params(''), now, 'abc')).toBe('since=2026-11-08&until=2026-12-07&cursor=abc');
  });

  it('sends the rule filters that are set and nothing else', () => {
    expect(rulesQuery(params('q=tag&owner=u1&place=instance&sort=-changed&cursor=zzz&period=7'))).toBe(
      'q=tag&place=instance&owner=u1&sort=-changed',
    );
    expect(rulesQuery(params(''))).toBe('');
  });
  it('sends the run log its period always, so a log that keeps longer still shows 30 days', () => {
    expect(runsQuery(params(''), now)).toBe('since=2026-11-08&until=2026-12-07');
    expect(runsQuery(params('status=failed&run=42&rule=r1&period=7'), now)).toBe(
      'rule=r1&status=failed&run=42&since=2026-12-01&until=2026-12-07',
    );
  });
  it('asks for the page after a page of the run log by its cursor', () => {
    expect(runsQuery(params(''), now, 'abc')).toBe('since=2026-11-08&until=2026-12-07&cursor=abc');
  });
  it('sends the usage its days, both included', () => {
    expect(usageQuery(params('period=90'), now)).toBe('from=2026-09-09&to=2026-12-07');
  });
});

describe('the switch of a rule (PLT-113, PLT-078)', () => {
  it('turns a rule on or off at once when nothing is in the way', () => {
    expect(switchState(rule())).toEqual({ on: false, enabled: true });
    expect(switchState(rule({ enabled: true }))).toEqual({ on: true, enabled: true });
  });
  it('keeps a rule that still needs fixing off, and says how many things need it', () => {
    const problems = [
      { step: 0, message: 'a' },
      { step: 1, message: 'b' },
    ];
    expect(switchState(rule({ problems }))).toEqual({
      on: false,
      enabled: false,
      reason: 'problems',
      count: 2,
    });
  });
  it('lets a rule that is on be turned off although it needs fixing, so it never keeps running', () => {
    expect(switchState(rule({ enabled: true, problems: [{ step: 0, message: 'a' }] }))).toEqual({
      on: true,
      enabled: true,
    });
  });
  it('says that someone else holds a rule that cannot be turned on by whoever is not its holder', () => {
    expect(switchState(rule({ you_hold: false }))).toEqual({ on: false, enabled: false, reason: 'held' });
    expect(switchState(rule({ you_hold: false, enabled: true })).enabled).toBe(true);
  });
  it('shows a rule paused at its limit as off, with the reason, and lets its holder start it again', () => {
    const paused = rule({ enabled: true, paused_at: '2026-12-07T10:00:00Z' });
    expect(switchState(paused)).toEqual({ on: false, enabled: true, reason: 'paused' });
    expect(switchState({ ...paused, you_hold: false })).toEqual({
      on: false,
      enabled: false,
      reason: 'held',
    });
  });
  it('never lets the list switch a rule that is only read there', () => {
    expect(switchState(rule({ read_only: true, enabled: true }))).toEqual({
      on: true,
      enabled: false,
      reason: 'read_only',
    });
  });
});

describe('the places a list may be narrowed to', () => {
  it('holds this space first, which shows what acts there, then its own rules and the instance (PLT-115)', () => {
    expect(placeChoices('space')).toEqual({ values: ['here', 'space', 'instance'], fallback: 'here' });
  });
  it('holds all rules first in the administration, then the instance', () => {
    expect(placeChoices('admin')).toEqual({ values: ['all', 'instance'], fallback: 'all' });
  });
});

describe('how long a run took', () => {
  it('is said in the unit that fits', () => {
    expect(tookParts(null)).toBeNull();
    expect(tookParts(0)).toEqual({ unit: 'ms', value: 0 });
    expect(tookParts(850)).toEqual({ unit: 'ms', value: 850 });
    expect(tookParts(1000)).toEqual({ unit: 's', value: 1 });
    expect(tookParts(3240)).toEqual({ unit: 's', value: 3.2 });
    expect(tookParts(12_800)).toEqual({ unit: 's', value: 13 });
    expect(tookParts(125_000)).toEqual({ unit: 'min', value: 2, seconds: 5 });
  });
});

describe('the line above the run table (PLT-119)', () => {
  it('says which rows are shown out of how many', () => {
    expect(runCountLine(0, 0, false)).toEqual({ key: 'none' });
    expect(runCountLine(7, 7, false)).toEqual({ key: 'all', shown: 7 });
    expect(runCountLine(50, 120, false)).toEqual({ key: 'some', shown: 50, total: 120 });
    expect(runCountLine(50, 10_000, true)).toEqual({ key: 'capped', shown: 50, total: 10_000 });
  });
});
