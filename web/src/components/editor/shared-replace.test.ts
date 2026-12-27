// SPDX-License-Identifier: Apache-2.0
// The writer of the editing service puts a decided text in the shared document without knowing the
// schema (spec 105, D104). What it writes must be what the editor's binding would have written: else
// opening the page would change the shared document, for everyone and in someone's name.
import { getSchema } from '@tiptap/core';
import { prosemirrorJSONToYXmlFragment, updateYFragment } from '@tiptap/y-tiptap';
import { describe, expect, it } from 'vitest';
import * as Y from 'yjs';
import { readSharedCases } from '../../shared-cases';
import { documentExtensions } from './extensions';
// The service is plain JavaScript without types.
// @ts-expect-error TS7016
import { replaceText as untypedReplaceText } from '../../../../collab/replace.mjs';

const replaceText = untypedReplaceText as (document: Y.Doc, page: unknown) => void;
const schema = getSchema(documentExtensions({ shared: true }));
const cases = readSharedCases('internal/document/testdata/proposals/cases.json') as Record<
  string,
  { doc: unknown; result: unknown }
>;

const body = (doc: Y.Doc) => doc.getXmlFragment('default');

/** What the editor's binding changes in the shared document when it has to show this page. */
function changesByTheBinding(doc: Y.Doc, page: unknown): number {
  let updates = 0;
  doc.on('update', () => updates++);
  doc.transact(() => {
    updateYFragment(doc, body(doc), schema.nodeFromJSON(page), { mapping: new Map(), isOMark: new Map() });
  });
  return updates;
}

describe('a text the editing service wrote', () => {
  for (const [name, { doc: from, result }] of Object.entries(cases)) {
    it(`is what the binding would have written: ${name.replaceAll('-', ' ')}`, () => {
      const doc = new Y.Doc();
      prosemirrorJSONToYXmlFragment(schema, from, body(doc));
      const page = schema.nodeFromJSON(result).toJSON() as unknown;
      doc.transact(() => replaceText(doc, page));
      expect(changesByTheBinding(doc, page)).toBe(0);
    });
  }

  it('has every mark under the name the binding gives it', () => {
    for (const type of Object.values(schema.marks)) {
      const mark = type.create({ id: 'p1', by: 'ann', href: '/x' }).toJSON() as unknown;
      const text = (marks: unknown[]) => ({
        type: 'doc',
        content: [{ type: 'paragraph', content: [{ type: 'text', text: 'words', marks }] }],
      });
      const doc = new Y.Doc();
      prosemirrorJSONToYXmlFragment(schema, text([]), body(doc));
      doc.transact(() => replaceText(doc, text([mark])));
      expect(changesByTheBinding(doc, text([mark])), type.name).toBe(0);
    }
  });
});
