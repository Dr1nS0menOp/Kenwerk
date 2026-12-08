// SPDX-License-Identifier: Apache-2.0
import { describe, expect, it } from 'vitest';
import { parseRulesFile, RulesFileError, rulesFileText } from './rule-files';

const definition = { trigger: { kind: 'page.published' }, actions: [{ type: 'add_label', label: 'new' }] };

describe('the file of an exported rule (PLT-034, PLT-106)', () => {
  it('holds one rule as the name and the definition, as it always did', () => {
    expect(JSON.parse(rulesFileText([{ name: 'Tag', definition }]))).toEqual({ name: 'Tag', definition });
  });
  it('holds several rules as a list of them', () => {
    const text = rulesFileText([
      { name: 'Tag', definition },
      { name: 'Tell', definition },
    ]);
    expect(JSON.parse(text)).toEqual([
      { name: 'Tag', definition },
      { name: 'Tell', definition },
    ]);
  });
  it('keeps nothing of a rule but its name and what it does, so no owner, account or address of the rule travels', () => {
    const text = rulesFileText([
      { name: 'Tag', definition, owner_id: 'u1', account_id: 'u1', id: 'r1' } as never,
    ]);
    expect(Object.keys(JSON.parse(text)).sort()).toEqual(['definition', 'name']);
  });
});

describe('importing a file of rules', () => {
  it('reads one rule or a list of them', () => {
    expect(parseRulesFile(JSON.stringify({ name: 'Tag', definition }))).toEqual([
      { name: 'Tag', definition },
    ]);
    expect(
      parseRulesFile(
        JSON.stringify([
          { name: 'A', definition },
          { name: 'B', definition },
        ]),
      ),
    ).toHaveLength(2);
  });
  it('refuses a file that is not JSON, or has a rule without a name or definition, and says which', () => {
    const reasonOf = (text: string) => {
      try {
        parseRulesFile(text);
      } catch (error) {
        return error instanceof RulesFileError ? error.reason : 'other';
      }
      return 'none';
    };
    expect(reasonOf('not json')).toBe('not_json');
    expect(reasonOf(JSON.stringify({ name: 'Tag' }))).toBe('not_rules');
    expect(reasonOf(JSON.stringify([{ name: 'A', definition }, { definition }]))).toBe('not_rules');
    expect(reasonOf(JSON.stringify([]))).toBe('not_rules');
    expect(reasonOf('42')).toBe('not_rules');
  });
});
