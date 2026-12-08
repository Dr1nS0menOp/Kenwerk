// SPDX-License-Identifier: Apache-2.0
// The run log as `GET /spaces/{id}/runs` and `GET /admin/runs` give it (internal/automation/runlog.go),
// and the small decisions about how a run is told that need no screen.

export interface LoggedStep {
  index: number;
  action: string;
  state: string;
  note?: string;
  page_id?: string;
  page_title?: string;
  /** The page is one the reader may not see: its title and id are left out. */
  page_hidden?: boolean;
  took_ms?: number;
}

export interface LoggedRun {
  id: string;
  /** The run's own number, from one sequence for every rule; a run from before the numbers began has none. */
  number: number | null;
  rule_id: string;
  rule_name: string;
  rule_space_id: string | null;
  status: string;
  state: string;
  report: string;
  trigger: string;
  page_id?: string;
  page_title: string | null;
  page_hidden: boolean;
  steps: LoggedStep[];
  created_at: string;
  finished_at: string | null;
  took_ms: number | null;
}

export interface RunLogPage {
  runs: LoggedRun[];
  total: number;
  /** The total stopped counting at its cap: there are more runs than it says. */
  total_capped: boolean;
  /** What to ask for the page after this one, or empty. */
  next: string;
}

/** The statuses a run can have, as the run log names them (PLT-120). */
export const RUN_STATUSES = [
  'done',
  'nothing_to_do',
  'partly_failed',
  'failed',
  'paused',
  'running',
] as const;

/** The notes of a step that have words of their own; any other note is left unsaid. */
const KNOWN_NOTES = [
  'conditions_not_met',
  'conditions_need_page',
  'not_visible',
  'gone',
  'other_kind',
  'own_chain',
  'chain_too_long',
  'limit_of_actions',
  'account_may_not',
  'template_asks',
  'template_not_offered',
  'template_not_approved',
] as const;

const FOUND_NOTE = /^(\d+) found$/;

export type StepNote = { key: 'found'; count: number } | { key: (typeof KNOWN_NOTES)[number] };

/**
 * What a step's note says: a count of the pages found, or a reason with words of its own. A code
 * this screen has no words for is not shown, so an error code never reaches the page as it is.
 */
export function stepNote(note: string | undefined): StepNote | null {
  if (!note) return null;
  const found = FOUND_NOTE.exec(note);
  if (found?.[1]) return { key: 'found', count: Number(found[1]) };
  const known = KNOWN_NOTES.find((k) => k === note);
  return known ? { key: known } : null;
}
