// SPDX-License-Identifier: Apache-2.0
// The run log as `GET /spaces/{id}/runs` and `GET /admin/runs` give it (internal/automation/runlog.go),
// and the small decisions about how a run is told that need no screen.

export interface LoggedStep {
  index: number;
  /** Where the step stands: "2", or "3.1" for step 1 inside step 3; the pages of a step are asked by it. */
  place?: string;
  action: string;
  state: string;
  note?: string;
  page_id?: string;
  page_title?: string;
  /** The page is one the reader may not see: its title and id are left out. */
  page_hidden?: boolean;
  took_ms?: number;
  /** On a step told by the Runs tab of a rule: how many lines it gathers, and how many named a page. */
  count?: number;
  pages?: number;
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
  /** Of a run of a sweep (PLT-172): the pages it looked at, the steps it took, and why it stopped early. */
  sweep?: SweepCounts;
}

export interface SweepCounts {
  looked_at: number;
  acted: number;
  stopped?: string;
}

export interface RunLogPage {
  runs: LoggedRun[];
  total: number;
  /** The total stopped counting at its cap: there are more runs than it says. */
  total_capped: boolean;
  /** What to ask for the page after this one, or empty. */
  next: string;
}

/** A page of the pages one step of a run acted on, as `GET /rules/{id}/runs/{run}/steps/{place}/pages` gives it. */
export interface RunStepPagesPage {
  pages: LoggedStep[];
  total: number;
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
  'stopped_at_limit',
  'stopped',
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
  'value_not_available',
  'nobody_may_hear',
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

/** A line of the table of a run's steps, and what is to show beside it. */
export interface StepLine {
  step: LoggedStep;
  /** The number the reader sees: from 1, and "4.2" for the second step inside the fourth. */
  label: string;
  /** How many pages the step's place acted on, on the first line of that place and when it told counts. */
  showPages: number;
}

/** The number a person reads for the place of a step: places count from 0, people from 1. */
export function placeLabel(place: string): string {
  return place
    .split('.')
    .map((part) => String(Number(part) + 1))
    .join('.');
}

/**
 * The lines of a run's steps. A step that was told with counts (the Runs tab of a rule) offers
 * "Show each page" once for its place, on the first line of the place, for all the pages of every
 * line of it; a step as the run log of the screen tells it has no counts and offers nothing.
 */
export function stepLines(steps: readonly LoggedStep[]): StepLine[] {
  const pagesOfPlace = new Map<string, number>();
  for (const step of steps) {
    if (step.count !== undefined && step.place) {
      pagesOfPlace.set(step.place, (pagesOfPlace.get(step.place) ?? 0) + (step.pages ?? 0));
    }
  }
  const shown = new Set<string>();
  return steps.map((step) => {
    const label = step.place ? placeLabel(step.place) : String(step.index + 1);
    const first = step.place !== undefined && !shown.has(step.place);
    if (step.place) shown.add(step.place);
    return { step, label, showPages: first && step.place ? (pagesOfPlace.get(step.place) ?? 0) : 0 };
  });
}
