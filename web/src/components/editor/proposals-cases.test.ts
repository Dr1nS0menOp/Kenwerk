// SPDX-License-Identifier: Apache-2.0
// The two resolvers, one law (spec 105, section 4.4): the editor decides every shared case exactly
// as Go's document.Decide does, and the editor's real schema builds every result Go gives, because
// Go's allow-list is looser than the schema about what a block must contain.
import { getSchema } from '@tiptap/core';
import { Transform } from '@tiptap/pm/transform';
import { describe, expect, it } from 'vitest';
import { readSharedCases } from '../../shared-cases';
import { documentExtensions } from './extensions';
import { decideProposals, hasProposals, type Outcome } from './proposals';

const schema = getSchema(documentExtensions({ shared: true }));

interface Case {
  doc: unknown;
  accept: string[] | 'all';
  reject: string[] | 'all';
  result: unknown;
}

const cases = readSharedCases('internal/document/testdata/proposals/cases.json') as Record<string, Case>;

const decider =
  (c: Case) =>
  (id: string): Outcome | undefined => {
    if (c.accept === 'all' || c.accept.includes(id)) return 'accept';
    if (c.reject === 'all' || c.reject.includes(id)) return 'reject';
    return undefined;
  };

describe('the shared cases of the two resolvers', () => {
  it('are there to read', () => {
    expect(Object.keys(cases).length).toBeGreaterThanOrEqual(20);
  });

  for (const [name, c] of Object.entries(cases)) {
    it(name.replaceAll('-', ' '), () => {
      const expected = schema.nodeFromJSON(c.result);
      expected.check();
      const decided = decideProposals(new Transform(schema.nodeFromJSON(c.doc)), decider(c)).doc;
      decided.check();
      expect(decided.toJSON()).toEqual(expected.toJSON());
      if (c.accept === 'all' || c.reject === 'all') expect(hasProposals(decided)).toBe(false);
    });
  }
});
