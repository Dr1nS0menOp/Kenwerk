// SPDX-License-Identifier: Apache-2.0
// The Automation screen's addresses, the parameters its tabs send and its small decisions, apart
// from how it is drawn (spec 121, wave AU3, PLT-105 to PLT-128).
import { queryOf } from '../../components/list-address';
import { PERIODS, dateOnly, periodDays, type Period } from '../period';
import type { Rule } from '../rule-definition';

export const TABS = ['rules', 'runs', 'templates', 'usage'] as const;
export type AutomationTab = (typeof TABS)[number];

/** The address of a tab under the address of the screen; Rules sits at the screen's own (PLT-107). */
export function tabAddress(base: string, tab: AutomationTab): string {
  return tab === 'rules' ? base : `${base}/${tab}`;
}

/** The tab a last part of an address names. Rules has no part of its own, and `new` is not a tab. */
export function tabNamed(part: string | undefined): AutomationTab | null {
  const named = TABS.find((tab) => tab === part);
  return named && named !== 'rules' ? named : null;
}

/** The parameters of the list of rules, in the address and to the server (PLT-111, PLT-115). */
export const RULE_PARAMS = ['q', 'place', 'owner', 'action', 'trigger', 'label', 'sort'];
export const RULE_SORT_DEFAULT = 'name';
/** The parameters of the run log in the address; the period is the next three. */
export const RUN_PARAMS = ['rule', 'status', 'run', 'trigger', 'action'];
export const PERIOD_PARAMS = ['period', 'from', 'to'];
export const USAGE_SORT_DEFAULT = 'steps';

export type PeriodChoice = Period | 'range';
export const PERIOD_CHOICES: readonly PeriodChoice[] = [...PERIODS, 'range'];
export const DEFAULT_PERIOD: Period = '30';

export interface ChosenPeriod {
  choice: PeriodChoice;
  from: string;
  to: string;
}

const DAY_PATTERN = /^\d{4}-\d{2}-\d{2}$/;

function validDay(raw: string | null): string | null {
  if (!raw || !DAY_PATTERN.test(raw)) return null;
  const at = new Date(`${raw}T00:00:00Z`);
  return Number.isNaN(at.getTime()) || dateOnly(at) !== raw ? null : raw;
}

/**
 * The days a tab's period names (PLT-009, PLT-119, PLT-125): one of the periods of the list, or a
 * range of two days of which either may be left out. A value it does not understand gives the
 * last 30 days, so a copied address never opens an empty screen.
 */
export function periodOfAddress(params: URLSearchParams, now: Date): ChosenPeriod {
  const standard = periodDays(DEFAULT_PERIOD, now);
  const named = params.get('period') ?? DEFAULT_PERIOD;
  if (named === 'range') {
    const from = validDay(params.get('from')) ?? standard.from;
    const to = validDay(params.get('to')) ?? standard.to;
    return from <= to ? { choice: 'range', from, to } : { choice: 'range', ...standard };
  }
  const known = PERIODS.find((p) => p === named) ?? DEFAULT_PERIOD;
  return { choice: known, ...periodDays(known, now) };
}

/** The query of the list of rules: the filters that are set, nothing else. */
export function rulesQuery(params: URLSearchParams): string {
  return queryOf(params, RULE_PARAMS);
}

/**
 * The query of a page of the run log. The period is always sent, so a log that keeps longer than
 * 30 days still shows the 30 days the person sees named. `cursor` asks for the page after one.
 */
export function runsQuery(params: URLSearchParams, now: Date, cursor?: string): string {
  const out = new URLSearchParams(queryOf(params, RUN_PARAMS));
  const days = periodOfAddress(params, now);
  out.set('since', days.from);
  out.set('until', days.to);
  if (cursor) out.set('cursor', cursor);
  return out.toString();
}

/**
 * The query of a page of the runs of one rule: the status, the period and a cursor. The rule is in
 * the address of the route, so the other parameters of the run log do not apply (PLT-170).
 */
export function ruleRunsQuery(params: URLSearchParams, now: Date, cursor?: string): string {
  const out = new URLSearchParams(queryOf(params, ['status']));
  const days = periodOfAddress(params, now);
  out.set('since', days.from);
  out.set('until', days.to);
  if (cursor) out.set('cursor', cursor);
  return out.toString();
}

