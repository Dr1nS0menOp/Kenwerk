// SPDX-License-Identifier: Apache-2.0
// Exporting rules to a file and importing them from one (PLT-034, PLT-106). A file holds a name
// and a definition for each rule and nothing of who owns it or which account it acts as, so a rule
// can be given to another instance without giving anything of this one.
import type { Definition } from '../rule-definition';

export interface RuleFile {
  name: string;
  definition: Definition;
}

/** The text of a file: one rule as an object, as it always was, several as a list. */
export function rulesFileText(rules: RuleFile[]): string {
  const clean = rules.map((rule) => ({ name: rule.name, definition: rule.definition }));
  return JSON.stringify(clean.length === 1 ? clean[0] : clean, null, 2);
}

function isRuleFile(value: unknown): value is RuleFile {
  if (typeof value !== 'object' || value === null) return false;
  const rule = value as Record<string, unknown>;
  return (
    typeof rule.name === 'string' &&
    rule.name !== '' &&
    typeof rule.definition === 'object' &&
    rule.definition !== null
  );
}

/** Why a file is refused; the screen turns the reason into words for the person. */
export class RulesFileError extends Error {
  constructor(readonly reason: 'not_json' | 'not_rules') {
    super(reason);
  }
}

/** The rules a file holds. It throws a `RulesFileError` on a file that holds none. */
export function parseRulesFile(text: string): RuleFile[] {
  let parsed: unknown;
  try {
    parsed = JSON.parse(text);
  } catch {
    throw new RulesFileError('not_json');
  }
  const list = Array.isArray(parsed) ? parsed : [parsed];
  if (list.length === 0 || !list.every(isRuleFile)) throw new RulesFileError('not_rules');
  return list.map((rule) => ({ name: rule.name, definition: rule.definition }));
}

/** Gives the browser a file to save. */
export function saveRulesFile(rules: RuleFile[], fileName: string): void {
  const link = document.createElement('a');
  link.href = URL.createObjectURL(new Blob([rulesFileText(rules)], { type: 'application/json' }));
  link.download = `${fileName}.json`;
  link.click();
  URL.revokeObjectURL(link.href);
}
