// SPDX-License-Identifier: Apache-2.0
// The usage figures of the Automation screen as the server gives them (spec 121, PLT-125 to
// PLT-127), and the small decisions about how they are told.
import { sortRows } from '../../components/sort-table';
import { dateOnly } from '../period';

export interface UsedRule {
  id: string;
  name: string;
  space_id: string | null;
  enabled: boolean;
  paused: boolean;
  owner_id: string;
  owner_name: string;
  runs: number;
  /** The steps that ran. */
  steps: number;
  /** The most runs the rule had in one clock hour of the period, without those started by hand. */
  peak_hour: number;
}

export interface Usage {
  computed_at: string;
  from: string;
  to: string;
  /** The moment of the oldest run still kept, or null while there is none. */
  kept_from: string | null;
  /** The limit of runs of a rule in an hour (PLT-032). */
  limit: number;
  runs: number;
  steps: number;
  rules: UsedRule[];
}

/** From this share of its limit on, a rule stands out, so it is seen before it pauses. */
const NEAR_LIMIT_SHARE = 0.8;

export type LimitState = 'fine' | 'near' | 'reached';

export function limitState(peak: number, limit: number): LimitState {
  if (limit <= 0) return 'fine';
  if (peak >= limit) return 'reached';
  return peak >= limit * NEAR_LIMIT_SHARE ? 'near' : 'fine';
}

const VALUES: Record<string, (rule: UsedRule) => string | number> = {
  rule: (rule) => rule.name,
  steps: (rule) => rule.steps,
  runs: (rule) => rule.runs,
  peak: (rule) => rule.peak_hour,
  owner: (rule) => rule.owner_name,
  on: (rule) => Number(rule.enabled && !rule.paused),
};

/** The ranking sorted by a column, ties by name, so it never shuffles. A column it does not know leaves it as it is. */
export function rankRules(rules: UsedRule[], column: string, ascending: boolean): UsedRule[] {
  const value = VALUES[column];
  if (!value) return rules;
  const byName = sortRows(rules, (rule) => rule.name, true);
  return sortRows(byName, value, ascending);
}

/**
 * The first day the figures are counted from when the period starts before the log does: the
 * runs are kept for a while only, so a longer period is counted from the first day kept.
 */
export function keptNote(from: string, keptFrom: string | null): string | null {
  if (!keptFrom) return null;
  const first = dateOnly(new Date(keptFrom));
  return from < first ? first : null;
}