/** The query of the usage figures: whole days, both included. */
export function usageQuery(params: URLSearchParams, now: Date): string {
  const days = periodOfAddress(params, now);
  return new URLSearchParams({ from: days.from, to: days.to }).toString();
}

/** Why a switch cannot be pressed, in a word the screen turns into a sentence. */
export type SwitchReason = 'problems' | 'held' | 'paused' | 'read_only';

export interface SwitchState {
  /** What the switch shows. */
  on: boolean;
  /** Whether it can be pressed. */
  enabled: boolean;
  reason?: SwitchReason;
  /** How many things still need fixing, for the reason `problems`. */
  count?: number;
}

/**
 * What the switch of a rule in the list does (PLT-113). Turning off is always possible for whoever
 * may change the rule at all; turning on is for the holder (specs 092, 093) and only of a rule
 * that fits its steps (PLT-078). A rule paused at its limit shows off and starts again when
 * its holder turns it on, because saving a rule clears the pause. A rule that is only read shows
 * its state and cannot be changed.
 */
export function switchState(rule: Rule): SwitchState {
  const on = rule.enabled && !rule.paused_at;
  if (rule.read_only) return { on, enabled: false, reason: 'read_only' };
  if (on) return { on, enabled: true };
  if (!rule.you_hold) return { on, enabled: false, reason: 'held' };
  if (rule.problems.length > 0)
    return { on, enabled: false, reason: 'problems', count: rule.problems.length };
  return rule.paused_at ? { on, enabled: true, reason: 'paused' } : { on, enabled: true };
}

/**
 * Whether pressing the switch of a rule must first ask the holder to confirm: it does when the press
 * would put a dangerous step to work, which is switching a rule on and starting one again after a pause
 * (PLT-178), and when someone else changed the rule since its holder last switched it on, so the holder
 * looks at its steps first (spec 121, D134). Turning a rule off asks nothing. The server judges either way.
 */
export function needsConfirmingFirst(rule: Rule): boolean {
  const asks = (rule.dangerous_steps ?? []).length > 0 || rule.changed_by_other_at !== null;
  return !switchState(rule).on && asks;
}

/** What a place filter offers: the values, and the one that holds while the address names none (PLT-115). */
export interface PlaceChoices {
  values: string[];
  fallback: string;
}

/**
 * Where a rule acts, as a filter. In the settings of a space the standard is this space, which
 * lists everything that acts there: its own rules and those of the instance that reach it
 * (PLT-116). In the administration it is all rules. Choosing the standard takes the parameter away.
 */
export function placeChoices(where: 'space' | 'admin'): PlaceChoices {
  return where === 'space'
    ? { values: ['here', 'space', 'instance'], fallback: 'here' }
    : { values: ['all', 'instance'], fallback: 'all' };
}

/** How long a run took, in the unit that fits it; the screen turns it into words. */
export type Took =
  | { unit: 'ms'; value: number }
  | { unit: 's'; value: number }
  | { unit: 'min'; value: number; seconds: number };

const MS_PER_SECOND = 1000;
const SECONDS_PER_MINUTE = 60;
const WHOLE_SECONDS_FROM = 10;

export function tookParts(ms: number | null): Took | null {
  if (ms === null) return null;
  if (ms < MS_PER_SECOND) return { unit: 'ms', value: ms };
  const seconds = ms / MS_PER_SECOND;
  if (seconds < SECONDS_PER_MINUTE) {
    return {
      unit: 's',
      value: seconds < WHOLE_SECONDS_FROM ? Math.round(seconds * 10) / 10 : Math.round(seconds),
    };
  }
  const whole = Math.round(seconds);
  return { unit: 'min', value: Math.floor(whole / SECONDS_PER_MINUTE), seconds: whole % SECONDS_PER_MINUTE };
}

export type RunCountLine =
  | { key: 'none' }
  | { key: 'all'; shown: number }
  | { key: 'some'; shown: number; total: number }
  | { key: 'capped'; shown: number; total: number };

/** The line above the run table that says which rows are shown, out of how many (PLT-119). */
export function runCountLine(shown: number, total: number, capped: boolean): RunCountLine {
  if (total === 0) return { key: 'none' };
  if (capped) return { key: 'capped', shown, total };
  return shown >= total ? { key: 'all', shown } : { key: 'some', shown, total };
}
