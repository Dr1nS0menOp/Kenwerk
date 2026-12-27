// SPDX-License-Identifier: Apache-2.0
// The catalogue of templates as the server has it, for the tests of the screen. The file is written
// by a test of the server (internal/automation), which fails when a template changes and the file does not.
// Read through readSharedCases and never by a path from this file: Stryker runs the tests in a copy of
// web/, where such a path leads nowhere and ends the whole run before the first mutant.
import { readSharedCases } from '../../shared-cases';
import type { RuleTemplate } from './rule-templates';

export const CATALOGUE = readSharedCases('internal/automation/testdata/templates.json') as RuleTemplate[];
