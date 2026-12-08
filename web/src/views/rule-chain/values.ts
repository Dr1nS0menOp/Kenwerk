// SPDX-License-Identifier: Apache-2.0
// The values a step may write into its texts (spec 121): which the picker shows for a search and a
// kind, how they are grouped, and how one goes into a text. Pure, so each rule is tested. The
// server's check says which values exist for a step; nothing here knows a value by name.
import type { RuleValue } from '../rule-definition';

/** The key of the words of a value in the locale file: page.title is ruleChain.value.page_title. */
export function valueKey(name: string): string {
  return `ruleChain.value.${name.replace('.', '_')}`;
}

export interface ValueFilter {
  query: string;
  /** The kind to keep, or '' for every kind. */
  kind: string;
}

/** The kinds of the values, each once, in the order the values come. */
export function kindsOf(values: RuleValue[]): string[] {
  return [...new Set(values.map((v) => v.kind))];
}

/**
 * The values that fit a search: every word of the query is part of the value's words or of the
 * placeholder as it is written, whatever the case. A kind narrows them further.
 */
export function filterValues(
  values: RuleValue[],
  filter: ValueFilter,
  wordOf: (name: string) => string,
): RuleValue[] {
  const wanted = filter.query.toLowerCase().split(/\s+/).filter(Boolean);
  return values.filter((v) => {
    if (filter.kind !== '' && v.kind !== filter.kind) return false;
    const haystack = `${wordOf(v.name)} {${v.name}}`.toLowerCase();
    return wanted.every((word) => haystack.includes(word));
  });
}

export interface ValueGroup {
  /** What gives these values: "trigger", "rule", or the place of a step such as "step/1". */
  from: string;
  values: RuleValue[];
}

/** The values under what gives them, in the order of their first appearance. */
export function groupValues(values: RuleValue[]): ValueGroup[] {
  const groups: ValueGroup[] = [];
  for (const value of values) {
    const group = groups.find((g) => g.from === value.from);
    if (group) group.values.push(value);
    else groups.push({ from: value.from, values: [value] });
  }
  return groups;
}

/**
 * Puts a value into a text, in place of the selection, and says where the cursor goes after it.
 * Without a known cursor it goes at the end, and a cursor beyond the text counts as the end.
 */
export function putAt(
  text: string,
  start: number | null,
  end: number | null,
  name: string,
): { text: string; cursor: number } {
  const from = Math.min(start ?? text.length, text.length);
  const to = Math.min(Math.max(end ?? text.length, from), text.length);
  const placeholder = `{${name}}`;
  return { text: text.slice(0, from) + placeholder + text.slice(to), cursor: from + placeholder.length };
}
