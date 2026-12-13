// SPDX-License-Identifier: Apache-2.0
// The line under the row of filters of a table of runs, shared by the Run log of the Automation
// screen and the Runs tab of one rule (PLT-119, PLT-170).
import type { TFunction } from 'i18next';
import type { RunCountLine } from './automation-model';

/** Which rows are shown, out of how many, in words; nothing while there is no run at all. */
export function runCountWords(t: TFunction, line: RunCountLine): string | undefined {
  switch (line.key) {
    case 'none':
      return undefined;
    case 'all':
      return t('automation.runsAll', { count: line.shown });
    case 'capped':
      return t('automation.runsCapped', { shown: line.shown, total: line.total });
    default:
      return t('automation.runsSome', { shown: line.shown, total: line.total });
  }
}
