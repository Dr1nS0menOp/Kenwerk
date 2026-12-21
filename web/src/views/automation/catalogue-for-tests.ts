// SPDX-License-Identifier: Apache-2.0
// The catalogue of templates as the server has it, for the tests of the screen. The file is written
// by a test of the server (internal/automation), which fails when a template changes and the file does not.
import { readFileSync } from 'node:fs';
import type { RuleTemplate } from './rule-templates';

export const CATALOGUE: RuleTemplate[] = JSON.parse(
  readFileSync(new URL('../../../../internal/automation/testdata/templates.json', import.meta.url), 'utf8'),
) as RuleTemplate[];
